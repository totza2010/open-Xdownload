package jobs

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chenbin3625/open-Xdownload/internal/config"
	"github.com/chenbin3625/open-Xdownload/internal/parser"
	"github.com/chenbin3625/open-Xdownload/internal/storage"
	"github.com/chenbin3625/open-Xdownload/internal/xapi"
)

// listSource serves fixed pages of liked posts; the cursor is the page number.
type listSource struct {
	xapi.ExtendedSource
	pages   [][]parser.TweetData
	fetched []string
	err     error
}

func (s *listSource) WalkLikes(_ context.Context, _ xapi.User, options xapi.TweetTimelineOptions, save func(xapi.TweetTimelinePage) error) error {
	// Like X, a cursor points after a post, so it survives posts added on top.
	index := 0
	if options.Cursor != "" {
		for position, page := range s.pages {
			if len(page) > 0 && page[len(page)-1].ID == options.Cursor {
				index = position + 1
			}
		}
	}
	for ; index < len(s.pages); index++ {
		if s.err != nil {
			return s.err
		}
		s.fetched = append(s.fetched, fmt.Sprint(index))
		cursor := ""
		if len(s.pages[index]) > 0 {
			cursor = s.pages[index][len(s.pages[index])-1].ID
		}
		page := xapi.TweetTimelinePage{Tweets: []parser.TweetData{}, Cursor: cursor, HeadID: "900", Complete: index == len(s.pages)-1}
		for _, tweet := range s.pages[index] {
			if options.StopID == "" || xapi.TweetIDNewerThan(tweet.ID, options.StopID) {
				page.Tweets = append(page.Tweets, tweet)
			}
		}
		if err := save(page); err != nil {
			return err
		}
	}
	return nil
}

func previewTweet(id string) parser.TweetData {
	return parser.TweetData{ID: id, Text: "post " + id, CreatedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		Author: parser.Author{ID: "1", ScreenName: "alice", Name: "Alice"}}
}

func previewManager(t *testing.T, source xapi.Source) (*Manager, *storage.Store) {
	t.Helper()
	store, err := storage.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	manager := NewManager(store, parser.NewService(), nil)
	manager.SetXSourceFactory(func(context.Context, config.AppConfig) (xapi.Source, error) { return source, nil })
	return manager, store
}

