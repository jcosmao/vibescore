package store

// News feed: what users added (a score, a backing track, a video, a linked
// file), shown on the library page. One row per item; the feed hides rows
// whose item has since been deleted, and draft backing tracks from everyone
// but their uploader and the admins.

const newsSchema = `
CREATE TABLE IF NOT EXISTS news (
  id      INTEGER PRIMARY KEY AUTOINCREMENT,
  ts      INTEGER NOT NULL,
  user    TEXT NOT NULL DEFAULT '',
  kind    TEXT NOT NULL,
  song_id INTEGER NOT NULL,
  ref_id  INTEGER NOT NULL DEFAULT 0,
  label   TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_news_ts ON news(ts);
`

// News kinds. ref_id points at the item in its own table (the song id for a score).
const (
	NewsSong       = "song"
	NewsBacking    = "backing"
	NewsVideo      = "video"
	NewsAttachment = "attachment"
)

// NewsItem is one feed entry, with the song's current title and artist.
type NewsItem struct {
	ID     int64  `json:"id"`
	TS     int64  `json:"ts"` // unix seconds
	User   string `json:"user"`
	Kind   string `json:"kind"`
	SongID int64  `json:"song_id"`
	Label  string `json:"label"`
	Title  string `json:"title"`
	Artist string `json:"artist"`
}

// AddNews records one added item.
func (s *Store) AddNews(ts int64, user, kind string, songID, refID int64, label string) error {
	_, err := s.db.Exec(`INSERT INTO news (ts, user, kind, song_id, ref_id, label) VALUES (?,?,?,?,?,?)`,
		ts, user, kind, songID, refID, label)
	return err
}

// News returns the newest entries whose item still exists. Draft backing
// tracks only show to their uploader (viewer) or when all is set (admins).
func (s *Store) News(viewer string, all bool, limit int) ([]NewsItem, error) {
	if limit <= 0 || limit > 200 {
		limit = 30
	}
	rows, err := s.db.Query(`SELECT n.id, n.ts, n.user, n.kind, n.song_id, n.label, s.title, s.artist
FROM news n JOIN songs s ON s.id = n.song_id
WHERE (n.kind = 'song')
   OR (n.kind = 'backing' AND EXISTS (SELECT 1 FROM backing_tracks b WHERE b.id = n.ref_id AND (b.published = 1 OR ? OR b.added_by = ?)))
   OR (n.kind = 'video' AND EXISTS (SELECT 1 FROM videos v WHERE v.id = n.ref_id))
   OR (n.kind = 'attachment' AND EXISTS (SELECT 1 FROM attachments a WHERE a.id = n.ref_id))
ORDER BY n.id DESC LIMIT ?`, all, viewer, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []NewsItem{}
	for rows.Next() {
		var n NewsItem
		if err := rows.Scan(&n.ID, &n.TS, &n.User, &n.Kind, &n.SongID, &n.Label, &n.Title, &n.Artist); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}
