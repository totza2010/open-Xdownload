package jobs

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/chenbin3625/open-Xdownload/internal/config"
	"github.com/chenbin3625/open-Xdownload/internal/parser"
	"github.com/chenbin3625/open-Xdownload/internal/storage"
	"github.com/chenbin3625/open-Xdownload/internal/xapi"
)

// Likes, bookmarks and search archive without a user folder record. A file that fails
// there must be counted, not end the whole run on the retry queue's foreign key.
func TestFailedDownloadWithoutUserEntityDoesNotAbortTheRun(t *testing.T) {
	store, err := storage.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	useLegacyStorage(t, store)

	ctx := context.Background()
	cfg := config.AppConfig{DownloadDir: t.TempDir(), StorageType: config.StorageLocal}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/gone.mp4" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("jpeg bytes"))
	}))
	defer server.Close()

	manager := NewManager(store, parser.NewService(), NewEventBus())
	useLegacyTestDownloader(t, manager)
	job, err := store.CreateArchiveJob(ctx, storage.JobDraft{Kind: storage.JobKindLikes, Input: "self", ArchiveMode: storage.ArchiveBoth})
	if err != nil {
		t.Fatal(err)
	}
	post := func(id, path string, kind parser.MediaType) parser.TweetData {
		return parser.TweetData{ID: id, Author: parser.Author{ID: "u" + id, ScreenName: "author" + id}, Text: "liked " + id,
			Media: []parser.Media{{ID: "m" + id, Type: kind, BestURL: server.URL + path}}}
	}
	tweets := []parser.TweetData{post("1958434892058128801", "/gone.mp4", parser.MediaVideo), post("1958434892058128802", "/ok.jpg", parser.MediaPhoto)}
	stats, err := manager.archiveTweetsBatch(ctx, ctx, job, cfg, xapi.User{ScreenName: "点赞归档"}, storage.UserEntity{}, cfg.DownloadDir, tweets, nil)
	if err != nil {
		t.Fatalf("run ended on a failed file: %v", err)
	}
	if stats.Failed != 1 || stats.Downloaded != 1 {
		t.Fatalf("stats = %+v, want one failed and one downloaded", stats)
	}
}
