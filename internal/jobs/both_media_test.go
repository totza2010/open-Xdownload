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

// The tweet timeline of an active account ends at X's cap long before its media do. A run
// that archives posts and media also walks the media timeline, so older media are saved,
// without fetching again what the tweet timeline already saved.
func TestBothModeAlsoWalksTheMediaTimeline(t *testing.T) {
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

	user := xapi.User{ID: "u1", ScreenName: "alice", Name: "Alice", MediaCount: 2}
	post := func(id, path string) parser.TweetData {
		return parser.TweetData{ID: id, Author: parser.Author{ID: "u1", ScreenName: "alice"}, Text: "post " + id,
			Media: []parser.Media{{ID: "m" + id, Type: parser.MediaPhoto, BestURL: server.URL + path}}}
	}
	recent := post("1958434892058128900", "/recent.jpg")
	old := post("1658434892058128800", "/old.jpg")
	mediaWalks := 0
	source := &stubXSource{
		walkTweets: func(_ context.Context, _ xapi.User, _ xapi.TweetTimelineOptions, save func(xapi.TweetTimelinePage) error) error {
			// The tweet timeline stops at its cap: the old post is beyond it.
			return save(xapi.TweetTimelinePage{Tweets: []parser.TweetData{recent}, HeadID: recent.ID, Complete: true})
		},
		walkMedia: func(_ context.Context, _ xapi.User, _ xapi.UserMediaTimelineOptions, save func(xapi.UserMediaTimelinePage) error) (xapi.MediaFetchStats, error) {
			mediaWalks++
			return xapi.MediaFetchStats{Requests: 1, Pages: 1}, save(xapi.UserMediaTimelinePage{Tweets: []parser.TweetData{recent, old}, Complete: true})
		},
	}
	manager := NewManager(store, parser.NewService(), NewEventBus())
	useLegacyTestDownloader(t, manager)

	job, err := store.CreateArchiveJob(ctx, storage.JobDraft{Kind: storage.JobKindUser, Input: "alice", ArchiveMode: storage.ArchiveBoth})
	if err != nil {
		t.Fatal(err)
	}
	stats, err := manager.archiveUserWithBudget(ctx, ctx, job, cfg, source, user, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if mediaWalks != 1 {
		t.Fatalf("media timeline walked %d times, want 1", mediaWalks)
	}
	if stats.Failed != 0 || stats.Downloaded != 2 {
		t.Fatalf("stats = %+v, want both files downloaded", stats)
	}
	mu.Lock()
	if hits["/old.jpg"] != 1 || hits["/recent.jpg"] != 1 {
		t.Fatalf("hits = %v, want each file fetched once", hits)
	}
	mu.Unlock()
	if _, err := store.GetTweet(ctx, old.ID); err != nil {
		t.Fatalf("old post from the media timeline was not archived: %v", err)
	}

	// Posts only (no media) does not walk the media timeline.
	textJob, err := store.CreateArchiveJob(ctx, storage.JobDraft{Kind: storage.JobKindUser, Input: "alice", ArchiveMode: storage.ArchiveTweets})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := manager.archiveUserWithBudget(ctx, ctx, textJob, cfg, source, user, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if mediaWalks != 1 {
		t.Fatalf("posts-only run walked the media timeline (%d walks)", mediaWalks)
	}
}
