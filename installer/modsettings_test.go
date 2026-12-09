package main

import "testing"

// wide: text as two bytes a letter; big puts the high byte first
func wide(s string, big int) string {
	var b []byte
	for _, r := range s {
		pair := []byte{byte(r), byte(r >> 8)}
		b = append(b, pair[big], pair[1-big])
	}
	return string(b)
}

func TestEnableMod(t *testing.T) {
	cases := []struct {
		in, want string
		changed  bool
	}{
		{"[modwitcheraccess]\r\nEnabled=false\r\n", "[modwitcheraccess]\r\nEnabled=true\r\n", true},
		{"[modOther]\r\nEnabled=false\r\n[modWitcherAccess]\r\nenabled = FALSE\r\n", "[modOther]\r\nEnabled=false\r\n[modWitcherAccess]\r\nenabled = true\r\n", true},
		{"[modwitcheraccess]\nEnabled=true\n", "[modwitcheraccess]\nEnabled=true\n", false},
		{"[modOther]\nEnabled=false", "[modOther]\nEnabled=false", false},
		{"[modwitcheraccess]\nEnabled=false", "[modwitcheraccess]\nEnabled=true", true},
		{"", "", false},
		{"[modwitcheraccess]\r\nEnabled=0\r\n", "[modwitcheraccess]\r\nEnabled=true\r\n", true},
		{"\xef\xbb\xbf[modwitcheraccess]\r\nEnabled=false\r\n", "\xef\xbb\xbf[modwitcheraccess]\r\nEnabled=true\r\n", true},
		{wide("[modwitcheraccess]\r\nEnabled=0\r\n", 0), wide("[modwitcheraccess]\r\nEnabled=true\r\n", 0), true},
		{"\xff\xfe" + wide("[modOther\u00e9]\r\nEnabled=false\r\n[modwitcheraccess]\r\nEnabled=False", 0), "\xff\xfe" + wide("[modOther\u00e9]\r\nEnabled=false\r\n[modwitcheraccess]\r\nEnabled=true", 0), true},
		{"\xfe\xff" + wide("[modwitcheraccess]\r\nEnabled=false\r\n", 1), "\xfe\xff" + wide("[modwitcheraccess]\r\nEnabled=true\r\n", 1), true},
		{wide("[modwitcheraccess]\r\nEnabled=true\r\n", 0), wide("[modwitcheraccess]\r\nEnabled=true\r\n", 0), false},
		// 572: the other mod folders are switched back on too, another mod never
		{"[modWitcherAccessExpansions]\r\nEnabled=false\r\n[modwitcheraccesspics]\r\nEnabled=0\r\n[modwitcheraccessother]\r\nEnabled=false\r\n",
			"[modWitcherAccessExpansions]\r\nEnabled=true\r\n[modwitcheraccesspics]\r\nEnabled=true\r\n[modwitcheraccessother]\r\nEnabled=false\r\n", true},
	}
	for _, c := range cases {
		got, ch := enableMod([]byte(c.in))
		if string(got) != c.want || ch != c.changed {
			t.Errorf("enableMod(%q) = %q, %v; want %q, %v", c.in, got, ch, c.want, c.changed)
		}
	}
}
