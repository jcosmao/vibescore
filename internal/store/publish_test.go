package store

import (
	"database/sql"
	"path/filepath"
	"testing"
)

// A freshly uploaded stem is a draft; publishing flips every draft of the song
// and leaves the already-published ones alone.
func TestBackingTrackDraftUntilPublished(t *testing.T) {
	st := newTestStore(t)
	id := mustUpsert(t, st, "a.gpx", "A")

	tid, err := st.AddBackingTrack(id, "bass", "bass.mp3", "ju")
	if err != nil {
		t.Fatalf("AddBackingTrack: %v", err)
	}
	got, err := st.GetBackingTrack(tid)
	if err != nil {
		t.Fatalf("GetBackingTrack: %v", err)
	}
	if got.Published {
		t.Fatal("a new track is published; want draft")
	}

	n, err := st.PublishBackingTracks(id)
	if err != nil {
		t.Fatalf("PublishBackingTracks: %v", err)
	}
	if n != 1 {
		t.Errorf("published %d tracks, want 1", n)
	}
	if got, _ = st.GetBackingTrack(tid); !got.Published {
		t.Error("track still draft after publish")
	}
	// Idempotent: a second publish has nothing left to flip.
	if n, _ = st.PublishBackingTracks(id); n != 0 {
		t.Errorf("second publish flipped %d tracks, want 0", n)
	}

	if err := st.SetBackingTrackPublished(tid, false); err != nil {
		t.Fatalf("SetBackingTrackPublished: %v", err)
	}
	if got, _ = st.GetBackingTrack(tid); got.Published {
		t.Error("track still published after being sent back to draft")
	}
}

// Publishing one song must not touch another song's drafts.
func TestPublishBackingTracksIsPerSong(t *testing.T) {
	st := newTestStore(t)
	a := mustUpsert(t, st, "a.gpx", "A")
	b := mustUpsert(t, st, "b.gpx", "B")
	if _, err := st.AddBackingTrack(a, "bass", "a.mp3", "ju"); err != nil {
		t.Fatalf("AddBackingTrack a: %v", err)
	}
	other, err := st.AddBackingTrack(b, "bass", "b.mp3", "ju")
	if err != nil {
		t.Fatalf("AddBackingTrack b: %v", err)
	}
	if _, err := st.PublishBackingTracks(a); err != nil {
		t.Fatalf("PublishBackingTracks: %v", err)
	}
	if got, _ := st.GetBackingTrack(other); got.Published {
		t.Error("publishing song A published song B's draft")
	}
}

// A database written before the published column existed holds tracks that were
// already live for everyone: the migration must publish them, not hide them.
func TestMigrationPublishesPreExistingTracks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	_, err = db.Exec(`CREATE TABLE backing_tracks (
  id       INTEGER PRIMARY KEY,
  song_id  INTEGER NOT NULL,
  name     TEXT NOT NULL DEFAULT '',
  filename TEXT NOT NULL,
  volume   REAL NOT NULL DEFAULT 1,
  muted    INTEGER NOT NULL DEFAULT 0,
  sort     INTEGER NOT NULL DEFAULT 0
);
INSERT INTO backing_tracks (id, song_id, name, filename) VALUES (7, 1, 'bass', 'bass.mp3');`)
	if err != nil {
		t.Fatalf("seed legacy schema: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	st, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()
	got, err := st.GetBackingTrack(7)
	if err != nil {
		t.Fatalf("GetBackingTrack: %v", err)
	}
	if !got.Published {
		t.Error("a track that predates the column came back as a draft")
	}
}
