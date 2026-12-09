// Online (build 575): the helper's only network code. Nothing else in the
// helper or the installer may import net or net/http (netgate_test.go and
// make_release.py's network gate stop the build if one does).
//
// Two things, and nothing in the background beyond them:
//  1. Sending a saved problem report, only when the player says yes in the
//     report box (Enter or A): one HTTPS POST of the zip to <base>report, a
//     20 s limit, no retries. The zip was saved on the PC first and stays.
//  2. The update notice: once per helper start, after the game's window is
//     found, one GET of <base>version (5 s limit). A newer release is said
//     once, after the main menu has spoken. A failure is only written to
//     speechqueue.txt. A file called noupdatecheck.txt in the helper's folder
//     turns it off: then no request is made at all.
//
// The address is reportBaseURL, filled in at deploy. While it is still the
// placeholder the helper sends nothing and checks nothing, and says so.
package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// reportBaseURL: the Worker's address, ending in a slash. The Release
// Manager fills it in at deploy (tools/cloud/DEPLOY.md).
const reportBaseURL = "https://witcher-access.accessible-iptv-licence-server.workers.dev/"

const (
	reportMaxBytes = 4 << 20 // the Worker refuses anything bigger
	sendTimeout    = 20 * time.Second
	versionTimeout = 5 * time.Second
	noUpdateFile   = "noupdatecheck.txt"
	updateWords    = "An update to Witcher Access is available on Nexus Mods."
	userAgent      = "WitcherAccessSpeech/" + version
)

// reportDomain: a domain of our own for the Worker, when it has one
// ("reports.example.org"); "" while it runs on workers.dev alone. The
// address must be on workers.dev or on this domain (make_release.py checks
// the same).
const reportDomain = ""

// onlineBase and onlineClient are variables only so the tests can point
// them at a local test server; onlineTestBase is that server's address
// (always "" in the helper itself)
var (
	onlineBase     = reportBaseURL
	onlineClient   = func(timeout time.Duration) *http.Client { return &http.Client{Timeout: timeout} }
	onlineTestBase string
)

// client: one request's client. Redirects are never followed: a 307 or 308
// would send the zip again to wherever it points, and a 301 or 302 would
// turn the POST into a GET.
func client(timeout time.Duration) *http.Client {
	c := onlineClient(timeout)
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return c
}

// onlineReady: the address is filled in: HTTPS, nothing odd in it, and the
// top of a host on workers.dev or on reportDomain ("https://name.workers.dev/")
func onlineReady(base string) bool {
	if base != "" && base == onlineTestBase {
		return true
	}
	host := reportHost(base)
	if host == "" {
		return false
	}
	if strings.HasSuffix(host, ".workers.dev") {
		return true // reportHost allows no empty label, so a name comes first
	}
	return reportDomain != "" && (host == reportDomain || strings.HasSuffix(host, "."+reportDomain))
}

// hostLabelRe: one label of a host name, lower case
var hostLabelRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// reportHost: the host of a base address of exactly the form
// "https://<host>/", parsed, or "" when it is anything else: a placeholder,
// a fragment (#), a query (?), an escape (%), a user (@), a port, a path,
// an empty or odd label.
func reportHost(base string) string {
	if strings.Contains(base, "REPLACE-ME") || strings.ContainsAny(base, "#?%@<>\"'\\ \t\r\n") {
		return ""
	}
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Opaque != "" || u.User != nil || u.Port() != "" ||
		u.Path != "/" || u.RawPath != "" || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
		return ""
	}
	host := u.Hostname()
	if host == "" || base != "https://"+host+"/" {
		return ""
	}
	for _, l := range strings.Split(host, ".") {
		if !hostLabelRe.MatchString(l) {
			return ""
		}
	}
	return host
}

// ---------------------------------------------------------------- sending a report

// sendResult: how a send went. kind is "sent" (always with a reference),
// "notsetup", "noconn", "busy" (too many from this connection), "full" (too
// many today, or the service is down), "toobig", "refused", "badanswer" (a
// yes with no reference we know: not counted as sent) or "noread".
type sendResult struct {
	kind   string
	ref    string // the reference code, "sent" only
	detail string // for speechqueue.txt
}

var refRe = regexp.MustCompile(`^[A-Z0-9]{4,12}$`)

