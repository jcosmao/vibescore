package api

import (
	"encoding/binary"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/labstack/echo/v4"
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
	f, err := os.Open(path) // #nosec G304 -- path is built from a vetted soundfont name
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
	if id != "RIFF" || string(form[:]) != "sfbk" {
		return nil, fmt.Errorf("not a SoundFont (RIFF/sfbk) file")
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

// soundfontPresets returns the preset list of a soundfont by name (open: used to
// build the cross-font instrument picker). The name must be a listed file.
func (s *Server) soundfontPresets(c echo.Context) error {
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
