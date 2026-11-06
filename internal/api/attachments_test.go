package api

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/labstack/echo/v5"
)

// uploadAs posts one file to the song's attachments as user/group through the
// registered routes and returns the recorder.
func uploadAs(e *echo.Echo, songID int64, user, group, filename string, content []byte) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", filename)
	_, _ = fw.Write(content)
	_ = mw.Close()
	req := httptest.NewRequest(http.MethodPost, "/api/songs/"+strconv.FormatInt(songID, 10)+"/attachments", &buf)
	req.Header.Set(echo.HeaderContentType, mw.FormDataContentType())
	req.Header.Set("Remote-User", user)
	req.Header.Set("Remote-Groups", group)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	return rec
}

func get(e *echo.Echo, path, user, group string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if user != "" {
		req.Header.Set("Remote-User", user)
		req.Header.Set("Remote-Groups", group)
	}
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	return rec
}

func TestAttachmentsLifecycle(t *testing.T) {
	s, songID := newAuthTestServer(t)
	e := echo.New()
	s.Register(e)
	base := "/api/songs/" + strconv.FormatInt(songID, 10) + "/attachments/"

	// A read-only user may add a file, like a video memo.
	rec := uploadAs(e, songID, "reader", "readers", "Score.pdf", []byte("%PDF-1.4 test"))
	if rec.Code != http.StatusOK {
		t.Fatalf("reader upload = %d %s, want 200", rec.Code, rec.Body.String())
	}
	var a struct {
		ID      int64  `json:"id"`
		Name    string `json:"name"`
		AddedBy string `json:"added_by"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &a)
	if a.Name != "Score" || a.AddedBy != "reader" {
		t.Fatalf("uploaded = %+v, want name Score by reader", a)
	}
	file := base + strconv.FormatInt(a.ID, 10) + "/file"

	// Scriptable formats are refused: files are served from the app's origin.
	for _, bad := range []string{"x.html", "x.svg", "x.js", "noext"} {
		if rec := uploadAs(e, songID, "reader", "readers", bad, []byte("<script>alert(1)</script>")); rec.Code != http.StatusBadRequest {
			t.Errorf("upload %s = %d, want 400", bad, rec.Code)
		}
	}

	// Served with the type of its extension.
	if rec := get(e, file, "w", "writers"); rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/pdf" {
		t.Fatalf("GET file = %d %q, want 200 application/pdf", rec.Code, rec.Header().Get("Content-Type"))
	}
	// Only under its own song.
	if rec := get(e, "/api/songs/999/attachments/"+strconv.FormatInt(a.ID, 10)+"/file", "w", "writers"); rec.Code != http.StatusNotFound {
		t.Errorf("GET under another song = %d, want 404", rec.Code)
	}

	// Public share: readable by token, only for the shared song.
	if err := s.st.SetShareToken(songID, "tok123"); err != nil {
		t.Fatalf("SetShareToken: %v", err)
	}
	if rec := get(e, "/api/public/song/tok123/attachments/"+strconv.FormatInt(a.ID, 10)+"/file", "", ""); rec.Code != http.StatusOK {
		t.Errorf("public GET = %d, want 200", rec.Code)
	}
	if rec := get(e, "/api/public/song/nope/attachments/"+strconv.FormatInt(a.ID, 10)+"/file", "", ""); rec.Code != http.StatusNotFound {
		t.Errorf("public GET bad token = %d, want 404", rec.Code)
	}

	// Rename / delete: someone else is refused, the uploader is allowed.
	item := base + strconv.FormatInt(a.ID, 10)
	if got := serve(e, http.MethodPatch, item, "other", "writers", `{"name":"x"}`); got != http.StatusForbidden {
		t.Errorf("other rename = %d, want 403", got)
	}
	if got := serve(e, http.MethodDelete, item, "other", "writers", ""); got != http.StatusForbidden {
		t.Errorf("other delete = %d, want 403", got)
	}
	if got := serve(e, http.MethodPatch, item, "reader", "readers", `{"name":"Lead sheet"}`); got != http.StatusNoContent {
		t.Errorf("uploader rename = %d, want 204", got)
	}
	if got := serve(e, http.MethodDelete, item, "reader", "readers", ""); got != http.StatusNoContent {
		t.Errorf("uploader delete = %d, want 204", got)
	}
	if rec := get(e, file, "w", "writers"); rec.Code != http.StatusNotFound {
		t.Errorf("GET after delete = %d, want 404", rec.Code)
	}

	// An admin may delete anyone's file.
	rec = uploadAs(e, songID, "reader", "readers", "photo.JPG", []byte{0xff, 0xd8, 0xff})
	_ = json.Unmarshal(rec.Body.Bytes(), &a)
	if got := serve(e, http.MethodDelete, base+strconv.FormatInt(a.ID, 10), "boss", "admins", ""); got != http.StatusNoContent {
		t.Errorf("admin delete = %d, want 204", got)
	}
}
