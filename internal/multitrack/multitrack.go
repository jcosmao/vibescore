// Package multitrack turns one multichannel audio file (a Rock Band style
// .mogg / .ogx with 8-18 channels, one or two per instrument) into separate
// stems: silent channels are dropped, adjacent channels that form a stereo
// pair are kept together, every other channel becomes a mono stem.
//
// The file itself carries no channel -> instrument map (that lives in the
// game's songs.dta), so stems are named by channel number and renamed by hand.
package multitrack

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

const (
	// analysis decodes at a low rate: enough for levels and L/R correlation,
	// a fraction of the work of the full-rate stream.
	analysisRate = 8000
	// below this RMS a channel is treated as empty (unused instrument slot).
	silentDB = -60.0
	// adjacent channels pair as stereo above this |correlation| (wide drum
	// overheads measure ~0.45, distinct instruments < 0.1) ...
	pairCorr = 0.3
	// ... and when their levels are this close.
	pairDB  = 6.0
	timeout = 5 * time.Minute
)

// ErrEncryptedMogg is returned for a .mogg whose header is not the plain
// (version 0x0A) one: its Ogg stream is encrypted and not supported.
var ErrEncryptedMogg = errors.New("encrypted .mogg is not supported")

// StripMogg copies the Ogg stream of a .mogg to w, dropping the Harmonix
// header: uint32 LE version (0x0A = unencrypted), uint32 LE offset of the Ogg
// data, then a seek table.
func StripMogg(r io.Reader, w io.Writer) error {
	var hdr [8]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return fmt.Errorf("mogg header: %w", err)
	}
	if binary.LittleEndian.Uint32(hdr[0:4]) != 0x0A {
		return ErrEncryptedMogg
	}
	off := int64(binary.LittleEndian.Uint32(hdr[4:8]))
	if off < 8 {
		return fmt.Errorf("mogg header: bad ogg offset %d", off)
	}
	if _, err := io.CopyN(io.Discard, r, off-8); err != nil {
		return fmt.Errorf("mogg header: %w", err)
	}
	var magic [4]byte
	if _, err := io.ReadFull(r, magic[:]); err != nil || string(magic[:]) != "OggS" {
		return fmt.Errorf("mogg: no Ogg stream at offset %d", off)
	}
	if _, err := w.Write(magic[:]); err != nil {
		return err
	}
	_, err := io.Copy(w, r)
	return err
}

// Channels returns the channel count of the first audio stream.
func Channels(ffprobe, path string) (int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, ffprobe, // #nosec G204 -- ffprobe comes from exec.LookPath; path is server-derived
		"-v", "error", "-select_streams", "a:0",
		"-show_entries", "stream=channels", "-of", "csv=p=0", path).Output()
	if err != nil {
		return 0, fmt.Errorf("ffprobe: %w", err)
	}
	return strconv.Atoi(strings.TrimSpace(string(out)))
}

// Stats are per-channel measures: RMS level in dB and the correlation of each
// channel with the next one (Corr[i] = corr(i, i+1)).
type Stats struct {
	RMS  []float64
	Corr []float64
}

// Analyze decodes the n-channel file at a low rate and measures every channel.
func Analyze(ffmpeg, path string, n int) (Stats, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, ffmpeg, // #nosec G204 -- ffmpeg comes from exec.LookPath; path is server-derived, the rest literals
		"-v", "error", "-i", path, "-ar", strconv.Itoa(analysisRate), "-f", "f32le", "pipe:1")
	var errb bytes.Buffer
	cmd.Stderr = &errb
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return Stats{}, err
	}
	if err := cmd.Start(); err != nil {
		return Stats{}, err
	}
	ss := make([]float64, n)
	xy := make([]float64, n)
	frame := make([]byte, 4*n)
	f := make([]float64, n)
	var frames int
	br := bufio.NewReaderSize(stdout, 1<<16)
	for {
		if _, err := io.ReadFull(br, frame); err != nil {
			break
		}
		for c := range f {
			f[c] = float64(math.Float32frombits(binary.LittleEndian.Uint32(frame[4*c:])))
		}
		for c := range f {
			ss[c] += f[c] * f[c]
			if c+1 < n {
				xy[c] += f[c] * f[c+1]
			}
		}
		frames++
	}
	if err := cmd.Wait(); err != nil {
		return Stats{}, fmt.Errorf("ffmpeg: %v: %s", err, errb.String())
	}
	if frames == 0 {
		return Stats{}, errors.New("no audio decoded")
	}
	st := Stats{RMS: make([]float64, n), Corr: make([]float64, n)}
	for c := range n {
		st.RMS[c] = 10 * math.Log10(ss[c]/float64(frames)+1e-20)
		if c+1 < n && ss[c] > 0 && ss[c+1] > 0 {
			st.Corr[c] = xy[c] / math.Sqrt(ss[c]*ss[c+1])
		}
	}
	return st, nil
}

// Group turns the stats into stems: each is one channel (mono) or two
// adjacent channels (stereo), 0-based, in file order.
func Group(st Stats) [][]int {
	var out [][]int
	n := len(st.RMS)
	for c := 0; c < n; c++ {
		if st.RMS[c] < silentDB {
			continue
		}
		if c+1 < n && st.RMS[c+1] >= silentDB &&
			math.Abs(st.Corr[c]) > pairCorr && math.Abs(st.RMS[c]-st.RMS[c+1]) <= pairDB {
			out = append(out, []int{c, c + 1})
			c++
			continue
		}
		out = append(out, []int{c})
	}
	return out
}

// Name labels a stem by its 1-based channel numbers: "ch 9-10", "ch 1".
func Name(g []int) string {
	if len(g) == 2 {
		return fmt.Sprintf("ch %d-%d", g[0]+1, g[1]+1)
	}
	return fmt.Sprintf("ch %d", g[0]+1)
}

// Split encodes each group of channels to its own AAC file (outs[i] for
// groups[i], .m4a) in a single decode pass. AAC because every browser's
// decodeAudioData reads it, Safari included.
func Split(ffmpeg, path string, groups [][]int, outs []string) error {
	var fc strings.Builder
	args := []string{"-v", "error", "-y", "-i", path}
	for i, g := range groups {
		if i > 0 {
			fc.WriteByte(';')
		}
		if len(g) == 2 {
			fmt.Fprintf(&fc, "[0:a]pan=stereo|c0=c%d|c1=c%d[s%d]", g[0], g[1], i)
		} else {
			fmt.Fprintf(&fc, "[0:a]pan=mono|c0=c%d[s%d]", g[0], i)
		}
	}
	args = append(args, "-filter_complex", fc.String())
	for i := range groups {
		args = append(args, "-map", fmt.Sprintf("[s%d]", i), "-c:a", "aac", "-b:a", "192k", "-f", "mp4", outs[i])
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, ffmpeg, args...) // #nosec G204 -- ffmpeg comes from exec.LookPath; paths are server-derived, the filter is built from channel numbers
	var errb bytes.Buffer
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("ffmpeg: %v: %s", err, errb.String())
	}
	return nil
}
