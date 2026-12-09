package main

// The network gate (575): online.go is the only file in the helper or the
// installer that may use the network. make_release.py has the same rules
// (keep the two in step):
//   - net, net/..., golang.org/x/net/... and crypto/tls: only online.go (and
//     its test); vendored code may import "net" (x/sys/windows uses its
//     types) but nothing else of these
//   - os/exec: only single.go, which starts the game with -debugscripts
//   - the Windows network libraries named in a file: nowhere but the
//     vendored error-code table
//   - the shell's "execute" call: only installer/shortcut.go (it restarts
//     the installer as administrator) and the vendored x/sys/windows that
//     declares it
//   - os's "start process": nowhere; Windows' "create process": only the
//     vendored x/sys/windows
//   - the Windows socket libraries: only the vendored x/sys/windows files
//     that declare them, and no raw socket call outside vendor
// (The names are in namedOnly and sockCallRe, written in halves so this
// file passes its own gate.) Every allow-list is exact file paths.
// go/parser reads every way of writing an import (a block or alone,
// indented, double quotes or backticks).

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var (
	netAllowed  = map[string]bool{"helper/online.go": true, "helper/online_test.go": true}
	execAllowed = map[string]bool{"helper/single.go": true}
	dllAllowed  = map[string]bool{"helper/vendor/golang.org/x/sys/windows/zerrors_windows.go": true}
	// written in two halves so this file doesn't name them itself
	netDLLs = []string{"win" + "http", "win" + "inet"}
	xsys    = "helper/vendor/golang.org/x/sys/windows/"
	// other names a file may use only where listed (matched in any case)
	namedOnly = []struct {
		name, why string
		allowed   map[string]bool
	}{
		{"shell" + "execute", "only installer/shortcut.go may start a program this way",
			map[string]bool{"installer/shortcut.go": true, xsys + "syscall_windows.go": true, xsys + "zsyscall_windows.go": true}},
		{"start" + "process", "nothing may start a program this way", map[string]bool{}},
		{"create" + "process", "only helper/single.go may start another program (through os/exec)",
			map[string]bool{xsys + "exec_windows.go": true, xsys + "syscall_windows.go": true, xsys + "types_windows.go": true,
				xsys + "zerrors_windows.go": true, xsys + "zsyscall_windows.go": true}},
		{"ws2" + "_32", "only helper/online.go may use the network",
			map[string]bool{xsys + "syscall_windows.go": true, xsys + "zsyscall_windows.go": true}},
		{"msw" + "sock", "only helper/online.go may use the network",
			map[string]bool{xsys + "syscall_windows.go": true, xsys + "zsyscall_windows.go": true}},
		{"wsock" + "32", "only helper/online.go may use the network", map[string]bool{}},
	}
	// a raw socket call (through x/sys/windows, syscall or an alias), outside vendor
	sockCallRe = regexp.MustCompile(`\.(?:Sock` + `et|WSA` + `Startup|WSA` + `Socket\w*|Conn` + `ect|Bind|Listen|Accept\w*|Sendto|Recvfrom|WSA` +
		`Send\w*|WSA` + `Recv\w*|GetAddr` + `InfoW|Setsockopt|Getsockopt|Closesocket|WSA` + `Ioctl)\(`)
)

// netProblems: what one Go file does against the gate
func netProblems(rel string, src []byte) []string {
	f, err := parser.ParseFile(token.NewFileSet(), rel, src, parser.ImportsOnly)
	if err != nil {
		return []string{rel + ": " + err.Error()}
	}
	var bad []string
	vendored := strings.Contains(rel, "/vendor/")
	for _, im := range f.Imports {
		path, _ := strconv.Unquote(im.Path.Value)
		netty := path == "net" || strings.HasPrefix(path, "net/") || path == "golang.org/x/net" ||
			strings.HasPrefix(path, "golang.org/x/net/") || path == "crypto/tls"
		if netty && !netAllowed[rel] && !(vendored && path == "net") {
			bad = append(bad, rel+" imports "+strconv.Quote(path)+": only helper/online.go may use the network")
		}
		if path == "os/exec" && !execAllowed[rel] {
			bad = append(bad, rel+` imports "os/exec": only helper/single.go may start another program`)
		}
	}
	low := strings.ToLower(string(src))
	for _, dll := range netDLLs {
		if strings.Contains(low, dll) && !dllAllowed[rel] {
			bad = append(bad, rel+" names "+dll+": only helper/online.go may use the network")
		}
	}
	for _, n := range namedOnly {
		if strings.Contains(low, n.name) && !n.allowed[rel] {
			bad = append(bad, rel+" names "+n.name+": "+n.why)
		}
	}
	if m := sockCallRe.Find(src); m != nil && !vendored {
		bad = append(bad, rel+" makes a socket call ("+string(m)+"): only helper/online.go may use the network, through net/http")
	}
	return bad
}

