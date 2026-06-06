package gpx

// bitReader reads individual bits from a byte slice, MSB first within each byte.
// Port of the Python _BitReader.
type bitReader struct {
	data []byte
	pos  int // bit position
}

func newBitReader(data []byte, startBit int) *bitReader {
	return &bitReader{data: data, pos: startBit}
}

// bit reads a single bit.
func (b *bitReader) bit() int {
	by := b.data[b.pos>>3]
	v := int((by >> (7 - (b.pos & 7))) & 1)
	b.pos++
	return v
}

// bits reads n bits, most-significant bit first.
func (b *bitReader) bits(n int) int {
	v := 0
	for i := 0; i < n; i++ {
		v = (v << 1) | b.bit()
	}
	return v
}

// rbits reads n bits, least-significant bit first.
func (b *bitReader) rbits(n int) int {
	v := 0
	for i := 0; i < n; i++ {
		v |= b.bit() << i
	}
	return v
}
