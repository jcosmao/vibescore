// Package store is the SQLite index of the Guitar Pro collection: lightweight
// per-song metadata for search, plus a lazily-filled cache of the full song JSON.
package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite" // pure-Go SQLite driver (no cgo)
)

// Song is a row of indexed metadata. Files are identified by RelPath (relative
// to the collection root); the absolute path is reconstructed at serve time from
// the server's --root, so the database stays portable.
type Song struct {
	ID             int64             `json:"id"`
	RelPath        string            `json:"rel_path"`
	Filename       string            `json:"filename"`
	Title          string            `json:"title"`
	Artist         string            `json:"artist"`
	Album          string            `json:"album"`
	TempoBPM       *int              `json:"tempo_bpm"`
	TimeSignatures string            `json:"time_signatures"` // space-joined
	Key            string            `json:"key"`
	Bars           int               `json:"bars"`
	Starred        bool              `json:"starred"`
	Transpose      int               `json:"transpose"`
	Note           string            `json:"note"`          // free-form markdown note for the song
	Backing        string            `json:"backing"`       // legacy single backing filename, "" if none
	BackingCount   int               `json:"backing_count"` // number of backing-track stems
	BackingSync    string            `json:"backing_sync"`  // JSON sync data {offset, bpm, markers}
	Format         string            `json:"format"`
	Category       string            `json:"category"`              // "" = normal song, "pattern" = bass/drum pattern
	PatternType    string            `json:"pattern_type"`          // for patterns: "bass" | "drum" | "" (the _patterns/<type>/ folder)
	MidiMix        string            `json:"midi_mix"`              // JSON: per-song MIDI mixer state (master + per-channel)
	ShareToken     string            `json:"-"`                     // public read-only share capability ("" = not shared)
	Tags           []string          `json:"tags"`                  // the requesting user's personal tags; loaded from song_tags
	TagsBy         map[string]string `json:"tags_by,omitempty"`     // own tags another user put on the song (tag -> user); only they can remove them
	SharedTags     []SharedTag       `json:"shared_tags,omitempty"` // tags other users shared with the requesting user
	Mtime          int64             `json:"-"`
	Size           int64             `json:"-"`
}

// Store wraps the SQLite handle. SQLite allows only one writer at a time, so
// writes (Upsert, SetCache) are serialised through wmu while reads stay concurrent.
type Store struct {
	db  *sql.DB
	wmu sync.Mutex
}

// exec runs one write statement under the write mutex. All simple setters go
// through it; multi-statement writers (Upsert, ReorderBackingTracks…) take wmu
// themselves.
func (s *Store) exec(query string, args ...any) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	_, err := s.db.Exec(query, args...)
	return err
}

const schema = `
CREATE TABLE IF NOT EXISTS songs (
  id               INTEGER PRIMARY KEY AUTOINCREMENT,
  rel_path         TEXT UNIQUE NOT NULL,
  filename         TEXT NOT NULL DEFAULT '',
  title            TEXT NOT NULL DEFAULT '',
  artist           TEXT NOT NULL DEFAULT '',
  album            TEXT NOT NULL DEFAULT '',
  tempo_bpm        INTEGER,
  time_signatures  TEXT NOT NULL DEFAULT '',
  key              TEXT NOT NULL DEFAULT '',
  bars             INTEGER NOT NULL DEFAULT 0,
  starred          INTEGER NOT NULL DEFAULT 0,
  transpose        INTEGER NOT NULL DEFAULT 0,
  note             TEXT NOT NULL DEFAULT '',
  backing          TEXT NOT NULL DEFAULT '',
  backing_sync     TEXT NOT NULL DEFAULT '',
  format           TEXT NOT NULL DEFAULT '',
  category         TEXT NOT NULL DEFAULT '',
  pattern_type     TEXT NOT NULL DEFAULT '',
  midi_mix         TEXT NOT NULL DEFAULT '',
  mtime            INTEGER NOT NULL DEFAULT 0,
  size             INTEGER NOT NULL DEFAULT 0,
  json_cache       TEXT,
  json_cache_mtime INTEGER NOT NULL DEFAULT 0,
  indexed_at       INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_songs_artist ON songs(artist COLLATE NOCASE);
CREATE INDEX IF NOT EXISTS idx_songs_title  ON songs(title COLLATE NOCASE);
CREATE INDEX IF NOT EXISTS idx_songs_album  ON songs(album COLLATE NOCASE);
CREATE INDEX IF NOT EXISTS idx_songs_tempo  ON songs(tempo_bpm);

CREATE TABLE IF NOT EXISTS annotations (
  song_id      INTEGER NOT NULL,
  bar          INTEGER NOT NULL,
  text         TEXT NOT NULL DEFAULT '',
  diagram_json TEXT,
  PRIMARY KEY (song_id, bar)
);

CREATE TABLE IF NOT EXISTS chord_overrides (
  song_id      INTEGER NOT NULL,
  name         TEXT NOT NULL,
  diagram_json TEXT NOT NULL,
  PRIMARY KEY (song_id, name)
);

CREATE TABLE IF NOT EXISTS backing_tracks (
  id       INTEGER PRIMARY KEY,
  song_id  INTEGER NOT NULL,
  name     TEXT NOT NULL DEFAULT '',
  filename TEXT NOT NULL,
  volume   REAL NOT NULL DEFAULT 1,
  muted    INTEGER NOT NULL DEFAULT 0,
  sort     INTEGER NOT NULL DEFAULT 0,
  added_by TEXT NOT NULL DEFAULT '',
  midi_channel INTEGER,
  offset   REAL NOT NULL DEFAULT 0,
  published INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_backing_song ON backing_tracks(song_id);
CREATE TABLE IF NOT EXISTS videos (
  id       INTEGER PRIMARY KEY,
  song_id  INTEGER NOT NULL,
  name     TEXT NOT NULL DEFAULT '',
  filename TEXT NOT NULL,
  sort     INTEGER NOT NULL DEFAULT 0,
  added_by TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_videos_song ON videos(song_id);

-- Files linked to a song (PDF sheet music, photos), stored like videos.
CREATE TABLE IF NOT EXISTS attachments (
  id       INTEGER PRIMARY KEY,
  song_id  INTEGER NOT NULL,
  name     TEXT NOT NULL DEFAULT '',
  filename TEXT NOT NULL,
  sort     INTEGER NOT NULL DEFAULT 0,
  added_by TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_attachments_song ON attachments(song_id);

-- Personal tags on songs (acoustic, chant, …): each user has their own set and
-- never sees anyone else's. Kept in their own table so they survive reindex:
-- Upsert only touches the songs row, never this one, and song_id is stable
-- across reindex (the rel_path upsert preserves the id).
CREATE TABLE IF NOT EXISTS song_tags (
  song_id INTEGER NOT NULL REFERENCES songs(id) ON DELETE CASCADE,
  tag     TEXT NOT NULL,
  owner   TEXT NOT NULL DEFAULT '',
  added_by TEXT NOT NULL DEFAULT '', -- who put a shared tag on the song ('' = owner); only they take it off
  PRIMARY KEY (song_id, owner, tag)
);

-- Per-user MIDI mixer state, overriding the shared per-song midi_mix default.
CREATE TABLE IF NOT EXISTS user_midi_mix (
  user    TEXT NOT NULL,
  song_id INTEGER NOT NULL,
  mix     TEXT NOT NULL,
  PRIMARY KEY (user, song_id)
);

-- Per-user starred list ("worked-on" songs). Replaces the legacy global
-- songs.starred column, which is kept only as a migration source.
CREATE TABLE IF NOT EXISTS user_starred (
  user    TEXT NOT NULL,
  song_id INTEGER NOT NULL REFERENCES songs(id) ON DELETE CASCADE,
  PRIMARY KEY (user, song_id)
);

-- Per-user practice state for a song, one JSON blob per kind ('backing' =
-- {trackId:{volume,muted}}, 'sync' = the backing sync JSON, 'transpose' =
-- {"transpose":n}, ...). Overlays the shared per-song defaults; deleting a
-- row returns the user to the default. (The MIDI mixer overlay predates this
-- table and lives in user_midi_mix.)
CREATE TABLE IF NOT EXISTS user_song_prefs (
  user    TEXT NOT NULL,
  song_id INTEGER NOT NULL REFERENCES songs(id) ON DELETE CASCADE,
  kind    TEXT NOT NULL,
  json    TEXT NOT NULL,
  PRIMARY KEY (user, song_id, kind)
);

-- Pending "promote my setup as the song default" requests: a non-admin asks,
-- an admin previews the song with that user's overlays and accepts/rejects.
CREATE TABLE IF NOT EXISTS pref_requests (
  song_id INTEGER NOT NULL REFERENCES songs(id) ON DELETE CASCADE,
  user    TEXT NOT NULL,
  ts      INTEGER NOT NULL,
  PRIMARY KEY (song_id, user)
);

-- Audit trail of API requests (admin-only view).
CREATE TABLE IF NOT EXISTS audit_log (
  id     INTEGER PRIMARY KEY AUTOINCREMENT,
  ts     INTEGER NOT NULL,
  user   TEXT NOT NULL DEFAULT '',
  ip     TEXT NOT NULL DEFAULT '',
  method TEXT NOT NULL,
  path   TEXT NOT NULL,
  status INTEGER NOT NULL,
  detail TEXT NOT NULL DEFAULT '',
  error  TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_audit_ts ON audit_log(ts);
`

