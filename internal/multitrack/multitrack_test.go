package multitrack

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

// Levels/correlations measured on a real 18-channel Rock Band multitrack:
// ch 2, 15, 16 silent; wide drum pairs at ~0.47, instrument pairs ~0.98, a
// phase-inverted crowd pair at -0.77; unrelated neighbours below 0.1.
func TestGroupRockBandLayout(t *testing.T) {
	st := Stats{
		RMS:  []float64{-21.2, -106.5, -24.5, -22.9, -34.5, -30.1, -48.6, -46.8, -21.1, -21.0, -18.5, -18.5, -25.8, -25.6, -200, -200, -37.0, -37.8},
		Corr: []float64{0.03, 0, 0.48, 0, 0.47, -0.05, 0.46, -0.01, 0.98, 0.04, 1.0, -0.08, 0.98, 0, 0, 0, -0.77, 0},
	}
	want := [][]int{{0}, {2, 3}, {4, 5}, {6, 7}, {8, 9}, {10, 11}, {12, 13}, {16, 17}}
	if got := Group(st); !reflect.DeepEqual(got, want) {
		t.Errorf("Group = %v, want %v", got, want)
	}
}

func TestGroupNoPairOnLevelGap(t *testing.T) {
	st := Stats{RMS: []float64{-10, -30}, Corr: []float64{0.9, 0}}
	if got := Group(st); !reflect.DeepEqual(got, [][]int{{0}, {1}}) {
		t.Errorf("Group = %v, want two mono stems", got)
	}
}

func TestName(t *testing.T) {
	if got := Name([]int{8, 9}); got != "ch 9-10" {
		t.Errorf("Name pair = %q", got)
	}
	if got := Name([]int{0}); got != "ch 1" {
		t.Errorf("Name mono = %q", got)
	}
}

func moggHeader(version, off uint32) []byte {
	b := make([]byte, off)
	binary.LittleEndian.PutUint32(b[0:], version)
	binary.LittleEndian.PutUint32(b[4:], off)
	return b
}

func TestStripMogg(t *testing.T) {
	in := append(moggHeader(0x0A, 24), []byte("OggS rest of stream")...)
	var out bytes.Buffer
	if err := StripMogg(bytes.NewReader(in), &out); err != nil {
		t.Fatalf("StripMogg: %v", err)
	}
	if out.String() != "OggS rest of stream" {
		t.Errorf("out = %q", out.String())
	}
}

func TestStripMoggEncrypted(t *testing.T) {
	in := append(moggHeader(0x0B, 24), []byte("OggS")...)
	if err := StripMogg(bytes.NewReader(in), &bytes.Buffer{}); !errors.Is(err, ErrEncryptedMogg) {
		t.Errorf("err = %v, want ErrEncryptedMogg", err)
	}
}

// End to end through ffmpeg: 4 channels = a stereo pair (same tone on both),
// a silent channel, and an unrelated mono tone -> 2 stems.
func TestSplitWithFfmpeg(t *testing.T) {
	ffmpeg, err1 := exec.LookPath("ffmpeg")
	ffprobe, err2 := exec.LookPath("ffprobe")
	if err1 != nil || err2 != nil {
		t.Skip("ffmpeg/ffprobe not installed")
	}
	dir := t.TempDir()
	in := filepath.Join(dir, "in.wav")
	gen := exec.Command(ffmpeg, "-v", "error", // #nosec G204 -- test: fixed args
		"-f", "lavfi", "-i", "sine=f=220:d=2", "-f", "lavfi", "-i", "anullsrc=r=44100:cl=mono:d=2",
		"-f", "lavfi", "-i", "sine=f=1234:d=2",
		"-filter_complex", "[0:a]asplit[a][b];[a][b][1:a][2:a]join=inputs=4:channel_layout=4.0:map=0.0-FL|1.0-FR|2.0-FC|3.0-BC[o]",
		"-map", "[o]", "-t", "2", in)
	if out, err := gen.CombinedOutput(); err != nil {
		t.Fatalf("generate: %v: %s", err, out)
	}
	n, err := Channels(ffprobe, in)
	if err != nil || n != 4 {
		t.Fatalf("Channels = %d, %v", n, err)
	}
	st, err := Analyze(ffmpeg, in, n)
	if err != nil {
		t.Fatalf("Analyze: %v", err)
	}
	groups := Group(st)
	if !reflect.DeepEqual(groups, [][]int{{0, 1}, {3}}) {
		t.Fatalf("Group = %v (stats %+v)", groups, st)
	}
	outs := []string{filepath.Join(dir, "a.m4a"), filepath.Join(dir, "b.m4a")}
	if err := Split(ffmpeg, in, groups, outs); err != nil {
		t.Fatalf("Split: %v", err)
	}
	for i, want := range []int{2, 1} {
		if got, err := Channels(ffprobe, outs[i]); err != nil || got != want {
			t.Errorf("stem %d channels = %d, %v; want %d", i, got, err, want)
		}
	}
}