// sendReport: one POST of data (a zip) to <base>report. Never retries.
func sendReport(base string, data []byte) sendResult {
	if !onlineReady(base) {
		return sendResult{kind: "notsetup", detail: "the address is still the placeholder (or not HTTPS): nothing sent"}
	}
	if len(data) > reportMaxBytes {
		return sendResult{kind: "toobig", detail: fmt.Sprintf("%d bytes, over %d", len(data), reportMaxBytes)}
	}
	req, err := http.NewRequest("POST", base+"report", bytes.NewReader(data))
	if err != nil {
		return sendResult{kind: "notsetup", detail: err.Error()}
	}
	req.Header.Set("Content-Type", "application/zip")
	req.Header.Set("User-Agent", userAgent)
	resp, err := client(sendTimeout).Do(req)
	if err != nil {
		return sendResult{kind: "noconn", detail: err.Error()}
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	switch {
	case resp.StatusCode == 200 || resp.StatusCode == 201:
		var ans struct {
			Ref string `json:"ref"`
		}
		if json.Unmarshal(body, &ans) != nil || !refRe.MatchString(ans.Ref) {
			// a yes with no reference we know: can't say it arrived
			return sendResult{kind: "badanswer", detail: fmt.Sprintf("HTTP %d with no reference in the answer: %q", resp.StatusCode, body)}
		}
		return sendResult{kind: "sent", ref: ans.Ref, detail: fmt.Sprintf("HTTP %d", resp.StatusCode)}
	case resp.StatusCode == 429:
		return sendResult{kind: "busy", detail: "HTTP 429"}
	case resp.StatusCode == 413:
		return sendResult{kind: "toobig", detail: "HTTP 413"}
	case resp.StatusCode == 503:
		return sendResult{kind: "full", detail: "HTTP 503"}
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		return sendResult{kind: "refused", detail: "HTTP " + strconv.Itoa(resp.StatusCode) + ", a redirect (not followed) to " + resp.Header.Get("Location")}
	}
	return sendResult{kind: "refused", detail: "HTTP " + strconv.Itoa(resp.StatusCode)}
}

// spokenRef: "K7M4" as "K 7 M 4", so every voice says it a character at a
// time
func spokenRef(ref string) string {
	return strings.Join(strings.Split(ref, ""), " ")
}

// sendWords: what the player hears once the send is over; where is the
// reports folder in words
func sendWords(res sendResult, where string) string {
	if res.kind == "sent" {
		return "Report sent. Your reference is " + spokenRef(res.ref) + ". Quote it on the Nexus page. Back in the game."
	}
	why := map[string]string{
		"notsetup":  "sending isn't set up in this copy of the helper",
		"noconn":    "no connection",
		"busy":      "too many reports from your connection this hour",
		"full":      "the report service is full or down for now",
		"toobig":    "the report is too big",
		"refused":   "the report service refused it",
		"noread":    "the saved file can't be read",
		"badanswer": "the report service gave an answer it doesn't recognise",
	}[res.kind]
	if why == "" {
		why = "the report service refused it"
	}
	return "Could not send: " + why + ". Your report is saved on your PC, in " + where +
		". You can send that file as the Nexus page says. Back in the game."
}

// offerWords: the one line after saving, the question first. pad: the
// player used the controller last and the box can read it.
func offerWords(blank, pad bool) string {
	s := "Report saved. Send it to the mod's author online? That sends your message, "
	if blank {
		s = "Report saved, with no message. Send it to the mod's author online? That sends "
	}
	s += "this game's log and what the mod said, with your Windows name and folder names taken out. "
	if pad {
		return s + "A sends, B keeps it on your PC only."
	}
	return s + "Enter sends, Escape keeps it on your PC only."
}

// sendable: the saved zip as it is sent. A zip over reportMaxBytes is made
// again in memory with the start of the log (and of the speech notes) cut
// off; the file on the PC stays whole. trimmed says whether it was cut.
func sendable(path string) (data []byte, trimmed bool, err error) {
	data, err = os.ReadFile(path)
	if err != nil || len(data) <= reportMaxBytes {
		return data, false, err
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, false, err
	}
	type part struct {
		name string
		data []byte
		mod  time.Time
	}
	var parts []part
	for _, f := range z.File {
		rc, err := f.Open()
		if err != nil {
			return nil, false, err
		}
		b, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			return nil, false, err
		}
		parts = append(parts, part{f.Name, b, f.Modified})
	}
	// keep half, a quarter... of the logs' ends until it fits
	for keep := 2; keep <= 1<<12; keep *= 2 {
		var buf bytes.Buffer
		w := zip.NewWriter(&buf)
		for _, p := range parts {
			b := p.data
			if p.name == "scriptslog.txt" || p.name == "speechqueue.txt" {
				b = tailCut(b, len(b)/keep)
			}
			hw, err := w.CreateHeader(&zip.FileHeader{Name: p.name, Method: zip.Deflate, Modified: p.mod})
			if err == nil {
				_, err = hw.Write(b)
			}
			if err != nil {
				return nil, false, err
			}
		}
		if err := w.Close(); err != nil {
			return nil, false, err
		}
		if buf.Len() <= reportMaxBytes {
			return buf.Bytes(), true, nil
		}
	}
	return nil, false, errTooBig
}

// errTooBig: even with the logs cut, the zip doesn't fit
var errTooBig = errors.New("the report can't be made small enough to send")

// sendSaved: the saved zip at path, read (cut to fit when it must) and sent.
// trimmed: the logs' starts were cut for the send.
func sendSaved(base, path string) (res sendResult, trimmed bool) {
	data, trimmed, err := sendable(path)
	switch {
	case errors.Is(err, errTooBig):
		return sendResult{kind: "toobig", detail: err.Error()}, false
	case err != nil:
		return sendResult{kind: "noread", detail: err.Error()}, false
	}
	return sendReport(base, data), trimmed
}

