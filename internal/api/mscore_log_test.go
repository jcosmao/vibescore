package api

import (
	"os"
	"path/filepath"
	"testing"
)

// The cause of a failed conversion is lifted from MuseScore's log file, minus
// the boilerplate errors every run logs, the HTML markup and the server path.
func TestMscoreLogErrors(t *testing.T) {
	dir := t.TempDir()
	logs := filepath.Join(dir, "MuseScore", "MuseScore4", "logs")
	if err := os.MkdirAll(logs, 0o750); err != nil {
		t.Fatal(err)
	}
	log := `2026-11-21T19:29:32.321 | ERROR | main_thread     | CrashHandler::start | crash handler not exists, path: /opt/musescore/bin/crashpad_handler
2026-11-21T19:29:33.560 | ERROR | main_thread     | ExtensionsConfiguration::manifestConfigs | failed read config data, err: [406] An error occurred
2026-11-21T19:29:34.000 | INFO  | main_thread     | Foo::bar | fine
2026-11-21T19:29:36.332 | ERROR | main_thread     | ConverterController::convertFile | failed load notation, err: [2009] <b>Incomplete measure</b>: Full score, measure 93, staff 7. Found: 17/16. Expected: 4/4., path: /music/p/x.gpx
2026-11-21T19:29:36.414 | ERROR | main_thread     | ConsoleApp::processConverter | failed convert, error: [1320] 
`
	if err := os.WriteFile(filepath.Join(logs, "MuseScore_261121_192932.log"), []byte(log), 0o600); err != nil {
		t.Fatal(err)
	}
	want := "failed load notation, err: [2009] Incomplete measure: Full score, measure 93, staff 7. Found: 17/16. Expected: 4/4."
	if got := mscoreLogErrors(dir); got != want {
		t.Errorf("mscoreLogErrors =\n %q\nwant\n %q", got, want)
	}
	if got := mscoreLogErrors(t.TempDir()); got != "" {
		t.Errorf("no log: got %q, want empty", got)
	}
}
