// Package soundfont converts SoundFont 2 banks to SoundFont 3.
//
// An .sf3 is an .sf2 whose sample data is Ogg Vorbis instead of raw 16-bit PCM,
// which is what makes a General MIDI bank small enough to hand to a browser.
// The conversion is a rewrite of three things:
//
//   - the smpl chunk becomes the concatenated Ogg streams;
//   - each shdr record's start/end become BYTE offsets into that chunk (they
//     addressed 16-bit samples before), its loop points become frame offsets
//     RELATIVE to the sample, and its type gains the 0x10 Vorbis flag;
//   - ifil is bumped to 3.0.
//
// Everything else — presets, instruments, zones, modulators — is copied through
// untouched. Only the encoding is delegated, to ffmpeg's libvorbis.
package soundfont

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"time"
)

const (
	shdrSize     = 46     // one sample header record
	typeVorbis   = 0x10   // sampleType flag marking Vorbis-compressed data
	typeROM      = 0x8000 // sample lives in an external ROM, not in smpl
	encodeTimout = 2 * time.Minute
)

// QualityDefault is the libvorbis -q:a used when none is given. The scale runs
// -1..10; 7 stays clean enough to play from while still cutting a bank to a
// fraction of its .sf2 size.
const QualityDefault = 7.0

// shdr is one parsed sample header.
type shdr struct {
	name       [20]byte
	start, end uint32
	loopStart  uint32
	loopEnd    uint32
	rate       uint32
	pitch      uint8
	corr       int8
	link       uint16
	kind       uint16
}

func parseSHDR(b []byte) shdr {
	var s shdr
	copy(s.name[:], b[0:20])
	s.start = binary.LittleEndian.Uint32(b[20:])
	s.end = binary.LittleEndian.Uint32(b[24:])
	s.loopStart = binary.LittleEndian.Uint32(b[28:])
	s.loopEnd = binary.LittleEndian.Uint32(b[32:])
	s.rate = binary.LittleEndian.Uint32(b[36:])
	s.pitch = b[40]
	s.corr = int8(b[41])
	s.link = binary.LittleEndian.Uint16(b[42:])
	s.kind = binary.LittleEndian.Uint16(b[44:])
	return s
}

func (s shdr) bytes() []byte {
	b := make([]byte, shdrSize)
	copy(b[0:20], s.name[:])
	binary.LittleEndian.PutUint32(b[20:], s.start)
	binary.LittleEndian.PutUint32(b[24:], s.end)
	binary.LittleEndian.PutUint32(b[28:], s.loopStart)
	binary.LittleEndian.PutUint32(b[32:], s.loopEnd)
	binary.LittleEndian.PutUint32(b[36:], s.rate)
	b[40] = s.pitch
	b[41] = byte(s.corr)
	binary.LittleEndian.PutUint16(b[42:], s.link)
	binary.LittleEndian.PutUint16(b[44:], s.kind)
	return b
}

// chunk is one RIFF chunk: its four-character id, the list type when it is a
// LIST/RIFF container, and the bounds of its body within the source buffer.
type chunk struct {
	id       string
	listType string
	from, to int
}

// walk lists the chunks at one RIFF level. A malformed size that runs past the
// end stops the walk rather than panicking: these files come from users.
func walk(buf []byte, from, to int) []chunk {
	var out []chunk
	for pos := from; pos+8 <= to; {
		id := string(buf[pos : pos+4])
		size := int(binary.LittleEndian.Uint32(buf[pos+4:]))
		body := pos + 8
		if size < 0 || body+size > to {
			break
		}
		c := chunk{id: id, from: body, to: body + size}
		if id == "LIST" || id == "RIFF" {
			if body+4 <= to {
				c.listType = string(buf[body : body+4])
			}
		}
		out = append(out, c)
		pos = body + size + (size & 1) // chunks are word-aligned
	}
	return out
}

// writeChunk appends id + size + body, padded to an even length.
func writeChunk(w *bytes.Buffer, id string, body []byte) {
	w.WriteString(id)
	_ = binary.Write(w, binary.LittleEndian, uint32(len(body)))
	w.Write(body)
	if len(body)&1 == 1 {
		w.WriteByte(0)
	}
}

// encodeOgg pipes one mono 16-bit PCM sample through ffmpeg's libvorbis.
func encodeOgg(ffmpeg string, pcm []byte, rate uint32, quality float64) ([]byte, error) {
	if len(pcm) == 0 {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), encodeTimout)
	defer cancel()
	cmd := exec.CommandContext(ctx, ffmpeg, // #nosec G204 -- ffmpeg comes from exec.LookPath; every other argument is a literal or a number
		"-v", "error",
		"-f", "s16le", "-ar", fmt.Sprint(rate), "-ac", "1", "-i", "pipe:0",
		"-c:a", "libvorbis", "-q:a", fmt.Sprint(quality), "-f", "ogg", "pipe:1")
	cmd.Stdin = bytes.NewReader(pcm)
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("ffmpeg: %v: %s", err, errb.String())
	}
	return out.Bytes(), nil
}

