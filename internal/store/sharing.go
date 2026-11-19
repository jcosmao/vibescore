package store

import (
	"errors"
	"strconv"
	"strings"
	"time"
)

// Tag sharing. A tag stays its owner's: every (song, tag) row lives under the
// owner in song_tags, and tag_shares lists who else may see AND edit it (add
// songs, or remove the ones they added: song_tags.added_by records who put a
// song under the tag, and only that user takes it off, the owner included)
// — a user directly, or every member of a group. Groups are
// app-managed (user_groups / user_group_members); their owner counts as a
// member. users records who has signed in, so there is somebody to pick.

const sharingSchema = `
CREATE TABLE IF NOT EXISTS users (
  user      TEXT PRIMARY KEY,
  name      TEXT NOT NULL DEFAULT '',
  last_seen INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS user_groups (
  id    INTEGER PRIMARY KEY AUTOINCREMENT,
  name  TEXT NOT NULL,
  owner TEXT NOT NULL,
  UNIQUE (owner, name)
);
CREATE TABLE IF NOT EXISTS user_group_members (
  group_id INTEGER NOT NULL,
  user     TEXT NOT NULL,
  PRIMARY KEY (group_id, user)
);
-- kind 'user': target is a username; kind 'group': target is a user_groups id.
CREATE TABLE IF NOT EXISTS tag_shares (
  owner  TEXT NOT NULL,
  tag    TEXT NOT NULL,
  kind   TEXT NOT NULL,
  target TEXT NOT NULL,
  PRIMARY KEY (owner, tag, kind, target)
);
CREATE INDEX IF NOT EXISTS idx_tag_shares_target ON tag_shares(kind, target);
`

// sharedPairsSQL selects the (owner, tag) pairs shared with one user. It takes
// that user four times as argument (see sharedPairsArgs).
const sharedPairsSQL = `SELECT DISTINCT owner, tag FROM tag_shares WHERE owner != ? AND (
  (kind = 'user' AND target = ?)
  OR (kind = 'group' AND target IN (
    SELECT CAST(group_id AS TEXT) FROM user_group_members WHERE user = ?
    UNION SELECT CAST(id AS TEXT) FROM user_groups WHERE owner = ?)))`

func sharedPairsArgs(user string) []any { return []any{user, user, user, user} }

// SharedTag is a tag another user shared with the caller.
type SharedTag struct {
	Tag   string `json:"tag"`
	Owner string `json:"owner"`
	By    string `json:"by,omitempty"` // who put it on the song ("" = the owner); only they take it off
}

// SharedTagFacet is a shared tag with its (non-pattern) song count.
type SharedTagFacet struct {
	Name  string `json:"name"`
	Owner string `json:"owner"`
	Count int    `json:"count"`
}

// User is somebody who has signed in at least once.
type User struct {
	User string `json:"user"`
	Name string `json:"name"`
}

// Group is a named set of users, managed by its owner.
type Group struct {
	ID      int64    `json:"id"`
	Name    string   `json:"name"`
	Owner   string   `json:"owner"`
	Members []string `json:"members"`
}

// TagShare is one target a tag is shared with: Kind "user" (Target = username)
// or "group" (Target = group id).
type TagShare struct {
	Kind   string `json:"kind"`
	Target string `json:"target"`
}

// ErrNotOwner is returned when a group is edited by somebody else than its owner.
var ErrNotOwner = errors.New("not the owner")

// ErrNotTagger: a shared tag on a song is taken off only by whoever put it there.
var ErrNotTagger = errors.New("only whoever put the tag on the song can remove it")

// TouchUser records that user signed in (and their display name).
func (s *Store) TouchUser(user, name string) error {
	return s.exec(`INSERT INTO users (user, name, last_seen) VALUES (?, ?, ?)
	  ON CONFLICT(user) DO UPDATE SET name = excluded.name, last_seen = excluded.last_seen`,
		user, name, time.Now().Unix())
}

