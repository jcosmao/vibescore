package gpx

import (
	"errors"
	"strings"
)

var errNotGPIF = errors.New("not a GP6/GP7 (score.gpif) document")

// LoadMetadata reads a Guitar Pro file from disk and extracts lightweight
// metadata for indexing. It also returns the physical container format label.
func LoadMetadata(path string) (Metadata, string, error) {
	doc, format, err := ReadGPIF(path)
	if err != nil {
		return Metadata{}, "", err
	}
	if !isGPIF(doc) {
		return Metadata{}, format, errNotGPIF
	}
	m, err := parseMetadata(doc)
	return m, format, err
}

// LoadSong reads a Guitar Pro file from disk and produces the full song sheet.
func LoadSong(path string) (Song, error) {
	doc, _, err := ReadGPIF(path)
	if err != nil {
		return Song{}, err
	}
	if !isGPIF(doc) {
		return Song{}, errNotGPIF
	}
	song, err := parseSong(doc)
	if err != nil {
		return Song{}, err
	}
	// Fall back to the file name when the score carries no title.
	if song.Metadata.Title == "" {
		song.Metadata.Title = fileStem(path)
	}
	return song, nil
}

// LoadTab reads a Guitar Pro file from disk and produces its tablature (per
// stringed track). Returns an empty Tab (no tracks) when the score has none.
func LoadTab(path string) (Tab, error) {
	doc, _, err := ReadGPIF(path)
	if err != nil {
		return Tab{}, err
	}
	if !isGPIF(doc) {
		return Tab{}, errNotGPIF
	}
	return parseTab(doc)
}

func fileStem(path string) string {
	base := path
	if i := strings.LastIndexByte(base, '/'); i >= 0 {
		base = base[i+1:]
	}
	if i := strings.LastIndexByte(base, '.'); i > 0 {
		base = base[:i]
	}
	return base
}
