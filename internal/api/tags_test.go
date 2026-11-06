package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/labstack/echo/v5"
)

// putTags PUTs a tags body to the song's tags endpoint as the given caller and
// returns the status code and the decoded tags.
func putTags(s *Server, songID int64, user, group string, tags []string) (int, []string) {
	body, _ := json.Marshal(map[string]any{"tags": tags})
	req := httptest.NewRequest(http.MethodPut, "/", strings.NewReader(string(body)))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	c := ctxAs(s, user, group, req, rec)
	c.SetPathValues(echo.PathValues{{Name: "id", Value: strconv.FormatInt(songID, 10)}})
	err := s.putSongTags(c)
	if code := echo.StatusCode(err); code != 0 {
		return code, nil
	}
	if err != nil {
		return http.StatusInternalServerError, nil
	}
	var out struct {
		Tags []string `json:"tags"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		panic(err)
	}
	return rec.Code, out.Tags
}

// serve sends one request through the registered routes (auth middleware
// included) as user/group and returns the status code.
func serve(e *echo.Echo, method, path, user, group, body string) int {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	req.Header.Set("Remote-User", user)
	req.Header.Set("Remote-Groups", group)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	return rec.Code
}

// Tags are personal: a PUT only replaces the caller's own set and returns it.
func TestPutSongTagsPerUser(t *testing.T) {
	s, songID := newAuthTestServer(t)

	if status, tags := putTags(s, songID, "alice", "writers", []string{"acoustic", "chant"}); status != http.StatusOK || len(tags) != 2 {
		t.Fatalf("alice PUT = %d %v, want 200 [acoustic chant]", status, tags)
	}
	status, tags := putTags(s, songID, "bob", "writers", []string{"acoustic"})
	if status != http.StatusOK || len(tags) != 1 || tags[0] != "acoustic" {
		t.Fatalf("bob PUT = %d %v, want 200 [acoustic] (alice's chant is not his)", status, tags)
	}
	if got, _ := s.st.Tags(songID, "alice"); len(got) != 2 {
		t.Fatalf("bob's PUT changed alice's tags: %v", got)
	}
}

// Tagging is a personal write, like the star: read-only users may tag.
func TestReadOnlyUserCanTag(t *testing.T) {
	s, songID := newAuthTestServer(t)
	e := echo.New()
	s.Register(e)
	path := "/api/songs/" + strconv.FormatInt(songID, 10) + "/tags"
	if got := serve(e, http.MethodPut, path, "reader", "readers", `{"tags":["mine"]}`); got != http.StatusOK {
		t.Fatalf("reader PUT tags = %d, want 200", got)
	}
}

// Public share links and cache clearing are admin actions.
func TestShareAndRecacheAreAdminOnly(t *testing.T) {
	s, songID := newAuthTestServer(t)
	e := echo.New()
	s.Register(e)
	base := "/api/songs/" + strconv.FormatInt(songID, 10)
	for _, r := range []struct{ method, path string }{
		{http.MethodPost, base + "/share"},
		{http.MethodDelete, base + "/share"},
		{http.MethodPost, base + "/recache"},
	} {
		if got := serve(e, r.method, r.path, "w", "writers", ""); got != http.StatusForbidden {
			t.Errorf("writer %s %s = %d, want 403", r.method, r.path, got)
		}
		if got := serve(e, r.method, r.path, "boss", "admins", ""); got == http.StatusForbidden {
			t.Errorf("admin %s %s = 403, want allowed", r.method, r.path)
		}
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
