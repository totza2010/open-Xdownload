package jobs

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/chenbin3625/open-Xdownload/internal/parser"
	"github.com/chenbin3625/open-Xdownload/internal/storage"
	"github.com/chenbin3625/open-Xdownload/internal/xapi"
)

type watchSource struct {
	listSource
	users   map[string]xapi.User
	lookups []string
	limited bool
}

func (s *watchSource) GetUserByInput(_ context.Context, input string) (xapi.User, error) {
	s.lookups = append(s.lookups, input)
	if s.limited {
		return xapi.User{}, &xapi.RateLimitedError{RetryAt: time.Now().Add(time.Minute)}
	}
	user, ok := s.users[input]
	if !ok {
		return xapi.User{}, errors.New("no such user")
	}
	return user, nil
}

func watchSchedule(t *testing.T, store *storage.Store, items ...storage.ArchiveScheduleItem) storage.ArchiveSchedule {
	t.Helper()
	for index := range items {
		items[index].Watch = &storage.ArchiveWatch{}
		if items[index].ArchiveMode == "" {
			items[index].ArchiveMode = storage.ArchiveBoth
		}
	}
	schedule, err := store.CreateArchiveSchedule(context.Background(), storage.ArchiveSchedule{Name: "watch", Enabled: true, IntervalMinutes: 15, Items: items})
	if err != nil {
		t.Fatal(err)
	}
	return schedule
}

func TestWatchedScheduleOnlyQueuesTargetsWithNewPosts(t *testing.T) {
	ctx := context.Background()
	source := &watchSource{users: map[string]xapi.User{
		"alice": {ID: "1", ScreenName: "alice", StatusesCount: 10, MediaCount: 4},
		"bob":   {ID: "2", ScreenName: "bob", StatusesCount: 7, MediaCount: 1},
	}, listSource: listSource{pages: [][]parser.TweetData{{previewTweet("9")}, {previewTweet("8")}}}}
	manager, store := previewManager(t, source)
	schedule := watchSchedule(t, store,
		storage.ArchiveScheduleItem{Kind: storage.JobKindUser, Input: "https://x.com/Alice"},
		storage.ArchiveScheduleItem{Kind: storage.JobKindUser, Input: "bob", ArchiveMode: storage.ArchiveMedia},
		storage.ArchiveScheduleItem{Kind: storage.JobKindLikes, Input: "self"},
	)
	check := func() []string {
		t.Helper()
		current, err := store.GetArchiveSchedule(ctx, schedule.ID)
		if err != nil {
			t.Fatal(err)
		}
		before, _ := store.ListJobs(ctx, 50)
		if err := manager.checkWatchedSchedule(ctx, current); err != nil {
			t.Fatal(err)
		}
		after, _ := store.ListJobs(ctx, 50)
		started := []string{}
		for _, job := range after[:len(after)-len(before)] {
			started = append(started, job.Input)
			job.Status = storage.JobCompleted
			if err := store.UpdateJob(ctx, job); err != nil {
				t.Fatal(err)
			}
		}
		return started
	}
	if got := check(); len(got) != 3 {
		t.Fatalf("first check started %v, want every target once", got)
	}
	if got := check(); len(got) != 0 {
		t.Fatalf("nothing changed but %v was started", got)
	}
	if len(source.fetched) != 2 {
		t.Fatalf("likes pages fetched %v, want only the first page per check", source.fetched)
	}
	// A text post matters for alice (text and media) but not for bob (media only).
	source.users["alice"] = xapi.User{ID: "1", ScreenName: "alice", StatusesCount: 11, MediaCount: 4}
	source.users["bob"] = xapi.User{ID: "2", ScreenName: "bob", StatusesCount: 8, MediaCount: 1}
	if got := check(); len(got) != 1 || got[0] != "https://x.com/Alice" {
		t.Fatalf("started %v, want only alice", got)
	}
	source.pages = append([][]parser.TweetData{{previewTweet("3")}}, source.pages...)
	if got := check(); len(got) != 1 || got[0] != "self" {
		t.Fatalf("started %v, want only the likes", got)
	}
	if user, err := store.GetUser(ctx, "1"); err != nil || user.ScreenName != "alice" {
		t.Fatalf("checked accounts must become known: %+v, %v", user, err)
	}
}

