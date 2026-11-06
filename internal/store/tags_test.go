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

	if _, err := st.SetTags(id, []string{"acoustic", "chant"}, "alice"); err != nil {
		t.Fatalf("SetTags: %v", err)
	}
	got, err := st.Tags(id, "alice")
	if err != nil {
		t.Fatalf("Tags: %v", err)
	}
	// sorted case-insensitive: acoustic, chant
	if len(got) != 2 || got[0] != "acoustic" || got[1] != "chant" {
		t.Fatalf("Tags = %v, want [acoustic chant]", got)
	}

	// SetTags replaces the caller's whole set.
	if _, err := st.SetTags(id, []string{"electric"}, "alice"); err != nil {
		t.Fatalf("SetTags replace: %v", err)
	}
	got, _ = st.Tags(id, "alice")
	if len(got) != 1 || got[0] != "electric" {
		t.Fatalf("after replace Tags = %v, want [electric]", got)
	}

	// Empty clears.
	if _, err := st.SetTags(id, nil, "alice"); err != nil {
		t.Fatalf("SetTags clear: %v", err)
	}
	if got, _ = st.Tags(id, "alice"); len(got) != 0 {
		t.Fatalf("after clear Tags = %v, want []", got)
	}
}

func TestSearchTagsOR(t *testing.T) {
	st := newTestStore(t)
	a := mustUpsert(t, st, "a.gp", "A") // acoustic, chant
	b := mustUpsert(t, st, "b.gp", "B") // acoustic
	c := mustUpsert(t, st, "c.gp", "C") // chant
	_ = c
	must := func(id int64, tags ...string) {
		if _, err := st.SetTags(id, tags, "alice"); err != nil {
			t.Fatalf("SetTags: %v", err)
		}
	}
	must(a, "acoustic", "chant")
	must(b, "acoustic")
	must(c, "chant")

	// Single tag -> all carrying it.
	songs, _, err := st.Search(SearchParams{User: "alice", Tags: []string{"acoustic"}})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(songs) != 2 {
		t.Fatalf("acoustic -> %d songs, want 2", len(songs))
	}

	// OR: each selected tag adds its songs; a song carrying both is listed once.
	songs, _, err = st.Search(SearchParams{User: "alice", Tags: []string{"acoustic", "chant"}})
	if err != nil {
		t.Fatalf("Search OR: %v", err)
	}
	if len(songs) != 3 {
		t.Fatalf("acoustic OR chant -> %d songs, want 3", len(songs))
	}

	// Search results carry their tags.
	var sa *Song
	for i := range songs {
		if songs[i].ID == a {
			sa = &songs[i]
		}
	}
	if sa == nil || len(sa.Tags) != 2 {
		t.Fatalf("song A Tags = %v, want 2", sa)
	}
}

func TestTagsSurviveReindex(t *testing.T) {
	st := newTestStore(t)
	id := mustUpsert(t, st, "a.gp", "A")
	if _, err := st.SetTags(id, []string{"acoustic"}, "alice"); err != nil {
		t.Fatalf("SetTags: %v", err)
	}
	// Re-upsert the same file (reindex): id stays, tags must persist.
	if id2 := mustUpsert(t, st, "a.gp", "A (renamed)"); id2 != id {
		t.Fatalf("reindex changed id %d -> %d", id, id2)
	}
	if got, _ := st.Tags(id, "alice"); len(got) != 1 || got[0] != "acoustic" {
		t.Fatalf("after reindex Tags = %v, want [acoustic]", got)
	}
}

