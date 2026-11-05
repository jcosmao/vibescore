package gpx

import (
	"encoding/binary"
	"testing"
)

// bcfzBitWriter builds a BCFZ bitstream (MSB-first within each byte, matching
// bitReader.bit()) for constructing test fixtures.
type bcfzBitWriter struct {
	bytes []byte
	cur   byte
	nbits int
}

func (w *bcfzBitWriter) writeBit(b int) {
	w.cur = (w.cur << 1) | byte(b&1)
	w.nbits++
	if w.nbits == 8 {
		w.bytes = append(w.bytes, w.cur)
		w.cur = 0
		w.nbits = 0
	}
}

// writeBitsMSB writes n bits of v, most-significant bit first (matches bits()).
func (w *bcfzBitWriter) writeBitsMSB(v, n int) {
	for i := n - 1; i >= 0; i-- {
		w.writeBit((v >> i) & 1)
	}
}

// writeBitsLSB writes n bits of v, least-significant bit first (matches rbits()).
func (w *bcfzBitWriter) writeBitsLSB(v, n int) {
	for i := 0; i < n; i++ {
		w.writeBit((v >> i) & 1)
	}
}

func (w *bcfzBitWriter) finish() []byte {
	for w.nbits != 0 {
		w.writeBit(0)
	}
	return w.bytes
}

// TestBcfzDecompressCyclingCopy verifies a back-reference with off < cnt (a
// "repeat the last N bytes" token) reproduces the full requested count by
// cycling the pattern, not truncating to off bytes.
func TestBcfzDecompressCyclingCopy(t *testing.T) {
	var w bcfzBitWriter
	// one literal byte 'A'
	w.writeBit(0)
	w.writeBitsMSB(1, 2) // 1 literal follows
	w.writeBitsMSB('A', 8)
	// back-reference: off=1, cnt=7 -> repeat 'A' 7 more times
	w.writeBit(1)
	const ws = 4 // bits needed to encode 1 and 7
	w.writeBitsMSB(ws, 4)
	w.writeBitsLSB(1, ws) // off
	w.writeBitsLSB(7, ws) // cnt
	body := w.finish()

	header := make([]byte, 8)
	header[4] = 8 // expected uncompressed length (int32 LE) = 8
	data := append(header, body...)

	out := bcfzDecompress(data)
	want := "AAAAAAAA" // 1 literal + 7 cycled repeats
	if string(out) != want {
		t.Fatalf("bcfzDecompress = %q, want %q", out, want)
	}
}

// A crafted BCFS whose entries all repeat one block pointer must not inflate
// past maxUncompressed in total (it used to grow quadratically with file size).
func TestBcfsFilesBoundedAmplification(t *testing.T) {
	const entries = 70
	data := make([]byte, sector*(entries+2))
	copy(data, "BCFS")
	for e := 0; e < entries; e++ {
		off := sector * (e + 1)
		binary.LittleEndian.PutUint32(data[off+4:], 2)
		data[off+8] = byte('a' + e%26)
		data[off+9] = byte('a' + e/26)
		for k := 0; 0x98+4*k+4 <= sector; k++ {
			binary.LittleEndian.PutUint32(data[off+0x98+4*k:], uint32(entries+1))
		}
	}
	total := 0
	for _, b := range bcfsFiles(data) {
		total += len(b)
	}
	if total > maxUncompressed+sector {
		t.Fatalf("inflated to %d bytes, cap is %d", total, maxUncompressed)
	}
}
