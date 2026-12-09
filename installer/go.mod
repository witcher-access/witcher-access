module witcheraccess/installer

go 1.24

require (
	github.com/go-ole/go-ole v1.3.0
	golang.org/x/sys v0.30.0
	witcheraccess/speech v0.0.0
)

// the voice code is the speech helper's (helper/voice), one copy for both
replace witcheraccess/speech => ../helper
