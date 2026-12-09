// The desktop shortcut and asking Windows for permission (elevation).
package main

import (
	"os"
	"strings"
	"syscall"

	ole "github.com/go-ole/go-ole"
	"github.com/go-ole/go-ole/oleutil"
	"golang.org/x/sys/windows"
)

// makeShortcut writes a .lnk through Windows' own shell object
func makeShortcut(lnk, target, args, workDir, icon, desc string) error {
	unk, err := oleutil.CreateObject("WScript.Shell")
	if err != nil {
		return err
	}
	defer unk.Release()
	sh, err := unk.QueryInterface(ole.IID_IDispatch)
	if err != nil {
		return err
	}
	defer sh.Release()
	v, err := oleutil.CallMethod(sh, "CreateShortcut", lnk)
	if err != nil {
		return err
	}
	sc := v.ToIDispatch()
	defer sc.Release()
	for _, p := range []struct {
		name string
		val  interface{}
	}{
		{"TargetPath", target}, {"Arguments", args}, {"WorkingDirectory", workDir},
		{"IconLocation", icon}, {"Description", desc}, {"WindowStyle", 1},
	} {
		if _, err := oleutil.PutProperty(sc, p.name, p.val); err != nil {
			return err
		}
	}
	_, err = oleutil.CallMethod(sc, "Save")
	return err
}

// shortcutTarget reads a .lnk's target and arguments (for the tests and the
// report)
func shortcutTarget(lnk string) (target, args, workDir string, err error) {
	unk, err := oleutil.CreateObject("WScript.Shell")
	if err != nil {
		return
	}
	defer unk.Release()
	sh, err := unk.QueryInterface(ole.IID_IDispatch)
	if err != nil {
		return
	}
	defer sh.Release()
	v, err := oleutil.CallMethod(sh, "CreateShortcut", lnk)
	if err != nil {
		return
	}
	sc := v.ToIDispatch()
	defer sc.Release()
	get := func(n string) string {
		if r, e := oleutil.GetProperty(sc, n); e == nil {
			return r.ToString()
		}
		return ""
	}
	return get("TargetPath"), get("Arguments"), get("WorkingDirectory"), nil
}

func isAdmin() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}

// relaunchElevated starts this installer again with Windows' permission
// (the "Yes" box: Alt and Y), passing the folders found so far so the new
// copy doesn't look again (an administrator's Documents may differ)
func relaunchElevated(args []string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	var q []string
	for _, a := range args {
		q = append(q, syscall.EscapeArg(a))
	}
	cwd, _ := os.Getwd()
	return windows.ShellExecute(0, windows.StringToUTF16Ptr("runas"), windows.StringToUTF16Ptr(exe),
		windows.StringToUTF16Ptr(strings.Join(q, " ")), windows.StringToUTF16Ptr(cwd), windows.SW_SHOWNORMAL)
}
