package main

// Tests for online.go (575; 598: the update from GitHub) against a local HTTPS test server: nothing here
// reaches the internet.

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"witcheraccess/speech/updsig"
)

// testServer: a local HTTPS server; onlineClient trusts it for the test
func testServer(t *testing.T, h http.HandlerFunc) (*httptest.Server, string) {
	t.Helper()
	srv := httptest.NewTLSServer(h)
	old, oldBase := onlineClient, onlineTestBase
	onlineClient = func(timeout time.Duration) *http.Client {
		c := srv.Client()
		c.Timeout = timeout
		return c
	}
	onlineTestBase = srv.URL + "/"
	t.Cleanup(func() { onlineClient, onlineTestBase = old, oldBase; srv.Close() })
	return srv, srv.URL + "/"
}

// smallZip: a saved report as saveReport makes one
func smallZip(t *testing.T, dir string, logSize int, random bool) string {
	t.Helper()
	p := filepath.Join(dir, "Witcher Access report 2026-12-09 15-30.zip")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(f)
	log := make([]byte, logSize)
	if random {
		rand.Read(log) // doesn't compress: the zip stays big
	} else {
		for i := range log {
			log[i] = "abc\n"[i%4]
		}
	}
	for name, data := range map[string][]byte{"report.txt": []byte("What went wrong: the drowner hit me.\r\n"),
		"scriptslog.txt": log, "speechqueue.txt": []byte("12:00:00.000 hello\r\n")} {
		hw, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		hw.Write(data)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()
	return p
}

// placeholderBase: the address as it stands before a deploy fills it in
// (reportBaseURL is the real one once filled in, so tests of the
// placeholder never reach the live service)
const placeholderBase = "https://REPLACE-ME.example/"

func TestOnlineReady(t *testing.T) {
	if onlineReady(placeholderBase) {
		t.Error("the placeholder counts as ready")
	}
	if !strings.Contains(reportBaseURL, "REPLACE-ME") && !onlineReady(reportBaseURL) {
		t.Errorf("the filled-in address is not ready: %q", reportBaseURL)
	}
	for base, want := range map[string]bool{
		"https://witcher-access.someone.workers.dev/": true,
		"https://witcher-access.someone.workers.dev":  false, // no slash
		"http://witcher-access.someone.workers.dev/":  false, // not HTTPS
		"":                            false,
		"https://<name>.workers.dev/": false,
		"https://witcher-access.someone.workers.dev/x/":    false, // a path
		"https://.workers.dev/":                            false,
		"https://evil.example/":                            false, // not workers.dev, and no domain of our own set
		"https://a@witcher-access.someone.workers.dev/":    false,
		"https://witcher-access.someone.workers.dev.evil/": false,
		"https://127.0.0.1:8443/":                          false,
		"https://x.com#.workers.dev/":                      false, // the host is x.com
		"https://x.com?.workers.dev/":                      false,
		"https://x.com/#.workers.dev/":                     false,
		"https://x%2ecom.workers.dev/":                     false,
		"https://user:pw@a.workers.dev/":                   false,
		"https://a..workers.dev/":                          false, // an empty label
		"https://a.workers.dev:443/":                       false,
		"https://-a.workers.dev/":                          false,
		"https://A.Workers.dev/":                           false,
		"https://workers.dev/":                             false,
		"https://witcher-access.x-y1.workers.dev/":         true,
	} {
		if onlineReady(base) != want {
			t.Errorf("onlineReady(%q) wanted %v", base, want)
		}
	}
}

func TestSendSuccess(t *testing.T) {
	var got struct {
		method, path, ctype string
		length              int64
		body                []byte
	}
	_, base := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		got.method, got.path, got.ctype = r.Method, r.URL.Path, r.Header.Get("Content-Type")
		got.length = r.ContentLength
		got.body, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(201)
		w.Write([]byte(`{"ref":"K7M4Q2"}`))
	})
	p := smallZip(t, t.TempDir(), 1000, false)
	res, trimmed := sendSaved(base, p)
	if res.kind != "sent" || res.ref != "K7M4Q2" || trimmed {
		t.Fatalf("got %+v trimmed %v", res, trimmed)
	}
	if got.method != "POST" || got.path != "/report" || got.ctype != "application/zip" || !bytes.HasPrefix(got.body, []byte("PK\x03\x04")) {
		t.Errorf("the request: %s %s %s, %d bytes", got.method, got.path, got.ctype, len(got.body))
	}
	// the Worker refuses a report without its size (411), before reading it
	if got.length != int64(len(got.body)) || got.length <= 0 {
		t.Errorf("Content-Length %d for %d bytes", got.length, len(got.body))
	}
	want := "Report sent. Your reference is K 7 M 4 Q 2. Quote it on the Nexus page. Back in the game."
	if s := sendWords(res, "your Documents folder"); s != want {
		t.Errorf("words: %q", s)
	}
	if sp := sentPath(p, res.ref); !strings.HasSuffix(sp, "15-30 sent K7M4Q2.zip") {
		t.Errorf("sentPath %q", sp)
	}
	// a yes with no reference we know: not counted as sent, the file kept
	for _, body := range []string{`{"ref":"<b>"}`, ``, `{"ok":true}`} {
		_, base2 := testServer(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(body)) })
		res, _ := sendSaved(base2, p)
		if res.kind != "badanswer" || res.ref != "" {
			t.Errorf("odd answer %q: %+v", body, res)
		}
		if s := sendWords(res, "x"); !strings.HasPrefix(s, "Could not send: the report service gave an answer it doesn't recognise. Your report is saved on your PC, in x.") {
			t.Errorf("odd answer words: %q", s)
		}
	}
}

// redirects are never followed: the zip goes nowhere else, and a 301 or
// 302 (which would turn the POST into a GET) never says "sent"
func TestSendNoRedirects(t *testing.T) {
	p := smallZip(t, t.TempDir(), 1000, false)
	for _, code := range []int{301, 302, 307, 308} {
		var elsewhere atomic.Int32
		_, base := testServer(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/elsewhere" {
				elsewhere.Add(1)
				w.WriteHeader(201)
				w.Write([]byte(`{"ref":"K7M4Q2"}`))
				return
			}
			http.Redirect(w, r, "/elsewhere", code)
		})
		res, _ := sendSaved(base, p)
		if res.kind != "refused" || elsewhere.Load() != 0 {
			t.Errorf("HTTP %d: %+v, %d requests followed", code, res, elsewhere.Load())
		}
	}
}

