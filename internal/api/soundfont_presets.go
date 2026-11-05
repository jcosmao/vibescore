package api

import (
	"encoding/binary"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/labstack/echo/v5"
)

// sfPreset is one instrument preset declared in a SoundFont's PHDR chunk.
type sfPreset struct {
	Name    string `json:"name"`
	Program int    `json:"program"` // MIDI program (wPreset)
	Bank    int    `json:"bank"`    // MIDI bank (wBank; 128 = GM/GS percussion)
	Drum    bool   `json:"drum"`    // true for the percussion bank (128)
}

// readChunkHeader reads an 8-byte RIFF chunk header (FourCC + little-endian u32
// size) at the reader's current position.
func readChunkHeader(r io.Reader) (id string, size uint32, err error) {
	var hdr [8]byte
	if _, err = io.ReadFull(r, hdr[:]); err != nil {
		return "", 0, err
	}
	return string(hdr[:4]), binary.LittleEndian.Uint32(hdr[4:]), nil
}

// parseSoundfontPresets extracts the preset list from a .sf2/.sf3 file by walking
// only the RIFF structure: it seeks past the big `sdta` (sample) chunk and reads
// just `pdta/phdr`, so it never loads the whole (potentially huge) file. The pdta
// layout is identical in .sf2 and .sf3 — only sample encoding differs.
func parseSoundfontPresets(path string) ([]sfPreset, error) {
	f, err := os.Open(path) // #nosec G304 G703 -- path is built from a vetted (listed) soundfont name
	if err != nil {
		return nil, err
	}
	defer f.Close()

	// RIFF <size> sfbk
	id, _, err := readChunkHeader(f)
	if err != nil {
		return nil, err
	}
	var form [4]byte
	if _, err := io.ReadFull(f, form[:]); err != nil {
		return nil, err
	}
	if id != "RIFF" {
		return nil, fmt.Errorf("not a RIFF file")
	}
	switch string(form[:]) {
	case "sfbk": // SoundFont 2/3 — fall through to the pdta walk below
	case "DLS ": // DLS level 1/2 — instruments live in the lins LIST
		return parseDLSInstruments(f)
	default:
		return nil, fmt.Errorf("not a SoundFont (sfbk) or DLS file")
	}

	// Walk top-level chunks looking for the `pdta` LIST.
	for {
		cid, csize, err := readChunkHeader(f)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if cid == "LIST" {
			var lt [4]byte
			if _, err := io.ReadFull(f, lt[:]); err != nil {
				return nil, err
			}
			if string(lt[:]) == "pdta" {
				return parsePdta(io.LimitReader(f, int64(csize)-4))
			}
			// skip the rest of this LIST (already consumed the 4-byte list type)
			if _, err := f.Seek(int64(csize)-4, io.SeekCurrent); err != nil {
				return nil, err
			}
			continue
		}
		// skip non-LIST chunk data (chunks are word-aligned)
		skip := int64(csize)
		if skip%2 == 1 {
			skip++
		}
		if _, err := f.Seek(skip, io.SeekCurrent); err != nil {
			return nil, err
		}
	}
	return nil, fmt.Errorf("no pdta chunk found")
}

// parsePdta reads the `phdr` sub-chunk (38-byte preset-header records) from the
// pdta LIST body. The final record is the terminal sentinel and is skipped.
func parsePdta(r io.Reader) ([]sfPreset, error) {
	for {
		cid, csize, err := readChunkHeader(r)
		if err != nil {
			return nil, fmt.Errorf("no phdr chunk: %w", err)
		}
		if cid == "phdr" {
			n := int(csize) / 38
			out := make([]sfPreset, 0, n)
			rec := make([]byte, 38)
			for i := 0; i < n; i++ {
				if _, err := io.ReadFull(r, rec); err != nil {
					return nil, err
				}
				if i == n-1 {
					break // terminal "EOP" sentinel record
				}
				name := strings.TrimRight(string(rec[:20]), "\x00")
				name = strings.TrimSpace(strings.ToValidUTF8(name, ""))
				bank := int(binary.LittleEndian.Uint16(rec[22:24]))
				out = append(out, sfPreset{
					Name:    name,
					Program: int(binary.LittleEndian.Uint16(rec[20:22])),
					Bank:    bank,
					Drum:    bank == 128,
				})
			}
			return out, nil
		}
		// skip other pdta sub-chunks (word-aligned)
		skip := int64(csize)
		if skip%2 == 1 {
			skip++
		}
		if _, err := io.CopyN(io.Discard, r, skip); err != nil {
			return nil, err
		}
	}
}

