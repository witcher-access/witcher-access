package main

import "testing"

func TestHideName(t *testing.T) {
	const profile, user = `D:\People\Jo Smith`, "jsmith"
	for _, c := range [][2]string{
		{`Documents: C:\Users\Jo Smith\OneDrive\Documents`, `Documents: C:\Users\(your name)\OneDrive\Documents`},
		{`open c:\users\JOSMIT~1\x: no`, `open c:\users\(your name)\x: no`},
		{`open C:\Users\Jo Smith: no`, `open C:\Users\(your name): no`},
		{`D:\People\Jo Smith\Desktop`, `D:\People\(your name)\Desktop`},
		{`E:\jsmith\Games and "E:\jsmith"`, `E:\(your name)\Games and "E:\(your name)"`},
		{`C:\Program Files (x86)\Steam\jsmith games\x`, `C:\Program Files (x86)\Steam\jsmith games\x`},
	} {
		if got := hideName(c[0], profile, user); got != c[1] {
			t.Errorf("%q, wanted %q", got, c[1])
		}
	}
	if got := hideName(`C:\Users\Jo`+"\r\nGame: E:\\G\r\n", "", ""); got != `C:\Users\(your name)`+"\r\nGame: E:\\G\r\n" {
		t.Errorf("%q", got)
	}
}
