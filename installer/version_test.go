package main

import "testing"

func TestGameFit(t *testing.T) {
	for s, want := range map[string]fit{
		"4.4.0.1":      fitOld,
		"4.0.17.40000": fitOld,
		"5.0.16.41566": fitOld, // Steam's 5.0 (its other number is 1090142)
		"5.0.1.0":      fitOld,
		"5.0.16.41567": fitMaybe,
		"5.0.17.31491": fitMaybe,
		"5.0.17.31492": fitGood, // Steam's 5.02 (1145604)
		"5.0.17.31493": fitNewer,
		"5.0.18.0":     fitNewer,
		"5.1.0.0":      fitUnknown,
		"6.0.0.0":      fitUnknown,
	} {
		v, ok := parseVersion(s)
		if !ok {
			t.Fatal(s)
		}
		if got := gameFit(v); got != want {
			t.Errorf("%s: %d, wanted %d", s, got, want)
		}
	}
	// the two numbers Windows shows for one build
	if 16<<16+41566 != 1090142 || 17<<16+31492 != 1145604 {
		t.Error("build numbers")
	}
}
