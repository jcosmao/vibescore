package store

import "testing"

// Bass/drum patterns belong to the Create page: the library search and its
// facets leave them out, category=pattern lists only them.
func TestPatternsKeptOutOfLibrary(t *testing.T) {
	st := newTestStore(t)
	for _, s := range []Song{
		{RelPath: "a.gp", Title: "Song", Artist: "Band", Key: "G"},
		{RelPath: "_patterns/drum/p.gp", Title: "Groove", Artist: "Kit", Key: "C", Category: "pattern", PatternType: "drum"},
	} {
		if err := st.Upsert(s); err != nil {
			t.Fatalf("Upsert: %v", err)
		}
	}

	songs, total, err := st.Search(SearchParams{})
	if err != nil || total != 1 || len(songs) != 1 || songs[0].Title != "Song" {
		t.Fatalf("library search = %v (total %d, err %v), want only Song", songs, total, err)
	}
	if songs, _, _ := st.Search(SearchParams{Tags: []string{"pattern"}}); len(songs) != 0 {
		t.Errorf("tag=pattern in the library = %d songs, want 0", len(songs))
	}
	songs, total, err = st.Search(SearchParams{Category: "pattern"})
	if err != nil || total != 1 || songs[0].Title != "Groove" {
		t.Fatalf("category=pattern = %v (total %d, err %v), want only Groove", songs, total, err)
	}
	if len(songs[0].Tags) != 0 {
		t.Errorf("pattern got tags %v at index time, want none (its type is pattern_type)", songs[0].Tags)
	}

	f, err := st.Facets("")
	if err != nil {
		t.Fatalf("Facets: %v", err)
	}
	if f.Count != 1 || len(f.Artists) != 1 || f.Artists[0] != "Band" || len(f.Keys) != 1 || f.Keys[0] != "G" {
		t.Errorf("facets count=%d artists=%v keys=%v, want the song only", f.Count, f.Artists, f.Keys)
	}
	for _, tf := range f.Tags {
		if tf.Name == "pattern" || tf.Name == "drum" {
			t.Errorf("facet tag %q comes from a pattern", tf.Name)
		}
	}
}