// Open opens (creating if needed) the index database at path.
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	for _, pragma := range []string{
		"PRAGMA journal_mode=WAL",
		"PRAGMA busy_timeout=5000",
		"PRAGMA synchronous=NORMAL",
	} {
		if _, err := db.Exec(pragma); err != nil {
			db.Close()
			return nil, err
		}
	}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := db.Exec(sharingSchema); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := db.Exec(newsSchema); err != nil {
		db.Close()
		return nil, err
	}
	// Best-effort migrations for databases created before these columns existed.
	_, _ = db.Exec(`ALTER TABLE audit_log ADD COLUMN detail TEXT NOT NULL DEFAULT ''`)
	_, _ = db.Exec(`ALTER TABLE audit_log ADD COLUMN error TEXT NOT NULL DEFAULT ''`)
	_, _ = db.Exec(`ALTER TABLE songs ADD COLUMN key TEXT NOT NULL DEFAULT ''`)
	_, _ = db.Exec(`ALTER TABLE songs ADD COLUMN starred INTEGER NOT NULL DEFAULT 0`)
	_, _ = db.Exec(`ALTER TABLE songs ADD COLUMN transpose INTEGER NOT NULL DEFAULT 0`)
	_, _ = db.Exec(`ALTER TABLE songs ADD COLUMN note TEXT NOT NULL DEFAULT ''`)
	_, _ = db.Exec(`ALTER TABLE songs ADD COLUMN backing TEXT NOT NULL DEFAULT ''`)
	_, _ = db.Exec(`ALTER TABLE songs ADD COLUMN backing_sync TEXT NOT NULL DEFAULT ''`)
	// Drop the legacy absolute `path` column, keeping rel_path as the key so the
	// database is portable. Preserves ids (annotations/stars stay attached).
	if err := migrateDropPath(db); err != nil {
		db.Close()
		return nil, err
	}
	// Recreate indexes lost by the table rebuild (no-op otherwise).
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, err
	}
	// Added after the rebuild so legacy databases (which drop unknown columns when
	// migrateDropPath recreates the table) still gain them.
	_, _ = db.Exec(`ALTER TABLE songs ADD COLUMN category TEXT NOT NULL DEFAULT ''`)
	_, _ = db.Exec(`ALTER TABLE songs ADD COLUMN pattern_type TEXT NOT NULL DEFAULT ''`)
	if err := migrateAutoincrement(db); err != nil {
		db.Close()
		return nil, err
	}
	_, _ = db.Exec(`ALTER TABLE songs ADD COLUMN midi_mix TEXT NOT NULL DEFAULT ''`)
	// Patterns no longer carry prebuilt "pattern" + bass/drum tags (they're kept
	// out of the library by category instead): drop the ones older indexes wrote.
	_, _ = db.Exec(`DELETE FROM song_tags WHERE owner = 'system'`)
	// Public read-only share capability (unguessable token; NULL = not shared).
	_, _ = db.Exec(`ALTER TABLE songs ADD COLUMN share_token TEXT`)
	_, _ = db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_songs_share_token ON songs(share_token) WHERE share_token IS NOT NULL`)
	// Ownership of backing tracks (empty for tracks added before multi-user).
	_, _ = db.Exec(`ALTER TABLE backing_tracks ADD COLUMN added_by TEXT NOT NULL DEFAULT ''`)
	// Channel override: when midi_channel is set, the track replaces that MIDI
	// channel during MIDI playback (mutes it, plays this MP3 in sync) instead of
	// being a standalone whole-song stem. offset nudges the MP3 vs the MIDI clock.
	_, _ = db.Exec(`ALTER TABLE backing_tracks ADD COLUMN midi_channel INTEGER`)
	_, _ = db.Exec(`ALTER TABLE backing_tracks ADD COLUMN offset REAL NOT NULL DEFAULT 0`)
	// Draft/published state: a track is only visible to everyone once published.
	// The ALTER succeeds exactly once, on the database that predates the column;
	// its tracks were already live for everyone, so publish them all there.
	if _, err := db.Exec(`ALTER TABLE backing_tracks ADD COLUMN published INTEGER NOT NULL DEFAULT 0`); err == nil {
		if _, err := db.Exec(`UPDATE backing_tracks SET published = 1`); err != nil {
			db.Close()
			return nil, err
		}
	}
	// Seed the multi-track table from the legacy single backing column, so songs
	// indexed before multi-track support keep their existing backing as track 1.
	_, _ = db.Exec(`INSERT INTO backing_tracks (song_id, name, filename, volume, muted, sort)
SELECT id, 'Track', backing, 1, 0, 0 FROM songs
WHERE backing <> '' AND id NOT IN (SELECT song_id FROM backing_tracks)`)
	// Ownership of song tags (empty for tags added before multi-user).
	_, _ = db.Exec(`ALTER TABLE song_tags ADD COLUMN owner TEXT NOT NULL DEFAULT ''`)
	_, _ = db.Exec(`UPDATE song_tags SET owner = 'ju' WHERE owner = ''`)
	if err := migrateTagsPerUser(db); err != nil {
		db.Close()
		return nil, err
	}
	_, _ = db.Exec(`CREATE INDEX IF NOT EXISTS idx_song_tags_owner_tag ON song_tags(owner, tag)`)
	_, _ = db.Exec(`ALTER TABLE song_tags ADD COLUMN added_by TEXT NOT NULL DEFAULT ''`)
	return &Store{db: db}, nil
}

// migrateTagsPerUser rebuilds song_tags with the owner in its primary key, so
// two users can put the same tag on the same song. Tags were shared before;
// every existing row keeps its recorded owner and becomes that user's tag.
// SQLite cannot change a primary key in place, hence the copy.
func migrateTagsPerUser(db *sql.DB) error {
	var ddl string
	if err := db.QueryRow(`SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'song_tags'`).Scan(&ddl); err != nil {
		return err
	}
	if strings.Contains(ddl, "PRIMARY KEY (song_id, owner, tag)") {
		return nil
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, q := range []string{
		`CREATE TABLE song_tags_new (
  song_id INTEGER NOT NULL REFERENCES songs(id) ON DELETE CASCADE,
  tag     TEXT NOT NULL,
  owner   TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (song_id, owner, tag)
)`,
		`INSERT INTO song_tags_new (song_id, tag, owner) SELECT song_id, tag, owner FROM song_tags`,
		`DROP TABLE song_tags`,
		`ALTER TABLE song_tags_new RENAME TO song_tags`,
	} {
		if _, err := tx.Exec(q); err != nil {
			return fmt.Errorf("migrate song_tags: %w", err)
		}
	}
	return tx.Commit()
}

func (s *Store) Close() error { return s.db.Close() }

// AuditEntry is one logged API request.
type AuditEntry struct {
	ID     int64  `json:"id"`
	TS     int64  `json:"ts"` // unix seconds
	User   string `json:"user"`
	IP     string `json:"ip"`
	Method string `json:"method"`
	Path   string `json:"path"`
	Status int    `json:"status"`
	Detail string `json:"detail"` // uploaded file names, when any
	Error  string `json:"error"`  // error message returned to the client
}

// AddAudit appends an entry; roughly one write in fifty also trims the table
// to the newest 20000 rows so it can't grow without bound.
func (s *Store) AddAudit(e AuditEntry) error {
	_, err := s.db.Exec(`INSERT INTO audit_log (ts, user, ip, method, path, status, detail, error) VALUES (?,?,?,?,?,?,?,?)`,
		e.TS, e.User, e.IP, e.Method, e.Path, e.Status, e.Detail, e.Error)
	if err == nil && e.TS%50 == 0 {
		_, _ = s.db.Exec(`DELETE FROM audit_log WHERE id NOT IN (SELECT id FROM audit_log ORDER BY id DESC LIMIT 20000)`)
	}
	return err
}

// scanAuditRows collects audit rows (in the fixed column order) into a slice.
func scanAuditRows(rows *sql.Rows) ([]AuditEntry, error) {
	defer rows.Close()
	out := []AuditEntry{}
	for rows.Next() {
		var e AuditEntry
		if err := rows.Scan(&e.ID, &e.TS, &e.User, &e.IP, &e.Method, &e.Path, &e.Status, &e.Detail, &e.Error); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// AuditLog returns entries newest-first plus the matching total count. A non-empty
// user restricts both to that user (exact match).
func (s *Store) AuditLog(user string, limit, offset int) ([]AuditEntry, int, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	where, args := "", []any{}
	if user != "" {
		where = " WHERE user = ?"
		args = append(args, user)
	}
	total := 0
	// #nosec G202 -- `where` is a constant (""/ " WHERE user = ?"); the user value is a bound "?" in args.
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM audit_log`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	// #nosec G202 -- `where` is a constant (""/ " WHERE user = ?"); the user value is a bound "?" in args.
	rows, err := s.db.Query(`SELECT id, ts, user, ip, method, path, status, detail, error FROM audit_log`+where+
		` ORDER BY id DESC LIMIT ? OFFSET ?`, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	out, err := scanAuditRows(rows)
	return out, total, err
}