func TestSendFailures(t *testing.T) {
	p := smallZip(t, t.TempDir(), 1000, false)
	where := "your Documents folder, in The Witcher 3, in Witcher Access reports"
	for code, kind := range map[int]string{429: "busy", 413: "toobig", 503: "full", 500: "refused", 400: "refused", 404: "refused"} {
		_, base := testServer(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(code) })
		res, _ := sendSaved(base, p)
		if res.kind != kind {
			t.Errorf("HTTP %d: got %+v, wanted %s", code, res, kind)
		}
		if s := sendWords(res, where); !strings.HasPrefix(s, "Could not send: ") || !strings.Contains(s, "Your report is saved on your PC, in "+where+".") {
			t.Errorf("HTTP %d words: %q", code, s)
		}
	}
	// no connection: the server has gone
	srv, base := testServer(t, func(w http.ResponseWriter, r *http.Request) {})
	srv.Close()
	res, _ := sendSaved(base, p)
	if res.kind != "noconn" {
		t.Errorf("closed server: %+v", res)
	}
	want := "Could not send: no connection. Your report is saved on your PC, in " + where + ". You can send that file as the Nexus page says. Back in the game."
	if s := sendWords(res, where); s != want {
		t.Errorf("no connection words: %q", s)
	}
	// too slow: the time limit ends it, as no connection
	_, slow := testServer(t, func(w http.ResponseWriter, r *http.Request) { time.Sleep(time.Second) })
	old := onlineClient
	onlineClient = func(time.Duration) *http.Client { c := old(0); c.Timeout = 100 * time.Millisecond; return c }
	if res, _ := sendSaved(slow, p); res.kind != "noconn" {
		t.Errorf("timeout: %+v", res)
	}
	onlineClient = old
	// the saved file has gone
	if res, _ := sendSaved(base, filepath.Join(t.TempDir(), "gone.zip")); res.kind != "noread" || !strings.Contains(sendWords(res, where), "the saved file can't be read") {
		t.Errorf("missing file: %+v", res)
	}
}

func TestSendPlaceholderRefused(t *testing.T) {
	var hits atomic.Int32
	testServer(t, func(w http.ResponseWriter, r *http.Request) { hits.Add(1) })
	p := smallZip(t, t.TempDir(), 1000, false)
	res, _ := sendSaved(placeholderBase, p)
	if res.kind != "notsetup" || hits.Load() != 0 {
		t.Errorf("placeholder: %+v, %d requests", res, hits.Load())
	}
	if s := sendWords(res, "x"); !strings.HasPrefix(s, "Could not send: sending isn't set up in this copy of the helper.") {
		t.Errorf("words: %q", s)
	}
	if res, _ := sendSaved("http://127.0.0.1:1/", p); res.kind != "notsetup" {
		t.Errorf("plain HTTP: %+v", res)
	}
}

func TestSendableTrims(t *testing.T) {
	dir := t.TempDir()
	p := smallZip(t, dir, 6<<20, true) // 6 MB that won't compress
	before, _ := os.ReadFile(p)
	data, trimmed, err := sendable(p)
	if err != nil || !trimmed || len(data) > reportMaxBytes {
		t.Fatalf("err %v, trimmed %v, %d bytes", err, trimmed, len(data))
	}
	after, _ := os.ReadFile(p)
	if !bytes.Equal(before, after) {
		t.Error("the file on the PC changed")
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]string{}
	for _, f := range z.File {
		rc, _ := f.Open()
		b, _ := io.ReadAll(rc)
		rc.Close()
		seen[f.Name] = string(b)
	}
	if !strings.Contains(seen["report.txt"], "the drowner hit me") {
		t.Error("the message was cut")
	}
	if !strings.HasPrefix(seen["scriptslog.txt"], "(the start of this file was cut") {
		t.Error("the log's cut isn't said")
	}
	// small: sent as it is
	q := smallZip(t, t.TempDir(), 1000, false)
	small, _ := os.ReadFile(q)
	if data, trimmed, _ := sendable(q); trimmed || !bytes.Equal(data, small) {
		t.Error("a small zip was changed")
	}
}

func TestNewerVersion(t *testing.T) {
	for _, c := range []struct {
		latest, mine string
		want         bool
	}{
		{"1.1", "1.0", true}, {"1.0.1", "1.0", true}, {"1.10", "1.9", true}, {"2.0", "1.9.9", true},
		{"1.0", "1.0", false}, {"1.0.0", "1.0", false}, {"0.9", "1.0", false},
		{"", "1.0", false}, {"1.1-beta", "1.0", false}, {"<html>", "1.0", false}, {" 1.1", "1.0", true},
	} {
		if got := newerVersion(c.latest, c.mine); got != c.want {
			t.Errorf("newerVersion(%q, %q) = %v", c.latest, c.mine, got)
		}
	}
}

// ---------------------------------------------------------------- the update check and download (598)

// releaseServer: a local stand-in for GitHub: the latest release at
// /releases/latest (from testdata/release_latest.json, for version v with
// its zip and .sig), the files at /dl/. assetPrefix points at it.
type relFiles struct {
	zip, sig []byte
	v        string
	hits     atomic.Int32
	zipHits  atomic.Int32
	status   int // the release's answer: 0 = 200
}

func releaseServer(t *testing.T, f *relFiles) string {
	t.Helper()
	var base string
	_, base = testServer(t, func(w http.ResponseWriter, r *http.Request) {
		f.hits.Add(1)
		switch r.URL.Path {
		case "/releases/latest":
			if f.status != 0 {
				w.WriteHeader(f.status)
				return
			}
			w.Write(releaseJSON(t, base+"dl/", f.v, int64(len(f.zip)), int64(len(f.sig))))
		case "/dl/" + zipName(f.v):
			f.zipHits.Add(1)
			w.Header().Set("Content-Length", strconv.Itoa(len(f.zip)))
			w.Write(f.zip)
		case "/dl/" + zipName(f.v) + ".sig":
			w.Write(f.sig)
		default:
			w.WriteHeader(404)
		}
	})
	old := assetPrefix
	assetPrefix = base + "dl/"
	t.Cleanup(func() { assetPrefix = old })
	return base
}

// releaseJSON: the fixture, for version v, its files under prefix
func releaseJSON(t *testing.T, prefix, v string, zipSize, sigSize int64) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "release_latest.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := strings.ReplaceAll(string(b), "https://github.com/witcher-access/witcher-access/releases/download/v1.1/", prefix)
	s = strings.ReplaceAll(s, "1.1", v)
	s = strings.Replace(s, `"size": 209715200`, `"size": `+strconv.FormatInt(zipSize, 10), 1)
	s = strings.Replace(s, `"size": 89`, `"size": `+strconv.FormatInt(sigSize, 10), 1)
	return []byte(s)
}

// testKey: a key of the test's own in place of the helper's
func testKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	old := publicKey
	publicKey = func() ed25519.PublicKey { return pub }
	t.Cleanup(func() { publicKey = old })
	return priv
}

// updTestKey: a key of the test's own in place of the helper's
// update-test key
func updTestKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	old := testPublicKey
	testPublicKey = func() ed25519.PublicKey { return pub }
	t.Cleanup(func() { testPublicKey = old })
	return priv
}

// signTestBytes: the .sig of version v's test zip, as sign -test makes it
func signTestBytes(priv ed25519.PrivateKey, v string, data []byte) []byte {
	d := sha256.Sum256(data)
	sig, err := updsig.SignFor(true, priv, v, int64(len(data)), d[:])
	if err != nil {
		panic(err)
	}
	return []byte(sig)
}

