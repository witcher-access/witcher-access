package updsig

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPublicKeyBuiltIn(t *testing.T) {
	k := Key()
	if k == nil {
		t.Fatal("PublicKey isn't a 32-byte key")
	}
	if bytes.Equal(k, make([]byte, ed25519.PublicKeySize)) {
		t.Fatal("PublicKey is all zeros")
	}
}

func TestStatement(t *testing.T) {
	sum := sha256.Sum256([]byte("x"))
	got := Statement("1.1", 42, sum[:])
	want := "witcher-access-update/1\nversion=1.1\nzip=Witcher-Access-1.1.zip\nsize=42\nsha256=2d711642b726b04401627ca9fbac32f5c8530fb1903cc4db02258717921a4881\n"
	if got != want {
		t.Fatalf("Statement:\n%q\nwant\n%q", got, want)
	}
}

func TestVersionOf(t *testing.T) {
	for name, want := range map[string]string{"Witcher-Access-1.1.zip": "1.1", "Witcher-Access-1.0.2.zip": "1.0.2",
		"Witcher-Access-1.zip": "", "witcher-access-1.1.zip": "", "Witcher-Access-1.1.zip.exe": "", "Witcher-Access-1.1a.zip": ""} {
		v, ok := VersionOf(name)
		if v != want || ok != (want != "") {
			t.Errorf("VersionOf(%q) = %q %v, want %q", name, v, ok, want)
		}
	}
}