// AuditExport returns every audit entry (newest-first), optionally filtered to
// one user, for a full JSON download. Bounded by the table's own 20 000-row cap.
func (s *Store) AuditExport(user string) ([]AuditEntry, error) {
	where, args := "", []any{}
	if user != "" {
		where = " WHERE user = ?"
		args = append(args, user)
	}
	// #nosec G202 -- `where` is a constant (""/ " WHERE user = ?"); the user value is a bound "?" in args.
	rows, err := s.db.Query(`SELECT id, ts, user, ip, method, path, status, detail, error FROM audit_log`+where+` ORDER BY id DESC`, args...)
	if err != nil {
		return nil, err
	}
	return scanAuditRows(rows)
}

// AuditUsers lists the distinct users that appear in the audit log, for the
// activity-log filter.
func (s *Store) AuditUsers() ([]string, error) {
	rows, err := s.db.Query(`SELECT DISTINCT user FROM audit_log ORDER BY user`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var u string
		if err := rows.Scan(&u); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// migrateDropPath rebuilds the songs table without the legacy `path` column when
// an older database still has it. Row ids are preserved so annotations and stars
// remain linked.
func migrateDropPath(db *sql.DB) error {
	rows, err := db.Query(`PRAGMA table_info(songs)`)
	if err != nil {
		return err
	}
	hasPath := false
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt any
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			rows.Close()
			return err
		}
		if name == "path" {
			hasPath = true
		}
	}
	rows.Close()
	if !hasPath {
		return nil
	}
	stmts := []string{
		`CREATE TABLE songs_new (
  id INTEGER PRIMARY KEY, rel_path TEXT UNIQUE NOT NULL, filename TEXT NOT NULL DEFAULT '',
  title TEXT NOT NULL DEFAULT '', artist TEXT NOT NULL DEFAULT '', album TEXT NOT NULL DEFAULT '',
  tempo_bpm INTEGER, time_signatures TEXT NOT NULL DEFAULT '', key TEXT NOT NULL DEFAULT '',
  bars INTEGER NOT NULL DEFAULT 0, starred INTEGER NOT NULL DEFAULT 0,
  transpose INTEGER NOT NULL DEFAULT 0, note TEXT NOT NULL DEFAULT '',
  backing TEXT NOT NULL DEFAULT '', backing_sync TEXT NOT NULL DEFAULT '', format TEXT NOT NULL DEFAULT '',
  mtime INTEGER NOT NULL DEFAULT 0, size INTEGER NOT NULL DEFAULT 0, json_cache TEXT,
  json_cache_mtime INTEGER NOT NULL DEFAULT 0, indexed_at INTEGER NOT NULL DEFAULT 0)`,
		`INSERT INTO songs_new (id, rel_path, filename, title, artist, album, tempo_bpm,
  time_signatures, key, bars, starred, transpose, note, backing, backing_sync, format, mtime, size, json_cache, json_cache_mtime, indexed_at)
  SELECT id, rel_path, COALESCE(filename,''), COALESCE(title,''), COALESCE(artist,''),
  COALESCE(album,''), tempo_bpm, COALESCE(time_signatures,''), COALESCE(key,''),
  COALESCE(bars,0), COALESCE(starred,0), COALESCE(transpose,0), COALESCE(note,''),
  COALESCE(backing,''), COALESCE(backing_sync,''), COALESCE(format,''), COALESCE(mtime,0),
  COALESCE(size,0), json_cache, COALESCE(json_cache_mtime,0), COALESCE(indexed_at,0) FROM songs`,
		`DROP TABLE songs`,
		`ALTER TABLE songs_new RENAME TO songs`,
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	for _, q := range stmts {
		if _, err := tx.Exec(q); err != nil {
			tx.Rollback()
			return fmt.Errorf("migrate drop path: %w", err)
		}
	}
	return tx.Commit()
}

// migrateAutoincrement rebuilds a songs table declared without AUTOINCREMENT.
// Without it SQLite hands a pruned max id to the next new song, which then
// inherited everything still keyed by that id (<id>.mid, per-user rows). The
// copy keeps every id and column; the sequence starts past the current max.
func migrateAutoincrement(db *sql.DB) error {
	var ddl string
	if err := db.QueryRow(`SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'songs'`).Scan(&ddl); err != nil {
		return err
	}
	if strings.Contains(strings.ToUpper(ddl), "AUTOINCREMENT") {
		return nil
	}
	loc := regexp.MustCompile(`(?i)\bid\s+INTEGER\s+PRIMARY\s+KEY`).FindStringIndex(ddl)
	if loc == nil {
		return fmt.Errorf("migrate autoincrement: unexpected songs schema")
	}
	ddl = ddl[:loc[1]] + " AUTOINCREMENT" + ddl[loc[1]:]
	ddl = regexp.MustCompile(`(?i)^CREATE TABLE\s+(IF NOT EXISTS\s+)?"?songs"?`).ReplaceAllString(ddl, "CREATE TABLE songs_new")
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	for _, q := range []string{ddl, `INSERT INTO songs_new SELECT * FROM songs`, `DROP TABLE songs`, `ALTER TABLE songs_new RENAME TO songs`} {
		if _, err := tx.Exec(q); err != nil {
			tx.Rollback()
			return fmt.Errorf("migrate autoincrement: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	_, err = db.Exec(schema) // recreate the songs indexes dropped with the old table
	return err
}

// IndexState returns the stored mtime/size for a song (keyed by its path
// relative to the root), so the indexer can skip unchanged files. found is false
// when not yet indexed.
func (s *Store) IndexState(relPath string) (mtime, size int64, found bool, err error) {
	row := s.db.QueryRow(`SELECT mtime, size FROM songs WHERE rel_path = ?`, relPath)
	err = row.Scan(&mtime, &size)
	if err == sql.ErrNoRows {
		return 0, 0, false, nil
	}
	if err != nil {
		return 0, 0, false, err
	}
	return mtime, size, true, nil
}

// Upsert inserts or updates a song by path. It clears the JSON cache when the
// underlying file changed (mtime differs), so stale full-song JSON is never served.
func (s *Store) Upsert(song Song) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	_, err := s.db.Exec(`
INSERT INTO songs (rel_path, filename, title, artist, album, tempo_bpm,
                   time_signatures, "key", bars, format, category, pattern_type, mtime, size, indexed_at)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(rel_path) DO UPDATE SET
  filename=excluded.filename, title=excluded.title,
  artist=excluded.artist, album=excluded.album, tempo_bpm=excluded.tempo_bpm,
  time_signatures=excluded.time_signatures, "key"=excluded."key", bars=excluded.bars,
  format=excluded.format, category=excluded.category, pattern_type=excluded.pattern_type,
  size=excluded.size, indexed_at=excluded.indexed_at,
  json_cache = CASE WHEN songs.mtime = excluded.mtime THEN songs.json_cache ELSE NULL END,
  mtime=excluded.mtime`,
		song.RelPath, song.Filename, song.Title, song.Artist, song.Album,
		song.TempoBPM, song.TimeSignatures, song.Key, song.Bars, song.Format, song.Category,
		song.PatternType, song.Mtime, song.Size, time.Now().Unix())
	if err != nil {
		return err
	}
	return nil
}

// Prune deletes songs whose rel_path is not in seen (their source file no longer
// exists), along with every row keyed by their id. Explicit deletes: the FK
// cascades in the schema are inert (foreign_keys is never enabled).
// Returns the number of songs removed.
func (s *Store) Prune(seen map[string]bool) (int, error) {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	rows, err := s.db.Query(`SELECT id, rel_path FROM songs`)
	if err != nil {
		return 0, err
	}
	var del []int64
	for rows.Next() {
		var id int64
		var rp string
		if err := rows.Scan(&id, &rp); err != nil {
			rows.Close()
			return 0, err
		}
		if !seen[rp] {
			del = append(del, id)
		}
	}
	rows.Close()
	for _, id := range del {
		_, _ = s.db.Exec(`DELETE FROM annotations WHERE song_id = ?`, id)
		_, _ = s.db.Exec(`DELETE FROM chord_overrides WHERE song_id = ?`, id)
		_, _ = s.db.Exec(`DELETE FROM backing_tracks WHERE song_id = ?`, id)
		_, _ = s.db.Exec(`DELETE FROM videos WHERE song_id = ?`, id)
		_, _ = s.db.Exec(`DELETE FROM attachments WHERE song_id = ?`, id)
		_, _ = s.db.Exec(`DELETE FROM song_tags WHERE song_id = ?`, id)
		_, _ = s.db.Exec(`DELETE FROM user_midi_mix WHERE song_id = ?`, id)
		_, _ = s.db.Exec(`DELETE FROM user_starred WHERE song_id = ?`, id)
		_, _ = s.db.Exec(`DELETE FROM user_song_prefs WHERE song_id = ?`, id)
		_, _ = s.db.Exec(`DELETE FROM pref_requests WHERE song_id = ?`, id)
		if _, err := s.db.Exec(`DELETE FROM songs WHERE id = ?`, id); err != nil {
			return 0, err
		}
	}
	return len(del), nil
}

// SearchParams describes a metadata query.
type SearchParams struct {
	Q           string // matches title or artist
	Artist      string
	Album       string
	TempoMin    int
	TempoMax    int
	Sig         string
	Key         string
	Starred     bool
	User        string      // identity for the Starred and Tags filters (both personal)
	Category    string      // "pattern" = only patterns; anything else = exclude patterns
	PatternType string      // when listing patterns: filter by "bass" | "drum"
	Tags        []string    // OR filter: song must carry at least one listed tag of User
	SharedTags  []SharedTag // same OR filter, for tags shared with User
	Sort        string      // title|artist|album|tempo|bars (optionally with " desc")
	Limit       int
	Offset      int
}

const selectCols = `id, rel_path, filename, title, artist, album, tempo_bpm,
                    time_signatures, "key", bars, 0 AS starred, transpose, note, backing, backing_sync, format, category, pattern_type, midi_mix, COALESCE(share_token, ''), mtime, size,
                    (SELECT COUNT(*) FROM backing_tracks bt WHERE bt.song_id = songs.id AND bt.published = 1) AS backing_count`

func scanSong(rows *sql.Rows) (Song, error) {
	var s Song
	err := rows.Scan(&s.ID, &s.RelPath, &s.Filename, &s.Title, &s.Artist,
		&s.Album, &s.TempoBPM, &s.TimeSignatures, &s.Key, &s.Bars, &s.Starred,
		&s.Transpose, &s.Note, &s.Backing, &s.BackingSync, &s.Format, &s.Category, &s.PatternType, &s.MidiMix, &s.ShareToken, &s.Mtime, &s.Size, &s.BackingCount)
	return s, err
}

var sortColumns = map[string]string{
	"title": "title COLLATE NOCASE", "artist": "artist COLLATE NOCASE",
	"album": "album COLLATE NOCASE", "tempo": "tempo_bpm", "bars": "bars",
}

func (p SearchParams) where() (string, []any) {
	var conds []string
	var args []any
	if p.Q != "" {
		conds = append(conds, "(title LIKE ? OR artist LIKE ?)")
		like := "%" + p.Q + "%"
		args = append(args, like, like)
	}
	if p.Artist != "" {
		conds = append(conds, "artist LIKE ?")
		args = append(args, "%"+p.Artist+"%")
	}
	if p.Album != "" {
		conds = append(conds, "album LIKE ?")
		args = append(args, "%"+p.Album+"%")
	}
	if p.TempoMin > 0 {
		conds = append(conds, "tempo_bpm >= ?")
		args = append(args, p.TempoMin)
	}
	if p.TempoMax > 0 {
		conds = append(conds, "tempo_bpm <= ?")
		args = append(args, p.TempoMax)
	}
	if p.Sig != "" {
		// time_signatures is a space-joined list; match the token.
		conds = append(conds, "(' '||time_signatures||' ') LIKE ?")
		args = append(args, "% "+p.Sig+" %")
	}
	if p.Key != "" {
		conds = append(conds, `"key" = ?`)
		args = append(args, p.Key)
	}
	if p.Starred {
		// per-user starred list; p.User "" matches nothing (never all songs)
		conds = append(conds, "id IN (SELECT song_id FROM user_starred WHERE user = ?)")
		args = append(args, p.User)
	}
	// Tags: OR semantics — each selected tag adds its songs (the song must carry
	// at least one requested tag), personal and shared tags alike. A shared tag
	// only matches when it really is shared with the user (sharedPairsSQL).
	var tagConds []string
	if len(p.Tags) > 0 {
		ph := strings.TrimSuffix(strings.Repeat("?,", len(p.Tags)), ",")
		tagConds = append(tagConds, "id IN (SELECT song_id FROM song_tags WHERE owner = ? AND tag IN ("+ph+"))")
		args = append(args, p.User)
		for _, t := range p.Tags {
			args = append(args, t)
		}
	}
	for _, st := range p.SharedTags {
		tagConds = append(tagConds, "id IN (SELECT t.song_id FROM song_tags t JOIN ("+sharedPairsSQL+
			") p ON p.owner = t.owner AND p.tag = t.tag WHERE t.owner = ? AND t.tag = ?)")
		args = append(args, sharedPairsArgs(p.User)...)
		args = append(args, st.Owner, st.Tag)
	}
	if len(tagConds) > 0 {
		conds = append(conds, "("+strings.Join(tagConds, " OR ")+")")
	}
	// Bass/drum patterns belong to the Create page only: they're listed when
	// asked for explicitly (category=pattern) and kept out of the library.
	if p.Category == "pattern" {
		conds = append(conds, "category = 'pattern'")
		if p.PatternType != "" {
			conds = append(conds, "pattern_type = ?")
			args = append(args, p.PatternType)
		}
	} else {
		conds = append(conds, "category = ''")
	}
	if len(conds) == 0 {
		return "", args
	}
	return " WHERE " + strings.Join(conds, " AND "), args
}

// Search returns a page of matching songs and the total match count.
func (s *Store) Search(p SearchParams) ([]Song, int, error) {
	where, args := p.where()

	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM songs`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	order := "title COLLATE NOCASE"
	desc := ""
	sortKey := strings.TrimSpace(p.Sort)
	if strings.HasSuffix(strings.ToLower(sortKey), " desc") {
		desc = " DESC"
		sortKey = strings.TrimSpace(sortKey[:len(sortKey)-5])
	}
	if col, ok := sortColumns[sortKey]; ok {
		order = col
	}
	limit := p.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}

	// #nosec G201 -- selectCols is a constant; where carries only "?" placeholders (values in args); order comes from the sortColumns whitelist; desc is "" or " DESC".
	q := fmt.Sprintf("SELECT %s FROM songs%s ORDER BY %s%s, title COLLATE NOCASE LIMIT ? OFFSET ?",
		selectCols, where, order, desc)
	args = append(args, limit, p.Offset)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []Song
	for rows.Next() {
		sg, err := scanSong(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, sg)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if err := s.attachTags(p.User, out); err != nil {
		return nil, 0, err
	}
	if err := s.attachSharedTags(p.User, out); err != nil {
		return nil, 0, err
	}
	return out, total, nil
}

// attachTags fills the Tags slice of each song with user's tags, in one
// grouped query (no N+1).
func (s *Store) attachTags(user string, songs []Song) error {
	if len(songs) == 0 {
		return nil
	}
	idx := make(map[int64]int, len(songs))
	ph := make([]byte, 0, len(songs)*2)
	args := []any{user}
	for i := range songs {
		songs[i].Tags = nil
		songs[i].TagsBy = nil
		idx[songs[i].ID] = i
		ph = append(ph, '?', ',')
		args = append(args, songs[i].ID)
	}
	// #nosec G202 -- the interpolated part is only a run of "?" placeholders; every id goes through args.
	q := `SELECT song_id, tag, added_by FROM song_tags WHERE owner = ? AND song_id IN (` + string(ph[:len(ph)-1]) + `) ORDER BY tag COLLATE NOCASE`
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var tag, by string
		if err := rows.Scan(&id, &tag, &by); err != nil {
			return err
		}
		if i, ok := idx[id]; ok {
			songs[i].Tags = append(songs[i].Tags, tag)
			if by != "" {
				if songs[i].TagsBy == nil {
					songs[i].TagsBy = map[string]string{}
				}
				songs[i].TagsBy[tag] = by
			}
		}
	}
	return rows.Err()
}

// Tags returns user's tags on one song (sorted), or an empty slice.
func (s *Store) Tags(id int64, user string) ([]string, error) {
	rows, err := s.db.Query(`SELECT tag FROM song_tags WHERE song_id = ? AND owner = ? ORDER BY tag COLLATE NOCASE`, id, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// TagsBy returns owner's tags on one song that another user put there
// (tag -> that user). Owner cannot remove those (see SetTags).
func (s *Store) TagsBy(id int64, owner string) (map[string]string, error) {
	songs := []Song{{ID: id}}
	if err := s.attachTags(owner, songs); err != nil {
		return nil, err
	}
	return songs[0].TagsBy, nil
}

// SetTags replaces owner's tag set on a song with tags (already normalised by
// the caller). Other users' tags are separate rows and never touched, nor are
// owner's shared tags someone else put on the song: only they take those off.
// Returns owner's resulting tags, sorted.
func (s *Store) SetTags(id int64, tags []string, owner string) ([]string, error) {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM song_tags WHERE song_id = ? AND owner = ? AND added_by = ''`, id, owner); err != nil {
		return nil, err
	}
	for _, t := range tags {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO song_tags (song_id, tag, owner) VALUES (?, ?, ?)`, id, t, owner); err != nil {
			return nil, err
		}
	}
	final, err := queryTags(tx, `SELECT tag FROM song_tags WHERE song_id = ? AND owner = ? ORDER BY tag COLLATE NOCASE`, id, owner)
	if err != nil {
		return nil, err
	}
	return final, tx.Commit()
}

func queryTags(tx *sql.Tx, q string, args ...any) ([]string, error) {
	rows, err := tx.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// Get returns a single song by id.
func (s *Store) Get(id int64) (Song, error) {
	rows, err := s.db.Query("SELECT "+selectCols+" FROM songs WHERE id = ?", id)
	if err != nil {
		return Song{}, err
	}
	defer rows.Close()
	if !rows.Next() {
		return Song{}, sql.ErrNoRows
	}
	sg, err := scanSong(rows)
	if err != nil {
		return sg, err
	}
	return sg, nil
}

// GetByShareToken returns the song published under a public share token. An empty
// token never matches (a song with no token must not be reachable).
func (s *Store) GetByShareToken(token string) (Song, error) {
	if token == "" {
		return Song{}, sql.ErrNoRows
	}
	rows, err := s.db.Query("SELECT "+selectCols+" FROM songs WHERE share_token = ?", token)
	if err != nil {
		return Song{}, err
	}
	defer rows.Close()
	if !rows.Next() {
		return Song{}, sql.ErrNoRows
	}
	sg, err := scanSong(rows)
	if err != nil {
		return sg, err
	}
	return sg, nil
}

// SetShareToken sets (or rotates) a song's public share token.
func (s *Store) SetShareToken(id int64, token string) error {
	return s.exec(`UPDATE songs SET share_token = ? WHERE id = ?`, token, id)
}

// ClearShareToken revokes a song's public share token.
func (s *Store) ClearShareToken(id int64) error {
	return s.exec(`UPDATE songs SET share_token = NULL WHERE id = ?`, id)
}

// TagFacet is one tag and how many (non-pattern) songs carry it.
type TagFacet struct {
	Name   string `json:"name"`
	Count  int    `json:"count"`
	Shared int    `json:"shared,omitempty"` // how many users/groups the owner shares it with
}

// Facets are distinct filter values for the search UI.
type Facets struct {
	Artists      []string         `json:"artists"`
	Signatures   []string         `json:"signatures"`
	Keys         []string         `json:"keys"`
	PatternTypes []string         `json:"pattern_types"`
	Tags         []TagFacet       `json:"tags"`
	SharedTags   []SharedTagFacet `json:"shared_tags"` // tags other users shared with the caller
	TempoMin     int              `json:"tempo_min"`
	TempoMax     int              `json:"tempo_max"`
	Count        int              `json:"count"`
}

// Facets returns distinct artists (capped), signature tokens, the tempo range,
// and user's own tags with their counts.
func (s *Store) Facets(user string) (Facets, error) {
	var f Facets
	// Facets describe the song library, which excludes the bass/drum patterns
	// (those live on the Create page, see searchWhere).
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM songs WHERE category = ''`).Scan(&f.Count); err != nil {
		return f, err
	}
	rows, err := s.db.Query(`SELECT DISTINCT artist FROM songs WHERE category = '' AND artist <> '' ORDER BY artist COLLATE NOCASE LIMIT 2000`)
	if err != nil {
		return f, err
	}
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			rows.Close()
			return f, err
		}
		f.Artists = append(f.Artists, a)
	}
	rows.Close()

	// Signatures: split the space-joined lists into a distinct set.
	sigRows, err := s.db.Query(`SELECT DISTINCT time_signatures FROM songs WHERE category = '' AND time_signatures <> ''`)
	if err != nil {
		return f, err
	}
	sigSet := map[string]struct{}{}
	for sigRows.Next() {
		var t string
		if err := sigRows.Scan(&t); err != nil {
			sigRows.Close()
			return f, err
		}
		for _, tok := range strings.Fields(t) {
			sigSet[tok] = struct{}{}
		}
	}
	sigRows.Close()
	for k := range sigSet {
		f.Signatures = append(f.Signatures, k)
	}

	keyRows, err := s.db.Query(`SELECT DISTINCT "key" FROM songs WHERE category = '' AND "key" <> '' ORDER BY "key"`)
	if err != nil {
		return f, err
	}
	for keyRows.Next() {
		var k string
		if err := keyRows.Scan(&k); err != nil {
			keyRows.Close()
			return f, err
		}
		f.Keys = append(f.Keys, k)
	}
	keyRows.Close()

	var lo, hi sql.NullInt64
	if err := s.db.QueryRow(`SELECT MIN(tempo_bpm), MAX(tempo_bpm) FROM songs WHERE category = '' AND tempo_bpm IS NOT NULL`).Scan(&lo, &hi); err != nil {
		return f, err
	}
	f.TempoMin, f.TempoMax = int(lo.Int64), int(hi.Int64)

	// Distinct pattern types (the _patterns/<type>/ folders), for the patterns view filter.
	ptRows, err := s.db.Query(`SELECT DISTINCT pattern_type FROM songs WHERE category = 'pattern' AND pattern_type <> '' ORDER BY pattern_type COLLATE NOCASE`)
	if err != nil {
		return f, err
	}
	for ptRows.Next() {
		var t string
		if err := ptRows.Scan(&t); err != nil {
			ptRows.Close()
			return f, err
		}
		f.PatternTypes = append(f.PatternTypes, t)
	}
	ptRows.Close()

	// Tags with usage counts over library songs (not patterns), most-used first.
	tagRows, err := s.db.Query(`SELECT t.tag, COUNT(*) FROM song_tags t
	  JOIN songs s ON s.id = t.song_id WHERE s.category = '' AND t.owner = ?
	  GROUP BY t.tag ORDER BY COUNT(*) DESC, t.tag COLLATE NOCASE`, user)
	if err != nil {
		return f, err
	}
	for tagRows.Next() {
		var tf TagFacet
		if err := tagRows.Scan(&tf.Name, &tf.Count); err != nil {
			tagRows.Close()
			return f, err
		}
		f.Tags = append(f.Tags, tf)
	}
	tagRows.Close()
	// A tag the user shared but no song carries yet still has to be listed, or
	// there would be no way to reach its share settings.
	shared, err := s.SharedCounts(user)
	if err != nil {
		return f, err
	}
	for i := range f.Tags {
		f.Tags[i].Shared = shared[f.Tags[i].Name]
		delete(shared, f.Tags[i].Name)
	}
	for name, n := range shared {
		f.Tags = append(f.Tags, TagFacet{Name: name, Shared: n})
	}
	if f.SharedTags, err = s.SharedTagFacets(user); err != nil {
		return f, err
	}
	return f, nil
}