// signBytes: the .sig of version v's zip, as tools/release/sign makes it
func signBytes(priv ed25519.PrivateKey, v string, data []byte) []byte {
	d := sha256.Sum256(data)
	sig, err := updsig.Sign(priv, v, int64(len(data)), d[:])
	if err != nil {
		panic(err)
	}
	return []byte(sig)
}

// installerZip: a release zip as make_release.py makes one
func installerZip(t *testing.T, extra map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	files := map[string]string{installerExe: "MZ installer", "payload/manifest.txt": "x", "Read me.txt": "Witcher Access 9.9\r\n"}
	for k, v := range extra {
		files[k] = v
	}
	for name, body := range files {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(body))
	}
	big := make([]byte, 300<<10) // enough for the percent steps
	rand.Read(big)
	w, _ := z.CreateHeader(&zip.FileHeader{Name: "payload/big.bin", Method: zip.Store})
	w.Write(big)
	z.Close()
	return buf.Bytes()
}

func TestParseRelease(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("testdata", "release_latest.json"))
	if err != nil {
		t.Fatal(err)
	}
	r, err := parseRelease(b)
	if err != nil {
		t.Fatal(err)
	}
	want := release{version: "1.1", tag: "v1.1",
		zipURL: "https://github.com/witcher-access/witcher-access/releases/download/v1.1/Witcher-Access-1.1.zip", zipSize: 209715200,
		sigURL: "https://github.com/witcher-access/witcher-access/releases/download/v1.1/Witcher-Access-1.1.zip.sig", sigSize: 89}
	if r != want {
		t.Fatalf("got %+v", r)
	}
	s := string(b)
	for name, c := range map[string]struct{ from, to string }{
		"draft":               {`"draft": false`, `"draft": true`},
		"pre-release":         {`"prerelease": false`, `"prerelease": true`},
		"tag not a version":   {`"tag_name": "v1.1"`, `"tag_name": "latest"`},
		"tag with a suffix":   {`"tag_name": "v1.1"`, `"tag_name": "v1.1-beta"`},
		"no .sig":             {`"name": "Witcher-Access-1.1.zip.sig"`, `"name": "notes.txt"`},
		"no zip":              {`"name": "Witcher-Access-1.1.zip",`, `"name": "other.zip",`},
		"zip elsewhere":       {`"https://github.com/witcher-access/witcher-access/releases/download/v1.1/Witcher-Access-1.1.zip"`, `"https://evil.example/Witcher-Access-1.1.zip"`},
		"sig on another repo": {`"https://github.com/witcher-access/witcher-access/releases/download/v1.1/Witcher-Access-1.1.zip.sig"`, `"https://github.com/someone/else/releases/download/v1.1/Witcher-Access-1.1.zip.sig"`},
		"zip over http":       {`"https://github.com/witcher-access/witcher-access/releases/download/v1.1/Witcher-Access-1.1.zip"`, `"http://github.com/witcher-access/witcher-access/releases/download/v1.1/Witcher-Access-1.1.zip"`},
		"zip not uploaded": {`"state": "uploaded",
      "size": 209715200`, `"state": "starter",
      "size": 209715200`},
		"sig too big": {`"size": 89`, `"size": 5000`},
		"zip no size": {`"size": 209715200`, `"size": 0`},
	} {
		bad := strings.Replace(s, c.from, c.to, 1)
		if bad == s {
			t.Fatalf("%s: the fixture didn't change", name)
		}
		if r, err := parseRelease([]byte(bad)); err == nil {
			t.Errorf("%s: accepted %+v", name, r)
		}
	}
	// "V" and three numbers are fine; a zip over 1 GB is kept (refused out loud later)
	ok := strings.ReplaceAll(s, "1.1", "1.2.3")
	ok = strings.Replace(ok, `"tag_name": "v1.2.3"`, `"tag_name": "V1.2.3"`, 1)
	ok = strings.Replace(ok, `"size": 209715200`, `"size": 2147483648`, 1)
	if r, err := parseRelease([]byte(ok)); err != nil || r.version != "1.2.3" || r.zipSize != 2<<30 {
		t.Errorf("V1.2.3: %+v %v", r, err)
	}
	for _, junk := range []string{"", "<html>sign in</html>", "[]", `{"message":"Not Found"}`} {
		if _, err := parseRelease([]byte(junk)); err == nil {
			t.Errorf("accepted %q", junk)
		}
	}
}

func TestAllowedURL(t *testing.T) {
	for _, c := range []struct {
		u    string
		want bool
	}{
		{"https://github.com/witcher-access/witcher-access/releases/download/v1.1/a.zip", true},
		{"https://objects.githubusercontent.com/x", true},
		{"https://release-assets.githubusercontent.com/github-production-release-asset/1?sig=x", true},
		{"https://GitHub.com/x", true},
		{"http://github.com/x", false},
		{"https://github.com:8443/x", false},
		{"https://user@github.com/x", false},
		{"https://github.com.evil.example/x", false},
		{"https://evilgithub.com/x", false},
		{"https://api.github.com/x", false},
		{"https://raw.githubusercontent.com/x", false},
		{"ftp://github.com/x", false},
		{"//github.com/x", false},
		{"https:github.com", false},
		{"", false},
	} {
		if got := allowedURL(c.u, downloadHosts); got != c.want {
			t.Errorf("allowedURL(%q) = %v", c.u, got)
		}
	}
	if !allowedURL("https://api.github.com/repos/witcher-access/witcher-access/releases/latest", apiHosts) ||
		allowedURL("https://github.com/x", apiHosts) {
		t.Error("the API's hosts")
	}
	if !allowedURL(releasesAPI, apiHosts) {
		t.Error("the helper's own release address isn't allowed")
	}
}

func TestRedirectRule(t *testing.T) {
	rule := redirectRule(downloadHosts)
	get := func(u string) *http.Request { r, _ := http.NewRequest("GET", u, nil); return r }
	first := get("https://github.com/witcher-access/witcher-access/releases/download/v1.1/a.zip")
	if err := rule(get("https://release-assets.githubusercontent.com/x?sig=1"), []*http.Request{first}); err != nil {
		t.Errorf("GitHub's own redirect refused: %v", err)
	}
	if err := rule(get("https://evil.example/a.zip"), []*http.Request{first}); err == nil {
		t.Error("a redirect off GitHub followed")
	}
	if err := rule(get("http://objects.githubusercontent.com/x"), []*http.Request{first}); err == nil {
		t.Error("a redirect to http followed")
	}
	post, _ := http.NewRequest("POST", "https://github.com/x", nil)
	if err := rule(get("https://objects.githubusercontent.com/x"), []*http.Request{post}); err == nil {
		t.Error("a redirect of a POST followed")
	}
	put, _ := http.NewRequest("PUT", "https://objects.githubusercontent.com/x", nil)
	if err := rule(put, []*http.Request{first}); err == nil {
		t.Error("a redirect as a PUT followed")
	}
	via := []*http.Request{first, first, first, first, first}
	if err := rule(get("https://objects.githubusercontent.com/x"), via); err == nil {
		t.Error("a sixth redirect followed")
	}
	// the API: never to the download hosts
	if err := redirectRule(apiHosts)(get("https://github.com/x"), []*http.Request{get(releasesAPI)}); err == nil {
		t.Error("the API's request followed off api.github.com")
	}
}

