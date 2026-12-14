// Package updsig (build 598): what the speech helper, the installer and the
// release's sign tool share about an update, so the three can't drift apart.
// It uses neither the network nor other programs (the helper's network gate
// covers it).
//
// A release is installed only when its zip's signature checks against
// PublicKey. What is signed is a labelled statement, not the bare hash:
//
//	witcher-access-update/1
//	version=1.1
//	zip=Witcher-Access-1.1.zip
//	size=123456
//	sha256=<the zip's SHA-256, in lowercase hex>
//
// (each line ending in a line feed), so a signature can't be moved to
// another version's zip or name. The helper and the installer rebuild the
// statement from the version, the zip's name and its size, and check that.
//
// A test zip (make_release.py --test-update, for trying an update on the
// maintainer's own PC) is signed with a separate test key, TestPublicKey,
// over a statement headed witcher-access-update-test/1. The helper and the
// installer take it only when run for an update test (the helper's
// -updatetest, the installer's -updatetest), and then take nothing else; a
// normal update refuses a test-signed zip on both counts, the head and the
// key.
//
// The zip is opened once (OpenLocked: others may read it, but nobody may
// write, rename or delete it while it is open), checked on that handle, and
// unpacked from the same handle (Check, then Unzip), so what was checked is
// what is unpacked.
package updsig

import (
	"archive/zip"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"golang.org/x/sys/windows"
)

const (
	MaxZipBytes    = 1 << 30 // a release zip over 1 GB is refused
	MaxSigBytes    = 4096
	MaxUnpackBytes = 3 << 30 // all the zip's files together, unpacked
	MaxUnpackFiles = 50000
	statementHead  = "witcher-access-update/1"
	testHead       = "witcher-access-update-test/1"
)

var (
	versionRe  = regexp.MustCompile(`^[0-9]{1,6}(\.[0-9]{1,6}){1,3}$`)
	ErrBadSig  = errors.New("the signature doesn't match")
	ErrNoKey   = errors.New("no update key")
	ErrStopped = errors.New("stopped")
)

// ValidVersion: "1.0", "1.0.2" (two to four numbers)
func ValidVersion(v string) bool { return versionRe.MatchString(v) }

// ZipName: the release zip's name for a version, the same as
// make_release.py's zip_name and the GitHub release's asset
func ZipName(v string) string { return "Witcher-Access-" + v + ".zip" }

// VersionOf: the version in a release zip's name ("Witcher-Access-1.1.zip"
// gives "1.1"), or false for any other name
func VersionOf(name string) (string, bool) {
	v, ok := strings.CutPrefix(name, "Witcher-Access-")
	if !ok {
		return "", false
	}
	v, ok = strings.CutSuffix(v, ".zip")
	if !ok || !ValidVersion(v) {
		return "", false
	}
	return v, true
}

// Key: PublicKey decoded, or nil if it isn't a key
func Key() ed25519.PublicKey { return DecodeKey(PublicKey) }

// TestKey: TestPublicKey decoded, or nil; only for an update test
func TestKey() ed25519.PublicKey { return DecodeKey(TestPublicKey) }

// DecodeKey: a public key in base64, or nil
func DecodeKey(s string) ed25519.PublicKey {
	k, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	if err != nil || len(k) != ed25519.PublicKeySize {
		return nil
	}
	return ed25519.PublicKey(k)
}

// Statement: what is signed for version v's zip of size bytes with the
// SHA-256 sum
func Statement(v string, size int64, sum []byte) string {
	return StatementFor(false, v, size, sum)
}

// StatementFor: Statement, or with test the update test's statement
func StatementFor(test bool, v string, size int64, sum []byte) string {
	head := statementHead
	if test {
		head = testHead
	}
	return fmt.Sprintf("%s\nversion=%s\nzip=%s\nsize=%d\nsha256=%s\n", head, v, ZipName(v), size, hex.EncodeToString(sum))
}

// Sign: the .sig file's text for version v's zip (the sign tool's, and the
// tests')
func Sign(priv ed25519.PrivateKey, v string, size int64, sum []byte) (string, error) {
	return SignFor(false, priv, v, size, sum)
}