// GetCache returns the cached full-song JSON for id, valid only when it was
// generated from the current file (matching mtime).
func (s *Store) GetCache(id int64, mtime int64) (string, bool, error) {
	var cache sql.NullString
	var cmtime int64
	err := s.db.QueryRow(`SELECT json_cache, json_cache_mtime FROM songs WHERE id = ?`, id).Scan(&cache, &cmtime)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if cache.Valid && cmtime == mtime {
		return cache.String, true, nil
	}
	return "", false, nil
}

// ClearCaches drops every cached full-song JSON so it is regenerated on next
// access. Used by full reindex after the conversion output shape changes.
func (s *Store) ClearCaches() error {
	return s.exec(`UPDATE songs SET json_cache = NULL, json_cache_mtime = 0`)
}

// IDByRelPath returns the song id for a rel_path (0, sql.ErrNoRows if absent).
func (s *Store) IDByRelPath(rel string) (int64, error) {
	var id int64
	err := s.db.QueryRow(`SELECT id FROM songs WHERE rel_path = ?`, rel).Scan(&id)
	return id, err
}

// ClearCache drops one song's cached JSON, so it is re-parsed on the next read.
func (s *Store) ClearCache(id int64) error {
	return s.exec(`UPDATE songs SET json_cache = NULL, json_cache_mtime = 0 WHERE id = ?`, id)
}