func TestFacetsTags(t *testing.T) {
	st := newTestStore(t)
	a := mustUpsert(t, st, "a.gp", "A")
	b := mustUpsert(t, st, "b.gp", "B")
	_, _ = st.SetTags(a, []string{"acoustic", "chant"}, "alice")
	_, _ = st.SetTags(b, []string{"acoustic"}, "alice")

	f, err := st.Facets("alice")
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

// Tags are personal: two users can put the same tag on the same song, each
// only sees and edits their own, and search and facets follow the caller.
func TestTagsArePerUser(t *testing.T) {
	st := newTestStore(t)
	a := mustUpsert(t, st, "a.gp", "A")
	b := mustUpsert(t, st, "b.gp", "B")
	set := func(id int64, owner string, tags ...string) []string {
		t.Helper()
		got, err := st.SetTags(id, tags, owner)
		if err != nil {
			t.Fatalf("SetTags %s: %v", owner, err)
		}
		return got
	}
	set(a, "alice", "acoustic", "chant")
	if got := set(a, "bob", "acoustic"); len(got) != 1 || got[0] != "acoustic" {
		t.Fatalf("bob's SetTags returned %v, want only his [acoustic]", got)
	}
	set(b, "bob", "live")

	if got, _ := st.Tags(a, "alice"); len(got) != 2 {
		t.Fatalf("alice's tags on A = %v, want [acoustic chant]", got)
	}
	// bob clearing his tags on A leaves alice's untouched.
	set(a, "bob")
	if got, _ := st.Tags(a, "alice"); len(got) != 2 {
		t.Fatalf("bob's clear removed alice's tags: %v", got)
	}
	if got, _ := st.Tags(a, "bob"); len(got) != 0 {
		t.Fatalf("bob's tags on A = %v, want []", got)
	}

	// Search: the tag filter and the attached tags are the caller's.
	songs, _, err := st.Search(SearchParams{User: "bob", Tags: []string{"acoustic"}})
	if err != nil || len(songs) != 0 {
		t.Fatalf("bob searching his acoustic = %d songs (err %v), want 0 (only alice tagged it)", len(songs), err)
	}
	songs, _, err = st.Search(SearchParams{User: "bob", Tags: []string{"live"}})
	if err != nil || len(songs) != 1 || songs[0].ID != b || len(songs[0].Tags) != 1 {
		t.Fatalf("bob searching live = %+v (err %v), want song B carrying [live]", songs, err)
	}
	songs, _, _ = st.Search(SearchParams{User: "alice"})
	for _, sg := range songs {
		for _, tag := range sg.Tags {
			if tag == "live" {
				t.Fatalf("alice sees bob's tag on %s", sg.Title)
			}
		}
	}

	// Facets count the caller's tags only.
	f, _ := st.Facets("bob")
	if len(f.Tags) != 1 || f.Tags[0].Name != "live" {
		t.Fatalf("bob's facet tags = %v, want [live]", f.Tags)
	}
}

// A database from before per-user tags (primary key song_id, tag) is rebuilt
// on Open: every tag keeps its owner, and another user can then add the same
// tag to the same song.
func TestMigrateTagsPerUser(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	st, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	id := mustUpsert(t, st, "a.gp", "A")
	for _, q := range []string{
		`DROP TABLE song_tags`,
		`CREATE TABLE song_tags (song_id INTEGER NOT NULL REFERENCES songs(id) ON DELETE CASCADE,
		  tag TEXT NOT NULL, owner TEXT NOT NULL DEFAULT '', PRIMARY KEY (song_id, tag))`,
		`INSERT INTO song_tags (song_id, tag, owner) VALUES (1, 'acoustic', 'alice'), (1, 'chant', 'bob')`,
	} {
		if _, err := st.db.Exec(q); err != nil {
			t.Fatalf("old schema: %v", err)
		}
	}
	_ = st.Close()

	st, err = Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer st.Close()
	if got, _ := st.Tags(id, "alice"); len(got) != 1 || got[0] != "acoustic" {
		t.Fatalf("alice after migration = %v, want [acoustic]", got)
	}
	if got, _ := st.Tags(id, "bob"); len(got) != 1 || got[0] != "chant" {
		t.Fatalf("bob after migration = %v, want [chant]", got)
	}
	if _, err := st.SetTags(id, []string{"acoustic", "chant"}, "bob"); err != nil {
		t.Fatalf("bob adding alice's tag after migration: %v", err)
	}
	if got, _ := st.Tags(id, "alice"); len(got) != 1 {
		t.Fatalf("alice changed by bob's SetTags: %v", got)
	}
}