func TestWatchedScheduleSurvivesErrorsAndRateLimits(t *testing.T) {
	ctx := context.Background()
	source := &watchSource{users: map[string]xapi.User{"bob": {ID: "2", ScreenName: "bob", StatusesCount: 7}}}
	manager, store := previewManager(t, source)
	schedule := watchSchedule(t, store,
		storage.ArchiveScheduleItem{Kind: storage.JobKindUser, Input: "gone"},
		storage.ArchiveScheduleItem{Kind: storage.JobKindUser, Input: "bob"},
	)
	source.limited = true
	if err := manager.checkWatchedSchedule(ctx, schedule); err != nil {
		t.Fatal(err)
	}
	if len(source.lookups) != 1 {
		t.Fatalf("lookups = %v, want to stop at the rate limit", source.lookups)
	}
	source.limited = false
	if err := manager.checkWatchedSchedule(ctx, schedule); err != nil {
		t.Fatal(err)
	}
	stored, err := store.GetArchiveSchedule(ctx, schedule.ID)
	if err != nil || stored.Items[0].Watch.Error != "no such user" || stored.Items[1].Watch.JobID == 0 {
		t.Fatalf("items = %+v, %v", stored.Items, err)
	}
	if jobs, _ := store.ListJobs(ctx, 10); len(jobs) != 1 || jobs[0].Input != "bob" {
		t.Fatalf("jobs = %+v, want only bob", jobs)
	}
}

func TestPreviewAcceptsProfileLinks(t *testing.T) {
	source := &watchSource{listSource: listSource{pages: [][]parser.TweetData{{previewTweet("1")}}}, users: map[string]xapi.User{"alice": {ID: "1", ScreenName: "Alice", StatusesCount: 3}}}
	manager, store := previewManager(t, source)
	page, err := manager.StartPreview(context.Background(), PreviewLikes, "https://x.com/Alice/likes")
	if err != nil || len(source.lookups) != 1 || source.lookups[0] != "alice" {
		t.Fatalf("lookups = %v, %v", source.lookups, err)
	}
	if page.Profile == nil || page.Profile.ScreenName != "Alice" || page.Profile.Posts != 3 {
		t.Fatalf("profile = %+v", page.Profile)
	}
	if accounts, err := store.ListPreviewAccounts(context.Background()); err != nil || len(accounts) != 1 || accounts[0].ScreenName != "Alice" {
		t.Fatalf("a previewed account must be listed: %+v, %v", accounts, err)
	}
}

func TestWatchNeedsRun(t *testing.T) {
	ctx := context.Background()
	manager, store := previewManager(t, &watchSource{})
	now := time.Now().UTC()
	ago := func(d time.Duration) *time.Time { at := now.Add(-d); return &at }
	job, err := store.CreateJob(ctx, storage.JobKindUser, "x", "x")
	if err != nil {
		t.Fatal(err)
	}
	job.Status = storage.JobFailed
	if err := store.UpdateJob(ctx, job); err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]struct {
		watch storage.ArchiveWatch
		want  bool
	}{
		"first check":       {storage.ArchiveWatch{}, true},
		"unchanged":         {storage.ArchiveWatch{Signature: "a", RunAt: ago(2 * time.Hour)}, false},
		"changed":           {storage.ArchiveWatch{Signature: "b", RunAt: ago(time.Minute)}, true},
		"daily safety run":  {storage.ArchiveWatch{Signature: "a", RunAt: ago(25 * time.Hour)}, true},
		"failed job":        {storage.ArchiveWatch{Signature: "a", RunAt: ago(2 * time.Hour), JobID: job.ID}, true},
		"failed just now":   {storage.ArchiveWatch{Signature: "a", RunAt: ago(time.Minute), JobID: job.ID}, false},
		"deleted job is ok": {storage.ArchiveWatch{Signature: "a", RunAt: ago(2 * time.Hour), JobID: 999}, false},
	} {
		if got := manager.watchNeedsRun(ctx, test.watch, "a", now); got != test.want {
			t.Errorf("%s: run = %v, want %v", name, got, test.want)
		}
	}
}

func TestDueWatchScheduleIsDeferredAndNotClaimed(t *testing.T) {
	ctx := context.Background()
	source := &watchSource{users: map[string]xapi.User{"bob": {ID: "2", ScreenName: "bob", StatusesCount: 7}}}
	manager, store := previewManager(t, source)
	schedule := watchSchedule(t, store, storage.ArchiveScheduleItem{Kind: storage.JobKindUser, Input: "bob"})
	if _, err := store.RescheduleArchiveSchedule(ctx, schedule.ID, time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	manager.enqueueDueArchiveSchedules(ctx)
	stored, err := store.GetArchiveSchedule(ctx, schedule.ID)
	if err != nil || !stored.NextRunAt.After(time.Now().Add(10*time.Minute)) {
		t.Fatalf("next run = %v, %v", stored.NextRunAt, err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if jobs, _ := store.ListJobs(ctx, 10); len(jobs) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the background check did not queue the target")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