// SetCache stores generated full-song JSON for id, tagged with the file mtime.
func (s *Store) SetCache(id int64, json string, mtime int64) error {
	return s.exec(`UPDATE songs SET json_cache = ?, json_cache_mtime = ? WHERE id = ?`, json, mtime, id)
}

// SetStar marks (or unmarks) a song as worked-on for one user. Survives
// reindex (user_starred is never touched by Upsert).
func (s *Store) SetStar(user string, id int64, starred bool) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	if starred {
		_, err := s.db.Exec(`INSERT OR IGNORE INTO user_starred (user, song_id) VALUES (?, ?)`, user, id)
		return err
	}
	_, err := s.db.Exec(`DELETE FROM user_starred WHERE user = ? AND song_id = ?`, user, id)
	return err
}

// AttachStarred overwrites each song's Starred flag with the given user's
// per-user value (the row select carries a constant 0).
func (s *Store) AttachStarred(user string, songs []Song) error {
	if user == "" || len(songs) == 0 {
		return nil
	}
	idx := make(map[int64][]int, len(songs))
	ph := make([]byte, 0, len(songs)*2)
	args := []any{user}
	for i := range songs {
		songs[i].Starred = false
		idx[songs[i].ID] = append(idx[songs[i].ID], i)
		ph = append(ph, '?', ',')
		args = append(args, songs[i].ID)
	}
	// #nosec G202 -- the interpolated part is only a run of "?" placeholders; every id goes through args.
	q := `SELECT song_id FROM user_starred WHERE user = ? AND song_id IN (` + string(ph[:len(ph)-1]) + `)`
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return err
		}
		for _, i := range idx[id] {
			songs[i].Starred = true
		}
	}
	return rows.Err()
}