// SignFor: Sign, or with test a test zip's signature
func SignFor(test bool, priv ed25519.PrivateKey, v string, size int64, sum []byte) (string, error) {
	if !ValidVersion(v) {
		return "", fmt.Errorf("%q isn't a version", v)
	}
	return base64.StdEncoding.EncodeToString(ed25519.Sign(priv, []byte(StatementFor(test, v, size, sum)))) + "\n", nil
}

// Verify: sig (the .sig file's text) is pub's signature of the statement
// for version v's zip of size bytes with the SHA-256 sum
func Verify(pub ed25519.PublicKey, v string, size int64, sum, sig []byte) error {
	return VerifyFor(false, pub, v, size, sum, sig)
}

// VerifyFor: Verify, or with test against the update test's statement
func VerifyFor(test bool, pub ed25519.PublicKey, v string, size int64, sum, sig []byte) error {
	if len(pub) != ed25519.PublicKeySize {
		return ErrNoKey
	}
	if !ValidVersion(v) {
		return fmt.Errorf("%w: %q isn't a version", ErrBadSig, v)
	}
	if len(sig) > MaxSigBytes {
		return fmt.Errorf("%w: the .sig file is too big", ErrBadSig)
	}
	s, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sig)))
	if err != nil || len(s) != ed25519.SignatureSize {
		return fmt.Errorf("%w: the .sig file isn't a signature", ErrBadSig)
	}
	if len(sum) != sha256.Size || !ed25519.Verify(pub, []byte(StatementFor(test, v, size, sum)), s) {
		return ErrBadSig
	}
	return nil
}

// Digest: the SHA-256 of everything r gives, and how many bytes that was
func Digest(r io.Reader) ([]byte, int64, error) {
	h := sha256.New()
	n, err := io.Copy(h, r)
	if err != nil {
		return nil, n, err
	}
	return h.Sum(nil), n, nil
}

// OpenLocked: the file opened for reading, sharing only reading: while it is
// open nobody can write to it, rename it or delete it
func OpenLocked(path string) (*os.File, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil,
		windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(h), path), nil
}

// Check: f (from OpenLocked) is version v's release zip, signed with pub;
// the zip is read from the same handle afterwards
func Check(f *os.File, v string, sig []byte, pub ed25519.PublicKey) (*zip.Reader, error) {
	return CheckFor(false, f, v, sig, pub)
}

// CheckFor: Check, or with test against the update test's statement
func CheckFor(test bool, f *os.File, v string, sig []byte, pub ed25519.PublicKey) (*zip.Reader, error) {
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	size := st.Size()
	if size > MaxZipBytes {
		return nil, fmt.Errorf("the zip is %d bytes, more than %d", size, int64(MaxZipBytes))
	}
	sum, n, err := Digest(io.NewSectionReader(f, 0, size))
	if err != nil {
		return nil, err
	}
	if n != size {
		return nil, fmt.Errorf("the zip changed while it was read")
	}
	if err := VerifyFor(test, pub, v, size, sum, sig); err != nil {
		return nil, err
	}
	return zip.NewReader(f, size)
}

// EntryPath: where a zip's entry goes under dst, or an error for a name that
// would leave it (an absolute path, a drive, "..", a stream after a colon)
// or that Windows treats in its own way (a device name such as NUL or COM¹,
// a part ending in a dot or a space, a character Windows doesn't allow)
func EntryPath(dst, name string) (string, error) {
	n := strings.ReplaceAll(name, `\`, "/")
	if n == "" || strings.HasPrefix(n, "/") || strings.ContainsAny(n, `:*?"<>|`) {
		return "", fmt.Errorf("a file in the zip has a name that isn't allowed: %q", name)
	}
	for _, r := range n {
		if r < 32 || r == 0x7f {
			return "", fmt.Errorf("a file in the zip has a name that isn't allowed: %q", name)
		}
	}
	rel := filepath.FromSlash(strings.TrimSuffix(n, "/"))
	if !filepath.IsLocal(rel) {
		return "", fmt.Errorf("a file in the zip would go outside its folder: %q", name)
	}
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if part == "" || part == "." || part == ".." {
			return "", fmt.Errorf("a file in the zip would go outside its folder: %q", name)
		}
		if strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") || reservedName(part) {
			return "", fmt.Errorf("a file in the zip has a name that isn't allowed: %q", name)
		}
	}
	out := filepath.Join(dst, rel)
	if r, err := filepath.Rel(dst, out); err != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("a file in the zip would go outside its folder: %q", name)
	}
	return out, nil
}

