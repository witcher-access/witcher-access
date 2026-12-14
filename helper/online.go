// Online (build 575): the helper's only network code. Nothing else in the
// helper or the installer may import net or net/http (netgate_test.go and
// make_release.py's network gate stop the build if one does).
//
// Three things, and nothing in the background beyond them:
//  1. Sending a saved problem report, only when the player says yes in the
//     report box (Enter or A): one HTTPS POST of the zip to <base>report, a
//     20 s limit, no retries. The zip was saved on the PC first and stays.
//     The address is reportBaseURL, filled in at deploy; while it is still
//     the placeholder the helper sends nothing, and says so.
//  2. The update check (598, in place of 575's question to the report
//     service): once per helper start, after the game's window is found, one
//     GET of GitHub's latest release of witcher-access/witcher-access (5 s
//     limit, no token). A newer release is said once, after the main menu
//     has spoken. A failure is only written to speechqueue.txt. A file called
//     noupdatecheck.txt in the helper's folder (or its logs' folder) turns it
//     off: then no request is made at all.
//  3. The update's download, only when the player says yes as the game
//     closes (update.go, updatewin.go): the release's .sig and zip, over
//     HTTPS from GitHub's own hosts only, redirects followed for GET alone
//     and only to those hosts, the zip no bigger than the release said and
//     never over 1 GB.
package main

import (
	"archive/zip"
	"bytes"
	"context"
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

// ---------------------------------------------------------------- the update check (598)

// The release's address, and where its files may come from. Variables only
// so the tests can point them at a local test server.
var (
	releasesAPI = "https://api.github.com/repos/witcher-access/witcher-access/releases/latest"
	assetPrefix = "https://github.com/witcher-access/witcher-access/releases/download/"
)

// the hosts each request may reach, redirects included
var (
	apiHosts      = []string{"api.github.com"}
	downloadHosts = []string{"github.com", "objects.githubusercontent.com", "release-assets.githubusercontent.com"}
)

const (
	maxRedirects  = 5
	headerTimeout = 30 * time.Second
)

// stallLimit: a download with no data this long has stopped (a variable
// for the tests)
var stallLimit = 60 * time.Second

// versionRe: a release's version: numbers and dots, 2 to 4 numbers
var versionRe = regexp.MustCompile(`^[0-9]{1,6}(\.[0-9]{1,6}){1,3}$`)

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

// allowedURL: raw is HTTPS, on one of hosts, with no user and no port of
// its own (or the tests' local server)
func allowedURL(raw string, hosts []string) bool {
	if onlineTestBase != "" && strings.HasPrefix(raw, onlineTestBase) {
		return true
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Opaque != "" || u.User != nil || u.Port() != "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, h := range hosts {
		if host == h {
			return true
		}
	}
	return false
}

// redirectRule: a redirect is followed only for a GET, only to hosts, and
// at most maxRedirects times
func redirectRule(hosts []string) func(*http.Request, []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxRedirects {
			return fmt.Errorf("more than %d redirects", maxRedirects)
		}
		if req.Method != "GET" || (len(via) > 0 && via[0].Method != "GET") {
			return errors.New("a redirect for a request that isn't a GET")
		}
		if !allowedURL(req.URL.String(), hosts) {
			return fmt.Errorf("a redirect to %s, which isn't one of GitHub's hosts", req.URL.Redacted())
		}
		return nil
	}
}

// release: the newest release, as GitHub describes it
type release struct {
	version string // "1.1"
	tag     string // "v1.1"
	zipURL  string
	zipSize int64
	sigURL  string
	sigSize int64
	test    bool // -updatetest: the zip and its .sig are in the update folder already; nothing is fetched
}