func TestPreviewLoadsOnePageAtATimeAndQueuesSelection(t *testing.T) {
	ctx := context.Background()
	source := &listSource{pages: [][]parser.TweetData{{previewTweet("10"), previewTweet("9")}, {previewTweet("9"), previewTweet("8")}}}
	manager, store := previewManager(t, source)

	page, err := manager.StartPreview(ctx, PreviewLikes, "")
	if err != nil || len(page.Items) != 2 || page.Complete || page.ID == "" {
		t.Fatalf("first page = %+v, %v", page, err)
	}
	if len(source.fetched) != 1 {
		t.Fatalf("fetched pages %v, want only the first", source.fetched)
	}
	more, err := manager.MorePreview(ctx, page.ID)
	if err != nil || len(more.Items) != 1 || more.Items[0].ID != "8" || !more.Complete {
		t.Fatalf("second page = %+v, %v (a repeated post must not be listed twice)", more, err)
	}
	if jobs, _ := store.ListJobs(ctx, 10); len(jobs) != 0 {
		t.Fatalf("previewing must not create jobs: %+v", jobs)
	}
	if _, err := manager.DownloadPreview(ctx, page.ID, []string{"unknown"}, storage.ArchiveTweets); err == nil {
		t.Fatal("unknown posts must not create a job")
	}

	job, err := manager.DownloadPreview(ctx, page.ID, []string{"8", "10", "8"}, storage.ArchiveTweets)
	if err != nil {
		t.Fatal(err)
	}
	status, err := manager.PreviewStatus(ctx, page.ID)
	if err != nil || len(status.Jobs) != 1 || len(status.Posts) != 2 || status.Posts[0].State != PostQueued {
		t.Fatalf("status before the job ran = %+v, %v", status, err)
	}
	manager.process(ctx, ctx, job)
	status, err = manager.PreviewStatus(ctx, page.ID)
	if err != nil || status.Jobs[0].Done != 2 || status.Posts[0].State != PostDone || !status.Posts[0].Archived {
		t.Fatalf("status after the job ran = %+v, %v", status, err)
	}
	done, err := store.GetJob(ctx, job.ID)
	if err != nil || done.Status != storage.JobCompleted {
		t.Fatalf("job = %+v, %v", done, err)
	}
	archived, err := store.ArchivedTweetIDs(ctx, []string{"8", "9", "10"})
	if err != nil || !archived["8"] || !archived["10"] || archived["9"] {
		t.Fatalf("archived = %v, want only the selected posts (%v)", archived, err)
	}
	again, err := manager.StartPreview(ctx, PreviewLikes, "")
	if err != nil || !again.Items[0].Archived || again.Items[1].Archived {
		t.Fatalf("archived marks = %+v, %v", again.Items, err)
	}

	retried, err := store.RetryJob(ctx, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if posts, err := store.SelectedPosts(retried.Input); err != nil || len(posts) != 2 {
		t.Fatalf("a retried job must keep its selection: %v, %v", posts, err)
	}
}

func TestPostState(t *testing.T) {
	for _, test := range []struct {
		job     storage.JobStatus
		media   string
		reached bool
		want    string
	}{
		{storage.JobPending, "", false, PostQueued},
		{storage.JobDownloading, "", false, PostQueued},
		{storage.JobDownloading, "pending", true, PostDownloading},
		{storage.JobPending, "pending", true, PostQueued},
		{storage.JobDownloading, "completed", true, PostDone},
		{storage.JobCanceled, "completed", true, PostDone},
		{storage.JobCanceled, "", false, PostCanceled},
		{storage.JobCompletedWithErrors, "partial", true, PostFailed},
		{storage.JobFailed, "", false, PostFailed},
	} {
		if got := postState(storage.Job{Status: test.job}, test.media, test.reached); got != test.want {
			t.Errorf("postState(%s, %q, %v) = %s, want %s", test.job, test.media, test.reached, got, test.want)
		}
	}
}

func TestSelectedPostsIgnoreArchiveFilters(t *testing.T) {
	ctx := context.Background()
	manager, store := previewManager(t, &listSource{})
	cfg, err := store.GetConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ArchiveFilter = &config.ArchiveFilter{SinceDate: "2026-06-01"}
	if _, err := store.UpdateConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	job, err := store.CreateSelectedPostsJob(ctx, "likes #1", storage.ArchiveTweets, []parser.TweetData{previewTweet("5")})
	if err != nil {
		t.Fatal(err)
	}
	manager.process(ctx, ctx, job)
	if archived, _ := store.ArchivedTweetIDs(ctx, []string{"5"}); !archived["5"] {
		t.Fatal("an explicitly selected post was dropped by the archive filter")
	}
}

func TestPreviewReportsSourceErrorsAndExpiry(t *testing.T) {
	manager, _ := previewManager(t, &listSource{pages: [][]parser.TweetData{{}}, err: errors.New("boom")})
	var userFacing *storage.UserFacingError
	if _, err := manager.StartPreview(context.Background(), PreviewLikes, ""); !errors.As(err, &userFacing) || userFacing.Message != "boom" {
		t.Fatalf("error = %v, want a user-facing message", err)
	}
	if _, err := manager.MorePreview(context.Background(), "missing"); !errors.As(err, &userFacing) || userFacing.Status != 404 {
		t.Fatalf("error = %v, want 404 for an expired preview", err)
	}
}

// An older post liked after the last run sits on top of the list; it must not be
// mistaken for already archived content just because its ID is lower.
func TestIncrementalLikesKeepOlderPostsLikedLater(t *testing.T) {
	ctx := context.Background()
	source := &listSource{pages: [][]parser.TweetData{{previewTweet("90")}, {previewTweet("80")}, {previewTweet("70")}, {previewTweet("60")}}}
	manager, store := previewManager(t, source)
	cfg, _ := store.GetConfig(ctx)
	cfg.IncrementalArchive = true
	if _, err := store.UpdateConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	run := func() storage.Job {
		job, err := store.CreateArchiveJob(ctx, storage.JobDraft{Kind: storage.JobKindLikes, Input: "self", ArchiveMode: storage.ArchiveTweets})
		if err != nil {
			t.Fatal(err)
		}
		manager.process(ctx, ctx, job)
		done, _ := store.GetJob(ctx, job.ID)
		if done.Status != storage.JobCompleted {
			t.Fatalf("job = %+v", done)
		}
		return done
	}
	run()
	source.pages = append([][]parser.TweetData{{previewTweet("5")}}, source.pages...)
	source.fetched = nil
	run()
	if archived, _ := store.ArchivedTweetIDs(ctx, []string{"5"}); !archived["5"] {
		t.Fatal("an older post liked later was skipped")
	}
	if got := len(source.fetched); got != 1+savedListKnownPages {
		t.Fatalf("fetched %d pages, want to stop after %d known ones", got, savedListKnownPages)
	}
}

func TestSinceStopIDMarksStartDate(t *testing.T) {
	job := storage.Job{Filter: &config.ArchiveFilter{SinceDate: "2026-11-30"}}
	stop := sinceStopID(config.AppConfig{}, job)
	at := func(ts time.Time) string { return fmt.Sprint((ts.UnixMilli() - 1288834974657) << 22) }
	day := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	if !newerTweetID(at(day.Add(time.Minute)), stop) || newerTweetID(at(day.Add(-time.Minute)), stop) {
		t.Fatalf("stop id %s does not separate the start date", stop)
	}
	if newerStopID("", stop) != stop || newerStopID("99", stop) != stop || newerStopID(at(day.Add(time.Hour)), stop) == stop {
		t.Fatal("the newer boundary must win")
	}
	if sinceStopID(config.AppConfig{}, storage.Job{}) != "" {
		t.Fatal("no start date means no boundary")
	}
}

// listOf builds liked posts with descending IDs, the order X lists them in.
func listOf(ids ...string) []parser.TweetData {
	posts := make([]parser.TweetData, 0, len(ids))
	for _, id := range ids {
		posts = append(posts, previewTweet(id))
	}
	return posts
}

func previewIDs(items []PreviewPost) []string {
	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.ID)
	}
	return ids
}

