package gpx

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"strings"
)

const sector = 0x1000

// Format labels for the physical Guitar Pro container.
const (
	FormatGP6BCFZ = "gp6-bcfz"
	FormatGP6BCFS = "gp6-bcfs"
	FormatGP7Zip  = "gp7-zip"
	FormatRaw     = "raw-gpif"
)

func rint(data []byte, o int) int {
	if o < 0 || o+4 > len(data) {
		return 0
	}
	return int(int32(binary.LittleEndian.Uint32(data[o : o+4])))
}

// maxUncompressed caps how much any container may inflate to, bounding memory
// against a crafted file (a BCFZ declared length or a zip deflate ratio are both
// attacker-controlled). 256 MiB dwarfs any real score.
const maxUncompressed = 256 << 20

// bcfzDecompress inflates a BCFZ (compressed GP6) container.
func bcfzDecompress(data []byte) []byte {
	expected := rint(data, 4)
	if expected < 0 || expected > maxUncompressed {
		expected = maxUncompressed
	}
	padded := append(append([]byte{}, data...), make([]byte, 8)...)
	br := newBitReader(padded, 8*8)
	// expected is attacker-declared: let append grow past a sane first guess
	// instead of reserving up to 256 MiB before reading a single bit.
	out := make([]byte, 0, min(expected, 8*len(data)))
	maxBit := len(data) * 8
	for len(out) < expected && br.pos < maxBit {
		if br.bit() == 1 {
			ws := br.bits(4)
			off := br.rbits(ws)
			cnt := br.rbits(ws)
			if off <= 0 || off > len(out) {
				break // malformed back-reference past the start of output
			}
			for i := 0; i < cnt; i++ {
				out = append(out, out[len(out)-off])
			}
		} else {
			for i := br.bits(2); i > 0; i-- {
				out = append(out, byte(br.bits(8)))
			}
		}
	}
	return out
}

// bcfsFiles parses the BCFS pseudo-filesystem into name -> contents.
func bcfsFiles(data []byte) map[string][]byte {
	files := map[string][]byte{}
	total := 0 // all entries together, so repeated block pointers cannot amplify
	off := sector
	for off+0x98 < len(data) {
		if rint(data, off+4) == 2 { // file entry marker
			raw := data[off+8 : off+8+127]
			if i := bytes.IndexByte(raw, 0); i >= 0 {
				raw = raw[:i]
			}
			name := decodeLatin1(raw)
			size := rint(data, off+0x90)
			var blob []byte
			// block pointers live in the rest of this entry's own sector
			for k := 0; 0x98+4*k+4 <= sector && total < maxUncompressed; k++ {
				blk := rint(data, off+0x98+4*k)
				if blk == 0 {
					break
				}
				start := blk * sector
				end := start + sector
				if start < 0 || start >= len(data) {
					break // block pointer past end of container
				}
				if end > len(data) {
					end = len(data)
				}
				blob = append(blob, data[start:end]...)
				total += end - start
			}
			stripped := bytes.TrimRight(blob, "\x00")
			if len(stripped) >= size {
				files[name] = stripped
			} else if size <= len(blob) {
				files[name] = blob[:size]
			} else {
				files[name] = blob
			}
		}
		off += sector
	}
	return files
}

func decodeLatin1(b []byte) string {
	r := make([]rune, len(b))
	for i, c := range b {
		r[i] = rune(c)
	}
	return string(r)
}

// ReadGPIF reads any supported Guitar Pro file and returns the inner score.gpif
// XML bytes together with a label for the physical container format.
func ReadGPIF(path string) ([]byte, string, error) {
	raw, err := os.ReadFile(path) // #nosec G304 -- path is a server-resolved collection file (root + indexed rel_path), not raw client input
	if err != nil {
		return nil, "", err
	}
	format := FormatRaw
	if bytes.HasPrefix(raw, []byte("BCFZ")) {
		raw = bcfzDecompress(raw)
		format = FormatGP6BCFZ
	}
	if bytes.HasPrefix(raw, []byte("BCFS")) {
		if format == FormatRaw {
			format = FormatGP6BCFS
		}
		files := bcfsFiles(raw)
		if gpif, ok := files["score.gpif"]; ok {
			return gpif, format, nil
		}
		// fall back to the largest file
		var best []byte
		for _, v := range files {
			if len(v) > len(best) {
				best = v
			}
		}
		if best == nil {
			return nil, format, fmt.Errorf("no files in BCFS container: %s", path)
		}
		return best, format, nil
	}
	if bytes.HasPrefix(raw, []byte("PK")) { // GP7/GP8 zip
		zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
		if err != nil {
			return nil, "", err
		}
		for _, f := range zr.File {
			if strings.HasSuffix(f.Name, "score.gpif") {
				b, err := readZipFile(f)
				if err != nil {
					return nil, "", err
				}
				return b, FormatGP7Zip, nil
			}
		}
		return nil, FormatGP7Zip, fmt.Errorf("no score.gpif inside zip: %s", path)
	}
	return raw, format, nil // assume raw gpif xml
}

// readZipFile inflates one zip member, capped at maxUncompressed so a crafted
// container (a few KB deflating to gigabytes) can't exhaust memory — the same
// bound bcfzDecompress applies to its own declared length.
func readZipFile(f *zip.File) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	b, err := io.ReadAll(io.LimitReader(rc, maxUncompressed+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxUncompressed {
		return nil, fmt.Errorf("zip member %q exceeds %d bytes uncompressed", f.Name, maxUncompressed)
	}
	return b, nil
}