// parseRelease: GitHub's answer for the latest release. Refuses a draft, a
// pre-release, a tag that isn't a version, and a release without both the
// zip and its signature, or whose files aren't on the project's own page.
func parseRelease(body []byte) (release, error) {
	var ans struct {
		Tag        string `json:"tag_name"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
		Assets     []struct {
			Name  string `json:"name"`
			Size  int64  `json:"size"`
			URL   string `json:"browser_download_url"`
			State string `json:"state"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return release{}, fmt.Errorf("an answer that isn't a release: %q", cut(body, 80))
	}
	if ans.Draft || ans.Prerelease {
		return release{}, errors.New("the latest release is a draft or a pre-release")
	}
	v := strings.TrimPrefix(strings.TrimPrefix(ans.Tag, "v"), "V")
	if !versionRe.MatchString(v) {
		return release{}, fmt.Errorf("the latest release's tag %q isn't a version", cut([]byte(ans.Tag), 40))
	}
	r := release{version: v, tag: ans.Tag}
	for _, a := range ans.Assets {
		if a.State != "" && a.State != "uploaded" {
			continue
		}
		switch a.Name {
		case zipName(v):
			r.zipURL, r.zipSize = a.URL, a.Size
		case zipName(v) + ".sig":
			r.sigURL, r.sigSize = a.URL, a.Size
		}
	}
	if r.zipURL == "" || r.sigURL == "" {
		return release{}, fmt.Errorf("release %s has no %s and its .sig", v, zipName(v))
	}
	for _, u := range []string{r.zipURL, r.sigURL} {
		if !strings.HasPrefix(u, assetPrefix) || !allowedURL(u, downloadHosts) {
			return release{}, fmt.Errorf("release %s's files are somewhere else: %q", v, cut([]byte(u), 120))
		}
	}
	if r.zipSize <= 0 {
		return release{}, fmt.Errorf("release %s's zip has no size", v)
	}
	// (a zip over maxUpdateBytes is kept here: the question refuses it, out
	// loud, before anything is downloaded)
	if r.sigSize <= 0 || r.sigSize > maxSigBytes {
		return release{}, fmt.Errorf("release %s's .sig is %d bytes", v, r.sigSize)
	}
	return r, nil
}

var errUpdateTooBig = fmt.Errorf("the release's zip is over %d MB", maxUpdateBytes>>20)

func cut(b []byte, n int) string {
	if len(b) > n {
		return string(b[:n]) + "..."
	}
	return string(b)
}

// updateClient: a client whose redirects follow redirectRule(hosts)
func updateClient(timeout time.Duration, hosts []string) *http.Client {
	c := onlineClient(timeout)
	c.CheckRedirect = redirectRule(hosts)
	return c
}