// the real client: a redirect off the allowed hosts is never reached
func TestRedirectOffGitHub(t *testing.T) {
	var away atomic.Int32
	other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { away.Add(1) }))
	defer other.Close()
	_, base := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest", "/dl/a.zip", "/dl/a.sig":
			http.Redirect(w, r, other.URL+"/x", 302)
		case "/dl/hop.sig":
			http.Redirect(w, r, "/dl/real.sig", 302) // within the allowed hosts: followed
		case "/dl/real.sig":
			w.Write([]byte("signature"))
		}
	})
	if _, err := latestRelease(base + "releases/latest"); err == nil {
		t.Error("the release followed off GitHub")
	}
	if _, err := fetchSmall(context.Background(), base+"dl/a.sig", 100); err == nil {
		t.Error("the .sig followed off GitHub")
	}
	if err := download(context.Background(), base+"dl/a.zip", filepath.Join(t.TempDir(), "a.zip"), 10, nil); err == nil {
		t.Error("the zip followed off GitHub")
	}
	if away.Load() != 0 {
		t.Errorf("%d requests reached the other host", away.Load())
	}
	if b, err := fetchSmall(context.Background(), base+"dl/hop.sig", 100); err != nil || string(b) != "signature" {
		t.Errorf("a redirect within GitHub: %q %v", b, err)
	}
	// and never anywhere but GitHub to start with
	if _, err := latestRelease("https://evil.example/releases/latest"); err == nil {
		t.Error("a release address off GitHub used")
	}
	if err := download(context.Background(), "https://evil.example/a.zip", filepath.Join(t.TempDir(), "a.zip"), 10, nil); err == nil {
		t.Error("a zip off GitHub downloaded")
	}
}

func TestLatestRelease(t *testing.T) {
	f := &relFiles{v: "9.9", zip: []byte("zip"), sig: []byte("sig")}
	base := releaseServer(t, f)
	r, err := latestRelease(base + "releases/latest")
	if err != nil || r.version != "9.9" || r.zipURL != base+"dl/"+zipName("9.9") || r.zipSize != 3 {
		t.Fatalf("%+v %v", r, err)
	}
	f.status = 404
	if _, err := latestRelease(base + "releases/latest"); err == nil || !strings.Contains(err.Error(), "no release") {
		t.Errorf("404: %v", err)
	}
	f.status = 403 // GitHub's limit of 60 an hour
	if _, err := latestRelease(base + "releases/latest"); err == nil || !strings.Contains(err.Error(), "403") {
		t.Errorf("403: %v", err)
	}
}

// the request GitHub sees: a GET with our name, GitHub's JSON asked for, no token
func TestLatestReleaseRequest(t *testing.T) {
	var got http.Header
	var method string
	_, base := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		got, method = r.Header.Clone(), r.Method
		w.WriteHeader(404)
	})
	latestRelease(base + "releases/latest")
	if method != "GET" || got.Get("User-Agent") != userAgent || got.Get("Accept") != "application/vnd.github+json" ||
		got.Get("Authorization") != "" || got.Get("Cookie") != "" {
		t.Errorf("%s %v", method, got)
	}
}

func TestDownload(t *testing.T) {
	body := bytes.Repeat([]byte("0123456789"), 100000) // 1 MB
	var lie atomic.Int32
	_, base := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/f":
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
			w.Write(body)
		case "/short": // the connection drops part way
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
			w.Write(body[:1000])
			panic(http.ErrAbortHandler)
		case "/chunked": // no length: more than the release said
			lie.Add(1)
			w.(http.Flusher).Flush()
			w.Write(body)
		case "/stall":
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
			w.Write(body[:1000])
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		}
	})
	dir := t.TempDir()
	dst := filepath.Join(dir, "a.zip")
	var last int64
	if err := download(context.Background(), base+"f", dst, int64(len(body)), func(n int64) { last = n }); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dst); !bytes.Equal(b, body) || last != int64(len(body)) || exists(dst+".part") {
		t.Fatal("the file isn't what was sent")
	}
	// a size other than the release said: refused, nothing kept
	for name, c := range map[string]struct {
		path string
		want int64
	}{
		"smaller than said": {"f", int64(len(body)) + 1},
		"bigger than said":  {"chunked", 1000},
		"broken part way":   {"short", int64(len(body))},
		"over 1 GB":         {"f", maxUpdateBytes + 1},
		"no size":           {"f", 0},
	} {
		p := filepath.Join(dir, name+".zip")
		if err := download(context.Background(), base+c.path, p, c.want, nil); err == nil {
			t.Errorf("%s: no error", name)
		}
		if exists(p) || exists(p+".part") {
			t.Errorf("%s: a file was left", name)
		}
	}
	// stopped by the player
	ctx, cancel := context.WithCancel(context.Background())
	p := filepath.Join(dir, "stopped.zip")
	err := download(ctx, base+"stall", p, int64(len(body)), func(int64) { cancel() })
	if err == nil || exists(p) || exists(p+".part") {
		t.Errorf("stopped: %v", err)
	}
	// no data for stallLimit
	old := stallLimit
	stallLimit = 300 * time.Millisecond
	defer func() { stallLimit = old }()
	p = filepath.Join(dir, "stall.zip")
	if err := download(context.Background(), base+"stall", p, int64(len(body)), nil); !errors.Is(err, errStalled) || exists(p+".part") {
		t.Errorf("stall: %v", err)
	}
}