// Users lists every known user, by name.
func (s *Store) Users() ([]User, error) {
	rows, err := s.db.Query(`SELECT user, name FROM users ORDER BY name COLLATE NOCASE, user`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []User{}
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.User, &u.Name); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// Groups lists the groups user owns or belongs to, with their members.
func (s *Store) Groups(user string) ([]Group, error) {
	rows, err := s.db.Query(`SELECT id, name, owner FROM user_groups
	  WHERE owner = ? OR id IN (SELECT group_id FROM user_group_members WHERE user = ?)
	  ORDER BY name COLLATE NOCASE`, user, user)
	if err != nil {
		return nil, err
	}
	out := []Group{}
	for rows.Next() {
		g := Group{Members: []string{}}
		if err := rows.Scan(&g.ID, &g.Name, &g.Owner); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, g)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		m, err := s.db.Query(`SELECT user FROM user_group_members WHERE group_id = ? ORDER BY user`, out[i].ID)
		if err != nil {
			return nil, err
		}
		for m.Next() {
			var u string
			if err := m.Scan(&u); err != nil {
				m.Close()
				return nil, err
			}
			out[i].Members = append(out[i].Members, u)
		}
		m.Close()
	}
	return out, nil
}

// SaveGroup creates (id 0) or updates one of owner's groups: its name and its
// whole member list. Returns the group id.
func (s *Store) SaveGroup(id int64, owner, name string, members []string) (int64, error) {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	if id == 0 {
		res, err := tx.Exec(`INSERT INTO user_groups (name, owner) VALUES (?, ?)`, name, owner)
		if err != nil {
			return 0, err
		}
		if id, err = res.LastInsertId(); err != nil {
			return 0, err
		}
	} else {
		res, err := tx.Exec(`UPDATE user_groups SET name = ? WHERE id = ? AND owner = ?`, name, id, owner)
		if err != nil {
			return 0, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return 0, ErrNotOwner
		}
	}
	if _, err := tx.Exec(`DELETE FROM user_group_members WHERE group_id = ?`, id); err != nil {
		return 0, err
	}
	for _, m := range members {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO user_group_members (group_id, user) VALUES (?, ?)`, id, m); err != nil {
			return 0, err
		}
	}
	return id, tx.Commit()
}

// DeleteGroup removes one of owner's groups, its members, and every tag share
// that targeted it.
func (s *Store) DeleteGroup(id int64, owner string) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	res, err := s.db.Exec(`DELETE FROM user_groups WHERE id = ? AND owner = ?`, id, owner)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotOwner
	}
	if _, err := s.db.Exec(`DELETE FROM user_group_members WHERE group_id = ?`, id); err != nil {
		return err
	}
	_, err = s.db.Exec(`DELETE FROM tag_shares WHERE kind = 'group' AND target = ?`, strconv.FormatInt(id, 10))
	return err
}

// InGroup reports whether user owns or belongs to the group.
func (s *Store) InGroup(id int64, user string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM user_groups WHERE id = ? AND (owner = ?
	  OR id IN (SELECT group_id FROM user_group_members WHERE user = ?))`, id, user, user).Scan(&n)
	return n > 0, err
}

