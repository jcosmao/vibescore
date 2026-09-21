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

	if _, _, err := st.SetTags(id, []string{"acoustic", "chant"}, "alice"); err != nil {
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

	// SetTags replaces the whole set (when the caller owns every existing tag).
	if _, _, err := st.SetTags(id, []string{"electric"}, "alice"); err != nil {
		t.Fatalf("SetTags replace: %v", err)
	}
	got, _ = st.Tags(id)
	if len(got) != 1 || got[0] != "electric" {
		t.Fatalf("after replace Tags = %v, want [electric]", got)
	}

	// Empty clears (caller owns everything set so far).
	if _, _, err := st.SetTags(id, nil, "alice"); err != nil {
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
		if _, _, err := st.SetTags(id, tags, "alice"); err != nil {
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
	if _, _, err := st.SetTags(id, []string{"acoustic"}, "alice"); err != nil {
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
	_, _, _ = st.SetTags(a, []string{"acoustic", "chant"}, "alice")
	_, _, _ = st.SetTags(b, []string{"acoustic"}, "alice")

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

func TestSetTagsOwnership(t *testing.T) {
	st := newTestStore(t)
	id := mustUpsert(t, st, "a.gp", "A")

	// alice adds two tags.
	final, mine, err := st.SetTags(id, []string{"acoustic", "chant"}, "alice")
	if err != nil {
		t.Fatalf("SetTags alice: %v", err)
	}
	if len(final) != 2 || len(mine) != 2 {
		t.Fatalf("alice's SetTags final=%v mine=%v, want 2 and 2", final, mine)
	}

	// bob adds "electric" and resends "acoustic" (already alice's, so it's a
	// no-op for ownership) while omitting "chant" (not his to delete).
	final, mine, err = st.SetTags(id, []string{"acoustic", "electric"}, "bob")
	if err != nil {
		t.Fatalf("SetTags bob: %v", err)
	}
	wantFinal := []string{"acoustic", "chant", "electric"} // chant survives: bob doesn't own it
	if len(final) != len(wantFinal) {
		t.Fatalf("final = %v, want %v", final, wantFinal)
	}
	for i, tag := range wantFinal {
		if final[i] != tag {
			t.Fatalf("final = %v, want %v", final, wantFinal)
		}
	}
	if len(mine) != 1 || mine[0] != "electric" { // bob only owns "electric" -- "acoustic" stayed alice's
		t.Fatalf("bob's mine = %v, want [electric]", mine)
	}

	// bob resends the same list -- "chant" still isn't his, still survives.
	final, _, err = st.SetTags(id, []string{"acoustic", "electric"}, "bob")
	if err != nil {
		t.Fatalf("SetTags bob resend: %v", err)
	}
	stillHasChant := false
	for _, tag := range final {
		if tag == "chant" {
			stillHasChant = true
		}
	}
	if !stillHasChant {
		t.Fatalf("bob deleted alice's tag: final = %v", final)
	}

	// alice drops her own "chant" (omits it); "electric" survives even though
	// she also omits it, because she doesn't own it.
	final, mine, err = st.SetTags(id, []string{"acoustic"}, "alice")
	if err != nil {
		t.Fatalf("SetTags alice delete: %v", err)
	}
	wantFinal = []string{"acoustic", "electric"}
	if len(final) != len(wantFinal) {
		t.Fatalf("final = %v, want %v", final, wantFinal)
	}
	for i, tag := range wantFinal {
		if final[i] != tag {
			t.Fatalf("final = %v, want %v", final, wantFinal)
		}
	}
	if len(mine) != 1 || mine[0] != "acoustic" { // alice has owned "acoustic" since her first call
		t.Fatalf("alice's mine = %v, want [acoustic]", mine)
	}
}

func TestAttachMine(t *testing.T) {
	st := newTestStore(t)
	a := mustUpsert(t, st, "a.gp", "A")
	b := mustUpsert(t, st, "b.gp", "B")
	if _, _, err := st.SetTags(a, []string{"acoustic", "chant"}, "alice"); err != nil {
		t.Fatalf("SetTags a: %v", err)
	}
	if _, _, err := st.SetTags(a, []string{"acoustic", "chant", "electric"}, "bob"); err != nil {
		t.Fatalf("SetTags a bob: %v", err)
	}
	if _, _, err := st.SetTags(b, []string{"acoustic"}, "alice"); err != nil {
		t.Fatalf("SetTags b: %v", err)
	}

	songs := []Song{{ID: a}, {ID: b}}
	if err := st.AttachMine("alice", songs); err != nil {
		t.Fatalf("AttachMine: %v", err)
	}
	if len(songs[0].Mine) != 2 { // alice owns acoustic + chant on song a
		t.Fatalf("song a Mine = %v, want [acoustic chant]", songs[0].Mine)
	}
	if len(songs[1].Mine) != 1 || songs[1].Mine[0] != "acoustic" {
		t.Fatalf("song b Mine = %v, want [acoustic]", songs[1].Mine)
	}

	if err := st.AttachMine("bob", songs); err != nil {
		t.Fatalf("AttachMine bob: %v", err)
	}
	if len(songs[0].Mine) != 1 || songs[0].Mine[0] != "electric" { // bob only owns "electric" on song a
		t.Fatalf("song a Mine (bob) = %v, want [electric]", songs[0].Mine)
	}
	if len(songs[1].Mine) != 0 { // bob owns nothing on song b
		t.Fatalf("song b Mine (bob) = %v, want []", songs[1].Mine)
	}
}

func TestPatternTagOwnedBySystem(t *testing.T) {
	st := newTestStore(t)
	if err := st.Upsert(Song{RelPath: "p.gp", Title: "Pattern", Category: "pattern", PatternType: "bass"}); err != nil {
		t.Fatalf("Upsert: %v", err)
	}
	id, err := st.IDByRelPath("p.gp")
	if err != nil {
		t.Fatalf("IDByRelPath: %v", err)
	}
	songs := []Song{{ID: id}}
	for _, user := range []string{"alice", "bob", "ju"} {
		if err := st.AttachMine(user, songs); err != nil {
			t.Fatalf("AttachMine %s: %v", user, err)
		}
		if len(songs[0].Mine) != 0 {
			t.Fatalf("%s owns pattern tags %v, want none", user, songs[0].Mine)
		}
	}
}
