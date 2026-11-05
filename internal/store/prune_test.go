package store

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

// A pruned max id must not be handed to the next new song, and per-user rows of
// the pruned song must go with it.
func TestPruneDoesNotLeakIntoNewSong(t *testing.T) {
	st := newTestStore(t)
	mustUpsert(t, st, "a.gp", "A")
	b := mustUpsert(t, st, "b.gp", "B")
	if err := st.SetStar("u", b, true); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Prune(map[string]bool{"a.gp": true}); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := st.db.QueryRow(`SELECT COUNT(*) FROM user_starred WHERE song_id = ?`, b).Scan(&n); err != nil || n != 0 {
		t.Fatalf("user_starred rows left for pruned song: %d (%v)", n, err)
	}
	if c := mustUpsert(t, st, "c.gp", "C"); c == b {
		t.Fatalf("new song reused pruned id %d", b)
	}
}

// A database created before AUTOINCREMENT keeps its ids through the migration
// and stops reusing them afterwards.
func TestMigrateAutoincrementKeepsIDs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	st0, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	st0.Close()
	// Rewrite songs the way it was declared before: no AUTOINCREMENT.
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	var ddl string
	if err := db.QueryRow(`SELECT sql FROM sqlite_master WHERE name = 'songs'`).Scan(&ddl); err != nil {
		t.Fatal(err)
	}
	ddl = strings.Replace(strings.Replace(ddl, " AUTOINCREMENT", "", 1), "songs", "songs_old", 1)
	for _, q := range []string{ddl, `DROP TABLE songs`, `ALTER TABLE songs_old RENAME TO songs`,
		`INSERT INTO songs (id, rel_path) VALUES (7, 'x.gp'), (9, 'y.gp')`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.Close()
	st, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if id, err := st.IDByRelPath("y.gp"); err != nil || id != 9 {
		t.Fatalf("id after migration = %d (%v), want 9", id, err)
	}
	if _, err := st.Prune(map[string]bool{"x.gp": true}); err != nil {
		t.Fatal(err)
	}
	if id := mustUpsert(t, st, "z.gp", "Z"); id <= 9 {
		t.Fatalf("new id %d reuses a pruned one", id)
	}
}