// fetchUpdate: the whole of a yes, against the local stand-in for GitHub
func TestFetchUpdate(t *testing.T) {
	priv := testKey(t)
	zb := installerZip(t, nil)
	f := &relFiles{v: "9.9", zip: zb, sig: signBytes(priv, "9.9", zb)}
	base := releaseServer(t, f)
	rel, err := latestRelease(base + "releases/latest")
	if err != nil {
		t.Fatal(err)
	}
	// a game folder with the installed updater (every install from 598 on)
	game := t.TempDir()
	upd := filepath.Join(game, "WitcherAccessSpeech", updaterExe)
	os.MkdirAll(filepath.Dir(upd), 0o755)
	os.WriteFile(upd, []byte("MZ updater"), 0o644)
	dir := filepath.Join(t.TempDir(), "update", "9.9")
	zpath := filepath.Join(dir, zipName("9.9"))
	var said, notes []string
	say := func(s string) { said = append(said, s) }
	note := func(s string) { notes = append(notes, s) }
	exe, args, words, how, err := fetchUpdate(context.Background(), rel, dir, game, say, note, func(int64) {})
	if err != nil || exe != upd || words != "" || how != "" ||
		strings.Join(args, "|") != strings.Join([]string{"-update", "-zip", zpath, "-game", game}, "|") {
		t.Fatalf("%q %q %q %q %v", exe, args, words, how, err)
	}
	if exists(filepath.Join(dir, unpackedDir)) {
		t.Error("unpacked, though the updater unpacks it itself")
	}
	all := strings.Join(said, " | ")
	for _, w := range []string{startWords("9.9", int64(len(zb))), "Downloading, 25 percent.", "Downloading, 50 percent.", "Downloading, 75 percent.", "Downloaded. Checking it."} {
		if !strings.Contains(all, w) {
			t.Errorf("not said: %q (said %q)", w, all)
		}
	}
	// asked again: the zip there already is checked and used again, not downloaded
	said = nil
	if exe, _, _, _, err := fetchUpdate(context.Background(), rel, dir, game, say, note, func(int64) {}); err != nil || exe != upd || f.zipHits.Load() != 1 {
		t.Errorf("again: %v, %d downloads", err, f.zipHits.Load())
	}
	if len(said) == 0 || said[0] != checkingWords {
		t.Errorf("used again, said %q", said)
	}

	// no updater, and the game's folder can be written in: the zip's own
	// installer, unpacked
	game2 := t.TempDir()
	exe, args, words, how, err = fetchUpdate(context.Background(), rel, dir, game2, say, note, func(int64) {})
	if err != nil || exe != filepath.Join(dir, unpackedDir, installerExe) || strings.Join(args, "|") != "-update|-game|"+game2 {
		t.Fatalf("no updater: %q %q %q %q %v", exe, args, words, how, err)
	}
	if !exists(filepath.Join(dir, unpackedDir, "payload", "big.bin")) {
		t.Error("not unpacked")
	}
	// no updater, and the game's folder needs permission (here: it isn't
	// there): the player is told where the installer is
	exe, _, words, how, err = fetchUpdate(context.Background(), rel, dir, filepath.Join(game2, "missing"), say, note, func(int64) {})
	if exe != "" || how != "failed" || err == nil || words != byHandWords(filepath.Join(dir, unpackedDir)) {
		t.Errorf("by hand: %q %q %q %v", exe, words, how, err)
	}

	// a zip signed by another key: refused, deleted, nothing unpacked
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	f.sig = signBytes(other, "9.9", zb)
	dir2 := filepath.Join(t.TempDir(), "9.9")
	exe, _, words, how, err = fetchUpdate(context.Background(), rel, dir2, game, say, note, func(int64) {})
	if exe != "" || words != badSigWords || how != "failed" || !errors.Is(err, updsig.ErrBadSig) ||
		exists(filepath.Join(dir2, zipName("9.9"))) || exists(filepath.Join(dir2, unpackedDir)) {
		t.Errorf("wrong key: %q %q %q %v", exe, words, how, err)
	}
	// signed, but for another version: refused
	f.sig = signBytes(priv, "9.8", zb)
	if exe, _, words, _, _ := fetchUpdate(context.Background(), rel, filepath.Join(t.TempDir(), "9.9"), game, say, note, func(int64) {}); exe != "" || words != badSigWords {
		t.Errorf("another version's signature: %q %q", exe, words)
	}
	// the bare hash signed (the first 598's way): refused
	d := sha256.Sum256(zb)
	f.sig = []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, d[:])))
	if exe, _, words, _, _ := fetchUpdate(context.Background(), rel, filepath.Join(t.TempDir(), "9.9"), game, say, note, func(int64) {}); exe != "" || words != badSigWords {
		t.Errorf("bare hash: %q %q", exe, words)
	}
	// a zip changed after it was signed
	f.sig = signBytes(priv, "9.9", zb)
	bad := append([]byte(nil), zb...)
	bad[len(bad)/2] ^= 1
	f.zip = bad
	dir3 := filepath.Join(t.TempDir(), "9.9")
	if exe, _, words, _, _ := fetchUpdate(context.Background(), rel, dir3, game, say, note, func(int64) {}); exe != "" || words != badSigWords {
		t.Errorf("changed zip: %q %q", exe, words)
	}
	// over 1 GB: refused before anything is downloaded
	big := rel
	big.zipSize = maxUpdateBytes + 1
	n := f.hits.Load()
	if exe, _, words, _, _ := fetchUpdate(context.Background(), big, t.TempDir(), game, say, note, func(int64) {}); exe != "" || words != tooBigWords || f.hits.Load() != n {
		t.Errorf("too big: %q %q", exe, words)
	}
	// the zip's files would leave the folder: signed or not, nothing unpacked
	evil := installerZip(t, map[string]string{"../../evil.txt": "x"})
	f.zip, f.sig = evil, signBytes(priv, "9.9", evil)
	rel2, _ := latestRelease(base + "releases/latest")
	dir4 := filepath.Join(t.TempDir(), "a", "9.9")
	exe, _, words, _, err = fetchUpdate(context.Background(), rel2, dir4, game2, say, note, func(int64) {})
	if exe != "" || !strings.HasPrefix(words, "The download didn't finish") || exists(filepath.Join(filepath.Dir(filepath.Dir(dir4)), "evil.txt")) {
		t.Errorf("zip-slip: %q %q %v", exe, words, err)
	}
	// GitHub unreachable
	srvGone := rel
	srvGone.sigURL = "https://github.com:1/x.sig" // not allowed: refused before any request
	if exe, _, words, _, _ := fetchUpdate(context.Background(), srvGone, t.TempDir(), game, say, note, func(int64) {}); exe != "" || !strings.Contains(words, "GitHub couldn't be reached") {
		t.Errorf("unreachable: %q %q", exe, words)
	}
	// stopped by the player
	f.zip, f.sig = zb, signBytes(priv, "9.9", zb)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if exe, _, words, how, _ := fetchUpdate(ctx, rel, t.TempDir(), game, say, note, func(int64) {}); exe != "" || words != stoppedWords || how != "stopped" {
		t.Errorf("stopped: %q %q %q", exe, words, how)
	}
	// no word said is Go's own error text
	for _, s := range said {
		if strings.Contains(s, "\\") || strings.Contains(strings.ToLower(s), "error") {
			t.Errorf("said something technical: %q", s)
		}
	}
}

// runUpdater: start the check and wait (up to 7 s) for its answer
func runUpdater(t *testing.T, u *updater, r *rig) {
	t.Helper()
	u.start(r.s.noteFile)
	for end := time.Now().Add(7 * time.Second); u.ch != nil && time.Now().Before(end); {
		u.tick(r.s, r.c.now())
		time.Sleep(10 * time.Millisecond)
	}
	if u.ch != nil {
		t.Fatal("no answer in 7 s")
	}
}

// saidWords: whether w was said or is waiting
func saidWords(r *rig, w string) bool {
	r.s.next()
	for _, s := range r.v.said {
		if s == w {
			return true
		}
	}
	for _, q := range r.s.queue {
		if q.text == w {
			return true
		}
	}
	return false
}