// TagShares lists who owner's tag is shared with.
func (s *Store) TagShares(owner, tag string) ([]TagShare, error) {
	rows, err := s.db.Query(`SELECT kind, target FROM tag_shares WHERE owner = ? AND tag = ? ORDER BY kind, target`, owner, tag)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TagShare{}
	for rows.Next() {
		var t TagShare
		if err := rows.Scan(&t.Kind, &t.Target); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// SetTagShares replaces the share list of owner's tag.
func (s *Store) SetTagShares(owner, tag string, shares []TagShare) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM tag_shares WHERE owner = ? AND tag = ?`, owner, tag); err != nil {
		return err
	}
	for _, sh := range shares {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO tag_shares (owner, tag, kind, target) VALUES (?, ?, ?, ?)`,
			owner, tag, sh.Kind, sh.Target); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SharedTagAccess reports whether owner's tag is shared with user.
func (s *Store) SharedTagAccess(user, owner, tag string) (bool, error) {
	var n int
	args := append(sharedPairsArgs(user), owner, tag)
	err := s.db.QueryRow(`SELECT COUNT(*) FROM (`+sharedPairsSQL+`) WHERE owner = ? AND tag = ?`, args...).Scan(&n)
	return n > 0, err
}

// SetSharedTag puts (on) or removes a song under owner's tag on behalf of
// user `by`, recorded as the tagger. Removal is the tagger's alone
// (ErrNotTagger otherwise). The caller has already checked by's access with
// SharedTagAccess.
func (s *Store) SetSharedTag(songID int64, owner, tag, by string, on bool) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	if on {
		_, err := s.db.Exec(`INSERT OR IGNORE INTO song_tags (song_id, tag, owner, added_by) VALUES (?, ?, ?, ?)`, songID, tag, owner, by)
		return err
	}
	res, err := s.db.Exec(`DELETE FROM song_tags WHERE song_id = ? AND tag = ? AND owner = ? AND added_by = ?`, songID, tag, owner, by)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return nil
	}
	var left int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM song_tags WHERE song_id = ? AND tag = ? AND owner = ?`, songID, tag, owner).Scan(&left); err != nil {
		return err
	}
	if left > 0 {
		return ErrNotTagger
	}
	return nil
}

// SharedTagFacets lists the tags shared with user, with their (non-pattern)
// song counts. A shared tag no song carries yet is listed with a zero count.
func (s *Store) SharedTagFacets(user string) ([]SharedTagFacet, error) {
	rows, err := s.db.Query(`SELECT p.tag, p.owner,
	    (SELECT COUNT(*) FROM song_tags t JOIN songs s ON s.id = t.song_id
	      WHERE t.owner = p.owner AND t.tag = p.tag AND s.category = '')
	  FROM (`+sharedPairsSQL+`) p ORDER BY p.tag COLLATE NOCASE, p.owner`, sharedPairsArgs(user)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SharedTagFacet{}
	for rows.Next() {
		var f SharedTagFacet
		if err := rows.Scan(&f.Name, &f.Owner, &f.Count); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// SharedCounts returns, for each of owner's tags that is shared, how many
// targets it is shared with.
func (s *Store) SharedCounts(owner string) (map[string]int, error) {
	rows, err := s.db.Query(`SELECT tag, COUNT(*) FROM tag_shares WHERE owner = ? GROUP BY tag`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var t string
		var n int
		if err := rows.Scan(&t, &n); err != nil {
			return nil, err
		}
		out[t] = n
	}
	return out, rows.Err()
}

// SongSharedTags returns the tags shared with user that one song carries.
func (s *Store) SongSharedTags(id int64, user string) ([]SharedTag, error) {
	songs := []Song{{ID: id}}
	if err := s.attachSharedTags(user, songs); err != nil {
		return nil, err
	}
	return songs[0].SharedTags, nil
}

// attachSharedTags fills SharedTags of each song with the tags shared with user.
func (s *Store) attachSharedTags(user string, songs []Song) error {
	if len(songs) == 0 {
		return nil
	}
	idx := make(map[int64]int, len(songs))
	args := sharedPairsArgs(user)
	for i := range songs {
		songs[i].SharedTags = nil
		idx[songs[i].ID] = i
		args = append(args, songs[i].ID)
	}
	ph := strings.TrimSuffix(strings.Repeat("?,", len(songs)), ",")
	// #nosec G202 -- the interpolated parts are a constant subquery and a run of "?" placeholders.
	q := `SELECT t.song_id, t.tag, t.owner, t.added_by FROM song_tags t JOIN (` + sharedPairsSQL + `) p
	  ON p.owner = t.owner AND p.tag = t.tag WHERE t.song_id IN (` + ph + `) ORDER BY t.tag COLLATE NOCASE, t.owner`
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var st SharedTag
		if err := rows.Scan(&id, &st.Tag, &st.Owner, &st.By); err != nil {
			return err
		}
		if i, ok := idx[id]; ok {
			songs[i].SharedTags = append(songs[i].SharedTags, st)
		}
	}
	return rows.Err()
}