// MigrateStarredTo copies the legacy global songs.starred flags into one
// user's per-user starred list (one-shot, idempotent).
func (s *Store) MigrateStarredTo(user string) (int64, error) {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	res, err := s.db.Exec(`INSERT OR IGNORE INTO user_starred (user, song_id)
	                       SELECT ?, id FROM songs WHERE starred = 1`, user)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// UserPref returns one per-user practice-state blob for a song, if set.
func (s *Store) UserPref(user string, songID int64, kind string) (string, bool, error) {
	var j string
	err := s.db.QueryRow(`SELECT json FROM user_song_prefs WHERE user = ? AND song_id = ? AND kind = ?`,
		user, songID, kind).Scan(&j)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	return j, err == nil, err
}

// UserPrefs returns every kind the user has overridden for a song.
func (s *Store) UserPrefs(user string, songID int64) (map[string]string, error) {
	rows, err := s.db.Query(`SELECT kind, json FROM user_song_prefs WHERE user = ? AND song_id = ?`, user, songID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, j string
		if err := rows.Scan(&k, &j); err != nil {
			return nil, err
		}
		out[k] = j
	}
	return out, rows.Err()
}

// SetUserPref upserts one per-user blob; empty json deletes the override
// (back to the shared default).
func (s *Store) SetUserPref(user string, songID int64, kind, json string) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	if json == "" {
		_, err := s.db.Exec(`DELETE FROM user_song_prefs WHERE user = ? AND song_id = ? AND kind = ?`, user, songID, kind)
		return err
	}
	_, err := s.db.Exec(`
INSERT INTO user_song_prefs (user, song_id, kind, json) VALUES (?,?,?,?)
ON CONFLICT(user, song_id, kind) DO UPDATE SET json = excluded.json`, user, songID, kind, json)
	return err
}

// UpsertPrefRequest records (or refreshes) a user's "promote my setup"
// request for a song.
func (s *Store) UpsertPrefRequest(songID int64, user string) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	_, err := s.db.Exec(`
INSERT INTO pref_requests (song_id, user, ts) VALUES (?,?,?)
ON CONFLICT(song_id, user) DO UPDATE SET ts = excluded.ts`, songID, user, time.Now().Unix())
	return err
}

// DeletePrefRequest drops one request (cancel / reject / after accept).
func (s *Store) DeletePrefRequest(songID int64, user string) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	_, err := s.db.Exec(`DELETE FROM pref_requests WHERE song_id = ? AND user = ?`, songID, user)
	return err
}

// PrefRequest is one pending promotion request (admin listing).
type PrefRequest struct {
	SongID int64  `json:"song_id"`
	Title  string `json:"title"`
	Artist string `json:"artist"`
	User   string `json:"user"`
	TS     int64  `json:"ts"`
}

