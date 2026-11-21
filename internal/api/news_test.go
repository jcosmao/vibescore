package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"vibescore/internal/store"
)

// A new backing track shows in the feed; while it is a draft only its uploader
// and the admins see it, and a deleted track drops out.
func TestNewsFeed(t *testing.T) {
	s, songID := newAuthTestServer(t)
	tid, err := s.st.AddBackingTrack(songID, "bass", "bass.mp3", "ju")
	if err != nil {
		t.Fatalf("AddBackingTrack: %v", err)
	}
	if err := s.st.AddNews(100, "ju", store.NewsBacking, songID, tid, "bass"); err != nil {
		t.Fatalf("AddNews: %v", err)
	}
	if err := s.st.AddNews(101, "max", store.NewsSong, songID, songID, "a.gpx"); err != nil {
		t.Fatalf("AddNews: %v", err)
	}

	feed := func(user, group string) []store.NewsItem {
		rec := httptest.NewRecorder()
		c := ctxAs(s, user, group, httptest.NewRequest(http.MethodGet, "/api/news", nil), rec)
		if err := s.getNews(c); err != nil {
			t.Fatalf("getNews: %v", err)
		}
		var items []store.NewsItem
		if err := json.Unmarshal(rec.Body.Bytes(), &items); err != nil {
			t.Fatalf("decode: %v", err)
		}
		return items
	}

	if got := feed("ju", "writers"); len(got) != 2 || got[0].Kind != store.NewsSong || got[0].Title != "A" || got[1].Label != "bass" {
		t.Errorf("uploader feed = %+v", got)
	}
	if got := feed("boss", "admins"); len(got) != 2 {
		t.Errorf("admin feed = %+v, want 2 items", got)
	}
	if got := feed("other", "readers"); len(got) != 1 || got[0].Kind != store.NewsSong {
		t.Errorf("reader feed = %+v, want the score only (draft track hidden)", got)
	}
	if _, err := s.st.PublishBackingTracks(songID); err != nil {
		t.Fatalf("PublishBackingTracks: %v", err)
	}
	if got := feed("other", "readers"); len(got) != 2 {
		t.Errorf("reader feed after publish = %+v, want 2 items", got)
	}
	if err := s.st.DeleteBackingTrack(tid); err != nil {
		t.Fatalf("DeleteBackingTrack: %v", err)
	}
	if got := feed("ju", "writers"); len(got) != 1 {
		t.Errorf("feed after delete = %+v, want 1 item", got)
	}
}
