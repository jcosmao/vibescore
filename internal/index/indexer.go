// Package index walks a directory tree of Guitar Pro files and upserts their
// lightweight metadata into the store, concurrently and incrementally.
package index

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"

	"vibescore/internal/gpx"
	"vibescore/internal/store"
)

// supportedExt are the Guitar Pro / MuseScore container extensions we index.
var supportedExt = map[string]bool{
	".gpx": true, ".gp": true, ".gp5": true,
	".mscz": true, ".mscx": true,
}

// Stats reports the outcome of a run.
type Stats struct {
	Scanned int64 // files visited with a supported extension
	Indexed int64 // files parsed and upserted
	Skipped int64 // unchanged since last index
	Errors  int64 // files that failed to parse
	Removed int64 // DB rows pruned because their source file no longer exists
}

// Options configures a run.
type Options struct {
	Root string
	// UploadsDir is an optional SECOND tree holding UI-uploaded scores (kept on
	// writable storage when Root is read-only). Its files are indexed under the
	// virtual "_uploads/" rel_path prefix, exactly where they'd live in a
	// single-root setup.
	UploadsDir string
	Workers    int
	Full       bool                         // reindex even if mtime/size unchanged
	Progress   func(s Stats, path string)   // optional, called per processed file
	OnError    func(path string, err error) // optional, called per file that failed
}

// UploadsPrefix is the virtual rel_path prefix of UI-uploaded scores.
const UploadsPrefix = "_uploads/"

// Run scans opt.Root and indexes every supported file into st.
func Run(st *store.Store, opt Options) (Stats, error) {
	if opt.Workers <= 0 {
		opt.Workers = 8
	}
	// A full reindex re-derives metadata; drop stale per-song JSON caches so the
	// served song JSON reflects the current converter output (e.g. new fields).
	if opt.Full {
		_ = st.ClearCaches()
	}
	var stats Stats

	type job struct{ path, rel string }
	jobs := make(chan job, 256)
	var wg sync.WaitGroup
	for i := 0; i < opt.Workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobs {
				processFile(st, opt, j.path, j.rel, &stats)
			}
		}()
	}

	// rel_paths seen this run, so we can prune DB rows whose source file is gone.
	seen := make(map[string]bool)
	walk := func(root, relPrefix string) error {
		return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil // tolerate unreadable dirs (e.g. NAS hiccups)
			}
			if d.IsDir() {
				return nil
			}
			if !supportedExt[strings.ToLower(filepath.Ext(path))] {
				return nil
			}
			rel, e := filepath.Rel(root, path)
			if e != nil {
				return nil
			}
			rel = relPrefix + rel
			seen[rel] = true
			jobs <- job{path, rel}
			return nil
		})
	}
	walkErr := walk(opt.Root, "")
	if opt.UploadsDir != "" {
		// separate writable tree for UI uploads; missing dir just means none yet
		if _, err := os.Stat(opt.UploadsDir); err == nil {
			if err := walk(opt.UploadsDir, UploadsPrefix); err != nil && walkErr == nil {
				walkErr = err
			}
		}
	}
	close(jobs)
	wg.Wait()

	// Prune rows for files that no longer exist — but only after a clean, non-empty
	// walk, so a transient NAS/mount failure can't wipe the whole index.
	if walkErr == nil && len(seen) > 0 {
		if n, err := st.Prune(seen); err == nil {
			atomic.AddInt64(&stats.Removed, int64(n))
		}
	}
	return stats, walkErr
}

func processFile(st *store.Store, opt Options, path, rel string, stats *Stats) {
	atomic.AddInt64(&stats.Scanned, 1)

	// A malformed container can panic deep in the binary parsers. Contain it to
	// this one file (count it as an error) so a single bad file never crashes the
	// whole indexer goroutine and takes the server down with it.
	defer func() {
		if r := recover(); r != nil {
			atomic.AddInt64(&stats.Errors, 1)
			if opt.OnError != nil {
				opt.OnError(path, fmt.Errorf("panic: %v", r))
			}
			if opt.Progress != nil {
				opt.Progress(snapshot(stats), path)
			}
		}
	}()

	info, err := os.Stat(path)
	if err != nil {
		atomic.AddInt64(&stats.Errors, 1)
		if opt.OnError != nil {
			opt.OnError(path, err)
		}
		return
	}
	mtime, size := info.ModTime().Unix(), info.Size()

	if !opt.Full {
		if om, os_, found, err := st.IndexState(rel); err == nil && found && om == mtime && os_ == size {
			atomic.AddInt64(&stats.Skipped, 1)
			if opt.Progress != nil {
				opt.Progress(snapshot(stats), path)
			}
			return
		}
	}

	song, err := songFromMeta(rel, path, mtime, size)
	if err != nil {
		atomic.AddInt64(&stats.Errors, 1)
		if opt.OnError != nil {
			opt.OnError(path, err)
		}
		if opt.Progress != nil {
			opt.Progress(snapshot(stats), path)
		}
		return
	}
	if err := st.Upsert(song); err != nil {
		atomic.AddInt64(&stats.Errors, 1)
		if opt.OnError != nil {
			opt.OnError(path, err)
		}
	} else {
		atomic.AddInt64(&stats.Indexed, 1)
	}
	if opt.Progress != nil {
		opt.Progress(snapshot(stats), path)
	}
}