// latestRelease: one GET of GitHub's latest release
func latestRelease(api string) (release, error) {
	if !allowedURL(api, apiHosts) {
		return release{}, fmt.Errorf("the release address %q isn't GitHub's", api)
	}
	req, err := http.NewRequest("GET", api, nil)
	if err != nil {
		return release{}, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	resp, err := updateClient(versionTimeout, apiHosts).Do(req)
	if err != nil {
		return release{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 {
		return release{}, errors.New("HTTP 404: no release published yet")
	}
	if resp.StatusCode != 200 {
		return release{}, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return release{}, err
	}
	return parseRelease(b)
}

// fetchSmall: a small file (the .sig) into memory, at most max bytes
func fetchSmall(ctx context.Context, raw string, max int64) ([]byte, error) {
	if !allowedURL(raw, downloadHosts) {
		return nil, fmt.Errorf("%q isn't on GitHub's hosts", raw)
	}
	req, err := http.NewRequestWithContext(ctx, "GET", raw, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := updateClient(30*time.Second, downloadHosts).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, fmt.Errorf("more than %d bytes", max)
	}
	return b, nil
}

// errStalled: no data came for stallLimit
var errStalled = errors.New("no data came for a minute")

// download: one GET of raw into dst, through dst+".part", which must come
// to want bytes exactly (never over maxUpdateBytes). progress is called
// with the bytes so far. Cancelling ctx stops it; the .part is removed on
// any failure.
func download(ctx context.Context, raw, dst string, want int64, progress func(int64)) (err error) {
	if want <= 0 || want > maxUpdateBytes {
		return errUpdateTooBig
	}
	if !allowedURL(raw, downloadHosts) {
		return fmt.Errorf("%q isn't on GitHub's hosts", raw)
	}
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	watch := time.AfterFunc(stallLimit, func() { stop(errStalled) })
	defer watch.Stop()
	req, err := http.NewRequestWithContext(ctx, "GET", raw, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", userAgent)
	c := updateClient(0, downloadHosts) // no overall limit: the stall watch ends a dead one
	if t, ok := c.Transport.(*http.Transport); ok {
		t = t.Clone()
		t.ResponseHeaderTimeout = headerTimeout
		c.Transport = t
	} else if c.Transport == nil {
		t := http.DefaultTransport.(*http.Transport).Clone()
		t.ResponseHeaderTimeout = headerTimeout
		c.Transport = t
	}
	resp, err := c.Do(req)
	if err != nil {
		if cause := context.Cause(ctx); cause != nil && !errors.Is(cause, context.Canceled) {
			return cause
		}
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength >= 0 && resp.ContentLength != want {
		return fmt.Errorf("the file is %d bytes, not the %d the release said", resp.ContentLength, want)
	}
	part := dst + ".part"
	f, err := os.Create(part)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			f.Close()
			os.Remove(part)
		}
	}()
	buf := make([]byte, 256<<10)
	var got int64
	body := io.LimitReader(resp.Body, want+1)
	for {
		n, rerr := body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				return werr
			}
			got += int64(n)
			if got > want {
				return fmt.Errorf("the file is bigger than the %d bytes the release said", want)
			}
			watch.Reset(stallLimit)
			if progress != nil {
				progress(got)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			if cause := context.Cause(ctx); cause != nil && !errors.Is(cause, context.Canceled) {
				return cause
			}
			return rerr
		}
	}
	if got != want {
		return fmt.Errorf("the file stopped at %d of %d bytes", got, want)
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		os.Remove(part)
		return err
	}
	if err = os.Rename(part, dst); err != nil {
		os.Remove(part)
		return err
	}
	return nil
}

// ---------------------------------------------------------------- the notice during play

// updater: the update check, driven from the main loop. Only the check
// itself runs in the background; everything it says goes through tick.
type updater struct {
	dirs    []string // where noupdatecheck.txt may be: the helper's folder, its logs' folder
	api     string   // GitHub's latest release
	started bool
	ch      chan updAnswer
	rel     *release  // the newer release, nil none (yet)
	test    *release  // -updatetest's zip, in the update folder already: no GitHub check (update.go)
	menuAt  time.Time // when the main menu last spoke
	said    bool
	heldTil time.Time // nothing said before this: the report box's last words come first

	// when the game closes (the question, updatewin.go)
	gameSeen bool      // the game has run since the helper started
	closedAt time.Time // when it was last seen to close; zero while it runs
	asked    bool      // the question was opened since the game last ran
	off      bool      // N in the question: never again in this run (noupdatecheck.txt is written)
}

// updAfterBox: the update notice waits this long after the report box
// closes, and while the box's last words wait for a screen reader
const updAfterBox = 5 * time.Second

// askAfterClose: the question opens this long after the game has gone
const askAfterClose = 3 * time.Second

// hold: the notice waits until at least then
func (u *updater) hold(until time.Time) {
	if until.After(u.heldTil) {
		u.heldTil = until
	}
}

type updAnswer struct {
	rel release
	err error
}

// offFile: the noupdatecheck.txt that is there, or ""
func (u *updater) offFile() string {
	for _, d := range u.dirs {
		if d == "" {
			continue
		}
		p := filepath.Join(d, noUpdateFile)
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// start: the check, once (the game's window has just been found). note
// writes to speechqueue.txt.
func (u *updater) start(note func(string)) {
	if u.started {
		return
	}
	u.started = true
	if u.test != nil {
		// the hidden -updatetest: the zip given stands for the answer;
		// everything after the answer is the same as for GitHub's
		note("update check: -updatetest " + u.test.version + ": no GitHub check, no download")
		if p := u.offFile(); p != "" {
			note("update check: " + p + " is there, set aside for the test")
		}
		u.ch = make(chan updAnswer, 1)
		u.ch <- updAnswer{rel: *u.test}
		return
	}
	if p := u.offFile(); p != "" {
		note("update check: " + p + " is there: no check, no request")
		return
	}
	u.ch = make(chan updAnswer, 1)
	api := u.api
	go func() {
		r, err := latestRelease(api)
		u.ch <- updAnswer{r, err}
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
			case newerVersion(a.rel.version, version):
				r := a.rel
				u.rel = &r
				sp.noteFile(fmt.Sprintf("update check: %s is out (%s, %d bytes), this helper is %s: said at the main menu, asked when the game closes",
					r.version, r.tag, r.zipSize, version))
			default:
				sp.noteFile("update check: the latest is " + a.rel.version + ", this helper is " + version + ": nothing to say")
			}
		default:
		}
	}
	if u.rel == nil || u.said || u.menuAt.IsZero() || now.Sub(u.menuAt) > time.Minute {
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
	sp.addLine(readyWords(u.rel.version), 1, false, true)
}

// game: once a second, whether the game is running
func (u *updater) game(running bool, now time.Time) {
	switch {
	case running:
		// the game running again: Escape's "asks again next time" holds
		// in this same run of the helper too
		u.gameSeen, u.closedAt, u.asked = true, time.Time{}, false
	case u.gameSeen && u.closedAt.IsZero():
		u.closedAt = now
	}
}

// askDue: the game has been closed for askAfterClose, a newer release is
// known and the question hasn't been opened since the game last ran
func (u *updater) askDue(now time.Time) bool {
	return u.rel != nil && !u.asked && !u.off && !u.closedAt.IsZero() && now.Sub(u.closedAt) >= askAfterClose
}