func TestSavedPreviewRefreshesTheTopAndKeepsWhatLeftX(t *testing.T) {
	ctx := context.Background()
	source := &listSource{pages: [][]parser.TweetData{listOf("90", "80"), listOf("70", "60"), listOf("50")}}
	manager, _ := previewManager(t, source)

	first, err := manager.StartPreview(ctx, PreviewLikes, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := manager.MorePreview(ctx, first.ID); err != nil {
		t.Fatal(err)
	}

	// Back later: two new likes on top, nothing fetched beyond the known part.
	source.pages = [][]parser.TweetData{listOf("95", "40"), listOf("90", "80"), listOf("70", "60"), listOf("50")}
	source.fetched = nil
	again, err := manager.StartPreview(ctx, PreviewLikes, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := previewIDs(again.Items); !again.Replace || again.SavedAt == nil || again.NewCount != 2 || strings.Join(got, ",") != "95,40,90,80,70,60" {
		t.Fatalf("saved list = %v (new %d, replace %v)", got, again.NewCount, again.Replace)
	}
	if len(source.fetched) != 3 {
		t.Fatalf("refresh fetched pages %v, want to stop after two known pages", source.fetched)
	}
	// Loading more continues below the saved part instead of starting over.
	more, err := manager.MorePreview(ctx, again.ID)
	if err != nil || strings.Join(previewIDs(more.Items), ",") != "50" {
		t.Fatalf("more = %v, %v", previewIDs(more.Items), err)
	}

	// 80 was unliked (or deleted): a full check keeps it, marked as gone; 85 is new mid-list.
	source.pages = [][]parser.TweetData{listOf("95", "40"), listOf("90", "85"), listOf("70", "60"), listOf("50")}
	if err := manager.RecheckPreview(again.ID); err != nil {
		t.Fatal(err)
	}
	var last PreviewPage
	for !last.Complete {
		if last, err = manager.MorePreview(ctx, again.ID); err != nil {
			t.Fatal(err)
		}
	}
	if !last.Replace || strings.Join(previewIDs(last.Items), ",") != "95,40,90,85,80,70,60,50" {
		t.Fatalf("after the check = %v", previewIDs(last.Items))
	}
	for _, item := range last.Items {
		if (item.GoneAt != nil) != (item.ID == "80") {
			t.Fatalf("post %s gone = %v", item.ID, item.GoneAt)
		}
	}

	if again.ID != first.ID {
		t.Fatal("an open list must be reused rather than loaded twice")
	}

	// After a restart the list comes from its file. Offline it still shows, with the
	// reason the refresh failed.
	restarted := NewManager(manager.store, parser.NewService(), nil)
	restarted.SetXSourceFactory(func(context.Context, config.AppConfig) (xapi.Source, error) { return source, nil })
	source.err = errors.New("network down")
	offline, err := restarted.StartPreview(ctx, PreviewLikes, "")
	if err != nil || len(offline.Items) != 8 || offline.RefreshError != "network down" || offline.Items[4].GoneAt == nil {
		t.Fatalf("offline = %d items, %q, %v", len(offline.Items), offline.RefreshError, err)
	}
}
