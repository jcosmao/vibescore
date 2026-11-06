package store

import "database/sql"

// Attachment is a file linked to a song (PDF sheet music, a photo of a chart).
// Stored like videos: the file on the media dir, metadata here. Visible to
// everyone; renamed or deleted by its uploader or an admin.
type Attachment struct {
	ID       int64  `json:"id"`
	SongID   int64  `json:"song_id"`
	Name     string `json:"name"`
	Filename string `json:"filename"`
	Sort     int    `json:"sort"`
	AddedBy  string `json:"added_by"`
}

const attachmentCols = `id, song_id, name, filename, sort, added_by`

func scanAttachment(sc interface{ Scan(...any) error }) (Attachment, error) {
	var a Attachment
	err := sc.Scan(&a.ID, &a.SongID, &a.Name, &a.Filename, &a.Sort, &a.AddedBy)
	return a, err
}

// Attachments returns a song's files ordered by sort then id.
func (s *Store) Attachments(songID int64) ([]Attachment, error) {
	rows, err := s.db.Query(`SELECT `+attachmentCols+` FROM attachments WHERE song_id = ? ORDER BY sort, id`, songID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Attachment
	for rows.Next() {
		a, err := scanAttachment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// GetAttachment returns a single attachment by id.
func (s *Store) GetAttachment(id int64) (Attachment, error) {
	return scanAttachment(s.db.QueryRow(`SELECT `+attachmentCols+` FROM attachments WHERE id = ?`, id))
}

// AddAttachment inserts a new attachment (filename set later via
// SetAttachmentFilename, once the id used in the on-disk name is known).
func (s *Store) AddAttachment(songID int64, name, addedBy string) (int64, error) {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	var maxSort sql.NullInt64
	_ = s.db.QueryRow(`SELECT MAX(sort) FROM attachments WHERE song_id = ?`, songID).Scan(&maxSort)
	res, err := s.db.Exec(`INSERT INTO attachments (song_id, name, filename, sort, added_by) VALUES (?,?,'',?,?)`,
		songID, name, maxSort.Int64+1, addedBy)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// SetAttachmentFilename records the on-disk filename of an attachment.
func (s *Store) SetAttachmentFilename(id int64, filename string) error {
	return s.exec(`UPDATE attachments SET filename = ? WHERE id = ?`, filename, id)
}

// UpdateAttachmentName renames an attachment.
func (s *Store) UpdateAttachmentName(id int64, name string) error {
	return s.exec(`UPDATE attachments SET name = ? WHERE id = ?`, name, id)
}

// DeleteAttachment removes an attachment row.
func (s *Store) DeleteAttachment(id int64) error {
	return s.exec(`DELETE FROM attachments WHERE id = ?`, id)
}
