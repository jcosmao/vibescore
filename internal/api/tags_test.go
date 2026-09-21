package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"
)

// putTags PUTs a tags body to the song's tags endpoint as the given caller and
// returns the decoded response and status code (via echo.HTTPError when the
// handler returns an error instead of writing a body).
func putTags(s *Server, songID int64, user, group string, tags []string) (int, struct {
	Tags []string `json:"tags"`
	Mine []string `json:"mine"`
}) {
	body, _ := json.Marshal(map[string]any{"tags": tags})
	req := httptest.NewRequest(http.MethodPut, "/", strings.NewReader(string(body)))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	c := ctxAs(s, user, group, req, rec)
	c.SetParamNames("id")
	c.SetParamValues(strconv.FormatInt(songID, 10))

	var out struct {
		Tags []string `json:"tags"`
		Mine []string `json:"mine"`
	}
	err := s.putSongTags(c)
	var he *echo.HTTPError
	if errors.As(err, &he) {
		return he.Code, out
	}
	if err != nil {
		return http.StatusInternalServerError, out
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		panic(err)
	}
	return rec.Code, out
}

func contains(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

// The owner/"mine" coupling between putSongTags (identityFromCtx(c).owner())
// and searchSongs (also identityFromCtx(c).owner()) is what drives the delete
// button in the UI. A drift between the two would hide every delete button
// for everyone, so this exercises putSongTags end to end across two callers.
func TestPutSongTagsOwnership(t *testing.T) {
	s, songID := newAuthTestServer(t)

	status, resp := putTags(s, songID, "alice", "writers", []string{"acoustic", "chant"})
	if status != http.StatusOK {
		t.Fatalf("alice PUT status = %d, want 200", status)
	}
	if !contains(resp.Tags, "acoustic") || !contains(resp.Tags, "chant") {
		t.Fatalf("alice tags = %v, want acoustic and chant", resp.Tags)
	}
	if !contains(resp.Mine, "acoustic") || !contains(resp.Mine, "chant") {
		t.Fatalf("alice mine = %v, want acoustic and chant", resp.Mine)
	}

	status, resp = putTags(s, songID, "bob", "writers", []string{"acoustic"})
	if status != http.StatusOK {
		t.Fatalf("bob PUT status = %d, want 200", status)
	}
	if !contains(resp.Tags, "chant") {
		t.Fatalf("bob's PUT deleted alice's chant tag: tags = %v", resp.Tags)
	}
	if len(resp.Mine) != 0 {
		t.Fatalf("bob mine = %v, want none (acoustic was already alice's)", resp.Mine)
	}
}

// Fix 2: over the 16-tag cap, putSongTags rejects instead of truncating (a
// truncation could silently delete a tag the caller owns but didn't list).
func TestPutSongTagsRejectsOverCap(t *testing.T) {
	s, songID := newAuthTestServer(t)

	tags := make([]string, 17)
	for i := range tags {
		tags[i] = fmt.Sprintf("t%d", i+1)
	}
	status, _ := putTags(s, songID, "bob", "writers", tags)
	if status != http.StatusBadRequest {
		t.Fatalf("17-tag PUT status = %d, want 400", status)
	}
}
