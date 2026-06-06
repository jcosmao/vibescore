package gpx

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// goldenCases are reference .gpx files paired with the JSON the Python converter
// produced for them. The Go port must reproduce these exactly.
var goldenCases = []string{
	"david-bowie_heroes-official-2457982",
	"david-bowie_rebel-rebel-official-2085319",
}

func TestParseSongMatchesPython(t *testing.T) {
	dir := filepath.Join("..", "..", "testdata")
	for _, name := range goldenCases {
		t.Run(name, func(t *testing.T) {
			got, err := LoadSong(filepath.Join(dir, name+".gpx"))
			if err != nil {
				t.Fatalf("LoadSong: %v", err)
			}
			// Round-trip through JSON so we compare the serialised shape, the
			// thing the API actually returns.
			gotJSON, _ := json.Marshal(got)
			var gotAny, wantAny any
			if err := json.Unmarshal(gotJSON, &gotAny); err != nil {
				t.Fatal(err)
			}
			wantBytes, err := os.ReadFile(filepath.Join(dir, name+".json"))
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(wantBytes, &wantAny); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(gotAny, wantAny) {
				t.Errorf("mismatch for %s\n--- got ---\n%s", name, indent(gotAny))
				diffReport(t, "", wantAny, gotAny)
			}
		})
	}
}

func indent(v any) string { b, _ := json.MarshalIndent(v, "", "  "); return string(b) }

// diffReport walks two decoded JSON trees and reports the first few divergences
// with their path, so failures are debuggable without eyeballing huge blobs.
func diffReport(t *testing.T, path string, want, got any) {
	if t.Failed() && diffCount >= 25 {
		return
	}
	switch w := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok {
			report(t, path, want, got)
			return
		}
		for k, wv := range w {
			diffReport(t, path+"."+k, wv, g[k])
		}
		for k := range g {
			if _, ok := w[k]; !ok {
				report(t, path+"."+k, nil, g[k])
			}
		}
	case []any:
		g, ok := got.([]any)
		if !ok {
			report(t, path, want, got)
			return
		}
		n := len(w)
		if len(g) < n {
			n = len(g)
		}
		for i := 0; i < n; i++ {
			diffReport(t, path+"["+itoa(i)+"]", w[i], g[i])
		}
		if len(w) != len(g) {
			report(t, path+".len", len(w), len(g))
		}
	default:
		if !reflect.DeepEqual(want, got) {
			report(t, path, want, got)
		}
	}
}

var diffCount int

func report(t *testing.T, path string, want, got any) {
	if diffCount >= 25 {
		return
	}
	diffCount++
	t.Errorf("  at %s:\n    want %#v\n    got  %#v", path, want, got)
}

func itoa(i int) string { b, _ := json.Marshal(i); return string(b) }
