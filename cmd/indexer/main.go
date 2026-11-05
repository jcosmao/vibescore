// Command indexer scans a directory tree of Guitar Pro files and builds/updates
// the SQLite search index.
//
//	indexer --root ~/nas.lan/guitare/GuitarPro --db vibescore.db [--workers N] [--full]
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"vibescore/internal/index"
	"vibescore/internal/store"
)

func main() {
	root := flag.String("root", "", "root directory of Guitar Pro files (required)")
	dbPath := flag.String("db", "vibescore.db", "path to the SQLite index database")
	workers := flag.Int("workers", 8, "number of parsing workers")
	full := flag.Bool("full", false, "reindex every file, even if unchanged")
	clearCache := flag.Bool("clearcache", false, "drop cached song JSON and exit (no reindex)")
	// Must match the server's: without it the UI-uploaded songs are not walked
	// and Prune deletes them, with their annotations, tracks and videos.
	uploadsDir := flag.String("uploads-dir", os.Getenv("UPLOADS_DIR"), "writable dir holding UI-uploaded scores, as given to the server (default: <root>/_uploads)")
	flag.Parse()

	if !*clearCache && *root == "" {
		fmt.Fprintln(os.Stderr, "error: --root is required")
		flag.Usage()
		os.Exit(2)
	}

	st, err := store.Open(*dbPath)
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	defer st.Close()

	if *clearCache {
		if err := st.ClearCaches(); err != nil {
			log.Fatalf("clear cache: %v", err)
		}
		fmt.Println("song JSON caches cleared")
		return
	}

	start := time.Now()
	var lastPrint int64
	var errMu sync.Mutex
	var failures []string
	stats, err := index.Run(st, index.Options{
		Root:       *root,
		UploadsDir: *uploadsDir,
		Workers:    *workers,
		Full:       *full,
		OnError: func(path string, e error) {
			errMu.Lock()
			failures = append(failures, fmt.Sprintf("%s: %v", path, e))
			errMu.Unlock()
		},
		Progress: func(s index.Stats, _ string) {
			// Throttle progress output to a few times per second.
			now := time.Now().UnixMilli()
			if now-atomic.LoadInt64(&lastPrint) < 250 {
				return
			}
			atomic.StoreInt64(&lastPrint, now)
			fmt.Printf("\r  scanned %d  indexed %d  skipped %d  errors %d",
				s.Scanned, s.Indexed, s.Skipped, s.Errors)
		},
	})
	fmt.Printf("\r  scanned %d  indexed %d  skipped %d  errors %d\n",
		stats.Scanned, stats.Indexed, stats.Skipped, stats.Errors)
	if err != nil {
		log.Printf("walk warning: %v", err)
	}
	if len(failures) > 0 {
		sort.Strings(failures)
		fmt.Fprintf(os.Stderr, "\n%d file(s) failed:\n", len(failures))
		for _, f := range failures {
			fmt.Fprintf(os.Stderr, "  %s\n", f)
		}
	}
	fmt.Printf("done in %s\n", time.Since(start).Round(time.Millisecond))
}