func saidUpdate(r *rig) bool { return saidWords(r, readyWords("9.9")) }

func TestUpdateNewer(t *testing.T) {
	f := &relFiles{v: "9.9", zip: []byte("zip"), sig: []byte("sig")}
	base := releaseServer(t, f)
	api := base + "releases/latest"
	r := newRig("Windows voice", 50)
	u := &updater{dirs: []string{t.TempDir()}, api: api}
	runUpdater(t, u, r)
	if u.rel == nil || u.rel.version != "9.9" || f.hits.Load() != 1 {
		t.Fatalf("release %+v, %d requests", u.rel, f.hits.Load())
	}
	if !strings.Contains(r.notes.String(), "update check: 9.9 is out") || !strings.Contains(r.notes.String(), "asked when the game closes") {
		t.Errorf("notes %q", r.notes.String())
	}
	// nothing until the main menu speaks
	u.tick(r.s, r.c.now())
	if saidUpdate(r) {
		t.Fatal("said before the main menu")
	}
	// the main menu's line is being said: the notice waits, never cuts it
	r.s.add("Main menu. Continue, button, 1 of 7.", 1, true)
	r.s.next()
	u.menuSpoke("Main menu. Continue, button, 1 of 7.", r.c.now())
	u.tick(r.s, r.c.now())
	if saidUpdate(r) {
		t.Fatal("said over the main menu's words")
	}
	r.finish()
	u.tick(r.s, r.c.now())
	if !saidUpdate(r) {
		t.Fatal("not said once the menu went quiet")
	}
	// once only
	n := len(r.v.said)
	u.menuSpoke("Main menu. Continue, button, 1 of 7.", r.c.now())
	r.finish()
	u.tick(r.s, r.c.now())
	r.s.next()
	if len(r.v.said) != n {
		t.Error("said twice")
	}
	// started once only per helper start
	u.start(r.s.noteFile)
	if f.hits.Load() != 1 {
		t.Error("asked twice")
	}
	// never over the report box: kept until it closes
	r3 := newRig("Windows voice", 50)
	u3 := &updater{dirs: []string{t.TempDir()}, api: api}
	runUpdater(t, u3, r3)
	u3.menuSpoke("Main menu. Continue.", r3.c.now())
	theBox.running.Store(true)
	held := false
	for i := 0; i < 3; i++ {
		r3.c.wait(30 * time.Second)
		u3.tick(r3.s, r3.c.now())
		held = held || saidUpdate(r3)
	}
	theBox.running.Store(false)
	if held {
		t.Fatal("said while the report box was open")
	}
	u3.hold(r3.c.now().Add(updAfterBox))
	r3.c.wait(time.Second)
	u3.tick(r3.s, r3.c.now())
	if saidUpdate(r3) {
		t.Fatal("said before the box's last words")
	}
	r3.c.wait(updAfterBox + time.Second)
	u3.tick(r3.s, r3.c.now())
	if !saidUpdate(r3) {
		t.Error("not said once the report box closed and its words were said")
	}
	// more than a minute after the menu spoke: waits for the menu again
	r2 := newRig("Windows voice", 50)
	u2 := &updater{dirs: []string{t.TempDir()}, api: api}
	runUpdater(t, u2, r2)
	u2.menuSpoke("Main menu. Continue.", r2.c.now())
	r2.c.wait(2 * time.Minute)
	u2.tick(r2.s, r2.c.now())
	if saidUpdate(r2) {
		t.Error("said in the game, long after the main menu")
	}
}

// the question: due 3 s after the game closes, once until it runs again,
// never after N, never with no newer release
func TestUpdateAskWhenClosed(t *testing.T) {
	t0 := time.Date(2026, 12, 13, 20, 0, 0, 0, time.UTC)
	u := &updater{}
	u.game(true, t0)
	u.game(false, t0.Add(time.Second))
	if u.askDue(t0.Add(time.Hour)) {
		t.Fatal("due with no newer release")
	}
	u.rel = &release{version: "9.9"}
	if u.askDue(t0.Add(2 * time.Second)) {
		t.Error("due before 3 s")
	}
	if !u.askDue(t0.Add(4 * time.Second)) {
		t.Fatal("not due 3 s after the game closed")
	}
	u.asked = true
	u.game(false, t0.Add(5*time.Second))
	if u.askDue(t0.Add(time.Minute)) {
		t.Error("due twice for one close")
	}
	// the game runs and closes again: asked again (Escape: "next time")
	u.game(true, t0.Add(2*time.Minute))
	if u.askDue(t0.Add(2 * time.Minute)) {
		t.Error("due while the game runs")
	}
	u.game(false, t0.Add(3*time.Minute))
	if !u.askDue(t0.Add(3*time.Minute + 4*time.Second)) {
		t.Error("not due after the next close")
	}
	u.off = true // N
	if u.askDue(t0.Add(time.Hour)) {
		t.Error("due after N")
	}
	// the game never seen running: never due (the helper started on its own)
	u2 := &updater{rel: &release{version: "9.9"}}
	u2.game(false, t0)
	if u2.askDue(t0.Add(time.Hour)) {
		t.Error("due with the game never run")
	}
}

func TestUpdateSameAndUnreachable(t *testing.T) {
	f := &relFiles{v: version, zip: []byte("zip"), sig: []byte("sig")}
	base := releaseServer(t, f)
	r := newRig("Windows voice", 50)
	u := &updater{dirs: []string{t.TempDir()}, api: base + "releases/latest"}
	runUpdater(t, u, r)
	u.menuSpoke("Main menu.", r.c.now())
	u.tick(r.s, r.c.now())
	if u.rel != nil || len(r.v.said) != 0 || !strings.Contains(r.notes.String(), "nothing to say") {
		t.Errorf("same version: notes %q", r.notes.String())
	}
	// an older release (a mistake on the page): nothing said either
	f.v = "0.9"
	r1 := newRig("Windows voice", 50)
	u1 := &updater{dirs: []string{t.TempDir()}, api: base + "releases/latest"}
	runUpdater(t, u1, r1)
	if u1.rel != nil {
		t.Error("an older release offered")
	}

	srv, base2 := testServer(t, func(w http.ResponseWriter, r *http.Request) {})
	srv.Close()
	r2 := newRig("Windows voice", 50)
	u2 := &updater{dirs: []string{t.TempDir()}, api: base2 + "releases/latest"}
	runUpdater(t, u2, r2)
	u2.menuSpoke("Main menu.", r2.c.now())
	u2.tick(r2.s, r2.c.now())
	if u2.rel != nil || len(r2.v.said) != 0 || !strings.Contains(r2.notes.String(), "update check: failed, nothing said") {
		t.Errorf("unreachable: said %v, notes %q", r2.v.said, r2.notes.String())
	}

	// a page that isn't the answer (a captive portal's login page, say)
	_, base3 := testServer(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("<html>sign in</html>")) })
	r3 := newRig("Windows voice", 50)
	u3 := &updater{dirs: []string{t.TempDir()}, api: base3 + "releases/latest"}
	runUpdater(t, u3, r3)
	if u3.rel != nil || !strings.Contains(r3.notes.String(), "failed, nothing said") {
		t.Errorf("a page that isn't the answer: notes %q", r3.notes.String())
	}
}