// ListPrefRequests returns every pending request, newest first.
func (s *Store) ListPrefRequests() ([]PrefRequest, error) {
	rows, err := s.db.Query(`
SELECT r.song_id, COALESCE(sg.title, ''), COALESCE(sg.artist, ''), r.user, r.ts
FROM pref_requests r LEFT JOIN songs sg ON sg.id = r.song_id
ORDER BY r.ts DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PrefRequest
	for rows.Next() {
		var r PrefRequest
		if err := rows.Scan(&r.SongID, &r.Title, &r.Artist, &r.User, &r.TS); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// PrefRequestUsers lists the users with a pending request on one song.
func (s *Store) PrefRequestUsers(songID int64) ([]string, error) {
	rows, err := s.db.Query(`SELECT user FROM pref_requests WHERE song_id = ? ORDER BY ts`, songID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var u string
		if err := rows.Scan(&u); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// UserPrefVersion is one user's saved state for a song+kind (admin picker).
type UserPrefVersion struct {
	User string `json:"user"`
	JSON string `json:"json"`
}

// AllUserPrefs lists every user's override for a song+kind, ordered by user.
// kind "midi_mix" reads the (older) user_midi_mix table.
func (s *Store) AllUserPrefs(songID int64, kind string) ([]UserPrefVersion, error) {
	q := `SELECT user, json FROM user_song_prefs WHERE song_id = ? AND kind = ? ORDER BY user`
	args := []any{songID, kind}
	if kind == "midi_mix" {
		q = `SELECT user, mix FROM user_midi_mix WHERE song_id = ? ORDER BY user`
		args = []any{songID}
	}
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UserPrefVersion
	for rows.Next() {
		var v UserPrefVersion
		if err := rows.Scan(&v.User, &v.JSON); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// BackingTrack is one audio stem of a song's backing (e.g. bass, drums). All
// tracks of a song share the per-song backing_sync timeline; each has its own
// playback volume (linear gain) and mute state.
type BackingTrack struct {
	ID       int64   `json:"id"`
	SongID   int64   `json:"song_id"`
	Name     string  `json:"name"`
	Filename string  `json:"filename"`
	Volume   float64 `json:"volume"`
	Muted    bool    `json:"muted"`
	Sort     int     `json:"sort"`
	AddedBy  string  `json:"added_by"` // SSO user who uploaded it ("" = legacy/local)
	// MidiChannel, when non-nil, makes this track a channel override: it replaces
	// that MIDI channel during MIDI playback instead of being a standalone stem.
	MidiChannel *int    `json:"midi_channel"`
	Offset      float64 `json:"offset"` // seconds to nudge the MP3 vs the MIDI clock
	// Published reports whether the track is visible to everyone. A fresh upload
	// is a draft: only its uploader and admins see it until the song is published.
	Published bool `json:"published"`
	// Solo is personal-only: it has no column, it comes from the caller's
	// 'backing' overlay and never becomes a shared default.
	Solo bool `json:"solo"`
}

// scanBackingTrack scans a row into t, mapping a NULL midi_channel to nil.
func scanBackingTrack(sc interface{ Scan(...any) error }, t *BackingTrack) error {
	var ch sql.NullInt64
	if err := sc.Scan(&t.ID, &t.SongID, &t.Name, &t.Filename, &t.Volume, &t.Muted, &t.Sort, &t.AddedBy, &ch, &t.Offset, &t.Published); err != nil {
		return err
	}
	if ch.Valid {
		v := int(ch.Int64)
		t.MidiChannel = &v
	}
	return nil
}

const backingCols = `id, song_id, name, filename, volume, muted, sort, added_by, midi_channel, offset, published`

// BackingTracks returns a song's backing tracks ordered by sort then id.
func (s *Store) BackingTracks(songID int64) ([]BackingTrack, error) {
	rows, err := s.db.Query(`SELECT `+backingCols+`
FROM backing_tracks WHERE song_id = ? ORDER BY sort, id`, songID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BackingTrack
	for rows.Next() {
		var t BackingTrack
		if err := scanBackingTrack(rows, &t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// GetBackingTrack returns a single backing track by id.
func (s *Store) GetBackingTrack(id int64) (BackingTrack, error) {
	var t BackingTrack
	err := scanBackingTrack(s.db.QueryRow(`SELECT `+backingCols+`
FROM backing_tracks WHERE id = ?`, id), &t)
	return t, err
}

// AddBackingTrack inserts a new track for a song (appended after existing ones)
// and returns its id. The filename is set later via SetBackingTrackFilename once
// the id (used in the on-disk name) is known. addedBy records the uploader.
func (s *Store) AddBackingTrack(songID int64, name, filename, addedBy string) (int64, error) {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	var maxSort sql.NullInt64
	_ = s.db.QueryRow(`SELECT MAX(sort) FROM backing_tracks WHERE song_id = ?`, songID).Scan(&maxSort)
	res, err := s.db.Exec(`INSERT INTO backing_tracks (song_id, name, filename, volume, muted, sort, added_by)
VALUES (?,?,?,1,0,?,?)`, songID, name, filename, maxSort.Int64+1, addedBy)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// SetBackingTrackFilename updates the on-disk filename of a track.
func (s *Store) SetBackingTrackFilename(id int64, filename string) error {
	return s.exec(`UPDATE backing_tracks SET filename = ? WHERE id = ?`, filename, id)
}

// UpdateBackingTrack updates a track's name, volume and mute state.
func (s *Store) UpdateBackingTrack(id int64, name string, volume float64, muted bool) error {
	return s.exec(`UPDATE backing_tracks SET name = ?, volume = ?, muted = ? WHERE id = ?`,
		name, volume, muted, id)
}

// SetBackingTrackChannel binds (ch non-nil) or unbinds (nil) a track as the
// override for a MIDI channel.
func (s *Store) SetBackingTrackChannel(id int64, ch *int) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	var v any
	if ch != nil {
		v = *ch
	}
	_, err := s.db.Exec(`UPDATE backing_tracks SET midi_channel = ? WHERE id = ?`, v, id)
	return err
}

// SetBackingTrackOffset sets a track's MP3-vs-MIDI nudge in seconds.
func (s *Store) SetBackingTrackOffset(id int64, offset float64) error {
	return s.exec(`UPDATE backing_tracks SET offset = ? WHERE id = ?`, offset, id)
}

// ReorderBackingTracks sets each track's sort to its position in ids (tracks not
// belonging to songID are ignored). Used to persist drag-reordering of stems.
func (s *Store) ReorderBackingTracks(songID int64, ids []int64) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	for i, id := range ids {
		if _, err := tx.Exec(`UPDATE backing_tracks SET sort = ? WHERE id = ? AND song_id = ?`, i, id, songID); err != nil {
			tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

// DeleteBackingTrack removes a track row by id.
func (s *Store) DeleteBackingTrack(id int64) error {
	return s.exec(`DELETE FROM backing_tracks WHERE id = ?`, id)
}

// PublishBackingTracks makes every draft track of a song visible to everyone
// and returns how many it flipped.
func (s *Store) PublishBackingTracks(songID int64) (int64, error) {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	res, err := s.db.Exec(`UPDATE backing_tracks SET published = 1 WHERE song_id = ? AND published = 0`, songID)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// SetBackingTrackPublished publishes a single track or sends it back to draft.
func (s *Store) SetBackingTrackPublished(id int64, published bool) error {
	return s.exec(`UPDATE backing_tracks SET published = ? WHERE id = ?`, published, id)
}

// Video is a per-song recorded clip (memo: the player playing the song). Stored
// like backing tracks (file on the media dir, metadata here).
type Video struct {
	ID       int64  `json:"id"`
	SongID   int64  `json:"song_id"`
	Name     string `json:"name"`
	Filename string `json:"filename"`
	Sort     int    `json:"sort"`
	AddedBy  string `json:"added_by"`
}

// Videos returns a song's videos ordered by sort then id.
func (s *Store) Videos(songID int64) ([]Video, error) {
	rows, err := s.db.Query(`SELECT id, song_id, name, filename, sort, added_by
FROM videos WHERE song_id = ? ORDER BY sort, id`, songID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Video
	for rows.Next() {
		var v Video
		if err := rows.Scan(&v.ID, &v.SongID, &v.Name, &v.Filename, &v.Sort, &v.AddedBy); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// GetVideo returns a single video by id.
func (s *Store) GetVideo(id int64) (Video, error) {
	var v Video
	err := s.db.QueryRow(`SELECT id, song_id, name, filename, sort, added_by
FROM videos WHERE id = ?`, id).Scan(&v.ID, &v.SongID, &v.Name, &v.Filename, &v.Sort, &v.AddedBy)
	return v, err
}

// AddVideo inserts a new video (filename set later via SetVideoFilename, once the
// id used in the on-disk name is known) and returns its id.
func (s *Store) AddVideo(songID int64, name, filename, addedBy string) (int64, error) {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	var maxSort sql.NullInt64
	_ = s.db.QueryRow(`SELECT MAX(sort) FROM videos WHERE song_id = ?`, songID).Scan(&maxSort)
	res, err := s.db.Exec(`INSERT INTO videos (song_id, name, filename, sort, added_by)
VALUES (?,?,?,?,?)`, songID, name, filename, maxSort.Int64+1, addedBy)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// SetVideoFilename updates the on-disk filename of a video.
func (s *Store) SetVideoFilename(id int64, filename string) error {
	return s.exec(`UPDATE videos SET filename = ? WHERE id = ?`, filename, id)
}

// UpdateVideoName renames a video.
func (s *Store) UpdateVideoName(id int64, name string) error {
	return s.exec(`UPDATE videos SET name = ? WHERE id = ?`, name, id)
}

// DeleteVideo removes a video row.
func (s *Store) DeleteVideo(id int64) error {
	return s.exec(`DELETE FROM videos WHERE id = ?`, id)
}

// SetBackingSync stores the JSON sync data (offset, bpm, section markers).
func (s *Store) SetBackingSync(id int64, sync string) error {
	return s.exec(`UPDATE songs SET backing_sync = ? WHERE id = ?`, sync, id)
}

// SetMidiMix stores the shared per-song MIDI mixer state (JSON blob). Used as the
// default seed; live edits go to user_midi_mix via SetUserMidiMix.
func (s *Store) SetMidiMix(id int64, mix string) error {
	return s.exec(`UPDATE songs SET midi_mix = ? WHERE id = ?`, mix, id)
}

// UserMidiMix returns a user's saved MIDI mixer state for a song, if any.
func (s *Store) UserMidiMix(user string, songID int64) (string, bool, error) {
	var mix string
	err := s.db.QueryRow(`SELECT mix FROM user_midi_mix WHERE user = ? AND song_id = ?`, user, songID).Scan(&mix)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return mix, true, nil
}

// SetUserMidiMix upserts a user's per-song MIDI mixer state. An empty mix removes
// the override, so the user falls back to the shared default.
func (s *Store) SetUserMidiMix(user string, songID int64, mix string) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	if mix == "" {
		_, err := s.db.Exec(`DELETE FROM user_midi_mix WHERE user = ? AND song_id = ?`, user, songID)
		return err
	}
	_, err := s.db.Exec(`
INSERT INTO user_midi_mix (user, song_id, mix) VALUES (?,?,?)
ON CONFLICT(user, song_id) DO UPDATE SET mix = excluded.mix`, user, songID, mix)
	return err
}

// SetSongNote stores the free-form markdown note for a song.
func (s *Store) SetSongNote(id int64, note string) error {
	return s.exec(`UPDATE songs SET note = ? WHERE id = ?`, note, id)
}

// SetTranspose stores the display transposition (in semitones) for a song.
func (s *Store) SetTranspose(id int64, semitones int) error {
	return s.exec(`UPDATE songs SET transpose = ? WHERE id = ?`, semitones, id)
}

// Annotation is a per-bar note: free text and/or a custom chord diagram. The
// diagram is passed through verbatim as JSON ({name, frets, base_fret}).
type Annotation struct {
	Bar     int             `json:"bar"`
	Text    string          `json:"text"`
	Diagram json.RawMessage `json:"diagram,omitempty"`
}

// Annotations returns all annotations for a song, ordered by bar.
func (s *Store) Annotations(songID int64) ([]Annotation, error) {
	rows, err := s.db.Query(`SELECT bar, text, diagram_json FROM annotations WHERE song_id = ? ORDER BY bar`, songID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Annotation
	for rows.Next() {
		var a Annotation
		var diag sql.NullString
		if err := rows.Scan(&a.Bar, &a.Text, &diag); err != nil {
			return nil, err
		}
		if diag.Valid && diag.String != "" {
			a.Diagram = json.RawMessage(diag.String)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// PutAnnotation upserts an annotation for (song, bar). An empty text with no
// diagram deletes the row, so clearing a note removes it.
func (s *Store) PutAnnotation(songID int64, a Annotation) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	if strings.TrimSpace(a.Text) == "" && len(a.Diagram) == 0 {
		_, err := s.db.Exec(`DELETE FROM annotations WHERE song_id = ? AND bar = ?`, songID, a.Bar)
		return err
	}
	var diag any
	if len(a.Diagram) > 0 {
		diag = string(a.Diagram)
	}
	_, err := s.db.Exec(`
INSERT INTO annotations (song_id, bar, text, diagram_json) VALUES (?,?,?,?)
ON CONFLICT(song_id, bar) DO UPDATE SET text = excluded.text, diagram_json = excluded.diagram_json`,
		songID, a.Bar, a.Text, diag)
	return err
}

// DeleteAnnotation removes the annotation for (song, bar), if any.
func (s *Store) DeleteAnnotation(songID int64, bar int) error {
	return s.exec(`DELETE FROM annotations WHERE song_id = ? AND bar = ?`, songID, bar)
}

// ChordOverrides returns custom fingerings for a song, keyed by chord name. Each
// value is the raw diagram JSON ({frets, base_fret}).
func (s *Store) ChordOverrides(songID int64) (map[string]json.RawMessage, error) {
	rows, err := s.db.Query(`SELECT name, diagram_json FROM chord_overrides WHERE song_id = ?`, songID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]json.RawMessage{}
	for rows.Next() {
		var name, diag string
		if err := rows.Scan(&name, &diag); err != nil {
			return nil, err
		}
		out[name] = json.RawMessage(diag)
	}
	return out, rows.Err()
}

// PutChordOverride sets a custom fingering for a chord. An empty diagram removes it.
func (s *Store) PutChordOverride(songID int64, name string, diagram json.RawMessage) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	if len(diagram) == 0 {
		_, err := s.db.Exec(`DELETE FROM chord_overrides WHERE song_id = ? AND name = ?`, songID, name)
		return err
	}
	_, err := s.db.Exec(`
INSERT INTO chord_overrides (song_id, name, diagram_json) VALUES (?,?,?)
ON CONFLICT(song_id, name) DO UPDATE SET diagram_json = excluded.diagram_json`,
		songID, name, string(diagram))
	return err
}

// DeleteChordOverride removes a chord's custom fingering, if any.
func (s *Store) DeleteChordOverride(songID int64, name string) error {
	return s.exec(`DELETE FROM chord_overrides WHERE song_id = ? AND name = ?`, songID, name)
}

// SoundfontUsage counts, per soundfont filename, how many saved mixes bind it to
// a channel. A mix stores a cross-font instrument as {"ch":{"<g>":{"op":{"f":
// "<file>"}}}}, so a font is "in use" when any song's shared mix — or any user's
// personal one — names it. Malformed blobs are skipped rather than failing the
// whole count: this feeds a UI hint, not a decision.
func (s *Store) SoundfontUsage() (map[string]int, error) {
	type mixDoc struct {
		Ch map[string]struct {
			Op *struct {
				F string `json:"f"`
			} `json:"op"`
		} `json:"ch"`
	}
	out := map[string]int{}
	count := func(blob string) {
		if blob == "" {
			return
		}
		var d mixDoc
		if json.Unmarshal([]byte(blob), &d) != nil {
			return
		}
		seen := map[string]bool{} // one mix counts a font once, not per channel
		for _, ch := range d.Ch {
			if ch.Op != nil && ch.Op.F != "" && !seen[ch.Op.F] {
				seen[ch.Op.F] = true
				out[ch.Op.F]++
			}
		}
	}
	for _, q := range []string{
		`SELECT midi_mix FROM songs WHERE midi_mix != ''`,
		`SELECT mix FROM user_midi_mix WHERE mix != ''`,
	} {
		rows, err := s.db.Query(q)
		if err != nil {
			return out, err
		}
		for rows.Next() {
			var blob string
			if err := rows.Scan(&blob); err == nil {
				count(blob)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return out, err
		}
	}
	return out, nil
}
