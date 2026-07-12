package store

import (
	"path/filepath"
	"testing"
)

// newTestStore opens a fresh on-disk store in a temp dir (WAL needs a real file).
func newTestStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func mustUpsert(t *testing.T, st *Store, rel, title string) int64 {
	t.Helper()
	if err := st.Upsert(Song{RelPath: rel, Title: title}); err != nil {
		t.Fatalf("Upsert %s: %v", rel, err)
	}
	id, err := st.IDByRelPath(rel)
	if err != nil {
		t.Fatalf("IDByRelPath %s: %v", rel, err)
	}
	return id
}

func TestSetAndGetTags(t *testing.T) {
	st := newTestStore(t)
	id := mustUpsert(t, st, "a.gp", "A")

	if err := st.SetTags(id, []string{"acoustic", "chant"}); err != nil {
		t.Fatalf("SetTags: %v", err)
	}
	got, err := st.Tags(id)
	if err != nil {
		t.Fatalf("Tags: %v", err)
	}
	// sorted case-insensitive: acoustic, chant
	if len(got) != 2 || got[0] != "acoustic" || got[1] != "chant" {
		t.Fatalf("Tags = %v, want [acoustic chant]", got)
	}

	// SetTags replaces the whole set.
	if err := st.SetTags(id, []string{"electric"}); err != nil {
		t.Fatalf("SetTags replace: %v", err)
	}
	got, _ = st.Tags(id)
	if len(got) != 1 || got[0] != "electric" {
		t.Fatalf("after replace Tags = %v, want [electric]", got)
	}

	// Empty clears.
	if err := st.SetTags(id, nil); err != nil {
		t.Fatalf("SetTags clear: %v", err)
	}
	if got, _ = st.Tags(id); len(got) != 0 {
		t.Fatalf("after clear Tags = %v, want []", got)
	}
}

func TestSearchTagsAND(t *testing.T) {
	st := newTestStore(t)
	a := mustUpsert(t, st, "a.gp", "A") // acoustic, chant
	b := mustUpsert(t, st, "b.gp", "B") // acoustic
	c := mustUpsert(t, st, "c.gp", "C") // chant
	_ = c
	must := func(id int64, tags ...string) {
		if err := st.SetTags(id, tags); err != nil {
			t.Fatalf("SetTags: %v", err)
		}
	}
	must(a, "acoustic", "chant")
	must(b, "acoustic")
	must(c, "chant")

	// Single tag -> all carrying it.
	songs, _, err := st.Search(SearchParams{Tags: []string{"acoustic"}})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(songs) != 2 {
		t.Fatalf("acoustic -> %d songs, want 2", len(songs))
	}

	// AND: both tags -> only the song carrying both.
	songs, _, err = st.Search(SearchParams{Tags: []string{"acoustic", "chant"}})
	if err != nil {
		t.Fatalf("Search AND: %v", err)
	}
	if len(songs) != 1 || songs[0].ID != a {
		t.Fatalf("acoustic AND chant -> %v, want [A]", songs)
	}

	// Search results carry their tags.
	if len(songs[0].Tags) != 2 {
		t.Fatalf("song.Tags = %v, want 2", songs[0].Tags)
	}
}

func TestTagsSurviveReindex(t *testing.T) {
	st := newTestStore(t)
	id := mustUpsert(t, st, "a.gp", "A")
	if err := st.SetTags(id, []string{"acoustic"}); err != nil {
		t.Fatalf("SetTags: %v", err)
	}
	// Re-upsert the same file (reindex): id stays, tags must persist.
	if id2 := mustUpsert(t, st, "a.gp", "A (renamed)"); id2 != id {
		t.Fatalf("reindex changed id %d -> %d", id, id2)
	}
	if got, _ := st.Tags(id); len(got) != 1 || got[0] != "acoustic" {
		t.Fatalf("after reindex Tags = %v, want [acoustic]", got)
	}
}

func TestFacetsTags(t *testing.T) {
	st := newTestStore(t)
	a := mustUpsert(t, st, "a.gp", "A")
	b := mustUpsert(t, st, "b.gp", "B")
	_ = st.SetTags(a, []string{"acoustic", "chant"})
	_ = st.SetTags(b, []string{"acoustic"})

	f, err := st.Facets()
	if err != nil {
		t.Fatalf("Facets: %v", err)
	}
	counts := map[string]int{}
	for _, tf := range f.Tags {
		counts[tf.Name] = tf.Count
	}
	if counts["acoustic"] != 2 || counts["chant"] != 1 {
		t.Fatalf("facet tags = %v, want acoustic:2 chant:1", f.Tags)
	}
	// Most-used first.
	if len(f.Tags) == 0 || f.Tags[0].Name != "acoustic" {
		t.Fatalf("facet tags not sorted by count: %v", f.Tags)
	}
}
