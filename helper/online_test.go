package main

// Tests for online.go (575) against a local HTTPS test server: nothing here
// reaches the internet.

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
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
		if _, err := latestVersion(base); err == nil || elsewhere.Load() != 0 {
			t.Errorf("version, HTTP %d: followed (%v)", code, err)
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

// saidUpdate: whether the update words were said or are waiting
func saidUpdate(r *rig) bool {
	r.s.next()
	for _, s := range r.v.said {
		if s == updateWords {
			return true
		}
	}
	for _, q := range r.s.queue {
		if q.text == updateWords {
			return true
		}
	}
	return false
}

func TestUpdateNewer(t *testing.T) {
	var hits atomic.Int32
	_, base := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Method != "GET" || r.URL.Path != "/version" {
			w.WriteHeader(404)
			return
		}
		w.Write([]byte(`{"version":"1.1"}`))
	})
	r := newRig("Windows voice", 50)
	u := &updater{dir: t.TempDir(), base: base}
	runUpdater(t, u, r)
	if u.newer != "1.1" || hits.Load() != 1 {
		t.Fatalf("newer %q, %d requests", u.newer, hits.Load())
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
	if hits.Load() != 1 {
		t.Error("asked twice")
	}
	// never over the report box: kept until it closes
	r3 := newRig("Windows voice", 50)
	u3 := &updater{dir: t.TempDir(), base: base}
	runUpdater(t, u3, r3)
	u3.menuSpoke("Main menu. Continue.", r3.c.now())
	theBox.running.Store(true)
	held := false
	for i := 0; i < 3; i++ { // the box open past the minute, the loop ticking
		r3.c.wait(30 * time.Second)
		u3.tick(r3.s, r3.c.now())
		held = held || saidUpdate(r3)
	}
	theBox.running.Store(false)
	if held {
		t.Fatal("said while the report box was open")
	}
	// the box closed: its last words (700 ms later with a screen reader)
	// come first, so the notice waits a few seconds
	u3.hold(r3.c.now().Add(updAfterBox))
	r3.c.wait(time.Second)
	u3.tick(r3.s, r3.c.now())
	if saidUpdate(r3) {
		t.Fatal("said before the box's last words")
	}
	// still waiting while those words wait (main holds it each tick)
	r3.c.wait(3 * time.Second)
	u3.hold(r3.c.now().Add(updAfterBox))
	u3.tick(r3.s, r3.c.now())
	if saidUpdate(r3) {
		t.Fatal("said while the box's last words were still waiting")
	}
	r3.c.wait(updAfterBox + time.Second)
	u3.tick(r3.s, r3.c.now())
	if !saidUpdate(r3) {
		t.Error("not said once the report box closed and its words were said")
	}
	// more than a minute after the menu spoke: waits for the menu again
	r2 := newRig("Windows voice", 50)
	u2 := &updater{dir: t.TempDir(), base: base}
	runUpdater(t, u2, r2)
	u2.menuSpoke("Main menu. Continue.", r2.c.now())
	r2.c.wait(2 * time.Minute)
	u2.tick(r2.s, r2.c.now())
	if saidUpdate(r2) {
		t.Error("said in the game, long after the main menu")
	}
}

func TestUpdateSameAndUnreachable(t *testing.T) {
	_, base := testServer(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"version":"` + version + `"}`)) })
	r := newRig("Windows voice", 50)
	u := &updater{dir: t.TempDir(), base: base}
	runUpdater(t, u, r)
	u.menuSpoke("Main menu.", r.c.now())
	u.tick(r.s, r.c.now())
	if saidUpdate(r) || !strings.Contains(r.notes.String(), "nothing to say") {
		t.Errorf("same version: notes %q", r.notes.String())
	}

	srv, base2 := testServer(t, func(w http.ResponseWriter, r *http.Request) {})
	srv.Close()
	r2 := newRig("Windows voice", 50)
	u2 := &updater{dir: t.TempDir(), base: base2}
	runUpdater(t, u2, r2)
	u2.menuSpoke("Main menu.", r2.c.now())
	u2.tick(r2.s, r2.c.now())
	if saidUpdate(r2) || len(r2.v.said) != 0 || !strings.Contains(r2.notes.String(), "update check: failed, nothing said") {
		t.Errorf("unreachable: said %v, notes %q", r2.v.said, r2.notes.String())
	}

	// a page that isn't the answer (a captive portal's login page, say)
	_, base3 := testServer(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("<html>sign in</html>")) })
	r3 := newRig("Windows voice", 50)
	u3 := &updater{dir: t.TempDir(), base: base3}
	runUpdater(t, u3, r3)
	u3.menuSpoke("Main menu.", r3.c.now())
	u3.tick(r3.s, r3.c.now())
	if saidUpdate(r3) {
		t.Error("said for a page that isn't the answer")
	}
}

func TestUpdateOffSwitch(t *testing.T) {
	var hits atomic.Int32
	_, base := testServer(t, func(w http.ResponseWriter, r *http.Request) { hits.Add(1); w.Write([]byte(`{"version":"9.0"}`)) })
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, noUpdateFile), nil, 0o644)
	r := newRig("Windows voice", 50)
	u := &updater{dir: dir, base: base}
	u.start(r.s.noteFile)
	time.Sleep(200 * time.Millisecond)
	u.menuSpoke("Main menu.", r.c.now())
	u.tick(r.s, r.c.now())
	if hits.Load() != 0 || u.ch != nil || saidUpdate(r) || !strings.Contains(r.notes.String(), "no check, no request") {
		t.Errorf("off switch: %d requests, notes %q", hits.Load(), r.notes.String())
	}
	// the placeholder: no request either
	r2 := newRig("Windows voice", 50)
	u2 := &updater{dir: t.TempDir(), base: placeholderBase}
	u2.start(r2.s.noteFile)
	if u2.ch != nil || !strings.Contains(r2.notes.String(), "placeholder") {
		t.Errorf("placeholder: notes %q", r2.notes.String())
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
