package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/labstack/echo/v5"
)

// call sends one request through the registered routes as user/group and
// returns the status code and the decoded JSON body.
func call(e *echo.Echo, method, path, user, group, body string) (int, map[string]any) {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	req.Header.Set("Remote-User", user)
	req.Header.Set("Remote-Groups", group)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

// songSharedTags returns the shared tags user sees on the first listed song,
// optionally filtered by ?stag.
func listed(e *echo.Echo, user, query string) []any {
	_, out := call(e, http.MethodGet, "/api/songs"+query, user, "writers", "")
	songs, _ := out["songs"].([]any)
	return songs
}

func TestTagSharing(t *testing.T) {
	s, songID := newAuthTestServer(t)
	e := echo.New()
	s.Register(e)
	song := "/api/songs/" + strconv.FormatInt(songID, 10)
	for _, u := range []string{"alice", "bob", "carol", "dave"} {
		call(e, http.MethodGet, "/api/me", u, "writers", "") // sign in: become a known user
	}

	// alice tags the song and shares the tag with bob.
	call(e, http.MethodPut, song+"/tags", "alice", "writers", `{"tags":["live"]}`)
	if code, _ := call(e, http.MethodPut, "/api/tag-shares", "alice", "writers",
		`{"tag":"live","shares":[{"kind":"user","target":"bob"},{"kind":"user","target":"nobody"}]}`); code != http.StatusOK {
		t.Fatalf("share: got %d", code)
	}
	_, out := call(e, http.MethodGet, "/api/tag-shares?tag=live", "alice", "writers", "")
	if shares, _ := out["shares"].([]any); len(shares) != 1 {
		t.Fatalf("unknown user must be dropped, got shares %v", out["shares"])
	}

	// bob sees it on the song and can filter by it; carol sees nothing.
	if got := listed(e, "bob", "?stag=alice:live"); len(got) != 1 {
		t.Fatalf("bob filtering by the shared tag: got %d songs", len(got))
	}
	if st, _ := listed(e, "bob", "")[0].(map[string]any)["shared_tags"].([]any); len(st) != 1 {
		t.Fatalf("bob should see 1 shared tag on the song, got %v", st)
	}
	if got := listed(e, "carol", "?stag=alice:live"); len(got) != 0 {
		t.Fatalf("carol must not reach a tag that is not shared with her, got %d songs", len(got))
	}
	if code, _ := call(e, http.MethodPut, song+"/shared-tags", "carol", "writers", `{"owner":"alice","tag":"live","on":false}`); code != http.StatusForbidden {
		t.Fatalf("carol editing alice's tag: got %d, want 403", code)
	}

	// only whoever put the tag on the song takes it off: bob cannot undo alice's.
	if code, _ := call(e, http.MethodPut, song+"/shared-tags", "bob", "writers", `{"owner":"alice","tag":"live","on":false}`); code != http.StatusForbidden {
		t.Fatalf("bob removing alice's tagging: got %d, want 403", code)
	}
	call(e, http.MethodPut, song+"/tags", "alice", "writers", `{"tags":[]}`)
	// bob tags it; alice, the tag's owner, cannot take bob's tagging off either.
	_, out = call(e, http.MethodPut, song+"/shared-tags", "bob", "writers", `{"owner":"alice","tag":"live","on":true}`)
	if st, _ := out["shared_tags"].([]any); len(st) != 1 || st[0].(map[string]any)["by"] != "bob" {
		t.Fatalf("bob's tagging should be marked as his, got %v", out["shared_tags"])
	}
	_, out = call(e, http.MethodPut, song+"/tags", "alice", "writers", `{"tags":[]}`)
	if tags, _ := out["tags"].([]any); len(tags) != 1 {
		t.Fatalf("alice must not drop bob's tagging, got tags %v", out["tags"])
	}
	// (the song detail needs --root; the library listing carries the same fields)
	row := listed(e, "alice", "")[0].(map[string]any)
	if by, _ := row["tags_by"].(map[string]any); by["live"] != "bob" {
		t.Fatalf("alice should see who put the tag, got tags_by %v", row["tags_by"])
	}
	if code, _ := call(e, http.MethodPut, song+"/shared-tags", "bob", "writers", `{"owner":"alice","tag":"live","on":false}`); code != http.StatusOK {
		t.Fatalf("bob removing his own tagging: got %d", code)
	}
	if tags, _ := listed(e, "alice", "")[0].(map[string]any)["tags"].([]any); len(tags) != 0 {
		t.Fatalf("alice's tag should be off the song, got %v", tags)
	}
	// the emptied tag is still listed for both sides
	_, out = call(e, http.MethodGet, "/api/facets", "bob", "writers", "")
	if st, _ := out["shared_tags"].([]any); len(st) != 1 {
		t.Fatalf("bob's facets should still list the shared tag, got %v", out["shared_tags"])
	}
	call(e, http.MethodPut, song+"/shared-tags", "bob", "writers", `{"owner":"alice","tag":"live","on":true}`)

	// groups: alice's group with carol; sharing with it reaches carol, not dave.
	code, out := call(e, http.MethodPost, "/api/groups", "alice", "writers", `{"name":"band","members":["carol","alice","ghost"]}`)
	if members, _ := out["members"].([]any); code != http.StatusOK || len(members) != 1 {
		t.Fatalf("create group: got %d, members %v", code, out["members"])
	}
	gid := strconv.Itoa(int(out["id"].(float64)))
	if code, _ := call(e, http.MethodPut, "/api/groups/"+gid, "carol", "writers", `{"name":"mine","members":[]}`); code != http.StatusForbidden {
		t.Fatalf("a member renaming the group: got %d, want 403", code)
	}
	if code, _ := call(e, http.MethodPut, "/api/tag-shares", "dave", "writers",
		`{"tag":"x","shares":[{"kind":"group","target":"`+gid+`"}]}`); code != http.StatusForbidden {
		t.Fatalf("an outsider sharing with the group: got %d, want 403", code)
	}
	call(e, http.MethodPut, "/api/tag-shares", "alice", "writers", `{"tag":"live","shares":[{"kind":"group","target":"`+gid+`"}]}`)
	if got := listed(e, "carol", "?stag=alice:live"); len(got) != 1 {
		t.Fatalf("carol, a group member, should reach the tag: got %d songs", len(got))
	}
	if got := listed(e, "bob", "?stag=alice:live"); len(got) != 0 {
		t.Fatalf("bob lost his direct share and is not in the group: got %d songs", len(got))
	}
	// deleting the group drops the share
	if code, _ := call(e, http.MethodDelete, "/api/groups/"+gid, "alice", "writers", ""); code != http.StatusNoContent {
		t.Fatalf("delete group: got %d", code)
	}
	if got := listed(e, "carol", "?stag=alice:live"); len(got) != 0 {
		t.Fatalf("the share must die with the group: got %d songs", len(got))
	}

	// read-only callers cannot share or manage groups
	if code, _ := call(e, http.MethodPost, "/api/groups", "ro", "readers", `{"name":"g","members":[]}`); code != http.StatusForbidden {
		t.Fatalf("read-only creating a group: got %d, want 403", code)
	}
}