func TestUpdateOffSwitch(t *testing.T) {
	f := &relFiles{v: "9.9", zip: []byte("zip"), sig: []byte("sig")}
	base := releaseServer(t, f)
	for i := 0; i < 2; i++ { // the helper's own folder, or its logs' folder
		dirs := []string{t.TempDir(), t.TempDir()}
		os.WriteFile(filepath.Join(dirs[i], noUpdateFile), nil, 0o644)
		r := newRig("Windows voice", 50)
		u := &updater{dirs: dirs, api: base + "releases/latest"}
		u.start(r.s.noteFile)
		time.Sleep(200 * time.Millisecond)
		u.menuSpoke("Main menu.", r.c.now())
		u.tick(r.s, r.c.now())
		if f.hits.Load() != 0 || u.ch != nil || u.rel != nil || saidUpdate(r) || !strings.Contains(r.notes.String(), "no check, no request") {
			t.Errorf("off switch in folder %d: %d requests, notes %q", i, f.hits.Load(), r.notes.String())
		}
	}
	// N in the question writes it where the check looks first
	dirs := []string{filepath.Join(t.TempDir(), "missing", "folder"), t.TempDir()}
	p, err := writeOffFile(dirs)
	if err != nil || p != filepath.Join(dirs[1], noUpdateFile) {
		t.Fatalf("%q %v", p, err)
	}
	if (&updater{dirs: dirs}).offFile() != p {
		t.Error("the check doesn't see the file N wrote")
	}
}

func TestHidePaths(t *testing.T) {
	in := `Loading D:\Games\Jo Bloggs Stuff\The Witcher 3\bin\x64_dx12\witcher3.exe and E:\SteamLibrary\steamapps\common\The Witcher 3\mods\modWitcherAccess\content\scripts\local\witcheraccess_menu.ws; see https://example.com/a/b`
	got := hidePaths(in)
	if strings.Contains(got, "Jo Bloggs") {
		t.Errorf("a folder's own name is still there: %q", got)
	}
	for _, keep := range []string{`The Witcher 3\bin\x64_dx12\witcher3.exe`, `steamapps\common\The Witcher 3\mods\modWitcherAccess\content\scripts\local\witcheraccess_menu.ws`, "https://example.com/a/b"} {
		if !strings.Contains(got, keep) {
			t.Errorf("%q lost: %q", keep, got)
		}
	}
	// the other forms (review of 575): escaped, a share, drive-relative,
	// another mod's folder; a game path stays
	for in, want := range map[string]string{
		`json "C:\\Users\\Jo Secret\\Documents\\a.txt"`:  `json "C:\\Users\\(folder)\\Documents\\a.txt"`,
		`share \\JOS-PC\private\The Witcher 3\bin\x.exe`: `share \\(folder)\(folder)\The Witcher 3\bin\x.exe`,
		`share \\\\JOS-PC\\private\\x.exe`:               `share \\\\(folder)\\(folder)\\x.exe`,
		`rel C:Jo Secret\games\x.exe`:                    `rel C:(folder)\games\x.exe`,
		`mods D:\mods\modJoSecret\content\a.ws`:          `mods D:\mods\(folder)\content\a.ws`,
		`ours D:\mods\modWitcherAccessToussaint\a.ws`:    `ours D:\mods\modWitcherAccessToussaint\a.ws`,
		`icon g://icons/a.png and G:\Jo\a.png`:           `icon g://icons/a.png and G:\(folder)\a.png`,
		// re-review of 575: ordinary text after a path isn't a folder...
		`ran D:\Stuff\x.exe A/B testing`:   `ran D:\(folder)\x.exe A/B testing`,
		`tried D:\Stuff\Jo A/B testing`:    `tried D:\(folder)\(name) A/B testing`,
		`Option A:Yes/No`:                  `Option A:Yes/No`,
		`Option A:Yes/No and B:\Jo\a.txt`:  `Option A:Yes/No and B:\(folder)\a.txt`,
		`see https://example.com/a/b.html`: `see https://example.com/a/b.html`,
		// ...and a path's last folder, a rooted path, mixed separators go
		`USERPROFILE=C:\Users\Name`:                 `USERPROFILE=C:\Users\(name)`,
		`at "D:\Stuff\Jo Bloggs" now`:               `at "D:\(folder)\(name) Bloggs" now`,
		`notes D:\Stuff\Jo notes.txt kept`:          `notes D:\(folder)\Jo notes.txt kept`,
		`home \Users\Name\Documents\a.txt`:          `home \Users\(folder)\Documents\a.txt`,
		`\Secret\a.txt at a line's start`:           `\(folder)\a.txt at a line's start`,
		`path="\Jo\Witcher\x.ws"`:                   `path="\(folder)\(folder)\x.ws"`,
		`mixed C:\Stuff/Jo/a.txt and C:/Jo Smith/b`: `mixed C:\(folder)/(folder)/a.txt and C:/(folder)/(name)`,
		`share \\JOS-PC\share`:                      `share \\(folder)\(name)`,
		`kept C:\Users\(your name) and D:\Mods`:     `kept C:\Users\(your name) and D:\Mods`,
		`a\tb and 50\100 stay`:                      `a\tb and 50\100 stay`,
	} {
		if got := hidePaths(in); got != want {
			t.Errorf("hidePaths(%q)\n got %q\nwant %q", in, got, want)
		}
	}
}

// the press that saved never also sends or keeps (review of 575): the
// question counts nothing until all is let go and askSettle has gone by
func TestAskSettles(t *testing.T) {
	var g askGate
	t0 := time.Now()
	g.open(t0)
	if g.step(true, t0.Add(100*time.Millisecond)) {
		t.Error("settled before askSettle")
	}
	if g.step(false, t0.Add(400*time.Millisecond)) {
		t.Error("settled with a key or button still down")
	}
	if !g.step(true, t0.Add(450*time.Millisecond)) || !g.settled {
		t.Error("not settled once all was let go")
	}
	if g.step(true, t0.Add(500*time.Millisecond)) {
		t.Error("settled twice")
	}
	// a pad that reads A or B as held for good: settled after 3 s anyway,
	// so Enter, Escape and the close button still work
	var stuck askGate
	stuck.open(t0)
	if stuck.step(false, t0.Add(2900*time.Millisecond)) {
		t.Error("settled before askSettleMax with a button held")
	}
	if !stuck.step(false, t0.Add(askSettleMax)) || !stuck.settled {
		t.Error("never settled with a button held")
	}
	// A went down in the box and saved; the question opened (seen cleared):
	// its release must not send
	var p padWatch
	p.step(padA, 0)
	p.seen = 0
	if a, _ := p.step(0, 0); a {
		t.Error("the A that saved also sent")
	}
	// a fresh press afterwards does count
	p.step(padA, 0)
	if a, _ := p.step(0, 0); !a {
		t.Error("a fresh A after the question settled didn't count")
	}
}

