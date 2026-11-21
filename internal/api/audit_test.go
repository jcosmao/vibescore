package api

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/labstack/echo/v5"
)

// The activity log records reads, auth rejections and failed uploads, with the
// error message and uploaded file name.
func TestAuditRecordsEverything(t *testing.T) {
	s, _ := newAuthTestServer(t)
	s.root = t.TempDir()
	e := echo.New()
	s.Register(e)

	do := func(method, target, group string, body *bytes.Buffer, ctype string) {
		if body == nil {
			body = &bytes.Buffer{}
		}
		req := httptest.NewRequest(method, target, body)
		req.Header.Set("Remote-User", "max")
		req.Header.Set("Remote-Groups", group)
		if ctype != "" {
			req.Header.Set(echo.HeaderContentType, ctype)
		}
		e.ServeHTTP(httptest.NewRecorder(), req)
	}

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	w, _ := mw.CreateFormFile("file", "old.gp5")
	_, _ = w.Write([]byte("FICHIER GUITAR PRO v5.00"))
	mw.Close()

	do(http.MethodGet, "/api/songs?q=bowie", "writers", nil, "")
	do(http.MethodPost, "/api/reindex", "writers", nil, "")
	do(http.MethodPost, "/api/songs/upload", "writers", &buf, mw.FormDataContentType())

	entries, total, err := s.st.AuditLog("max", 10, 0)
	if err != nil || total != 3 {
		t.Fatalf("AuditLog: %v, total %d, want 3", err, total)
	}
	// newest first
	up, denied, read := entries[0], entries[1], entries[2]
	if read.Method != http.MethodGet || read.Path != "/api/songs?q=bowie" || read.Status != 200 {
		t.Errorf("read entry = %+v", read)
	}
	if denied.Status != 403 || denied.Error != "admin access required" {
		t.Errorf("denied entry = %+v", denied)
	}
	if up.Status != 422 || up.Detail != "old.gp5 (24 B)" || up.Error != "cannot parse file: not a GP6/GP7 (score.gpif) document" {
		t.Errorf("upload entry = %+v", up)
	}
}
