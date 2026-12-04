package jobs

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"

	"github.com/chenbin3625/open-Xdownload/internal/config"
	"github.com/chenbin3625/open-Xdownload/internal/parser"
	"github.com/chenbin3625/open-Xdownload/internal/storage"
	"github.com/chenbin3625/open-Xdownload/internal/xapi"
)

// A post or a file the user deleted and ignored is not downloaded again by a later run,
// and the preview shows the stored copies of what is still there.
func TestIgnoredPostsAndMediaAreSkippedByLaterRuns(t *testing.T) {
	store, err := storage.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	useLegacyStorage(t, store)

	ctx := context.Background()
	cfg := config.AppConfig{DownloadDir: t.TempDir(), StorageType: config.StorageLocal}
	var mu sync.Mutex
	hits := map[string]int{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits[r.URL.Path]++
		mu.Unlock()
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("jpeg bytes " + r.URL.Path))
	}))
	defer server.Close()

	user := xapi.User{ID: "u1", ScreenName: "alice", Name: "Alice"}
	if _, err := store.UpsertUser(ctx, storageUser(user)); err != nil {
		t.Fatal(err)
	}
	manager := NewManager(store, parser.NewService(), NewEventBus())
	useLegacyTestDownloader(t, manager)
	entity, dir, err := manager.ensureUserEntity(ctx, cfg, user)
	if err != nil {
		t.Fatal(err)
	}
	post := func(id, path string) parser.TweetData {
		return parser.TweetData{ID: id, Author: parser.Author{ID: "u1", ScreenName: "alice"}, Text: "post " + id,
			Media: []parser.Media{{ID: "m" + id, Type: parser.MediaPhoto, BestURL: server.URL + path}}}
	}
	tweets := []parser.TweetData{post("1958434892058128801", "/a.jpg"), post("1958434892058128802", "/b.jpg"), post("1958434892058128803", "/c.jpg")}
	run := func() archiveStats {
		t.Helper()
		job, err := store.CreateArchiveJob(ctx, storage.JobDraft{Kind: storage.JobKindUser, Input: "alice", ArchiveMode: storage.ArchiveBoth})
		if err != nil {
			t.Fatal(err)
		}
		stats, err := manager.archiveTweetsBatch(ctx, ctx, job, cfg, user, entity, dir, tweets, nil)
		if err != nil {
			t.Fatal(err)
		}
		return stats
	}
	if stats := run(); stats.Downloaded != 3 {
		t.Fatalf("first run = %+v, want 3 downloaded", stats)
	}
	files, err := store.SavedMediaDownloads(ctx, []string{server.URL + "/a.jpg", server.URL + "/b.jpg", server.URL + "/c.jpg"})
	if err != nil || len(files) != 3 {
		t.Fatalf("saved = %v (err=%v)", files, err)
	}

	// The whole first post, and the file of the second, are deleted and ignored.
	if n, err := store.IgnoreTweets(ctx, []string{tweets[0].ID}); err != nil || n != 1 {
		t.Fatalf("ignore post = %d, %v", n, err)
	}
	if _, err := store.DeleteTweets(ctx, []string{tweets[0].ID}, true); err != nil {
		t.Fatal(err)
	}
	if n, err := store.IgnoreDownloads(ctx, []int64{files[server.URL+"/b.jpg"]}); err != nil || n != 1 {
		t.Fatalf("ignore media = %d, %v", n, err)
	}
	if _, err := store.DeleteDownloads(ctx, []int64{files[server.URL+"/b.jpg"]}, true); err != nil {
		t.Fatal(err)
	}

	stats := run()
	if stats.Failed != 0 || stats.Downloaded != 0 || stats.Tweets != 2 {
		t.Fatalf("second run = %+v, want the ignored post left out and nothing downloaded", stats)
	}
	mu.Lock()
	if hits["/a.jpg"] != 1 || hits["/b.jpg"] != 1 {
		t.Fatalf("hits = %v, want ignored media fetched only by the first run", hits)
	}
	mu.Unlock()
	if _, err := store.GetTweet(ctx, tweets[0].ID); err == nil {
		t.Fatal("ignored post was archived again")
	}
	if second, err := store.GetTweet(ctx, tweets[1].ID); err != nil || second.MediaStatus != "completed" {
		t.Fatalf("post with ignored media = %q (err=%v), want completed", second.MediaStatus, err)
	}

	items, err := store.ListIgnored(ctx)
	if err != nil || len(items) != 2 {
		t.Fatalf("ignore list = %+v (err=%v), want 2 entries", items, err)
	}
	for _, item := range items {
		if item.ScreenName != "alice" || item.Text == "" {
			t.Fatalf("entry %+v lacks the author or text", item)
		}
	}

	described, err := manager.describePreviewPosts(ctx, tweets, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !described[0].Ignored || len(described[1].IgnoredMedia) != 1 || described[2].Ignored {
		t.Fatalf("preview ignore flags = %v %v %v", described[0].Ignored, described[1].IgnoredMedia, described[2].Ignored)
	}
	if id := described[2].LocalMedia["m"+tweets[2].ID]; id == 0 || id != files[server.URL+"/c.jpg"] {
		t.Fatalf("local media = %v, want the stored file %d", described[2].LocalMedia, files[server.URL+"/c.jpg"])
	}
	if described[1].LocalMedia != nil {
		t.Fatalf("deleted file still offered as local: %v", described[1].LocalMedia)
	}

	// Taken off the list, the post is downloaded again.
	if err := store.Unignore(ctx, storage.IgnoredTweet, tweets[0].ID); err != nil {
		t.Fatal(err)
	}
	if stats := run(); stats.Downloaded != 1 {
		t.Fatalf("after unignore = %+v, want the post downloaded again", stats)
	}
}