// tailCut: the last n bytes of b, from a line's start, after a line saying
// the start was cut
func tailCut(b []byte, n int) []byte {
	if n >= len(b) {
		return b
	}
	t := b[len(b)-n:]
	if i := bytes.IndexByte(t, '\n'); i >= 0 {
		t = t[i+1:]
	}
	return append([]byte("(the start of this file was cut so that the report fits 4 MB)\r\n"), t...)
}

// sentPath: the saved zip's name with the reference in it, so the player
// can find the code again: "... 15-30 sent K7M4Q2.zip"
func sentPath(path, ref string) string {
	return strings.TrimSuffix(path, ".zip") + " sent " + ref + ".zip"
}

// ---------------------------------------------------------------- the update notice

// newerVersion: latest is a later release than mine ("1.0.1" > "1.0",
// "1.10" > "1.9"); anything that isn't numbers and dots is never newer
func newerVersion(latest, mine string) bool {
	parse := func(v string) ([]int, bool) {
		var n []int
		for _, p := range strings.Split(strings.TrimSpace(v), ".") {
			x, err := strconv.Atoi(p)
			if err != nil || x < 0 {
				return nil, false
			}
			n = append(n, x)
		}
		return n, len(n) > 0
	}
	a, ok1 := parse(latest)
	b, ok2 := parse(mine)
	if !ok1 || !ok2 {
		return false
	}
	for i := 0; i < len(a) || i < len(b); i++ {
		var x, y int
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x != y {
			return x > y
		}
	}
	return false
}

// latestVersion: one GET of <base>version, {"version":"1.0"}
func latestVersion(base string) (string, error) {
	req, err := http.NewRequest("GET", base+"version", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := client(versionTimeout).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var ans struct {
		Version string `json:"version"`
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	if err := json.Unmarshal(b, &ans); err != nil || ans.Version == "" {
		return "", fmt.Errorf("an answer that isn't a version: %q", string(b))
	}
	return ans.Version, nil
}

// updater: the update notice, driven from the main loop. Only the check
// itself runs in the background; everything it says goes through tick.
type updater struct {
	dir     string // the helper's folder (noupdatecheck.txt)
	base    string
	started bool
	ch      chan updAnswer
	newer   string    // the newer release, "" none (yet)
	menuAt  time.Time // when the main menu last spoke
	said    bool
	heldTil time.Time // nothing said before this: the report box's last words come first
}

// updAfterBox: the update notice waits this long after the report box
// closes, and while the box's last words wait for a screen reader
const updAfterBox = 5 * time.Second

// hold: the notice waits until at least then
func (u *updater) hold(until time.Time) {
	if until.After(u.heldTil) {
		u.heldTil = until
	}
}

type updAnswer struct {
	latest string
	err    error
}

// start: the check, once (the game's window has just been found). note
// writes to speechqueue.txt.
func (u *updater) start(note func(string)) {
	if u.started {
		return
	}
	u.started = true
	if _, err := os.Stat(filepath.Join(u.dir, noUpdateFile)); err == nil {
		note("update check: " + noUpdateFile + " is in the helper's folder: no check, no request")
		return
	}
	if !onlineReady(u.base) {
		note("update check: the address is still the placeholder: no check")
		return
	}
	u.ch = make(chan updAnswer, 1)
	base := u.base
	go func() {
		v, err := latestVersion(base)
		u.ch <- updAnswer{v, err}
	}()
}

// menuSpoke: a line the mod said; "Main menu." is the main menu's heading
func (u *updater) menuSpoke(text string, now time.Time) {
	if strings.Contains(text, "Main menu.") {
		u.menuAt = now
	}
}

// tick: every loop. The answer, when it comes, goes to speechqueue.txt; a
// newer release is said once, queued at a quiet moment within a minute of
// the main menu speaking (else at the main menu's next words).
func (u *updater) tick(sp *speaker, now time.Time) {
	if u.ch != nil {
		select {
		case a := <-u.ch:
			u.ch = nil
			switch {
			case a.err != nil:
				sp.noteFile("update check: failed, nothing said: " + a.err.Error())
			case newerVersion(a.latest, version):
				u.newer = a.latest
				sp.noteFile("update check: " + a.latest + " is out, this helper is " + version + ": said at the main menu")
			default:
				sp.noteFile("update check: the latest is " + a.latest + ", this helper is " + version + ": nothing to say")
			}
		default:
		}
	}
	if u.newer == "" || u.said || u.menuAt.IsZero() || now.Sub(u.menuAt) > time.Minute {
		return
	}
	if theBox.running.Load() || now.Before(u.heldTil) {
		// never over the report box, nor before its last words: kept (the
		// minute after the main menu waits meanwhile)
		u.menuAt = now
		return
	}
	if sp.busy() || len(sp.queue) > 0 {
		return
	}
	u.said = true
	sp.noteFile("update check: said")
	sp.addLine(updateWords, 1, false, true)
}