// parseDLSInstruments extracts the instrument list of a RIFF DLS file: the top-
// level `lins` LIST holds one `ins ` LIST per instrument (insh header with the
// bank/program locale + an INFO/INAM name). The reader is positioned right
// after the RIFF form tag. Mirrors what the sfbk path returns, so DLS fonts
// feed the cross-font instrument picker the same way.
func parseDLSInstruments(f *os.File) ([]sfPreset, error) {
	for {
		cid, csize, err := readChunkHeader(f)
		if err == io.EOF {
			return []sfPreset{}, nil // no lins: an empty (but valid) DLS
		}
		if err != nil {
			return nil, err
		}
		if cid == "LIST" {
			var lt [4]byte
			if _, err := io.ReadFull(f, lt[:]); err != nil {
				return nil, err
			}
			if string(lt[:]) == "lins" {
				return parseDLSLins(io.LimitReader(f, int64(csize)-4))
			}
			if _, err := f.Seek(int64(csize)-4, io.SeekCurrent); err != nil {
				return nil, err
			}
			continue
		}
		skip := int64(csize)
		if skip%2 == 1 {
			skip++
		}
		if _, err := f.Seek(skip, io.SeekCurrent); err != nil {
			return nil, err
		}
	}
}

// parseDLSLins walks the lins LIST body, one `ins ` LIST per instrument.
func parseDLSLins(r io.Reader) ([]sfPreset, error) {
	out := []sfPreset{}
	for {
		cid, csize, err := readChunkHeader(r)
		if err != nil {
			break // EOF (or a short trailing pad) ends the list
		}
		body := int64(csize)
		isIns := false
		if cid == "LIST" {
			var lt [4]byte
			if _, err := io.ReadFull(r, lt[:]); err != nil {
				return nil, err
			}
			body -= 4
			isIns = string(lt[:]) == "ins "
		}
		lr := io.LimitReader(r, body)
		if isIns {
			if p := parseDLSIns(lr); p != nil {
				out = append(out, *p)
			}
		}
		// drain whatever the instrument parse left + the word-align pad
		if _, err := io.Copy(io.Discard, lr); err != nil {
			return nil, err
		}
		if csize%2 == 1 {
			if _, err := io.CopyN(io.Discard, r, 1); err != nil {
				break
			}
		}
	}
	return out, nil
}

// parseDLSIns reads one `ins ` LIST body: the insh header (bank/program) and
// the INFO/INAM display name. Returns nil when no insh is present.
func parseDLSIns(r io.Reader) *sfPreset {
	var p sfPreset
	seen := false
	for {
		cid, csize, err := readChunkHeader(r)
		if err != nil {
			break
		}
		body := int64(csize)
		switch {
		case cid == "insh" && body >= 12:
			var b [12]byte
			if _, err := io.ReadFull(r, b[:]); err != nil {
				return nil
			}
			body -= 12
			ulBank := binary.LittleEndian.Uint32(b[4:8])
			p.Program = int(binary.LittleEndian.Uint32(b[8:12]) & 0x7f)
			p.Drum = ulBank&0x8000_0000 != 0 // F_INSTRUMENT_DRUMS
			if p.Drum {
				p.Bank = 128 // match the SF2 percussion-bank convention
			} else {
				p.Bank = int((ulBank >> 8) & 0x7f) // bank MSB (CC0)
			}
			seen = true
		case cid == "LIST":
			var lt [4]byte
			if _, err := io.ReadFull(r, lt[:]); err != nil {
				return nil
			}
			body -= 4
			if string(lt[:]) == "INFO" {
				lr := io.LimitReader(r, body)
				for {
					id2, sz2, err := readChunkHeader(lr)
					if err != nil {
						break
					}
					data := make([]byte, sz2)
					if _, err := io.ReadFull(lr, data); err != nil {
						break
					}
					if sz2%2 == 1 {
						if _, err := io.CopyN(io.Discard, lr, 1); err != nil {
							break
						}
					}
					if id2 == "INAM" {
						nm := strings.TrimRight(string(data), "\x00")
						p.Name = strings.TrimSpace(strings.ToValidUTF8(nm, ""))
					}
				}
				body = 0
				if _, err := io.Copy(io.Discard, lr); err != nil {
					return nil
				}
			}
		}
		// drain the rest of this chunk, then the word-align pad (parity of the
		// DECLARED size, not of what's left)
		if body > 0 {
			if _, err := io.CopyN(io.Discard, r, body); err != nil {
				break
			}
		}
		if csize%2 == 1 {
			if _, err := io.CopyN(io.Discard, r, 1); err != nil {
				break
			}
		}
	}
	if !seen {
		return nil
	}
	if p.Name == "" {
		p.Name = fmt.Sprintf("Instrument %d", p.Program)
	}
	return &p
}

// soundfontPresets returns the preset list of a soundfont by name (open: used to
// build the cross-font instrument picker). The name must be a listed file.
func (s *Server) soundfontPresets(c *echo.Context) error {
	name := c.Param("name")
	ok := false
	for _, f := range s.listSoundfonts() {
		if f == name {
			ok = true
			break
		}
	}
	if !ok {
		return echo.NewHTTPError(http.StatusNotFound, "no soundfont")
	}
	presets, err := parseSoundfontPresets(filepath.Join(s.soundfontDir, name))
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, err.Error())
	}
	c.Response().Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	return c.JSON(http.StatusOK, map[string]any{"name": name, "presets": presets})
}