// -updatetest: the zip given stands for GitHub's answer; nothing is asked
// for, the zip is copied in as if downloaded, and its signature is checked
// with the built-in update-test key (and only that)
func TestUpdateTestFlag(t *testing.T) {
	if updateTestFlag([]string{"-startgame"}) != "" || updateTestFlag([]string{"-updatetest"}) != "" {
		t.Error("a zip found where there is none")
	}
	if got := updateTestFlag([]string{"-startgame", "-UpdateTest", `C:\x\Witcher-Access-9.9.zip`}); got != `C:\x\Witcher-Access-9.9.zip` {
		t.Errorf("flag: %q", got)
	}
	priv := testKey(t)
	tpriv := updTestKey(t)
	zb := installerZip(t, nil)
	src := filepath.Join(t.TempDir(), zipName("9.9"))
	os.WriteFile(src, zb, 0o644)
	os.WriteFile(src+".sig", signTestBytes(tpriv, "9.9", zb), 0o644)
	root := t.TempDir()
	rel, err := testUpdate(src, root)
	if err != nil || rel.version != "9.9" || !rel.test || rel.zipSize != int64(len(zb)) || rel.zipURL != "" || rel.sigURL != "" {
		t.Fatalf("%+v %v", rel, err)
	}
	dir := filepath.Join(root, "9.9")
	if b, _ := os.ReadFile(filepath.Join(dir, zipName("9.9"))); !bytes.Equal(b, zb) || !exists(filepath.Join(dir, zipName("9.9")+".sig")) {
		t.Fatal("not copied into the update folder")
	}
	// the wrong name, or no .sig: refused
	if _, err := testUpdate(filepath.Join(filepath.Dir(src), "update.zip"), root); err == nil {
		t.Error("a zip of another name used")
	}
	nosig := filepath.Join(t.TempDir(), zipName("9.8"))
	os.WriteFile(nosig, zb, 0o644)
	if _, err := testUpdate(nosig, root); err == nil || exists(filepath.Join(root, "9.8", zipName("9.8"))) {
		t.Errorf("no .sig: %v", err)
	}

	// the check: no request (the address is a closed port), the test
	// release is the answer, even with noupdatecheck.txt there
	srv, base := testServer(t, func(w http.ResponseWriter, r *http.Request) { t.Error("GitHub asked") })
	srv.Close()
	off := t.TempDir()
	os.WriteFile(filepath.Join(off, noUpdateFile), nil, 0o644)
	r := newRig("Windows voice", 50)
	u := &updater{dirs: []string{off}, api: base + "releases/latest", test: &rel}
	runUpdater(t, u, r)
	if u.rel == nil || u.rel.version != "9.9" || !u.rel.test || !strings.Contains(r.notes.String(), "no GitHub check") {
		t.Fatalf("release %+v, notes %q", u.rel, r.notes.String())
	}
	u.menuSpoke("Main menu.", r.c.now())
	u.tick(r.s, r.c.now())
	if !saidUpdate(r) {
		t.Error("the notice isn't said for the test release")
	}

	// yes: the copied zip is checked and handed to the installed updater,
	// which is told it is a test (-updatetest)
	game := t.TempDir()
	upd := filepath.Join(game, "WitcherAccessSpeech", updaterExe)
	os.MkdirAll(filepath.Dir(upd), 0o755)
	os.WriteFile(upd, []byte("MZ updater"), 0o644)
	var said []string
	say := func(s string) { said = append(said, s) }
	note := func(string) {}
	exe, args, words, _, err := fetchUpdate(context.Background(), rel, dir, game, say, note, func(int64) {})
	zpath := filepath.Join(dir, zipName("9.9"))
	if err != nil || exe != upd || words != "" || strings.Join(args, "|") != strings.Join([]string{"-update", "-zip", zpath, "-game", game, "-updatetest"}, "|") {
		t.Fatalf("%q %q %q %v", exe, args, words, err)
	}
	if len(said) == 0 || said[0] != checkingWords {
		t.Errorf("said %q", said)
	}
	// a test-signed zip isn't taken without -updatetest: neither the test
	// statement with the release key nor the release statement checks
	if f, _, err := openChecked(zpath, "9.9", signTestBytes(tpriv, "9.9", zb), false); err == nil {
		f.Close()
		t.Error("a test-signed zip checked for a normal update")
	}
	if f, _, err := openChecked(zpath, "9.9", signTestBytes(priv, "9.9", zb), false); err == nil {
		f.Close()
		t.Error("the test statement checked for a normal update, even with the release key")
	}
	if f, _, err := openChecked(zpath, "9.9", signBytes(tpriv, "9.9", zb), true); err == nil {
		f.Close()
		t.Error("the release statement checked in a test")
	}
	// a real-signed zip still checks for a normal update
	if f, _, err := openChecked(zpath, "9.9", signBytes(priv, "9.9", zb), false); err != nil {
		t.Error("a real-signed zip:", err)
	} else {
		f.Close()
	}
	// signed with the real key, or another: an update test refuses it,
	// deletes it, never downloads, and asks no more
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	for _, k := range []ed25519.PrivateKey{priv, other} {
		os.WriteFile(src+".sig", signBytes(k, "9.9", zb), 0o644)
		if rel, err = testUpdate(src, root); err != nil {
			t.Fatal(err)
		}
		exe, _, words, _, err = fetchUpdate(context.Background(), rel, dir, game, say, note, func(int64) {})
		if exe != "" || !strings.HasPrefix(words, "The test update was refused") || !errors.Is(err, updsig.ErrBadSig) || exists(zpath) {
			t.Errorf("wrong key: %q %q %v", exe, words, err)
		}
	}
	// the copy gone before the yes: refused in the same words, not downloaded
	exe, _, words, _, err = fetchUpdate(context.Background(), rel, dir, game, say, note, func(int64) {})
	if exe != "" || !strings.HasPrefix(words, "The test update was refused") || err == nil {
		t.Errorf("gone: %q %q %v", exe, words, err)
	}
	// after a refusal the question isn't offered again in this run
	u.closedAt, u.asked = r.c.now().Add(-time.Hour), false
	if !u.askDue(r.c.now()) {
		t.Fatal("not due before the refusal")
	}
	u.boxClosed("failed")
	if u.askDue(r.c.now()) {
		t.Error("asked again after the test zip was refused")
	}
	// a normal update that failed is asked about again
	n := &updater{rel: &release{version: "9.9"}, closedAt: r.c.now().Add(-time.Hour)}
	n.boxClosed("failed")
	if !n.askDue(r.c.now()) {
		t.Error("a normal update isn't asked about again after a failure")
	}
}
