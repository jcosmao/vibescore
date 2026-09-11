package gpx

import "testing"

func fretsOf(fs ...int) []*int {
	out := make([]*int, len(fs))
	for i, f := range fs {
		if f >= 0 {
			v := f
			out[i] = &v
		}
	}
	return out
}

func sameFrets(a, b []*int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if (a[i] == nil) != (b[i] == nil) || (a[i] != nil && *a[i] != *b[i]) {
			return false
		}
	}
	return true
}

func TestPowerChordVoicingKeepsOnlyRootAndFifth(t *testing.T) {
	std := []int{40, 45, 50, 55, 59, 64}
	cases := []struct {
		name       string
		frets, out []*int
	}{
		// Communication Breakdown chorus: the riff's last-eighth G on the D string
		{"A5", fretsOf(5, 7, 5, -1, -1, -1), fretsOf(5, 7, -1, -1, -1, -1)},
		{"B5", fretsOf(7, 9, 7, -1, -1, -1), fretsOf(7, 9, -1, -1, -1, -1)},
		// A C# E lifted for an A5: the third goes, root and fifth stay
		{"A5", fretsOf(-1, -1, 7, 6, 5, -1), fretsOf(-1, -1, 7, -1, 5, -1)},
		// other qualities keep every string
		{"A7", fretsOf(5, 7, 5, 6, 5, 5), fretsOf(5, 7, 5, 6, 5, 5)},
	}
	for _, c := range cases {
		if got := powerChordTones(c.name, c.frets, std); !sameFrets(got, c.out) {
			t.Errorf("%s %v: got %v, want %v", c.name, indent(c.frets), indent(got), indent(c.out))
		}
	}
}
