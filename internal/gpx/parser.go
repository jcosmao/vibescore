package gpx

import "fmt"

// Parser turns a decoded document (the inner score.gpif bytes, or a future
// format's payload) into song data. Register additional formats by implementing
// this interface and calling Register; selection is by CanParse on the document
// content, so new formats slot in without touching existing code.
type Parser interface {
	Name() string
	CanParse(doc []byte) bool
	ParseMetadata(doc []byte) (Metadata, error)
	ParseSong(doc []byte) (Song, error)
	ParseTab(doc []byte) (Tab, error)
}

var registry []Parser

// Register adds a parser to the dispatch registry.
func Register(p Parser) { registry = append(registry, p) }

// Select returns the first registered parser that accepts the document.
func Select(doc []byte) (Parser, error) {
	for _, p := range registry {
		if p.CanParse(doc) {
			return p, nil
		}
	}
	return nil, fmt.Errorf("no parser for document")
}

// LoadMetadata reads a Guitar Pro file from disk and extracts lightweight
// metadata for indexing. It also returns the physical container format label.
func LoadMetadata(path string) (Metadata, string, error) {
	doc, format, err := ReadGPIF(path)
	if err != nil {
		return Metadata{}, "", err
	}
	p, err := Select(doc)
	if err != nil {
		return Metadata{}, format, err
	}
	m, err := p.ParseMetadata(doc)
	return m, format, err
}

// LoadSong reads a Guitar Pro file from disk and produces the full song sheet.
func LoadSong(path string) (Song, error) {
	doc, _, err := ReadGPIF(path)
	if err != nil {
		return Song{}, err
	}
	p, err := Select(doc)
	if err != nil {
		return Song{}, err
	}
	song, err := p.ParseSong(doc)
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
	p, err := Select(doc)
	if err != nil {
		return Tab{}, err
	}
	return p.ParseTab(doc)
}

func fileStem(path string) string {
	base := path
	if i := lastIndexByte(base, '/'); i >= 0 {
		base = base[i+1:]
	}
	if i := lastIndexByte(base, '.'); i > 0 {
		base = base[:i]
	}
	return base
}

func lastIndexByte(s string, c byte) int {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == c {
			return i
		}
	}
	return -1
}