// songFromMeta parses path and derives a store.Song (title/artist/category…).
// rel is the song's rel_path key (already prefixed for uploads).
func songFromMeta(rel, path string, mtime, size int64) (store.Song, error) {
	meta, format, err := gpx.LoadMetadata(path)
	if err != nil {
		return store.Song{}, err
	}
	base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(filepath.Base(path)))
	// The effective title is the score title, or the file name when blank.
	title := strings.TrimSpace(meta.Title)
	titleFromFile := title == ""
	if titleFromFile {
		title = base
	}
	// Many files leave Artist blank and pack the name as "Artist - Title" or, in
	// this collection, the slug "artist_title-official-<id>". Derive artist (and
	// title when the score had none) so search-by-artist works.
	artist := strings.TrimSpace(meta.Artist)
	if artist == "" {
		if a, t, ok := splitArtistTitle(title); ok {
			artist, title = a, t
		} else if a, t, ok := parseSlug(base); ok {
			artist = a
			if titleFromFile {
				title = t
			}
		}
	}
	// Last resort: the artist folder name (e.g. ".../david_bowie_9864/...").
	if artist == "" {
		if a := artistFromDir(path); a != "" {
			artist = a
		}
	}
	return store.Song{
		RelPath:        rel,
		Filename:       filepath.Base(path),
		Title:          title,
		Artist:         artist,
		Album:          meta.Album,
		TempoBPM:       meta.TempoBPM,
		TimeSignatures: strings.Join(meta.TimeSignatures, " "),
		Key:            meta.Key,
		Bars:           meta.Bars,
		Format:         format,
		Category:       categoryOf(rel),
		PatternType:    patternTypeOf(rel),
		Mtime:          mtime,
		Size:           size,
	}, nil
}

// Supported reports whether path has a supported score extension.
func Supported(path string) bool {
	return supportedExt[strings.ToLower(filepath.Ext(path))]
}

// IndexFile parses and upserts a single file under the given rel_path key and
// returns its song id. Used for ad-hoc uploads, outside a full Run.
func IndexFile(st *store.Store, rel, path string) (int64, error) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	song, err := songFromMeta(rel, path, info.ModTime().Unix(), info.Size())
	if err != nil {
		return 0, err
	}
	if err := st.Upsert(song); err != nil {
		return 0, err
	}
	return st.IDByRelPath(song.RelPath)
}

// slugID matches this collection's filename slug: "artist_title-official-<id>"
// or "artist_title-<id>" (the "-official" part is optional).
var slugID = regexp.MustCompile(`^(.+?)_(.+?)(?:-official)?-\d+$`)

// parseSlug extracts artist + title from a filename slug. Tries the id-anchored
// pattern first, then a plain "artist_title" split on the first underscore.
func parseSlug(base string) (artist, title string, ok bool) {
	if m := slugID.FindStringSubmatch(base); m != nil {
		return deslug(m[1]), deslug(m[2]), true
	}
	if i := strings.Index(base, "_"); i > 0 && i < len(base)-1 {
		return deslug(base[:i]), deslug(base[i+1:]), true
	}
	return "", "", false
}

// categoryOf classifies a song by its path: files anywhere under a "_patterns"
// directory are bass/drum practice patterns, kept out of the main song library.
func categoryOf(rel string) string {
	for _, seg := range strings.Split(rel, string(filepath.Separator)) {
		if strings.EqualFold(seg, "_patterns") {
			return "pattern"
		}
	}
	return ""
}

// patternTypeOf reads the pattern type from the folder right after "_patterns"
// in the layout "_patterns/<type>/...". The type is that folder's name verbatim;
// "" when not a pattern (or no type folder, e.g. a file directly in _patterns).
func patternTypeOf(rel string) string {
	segs := strings.Split(rel, string(filepath.Separator))
	for i, seg := range segs {
		// the type must be a folder (something follows it before the file)
		if strings.EqualFold(seg, "_patterns") && i+1 < len(segs)-1 {
			return segs[i+1]
		}
	}
	return ""
}

// artistFromDir derives an artist from the parent folder name, dropping a
// trailing numeric id ("david_bowie_9864" -> "David Bowie").
func artistFromDir(path string) string {
	dir := filepath.Base(filepath.Dir(path))
	dir = regexp.MustCompile(`_\d+$`).ReplaceAllString(dir, "")
	return deslug(dir)
}

// deslug turns "david-bowie" / "david_bowie" into "David Bowie".
func deslug(s string) string {
	s = strings.ReplaceAll(s, "-", " ")
	s = strings.ReplaceAll(s, "_", " ")
	words := strings.Fields(s)
	for i, w := range words {
		r := []rune(w)
		r[0] = unicode.ToUpper(r[0])
		words[i] = string(r)
	}
	return strings.Join(words, " ")
}

// splitArtistTitle splits "Artist - Title" on the first " - ", returning ok only
// when both sides are non-empty.
func splitArtistTitle(s string) (artist, title string, ok bool) {
	i := strings.Index(s, " - ")
	if i < 0 {
		return "", "", false
	}
	artist = strings.TrimSpace(s[:i])
	title = strings.TrimSpace(s[i+3:])
	if artist == "" || title == "" {
		return "", "", false
	}
	return artist, title, true
}

func snapshot(s *Stats) Stats {
	return Stats{
		Scanned: atomic.LoadInt64(&s.Scanned),
		Indexed: atomic.LoadInt64(&s.Indexed),
		Skipped: atomic.LoadInt64(&s.Skipped),
		Errors:  atomic.LoadInt64(&s.Errors),
	}
}