// reservedName: a Windows device name, with or without an extension ("CON",
// "nul.txt", "COM1.log", "LPT²"): Windows opens the device instead
func reservedName(part string) bool {
	base := []rune(strings.ToUpper(strings.TrimRight(strings.SplitN(part, ".", 2)[0], " ")))
	switch string(base) {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return true
	}
	if len(base) != 4 {
		return false
	}
	head := string(base[:3])
	d := base[3]
	return (head == "COM" || head == "LPT") && (d >= '0' && d <= '9' || d == '¹' || d == '²' || d == '³')
}

// Unzip: the zip's files whose names start with prefix ("" for all, else a
// folder such as "payload/"), into dst without the prefix. dst must exist
// and is expected to be empty: files are created, never overwritten. The
// whole zip is refused, before anything is written, for a name that would
// leave dst, a link, or too many or too big files. stop (may be nil) is
// asked between files and while one is written; when it says yes, Unzip
// returns ErrStopped. Returns how many files were written.
func Unzip(zr *zip.Reader, dst, prefix string, stop func() bool) (int, error) {
	type job struct {
		f   *zip.File
		out string
		dir bool
	}
	var jobs []job
	var total uint64
	for _, f := range zr.File {
		name := strings.ReplaceAll(f.Name, `\`, "/")
		if prefix != "" {
			rest, ok := strings.CutPrefix(name, prefix)
			if !ok {
				continue
			}
			if rest == "" {
				continue // the prefix's own folder
			}
			name = rest
		}
		out, err := EntryPath(dst, name)
		if err != nil {
			return 0, err
		}
		if m := f.Mode(); m&os.ModeSymlink != 0 || m&(os.ModeDevice|os.ModeNamedPipe|os.ModeSocket|os.ModeCharDevice|os.ModeIrregular) != 0 {
			return 0, fmt.Errorf("a file in the zip is a link, which isn't allowed: %q", f.Name)
		}
		total += f.UncompressedSize64
		if total > MaxUnpackBytes {
			return 0, fmt.Errorf("the zip unpacks to more than %d MB", MaxUnpackBytes>>20)
		}
		jobs = append(jobs, job{f, out, f.FileInfo().IsDir() || strings.HasSuffix(name, "/")})
		if len(jobs) > MaxUnpackFiles {
			return 0, fmt.Errorf("the zip has more than %d files", MaxUnpackFiles)
		}
	}
	stopped := func() bool { return stop != nil && stop() }
	n := 0
	for _, j := range jobs {
		if stopped() {
			return n, ErrStopped
		}
		if j.dir {
			if err := os.MkdirAll(j.out, 0o755); err != nil {
				return n, err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(j.out), 0o755); err != nil {
			return n, err
		}
		if err := unzipOne(j.f, j.out, stopped); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// stopReader: a reader that ends with ErrStopped once stop says so
type stopReader struct {
	r    io.Reader
	stop func() bool
}

func (s stopReader) Read(p []byte) (int, error) {
	if s.stop() {
		return 0, ErrStopped
	}
	if len(p) > 1<<20 {
		p = p[:1<<20] // asked at least every megabyte
	}
	return s.r.Read(p)
}

func unzipOne(f *zip.File, out string, stop func() bool) error {
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	w, err := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	n, err := io.Copy(w, stopReader{io.LimitReader(rc, int64(f.UncompressedSize64)+1), stop})
	if cerr := w.Close(); err == nil {
		err = cerr
	}
	if err == nil && uint64(n) != f.UncompressedSize64 {
		err = fmt.Errorf("%s isn't the size the zip says", f.Name)
	}
	if err != nil {
		os.Remove(out)
	}
	return err
}
