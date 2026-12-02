package storage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/chenbin3625/open-Xdownload/internal/config"
	"github.com/chenbin3625/open-Xdownload/internal/parser"
)

func TestNormalizeUserTarget(t *testing.T) {
	for input, want := range map[string]string{
		"alice": "alice", " @Alice ": "alice", "https://x.com/Alice/media?s=20": "alice",
		"twitter.com/alice": "alice", "12345": "12345", "": "",
	} {
		if got := NormalizeUserTarget(input); got != want {
			t.Errorf("NormalizeUserTarget(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestAddAndRemoveScheduleUserKeepOtherTargetsAndNextRun(t *testing.T) {
	ctx := context.Background()
	store := newDeleteJobTestStore(t)
	created, err := store.CreateArchiveSchedule(ctx, newTestSchedule("plan", 60, "https://x.com/Alice", "777"))
	if err != nil {
		t.Fatal(err)
	}
	added, err := store.AddArchiveScheduleUser(ctx, created.ID, ArchiveScheduleItem{Input: "bob", ArchiveMode: ArchiveBoth, Filter: &config.ArchiveFilter{SinceDate: "2026-11-30"}}, nil)
	if err != nil || len(added.Items) != 3 || added.Items[2].Filter == nil {
		t.Fatalf("added = %+v, %v", added, err)
	}
	if !added.NextRunAt.Equal(created.NextRunAt) || added.ClaimVersion != created.ClaimVersion {
		t.Fatal("adding an account must not move the next run")
	}
	// Same account under another spelling, and by numeric ID.
	for _, item := range []struct {
		input string
		alias []string
	}{{"alice", nil}, {"carol", []string{"777"}}} {
		again, err := store.AddArchiveScheduleUser(ctx, created.ID, ArchiveScheduleItem{Input: item.input, ArchiveMode: ArchiveMedia}, item.alias)
		if err != nil || len(again.Items) != 3 {
			t.Fatalf("%s was added twice: %+v, %v", item.input, again.Items, err)
		}
	}
	removed, err := store.RemoveArchiveScheduleUser(ctx, created.ID, []string{"@ALICE", "777"})
	if err != nil || len(removed.Items) != 1 || removed.Items[0].Input != "bob" {
		t.Fatalf("removed = %+v, %v", removed.Items, err)
	}
	var userFacing *UserFacingError
	if _, err := store.RemoveArchiveScheduleUser(ctx, created.ID, []string{"bob"}); !errors.As(err, &userFacing) {
		t.Fatalf("error = %v, want a message instead of an empty schedule", err)
	}
}

func TestSelectionsAreCleanedWithTheirJobs(t *testing.T) {
	ctx := context.Background()
	store := newDeleteJobTestStore(t)
	posts := []parser.TweetData{{ID: "1"}}
	job, err := store.CreateSelectedPostsJob(ctx, "likes #a", ArchiveBoth, posts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, `UPDATE jobs SET status = ? WHERE id = ?`, JobCompleted, job.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteJob(ctx, job.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateSelectedPostsJob(ctx, "likes #b", ArchiveBoth, posts); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SelectedPosts("likes #a"); err == nil {
		t.Fatal("the selection of a deleted job was kept")
	}
	saved, err := store.SavedMediaURLs(ctx, nil)
	if err != nil || len(saved) != 0 {
		t.Fatalf("saved = %v, %v", saved, err)
	}
}

func TestSavedMediaURLsMatchOtherSizes(t *testing.T) {
	ctx := context.Background()
	store := newDeleteJobTestStore(t)
	job, err := store.CreateJob(ctx, JobKindUser, "alice", "alice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateDownload(ctx, DownloadRecord{JobID: job.ID, TweetID: "1", MediaURL: "https://pbs.twimg.com/media/A.jpg?name=orig", FilePath: "/tmp/a.jpg", Bytes: 1}); err != nil {
		t.Fatal(err)
	}
	present := filepath.Join(t.TempDir(), "c.jpg")
	if err := os.WriteFile(present, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateDownload(ctx, DownloadRecord{JobID: job.ID, TweetID: "2", MediaURL: "https://pbs.twimg.com/media/C.jpg", FilePath: present, Bytes: 1}); err != nil {
		t.Fatal(err)
	}
	small, other, kept := "https://pbs.twimg.com/media/A.jpg?name=small", "https://pbs.twimg.com/media/B.jpg", "https://pbs.twimg.com/media/C.jpg?name=orig"
	saved, err := store.SavedMediaURLs(ctx, []string{small, other, kept})
	if err != nil || len(saved) != 2 || saved[small] || !saved[kept] {
		t.Fatalf("saved = %v, %v (A has a record but no file, C is on disk, B was never downloaded)", saved, err)
	}
}

func TestWatchedSchedulesAcceptOnlyCheckableTargets(t *testing.T) {
	ctx := context.Background()
	store := newDeleteJobTestStore(t)
	plan := newTestSchedule("plan", 15, "alice", "bob")
	plan.Items[0].Watch = &ArchiveWatch{}
	created, err := store.CreateArchiveSchedule(ctx, plan)
	if err != nil || created.Items[1].Watch == nil {
		t.Fatalf("every target of a watched schedule is checked: %+v, %v", created.Items, err)
	}
	added, err := store.AddArchiveScheduleUser(ctx, created.ID, ArchiveScheduleItem{Input: "carol", ArchiveMode: ArchiveBoth}, nil)
	if err != nil || added.Items[2].Watch == nil {
		t.Fatalf("an added account joins the checks: %+v, %v", added.Items, err)
	}
	plan.Items = append(plan.Items, ArchiveScheduleItem{Kind: JobKindList, Input: "1"})
	var userFacing *UserFacingError
	if _, err := store.CreateArchiveSchedule(ctx, plan); !errors.As(err, &userFacing) {
		t.Fatalf("error = %v, want a message for lists", err)
	}
}

func TestListPreviewAccounts(t *testing.T) {
	ctx := context.Background()
	store := newDeleteJobTestStore(t)
	if _, err := store.UpsertUser(ctx, User{ID: "7", ScreenName: "Alice", Name: "Alice A", AvatarURL: "https://pbs.twimg.com/a.jpg"}); err != nil {
		t.Fatal(err)
	}
	job, err := store.CreateJob(ctx, JobKindTweetLink, "https://x.com/bob/status/1", "bob")
	if err != nil {
		t.Fatal(err)
	}
	// Single posts: bob twice (one shared file), and alice under an older handle.
	for _, post := range []struct{ id, author, name, file string }{{"1", "8", "bob", "/tmp/1.jpg"}, {"2", "8", "bob", "/tmp/1.jpg"}, {"3", "8", "bob", "/tmp/3.jpg"}, {"4", "7", "old_alice", "/tmp/4.jpg"}, {"5", "9", "textonly", ""}} {
		tweet := parser.TweetData{ID: post.id, CreatedAt: time.Unix(1700000000, 0), Author: parser.Author{ID: post.author, ScreenName: post.name, Name: post.name, AvatarURL: "https://pbs.twimg.com/" + post.name + ".jpg"}}
		if err := store.ArchiveTweet(ctx, job.ID, tweet, "completed"); err != nil {
			t.Fatal(err)
		}
		if post.file == "" {
			continue
		}
		if _, err := store.CreateDownload(ctx, DownloadRecord{JobID: job.ID, TweetID: post.id, MediaURL: "https://pbs.twimg.com/media/" + post.id + ".jpg", FilePath: post.file, Bytes: 10}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.CreateArchiveSchedule(ctx, newTestSchedule("plan", 60, "@alice", "newcomer", "8")); err != nil {
		t.Fatal(err)
	}
	accounts, err := store.ListPreviewAccounts(ctx)
	if err != nil || len(accounts) != 3 {
		t.Fatalf("accounts = %+v, %v", accounts, err)
	}
	alice, bob, newcomer := accounts[0], accounts[1], accounts[2]
	if alice.ScreenName != "Alice" || alice.MediaCount != 1 || !alice.Scheduled {
		t.Fatalf("alice = %+v", alice)
	}
	if bob.ScreenName != "bob" || bob.MediaCount != 2 || bob.TotalBytes != 20 || bob.AvatarURL != "https://pbs.twimg.com/bob.jpg" || bob.LatestAt == nil || time.Since(*bob.LatestAt) > time.Hour || !bob.Scheduled {
		t.Fatalf("bob = %+v", bob)
	}
	if newcomer.ScreenName != "newcomer" || !newcomer.Scheduled {
		t.Fatalf("newcomer = %+v", newcomer)
	}
}