func TestNetworkGate(t *testing.T) {
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, top := range []string{"helper", "installer"} {
		base := filepath.Join(root, top)
		if _, err := os.Stat(base); err != nil {
			t.Fatalf("%s: %v", top, err)
		}
		filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") {
				return err
			}
			rel, _ := filepath.Rel(root, p)
			rel = filepath.ToSlash(rel)
			src, err := os.ReadFile(p)
			if err != nil {
				t.Errorf("%s: %v", rel, err)
				return nil
			}
			checked++
			for _, b := range netProblems(rel, src) {
				t.Error(b)
			}
			return nil
		})
	}
	if checked < 20 {
		t.Errorf("only %d files checked: the gate isn't looking in the right place", checked)
	}
}

// the gate itself: every way of writing a forbidden import is caught
func TestNetworkGateCatches(t *testing.T) {
	for name, src := range map[string]string{
		"backticks":     "package main\nimport `net/http`\n",
		"indented":      "package main\n\n\timport \"net\"\n",
		"block":         "package main\nimport (\n\t\"fmt\"\n\th \"net/http\"\n)\n",
		"same line":     "package main; import \"net/url\"\n",
		"x/net":         "package main\nimport _ \"golang.org/x/net/http2\"\n",
		"tls":           "package main\nimport \"crypto/tls\"\n",
		"exec":          "package main\nimport \"os/exec\"\n",
		"dll by string": "package main\nvar d = \"" + netDLLs[0] + ".dll\"\n",
		"dll upper":     "package main\nvar d = \"" + strings.ToUpper(netDLLs[1]) + ".DLL\"\n",
		"shell exec":    "package main\nfunc f() { windows.Shell" + "Execute(0, nil, nil, nil, nil, 1) }\n",
		"start proc":    "package main\nfunc f() { os.Start" + "Process(\"x\", nil, nil) }\n",
		"create proc":   "package main\nfunc f() { windows.Create" + "Process(nil, nil, nil, nil, false, 0, nil, nil, nil, nil) }\n",
		"ws2 by string": "package main\nvar d = \"WS2" + "_32.dll\"\n",
		"ms sock lib":   "package main\nvar d = \"msw" + "sock.dll\"\n",
		"w sock lib":    "package main\nvar d = \"wsock" + "32\"\n",
		"socket call":   "package main\nfunc f() { windows.Sock" + "et(2, 1, 6) }\n",
		"connect alias": "package main\nfunc f() { w.Conn" + "ect(s, sa) }\n",
		"wsa startup":   "package main\nfunc f() { syscall.WSA" + "Startup(0x202, &d) }\n",
	} {
		if len(netProblems("helper/probe.go", []byte(src))) == 0 {
			t.Errorf("%s: not caught", name)
		}
	}
	// and what is allowed stays allowed
	if b := netProblems("helper/online.go", []byte("package main\nimport (\"net/http\"; \"crypto/tls\")\n")); len(b) != 0 {
		t.Errorf("online.go refused: %v", b)
	}
	if b := netProblems("helper/vendor/golang.org/x/sys/windows/types.go", []byte("package windows\nimport \"net\"\n")); len(b) != 0 {
		t.Errorf("vendored net refused: %v", b)
	}
	if b := netProblems("helper/vendor/golang.org/x/sys/windows/types.go", []byte("package windows\nimport \"net/http\"\n")); len(b) == 0 {
		t.Error("vendored net/http allowed")
	}
	// the shortcut's restart as administrator stays allowed, but only there
	sh := []byte("package main\nfunc f() { windows.Shell" + "Execute(0, verb, exe, args, nil, 1) }\n")
	if b := netProblems("installer/shortcut.go", sh); len(b) != 0 {
		t.Errorf("installer/shortcut.go refused: %v", b)
	}
	if b := netProblems("installer/main.go", sh); len(b) == 0 {
		t.Error("the shell's execute call allowed outside installer/shortcut.go")
	}
	// the vendored declarations stay allowed, by exact path only
	ws := []byte("package windows\nvar m = NewLazySystemDLL(\"ws2" + "_32.dll\")\n")
	if b := netProblems(xsys+"zsyscall_windows.go", ws); len(b) != 0 {
		t.Errorf("the vendored socket declaration refused: %v", b)
	}
	if b := netProblems(xsys+"other_windows.go", ws); len(b) == 0 {
		t.Error("the socket library allowed in a vendored file not on the list")
	}
}