func TestSignVerify(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	sum := sha256.Sum256([]byte("the zip"))
	sig, err := Sign(priv, "1.1", 7, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	if err := Verify(pub, "1.1", 7, sum[:], []byte(sig)); err != nil {
		t.Fatalf("a good signature: %v", err)
	}
	other := sha256.Sum256([]byte("another zip"))
	otherPub, _, _ := ed25519.GenerateKey(rand.Reader)
	// the bare hash signed (the first 598's way) doesn't pass
	bare := ed25519.Sign(priv, sum[:])
	for what, e := range map[string]error{
		"another version":    Verify(pub, "1.2", 7, sum[:], []byte(sig)),
		"another size":       Verify(pub, "1.1", 8, sum[:], []byte(sig)),
		"another zip":        Verify(pub, "1.1", 7, other[:], []byte(sig)),
		"another key":        Verify(otherPub, "1.1", 7, sum[:], []byte(sig)),
		"the bare hash":      Verify(pub, "1.1", 7, sum[:], []byte(b64(bare))),
		"not a signature":    Verify(pub, "1.1", 7, sum[:], []byte("hello")),
		"not a version":      Verify(pub, "1.x", 7, sum[:], []byte(sig)),
		"a .sig far too big": Verify(pub, "1.1", 7, sum[:], bytes.Repeat([]byte("A"), MaxSigBytes+1)),
	} {
		if !errors.Is(e, ErrBadSig) {
			t.Errorf("%s: %v, want ErrBadSig", what, e)
		}
	}
	if err := Verify(nil, "1.1", 7, sum[:], []byte(sig)); !errors.Is(err, ErrNoKey) {
		t.Errorf("no key: %v", err)
	}
}

func b64(b []byte) string { return base64.StdEncoding.EncodeToString(b) }

func makeZip(t *testing.T, path string, files map[string]string) {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for name, body := range files {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		f.Write([]byte(body))
	}
	w.Close()
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCheckAndLock(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	dir := t.TempDir()
	zp := filepath.Join(dir, ZipName("1.1"))
	makeZip(t, zp, map[string]string{"payload/a.txt": "a", "Read me.txt": "r"})
	data, _ := os.ReadFile(zp)
	sum := sha256.Sum256(data)
	sig, _ := Sign(priv, "1.1", int64(len(data)), sum[:])

	f, err := OpenLocked(zp)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	// while it is open, nobody may change, rename or delete it
	if w, err := os.OpenFile(zp, os.O_WRONLY, 0); err == nil {
		w.Close()
		t.Error("the zip could be opened for writing while locked")
	}
	if err := os.Rename(zp, zp+".moved"); err == nil {
		t.Error("the zip could be renamed while locked")
	}
	if err := os.Remove(zp); err == nil {
		t.Error("the zip could be deleted while locked")
	}
	// others may still read it
	if r, err := os.Open(zp); err != nil {
		t.Errorf("reading beside the lock: %v", err)
	} else {
		r.Close()
	}
	zr, err := Check(f, "1.1", []byte(sig), pub)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if _, err := Check(f, "1.2", []byte(sig), pub); !errors.Is(err, ErrBadSig) {
		t.Errorf("Check as another version: %v", err)
	}
	out := filepath.Join(dir, "out")
	os.Mkdir(out, 0o755)
	n, err := Unzip(zr, out, "payload/", nil)
	if err != nil || n != 1 {
		t.Fatalf("Unzip: %d %v", n, err)
	}
	if b, _ := os.ReadFile(filepath.Join(out, "a.txt")); string(b) != "a" {
		t.Errorf("a.txt: %q", b)
	}
	if exists(filepath.Join(out, "Read me.txt")) {
		t.Error("a file outside the prefix was unpacked")
	}
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func TestEntryPath(t *testing.T) {
	dst := `C:\x\unpacked`
	good := []string{"payload/a.txt", "payload/WitcherAccessSpeech/ad/clip.ogg", "Install Witcher Access.exe", "dir/", "console.txt", "com10.txt", "COM.txt"}
	for _, n := range good {
		if _, err := EntryPath(dst, n); err != nil {
			t.Errorf("%q refused: %v", n, err)
		}
	}
	bad := []string{"", "/abs", `\abs`, "C:/x", "../up", "a/../../up", "a/./b", "a//b", "x:stream", "nul", "NUL.txt", "a/con", "COM1.log", "lpt9",
		"COM¹", "lpt².txt", "a/COM³", "trail.", "trail ", "dir./a", "dir /a", "a\x00b", "a\tb", "a*b", "a?b", `a"b`, "a<b", "a>b", "a|b", "CONIN$", "conout$.txt", "nul .txt"}
	for _, n := range bad {
		if _, err := EntryPath(dst, n); err == nil {
			t.Errorf("%q let through", n)
		}
	}
}

func TestUnzipRefusesAndStops(t *testing.T) {
	dir := t.TempDir()
	open := func(files map[string]string) *zip.Reader {
		zp := filepath.Join(dir, "t.zip")
		makeZip(t, zp, files)
		data, _ := os.ReadFile(zp)
		zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatal(err)
		}
		return zr
	}
	out := filepath.Join(dir, "out")
	os.Mkdir(out, 0o755)
	// a bad name anywhere: nothing is written
	if _, err := Unzip(open(map[string]string{"a.txt": "a", "../b.txt": "b"}), out, "", nil); err == nil {
		t.Error("../b.txt let through")
	}
	if es, _ := os.ReadDir(out); len(es) != 0 {
		t.Errorf("files written before the refusal: %d", len(es))
	}
	// a bad name outside the prefix is skipped, not unpacked
	if n, err := Unzip(open(map[string]string{"payload/a.txt": "a", "../b.txt": "b"}), out, "payload/", nil); err != nil || n != 1 {
		t.Errorf("prefix: %d %v", n, err)
	}
	// stop: asked before the first file
	out2 := filepath.Join(dir, "out2")
	os.Mkdir(out2, 0o755)
	if _, err := Unzip(open(map[string]string{"a.txt": "a"}), out2, "", func() bool { return true }); !errors.Is(err, ErrStopped) {
		t.Errorf("stop: %v", err)
	}
	// stop while a big file is written: it is removed
	big := strings.Repeat("x", 3<<20)
	calls := 0
	_, err := Unzip(open(map[string]string{"big.bin": big}), out2, "", func() bool { calls++; return calls > 2 })
	if !errors.Is(err, ErrStopped) {
		t.Errorf("stop part way: %v", err)
	}
	if exists(filepath.Join(out2, "big.bin")) {
		t.Error("the half-written file was left")
	}
}

func TestUnzipRefusesLinks(t *testing.T) {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	w, _ := z.Create("a.txt")
	w.Write([]byte("a"))
	h := &zip.FileHeader{Name: "link"}
	h.SetMode(os.ModeSymlink | 0o777)
	w, _ = z.CreateHeader(h)
	w.Write([]byte("../../outside"))
	z.Close()
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	if _, err := Unzip(zr, out, "", nil); err == nil {
		t.Error("a link unpacked")
	}
	if es, _ := os.ReadDir(out); len(es) != 0 {
		t.Errorf("files written before the refusal: %d", len(es))
	}
}
