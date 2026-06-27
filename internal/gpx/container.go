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

// Format labels for the physical Guitar Pro / MuseScore container.
const (
	FormatGP6BCFZ       = "gp6-bcfz"
	FormatGP6BCFS       = "gp6-bcfs"
	FormatGP7Zip        = "gp7-zip"
	FormatRaw           = "raw-gpif"
	FormatMuseScoreMSCZ = "musescore-mscz"
	FormatMuseScoreMSCX = "musescore-mscx"
)

func rint(data []byte, o int) int {
	if o < 0 || o+4 > len(data) {
		return 0
	}
	return int(int32(binary.LittleEndian.Uint32(data[o : o+4])))
}

// bcfzDecompress inflates a BCFZ (compressed GP6) container. Port of the Python
// _bcfz_decompress.
// maxBCFZ caps the decompressed size to bound memory against a crafted header
// (the declared length is attacker-controlled). 256 MiB dwarfs any real score.
const maxBCFZ = 256 << 20

func bcfzDecompress(data []byte) []byte {
	expected := rint(data, 4)
	if expected < 0 || expected > maxBCFZ {
		expected = maxBCFZ
	}
	padded := append(append([]byte{}, data...), make([]byte, 8)...)
	br := newBitReader(padded, 8*8)
	out := make([]byte, 0, expected)
	maxBit := len(data) * 8
	for len(out) < expected && br.pos < maxBit {
		if br.bit() == 1 {
			ws := br.bits(4)
			off := br.rbits(ws)
			cnt := br.rbits(ws)
			src := len(out) - off
			n := cnt
			if off < n {
				n = off
			}
			if src < 0 {
				break // malformed back-reference past the start of output
			}
			for i := 0; i < n; i++ {
				out = append(out, out[src+i])
			}
		} else {
			for i := br.bits(2); i > 0; i-- {
				out = append(out, byte(br.bits(8)))
			}
		}
	}
	return out
}

// bcfsFiles parses the BCFS pseudo-filesystem into name -> contents. Port of the
// Python _bcfs_files.
func bcfsFiles(data []byte) map[string][]byte {
	files := map[string][]byte{}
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
			for k := 0; ; k++ {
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
// XML bytes together with a label for the physical container format. Port of the
// Python read_gpif.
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
	if bytes.HasPrefix(raw, []byte("PK")) { // GP7/GP8 zip or MuseScore .mscz
		zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
		if err != nil {
			return nil, "", err
		}
		// Prefer a Guitar Pro score.gpif; fall back to a MuseScore .mscx member.
		var mscx *zip.File
		for _, f := range zr.File {
			if strings.HasSuffix(f.Name, "score.gpif") {
				b, err := readZipFile(f)
				if err != nil {
					return nil, "", err
				}
				return b, FormatGP7Zip, nil
			}
			if mscx == nil && strings.HasSuffix(strings.ToLower(f.Name), ".mscx") {
				mscx = f
			}
		}
		if mscx != nil {
			b, err := readZipFile(mscx)
			if err != nil {
				return nil, "", err
			}
			return b, FormatMuseScoreMSCZ, nil
		}
		return nil, FormatGP7Zip, fmt.Errorf("no score.gpif or .mscx inside zip: %s", path)
	}
	// Raw XML: MuseScore .mscx has a <museScore> root; everything else is gpif.
	head := bytes.TrimLeft(raw, "\x00 \t\r\n")
	if bytes.Contains(head[:min(512, len(head))], []byte("<museScore")) {
		return raw, FormatMuseScoreMSCX, nil
	}
	return raw, format, nil // assume raw gpif xml
}

func readZipFile(f *zip.File) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(rc)
}
