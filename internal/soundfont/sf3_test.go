package soundfont

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// buildSF2 writes a minimal but structurally valid SoundFont 2: INFO with an
// ifil of 2.1, an sdta holding `n` sine samples back to back, and a pdta whose
// shdr describes them plus the terminal record. Enough to exercise every offset
// the conversion rewrites, without carrying a binary fixture in the repo.
func buildSF2(t *testing.T, path string, n int, frames int) []shdr {
	t.Helper()
	var pcm bytes.Buffer
	var recs []shdr
	for i := 0; i < n; i++ {
		start := uint32(pcm.Len() / 2)
		for f := 0; f < frames; f++ {
			v := int16(8000 * math.Sin(2*math.Pi*float64(f)*(float64(i)+1)/32))
			_ = binary.Write(&pcm, binary.LittleEndian, v)
		}
		end := uint32(pcm.Len() / 2)
		var r shdr
		copy(r.name[:], []byte{'s', 'a', 'm', byte('0' + i)})
		r.start, r.end = start, end
		// loops sit inside the sample, so the rewrite has something to make relative
		r.loopStart, r.loopEnd = start+8, end-8
		r.rate = 22050
		r.pitch = 60
		recs = append(recs, r)
	}
	recs = append(recs, shdr{}) // terminal EOS record

	var shdrBody bytes.Buffer
	for _, r := range recs {
		shdrBody.Write(r.bytes())
	}

	var info bytes.Buffer
	info.WriteString("INFO")
	writeChunk(&info, "ifil", []byte{2, 0, 1, 0})
	writeChunk(&info, "isng", []byte("EMU8000\x00"))

	var sdta bytes.Buffer
	sdta.WriteString("sdta")
	writeChunk(&sdta, "smpl", pcm.Bytes())

	var pdta bytes.Buffer
	pdta.WriteString("pdta")
	writeChunk(&pdta, "phdr", make([]byte, 38)) // copied through untouched
	writeChunk(&pdta, "shdr", shdrBody.Bytes())

	var body bytes.Buffer
	writeChunk(&body, "LIST", info.Bytes())
	writeChunk(&body, "LIST", sdta.Bytes())
	writeChunk(&body, "LIST", pdta.Bytes())

	var out bytes.Buffer
	out.WriteString("RIFF")
	_ = binary.Write(&out, binary.LittleEndian, uint32(body.Len()+4))
	out.WriteString("sfbk")
	out.Write(body.Bytes())

	if err := os.WriteFile(path, out.Bytes(), 0o600); err != nil {
		t.Fatalf("write sf2: %v", err)
	}
	return recs
}

// readSHDR pulls the sample headers back out of a written bank.
func readSHDR(t *testing.T, path string) ([]shdr, []byte) {
	t.Helper()
	buf, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	var smpl, sh *chunk
	for _, top := range walk(buf, 12, len(buf)) {
		for _, c := range walk(buf, top.from+4, top.to) {
			cc := c
			if c.id == "smpl" {
				smpl = &cc
			}
			if c.id == "shdr" {
				sh = &cc
			}
		}
	}
	if smpl == nil {
		t.Fatal("converted file lost its smpl chunk")
		return nil, nil // unreachable: keeps the nil-deref analysis happy
	}
	if sh == nil {
		t.Fatal("converted file lost its shdr chunk")
		return nil, nil
	}
	var recs []shdr
	for off := sh.from; off+shdrSize <= sh.to; off += shdrSize {
		recs = append(recs, parseSHDR(buf[off:off+shdrSize]))
	}
	return recs, buf[smpl.from:smpl.to]
}

func TestConvertRewritesOffsetsAndFlags(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "in.sf2")
	dst := filepath.Join(dir, "out.sf3")
	const n, frames = 3, 2048
	orig := buildSF2(t, src, n, frames)

	if err := Convert(ffmpeg, src, dst, QualityDefault); err != nil {
		t.Fatalf("Convert: %v", err)
	}

	recs, smpl := readSHDR(t, dst)
	if len(recs) != n+1 {
		t.Fatalf("got %d shdr records, want %d", len(recs), n+1)
	}
	for i := 0; i < n; i++ {
		r := recs[i]
		if r.kind&typeVorbis == 0 {
			t.Errorf("sample %d: Vorbis flag not set (kind=%#x)", i, r.kind)
		}
		// start/end are byte offsets into smpl now, and must address real bytes
		if r.end <= r.start || int(r.end) > len(smpl) {
			t.Errorf("sample %d: bad byte range %d..%d in a %d-byte smpl", i, r.start, r.end, len(smpl))
			continue
		}
		if got := string(smpl[r.start : r.start+4]); got != "OggS" {
			t.Errorf("sample %d: does not start with an Ogg page, got %q", i, got)
		}
		// loop points became relative to the sample
		if want := orig[i].loopStart - orig[i].start; r.loopStart != want {
			t.Errorf("sample %d: loopStart = %d, want %d (relative)", i, r.loopStart, want)
		}
		if want := orig[i].loopEnd - orig[i].start; r.loopEnd != want {
			t.Errorf("sample %d: loopEnd = %d, want %d (relative)", i, r.loopEnd, want)
		}
		if r.rate != orig[i].rate || r.pitch != orig[i].pitch {
			t.Errorf("sample %d: rate/pitch not carried over", i)
		}
	}
	// consecutive samples must not overlap: each starts where the last ended
	for i := 1; i < n; i++ {
		if recs[i].start != recs[i-1].end {
			t.Errorf("sample %d starts at %d, previous ended at %d", i, recs[i].start, recs[i-1].end)
		}
	}
}

func TestConvertMarksTheBankAsSF3(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "in.sf2"), filepath.Join(dir, "out.sf3")
	// A real sample, not a toy one: an Ogg stream carries a few KB of fixed
	// headers, which swamp anything shorter and would make the size check
	// meaningless. 100k frames is 200 KB of PCM, the order of a real instrument.
	buildSF2(t, src, 1, 100000)
	if err := Convert(ffmpeg, src, dst, QualityDefault); err != nil {
		t.Fatalf("Convert: %v", err)
	}
	buf, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	var ifil []byte
	for _, top := range walk(buf, 12, len(buf)) {
		for _, c := range walk(buf, top.from+4, top.to) {
			if c.id == "ifil" {
				ifil = buf[c.from:c.to]
			}
		}
	}
	if len(ifil) < 2 || binary.LittleEndian.Uint16(ifil) != 3 {
		t.Errorf("ifil major = %v, want 3 (an sf2 stays unreadable as sf3 otherwise)", ifil)
	}
	// the whole point: Vorbis is smaller than the PCM it replaces
	in, _ := os.Stat(src)
	out, _ := os.Stat(dst)
	if out.Size() >= in.Size() {
		t.Errorf("converted bank is %d bytes, no smaller than the %d-byte source", out.Size(), in.Size())
	}
}

func TestConvertRejectsNonSoundfont(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "nope.sf2")
	if err := os.WriteFile(src, []byte("this is not a RIFF file at all"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Convert("ffmpeg", src, filepath.Join(dir, "out.sf3"), QualityDefault); err == nil {
		t.Error("Convert accepted a file that is not a SoundFont")
	}
}
