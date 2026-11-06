package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labstack/echo/v5"
)

// Renaming a soundfont renames a shared file, so it is admin-only.
func TestSoundfontRenameRequiresAdmin(t *testing.T) {
	s, _ := newAuthTestServer(t)
	e := echo.New()
	s.Register(e)

	status := func(group string) int {
		req := httptest.NewRequest(http.MethodPost, "/api/soundfont/rename", strings.NewReader(`{"from":"x.sf2","to":"y.sf2"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Remote-User", "someone")
		req.Header.Set("Remote-Groups", group)
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)
		return rec.Code
	}
	if got := status("writers"); got != http.StatusForbidden {
		t.Errorf("writer rename: status = %d, want 403", got)
	}
	// Admin gets past auth; the unknown font is then rejected by the handler.
	if got := status("admins"); got != http.StatusBadRequest {
		t.Errorf("admin rename: status = %d, want 400", got)
	}
}