// Convert rewrites the .sf2 at src into an .sf3 at dst, encoding every sample
// at the given libvorbis quality. Samples are encoded in parallel — the work is
// one ffmpeg process each and a bank holds hundreds.
func Convert(ffmpeg, src, dst string, quality float64) error {
	buf, err := os.ReadFile(src) // #nosec G304 -- src is a server-derived path under the soundfont dir
	if err != nil {
		return err
	}
	if len(buf) < 12 || string(buf[0:4]) != "RIFF" || string(buf[8:12]) != "sfbk" {
		return fmt.Errorf("not a SoundFont file")
	}

	var info, sdta, pdta *chunk
	top := walk(buf, 12, len(buf))
	for i := range top {
		switch top[i].listType {
		case "INFO":
			info = &top[i]
		case "sdta":
			sdta = &top[i]
		case "pdta":
			pdta = &top[i]
		}
	}
	if info == nil || sdta == nil || pdta == nil {
		return fmt.Errorf("missing INFO/sdta/pdta")
	}

	// the list type occupies the first four bytes of a LIST body
	var smpl, shdrChunk *chunk
	for _, c := range walk(buf, sdta.from+4, sdta.to) {
		if c.id == "smpl" {
			cc := c
			smpl = &cc
		}
	}
	for _, c := range walk(buf, pdta.from+4, pdta.to) {
		if c.id == "shdr" {
			cc := c
			shdrChunk = &cc
		}
	}
	if smpl == nil {
		return fmt.Errorf("no smpl chunk")
	}
	if shdrChunk == nil {
		return fmt.Errorf("no shdr chunk")
	}

	var recs []shdr
	for off := shdrChunk.from; off+shdrSize <= shdrChunk.to; off += shdrSize {
		recs = append(recs, parseSHDR(buf[off:off+shdrSize]))
	}
	if len(recs) < 2 { // the last record is the terminal EOS marker
		return fmt.Errorf("shdr holds no samples")
	}
	samples := recs[:len(recs)-1]

	// Encode in parallel, bounded by the CPU count: each sample is its own
	// ffmpeg process, and a bank can hold well over a thousand.
	oggs := make([][]byte, len(samples))
	errs := make([]error, len(samples))
	sem := make(chan struct{}, runtime.NumCPU())
	var wg sync.WaitGroup
	for i, r := range samples {
		if r.kind&typeROM != 0 {
			continue // lives in an external ROM: nothing of ours to encode
		}
		lo, hi := int(r.start)*2, int(r.end)*2
		if lo < 0 || hi < lo || smpl.from+hi > smpl.to {
			errs[i] = fmt.Errorf("sample %d out of range", i)
			continue
		}
		wg.Add(1)
		go func(i int, pcm []byte, rate uint32) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			oggs[i], errs[i] = encodeOgg(ffmpeg, pcm, rate, quality)
		}(i, buf[smpl.from+lo:smpl.from+hi], r.rate)
	}
	wg.Wait()
	for i, e := range errs {
		if e != nil {
			return fmt.Errorf("sample %d: %w", i, e)
		}
	}

	// Rebuild smpl as the concatenated streams, and shdr with byte offsets and
	// sample-relative loop points.
	var newSmpl, newSHDR bytes.Buffer
	for i, r := range samples {
		if r.kind&typeROM != 0 {
			newSHDR.Write(r.bytes())
			continue
		}
		offset := uint32(newSmpl.Len())
		newSmpl.Write(oggs[i])
		out := r
		out.start = offset
		out.end = offset + uint32(len(oggs[i]))
		out.loopStart = satSub(r.loopStart, r.start)
		out.loopEnd = satSub(r.loopEnd, r.start)
		out.kind = r.kind | typeVorbis
		newSHDR.Write(out.bytes())
	}
	newSHDR.Write(recs[len(recs)-1].bytes()) // terminal EOS record, unchanged

	// INFO, with ifil raised to 3.0 — that version is what marks the bank sf3.
	var infoBody bytes.Buffer
	infoBody.WriteString("INFO")
	for _, c := range walk(buf, info.from+4, info.to) {
		if c.id == "ifil" {
			writeChunk(&infoBody, "ifil", []byte{3, 0, 0, 0})
			continue
		}
		writeChunk(&infoBody, c.id, buf[c.from:c.to])
	}

	var sdtaBody bytes.Buffer
	sdtaBody.WriteString("sdta")
	writeChunk(&sdtaBody, "smpl", newSmpl.Bytes())

	var pdtaBody bytes.Buffer
	pdtaBody.WriteString("pdta")
	for _, c := range walk(buf, pdta.from+4, pdta.to) {
		if c.id == "shdr" {
			writeChunk(&pdtaBody, "shdr", newSHDR.Bytes())
			continue
		}
		writeChunk(&pdtaBody, c.id, buf[c.from:c.to])
	}

	var body bytes.Buffer
	writeChunk(&body, "LIST", infoBody.Bytes())
	writeChunk(&body, "LIST", sdtaBody.Bytes())
	writeChunk(&body, "LIST", pdtaBody.Bytes())

	var out bytes.Buffer
	out.WriteString("RIFF")
	_ = binary.Write(&out, binary.LittleEndian, uint32(body.Len()+4))
	out.WriteString("sfbk")
	out.Write(body.Bytes())

	return os.WriteFile(dst, out.Bytes(), 0o600)
}

// satSub is a-b, floored at zero: a loop point at or before the sample start
// would otherwise wrap around on an unsigned subtraction.
func satSub(a, b uint32) uint32 {
	if a < b {
		return 0
	}
	return a - b
}
