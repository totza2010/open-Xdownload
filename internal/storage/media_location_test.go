package storage

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStorageStatsSplitLocalAndRemote(t *testing.T) {
	for _, truncated := range []bool{false, true} {
		if truncated {
			original := librarySnapshotMaxEntries
			librarySnapshotMaxEntries = 1
			t.Cleanup(func() { librarySnapshotMaxEntries = original })
		}
		ctx := context.Background()
		dir := t.TempDir()
		store, err := Open(filepath.Join(dir, "test.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer store.Close()
		union, local := filepath.Join(dir, "union"), filepath.Join(dir, "local")
		write := func(root, name string) string {
			path := filepath.Join(root, "video", "alice", name)
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
			return path
		}
		// The union shows both files; only a.mp4 is still on the local disk.
		onLocal, onRemote := write(union, "a.mp4"), write(union, "b.mp4")
		write(local, "a.mp4")
		job, err := store.CreateJob(ctx, JobKindMediaURL, "x", "x")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.db.Exec(`INSERT INTO tweets(id, author_id, screen_name, author_name, body, payload, published_at, archived_at, updated_at) VALUES ('1', '9', 'alice', 'Alice', '', '{}', ?, ?, ?)`, time.Now(), time.Now(), time.Now()); err != nil {
			t.Fatal(err)
		}
		for path, bytes := range map[string]int64{onLocal: 10, onRemote: 20, filepath.Join(union, "video", "alice", "gone.mp4"): 40, "asset:1/s3.mp4": 80} {
			if _, err := store.CreateDownload(ctx, DownloadRecord{JobID: job.ID, TweetID: "1", MediaURL: "https://video.twimg.com/" + filepath.Base(path), FilePath: path, Bytes: bytes}); err != nil {
				t.Fatal(err)
			}
		}

		if stats, err := store.GetStorageStats(ctx); err != nil || stats.Locations != nil {
			t.Fatalf("split without configured paths: %+v, %v", stats.Locations, err)
		}
		patch := func(union, local string) error {
			fields := map[string]json.RawMessage{}
			fields["unionPath"], _ = json.Marshal(union)
			fields["localPath"], _ = json.Marshal(local)
			_, err := store.UpdateConfigPatch(ctx, fields)
			return err
		}
		var invalid *UserFacingError
		for _, paths := range [][2]string{{union, ""}, {union, union}, {"union", "local"}, {union, filepath.Join(dir, "nope")}} {
			if err := patch(paths[0], paths[1]); !errors.As(err, &invalid) {
				t.Fatalf("paths %v accepted: %v", paths, err)
			}
		}
		if err := patch(union, local); err != nil {
			t.Fatal(err)
		}

		stats, err := store.GetStorageStats(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if stats.Locations.Local != (FileTotals{1, 10}) || stats.Locations.Pending != (FileTotals{2, 60}) || !stats.Locations.Checking {
			t.Fatalf("first answer = %+v", stats.Locations)
		}
		for deadline := time.Now().Add(5 * time.Second); stats.Locations.Checking || stats.Locations.Pending.Count > 0; {
			if time.Now().After(deadline) {
				t.Fatalf("lookup never finished: %+v", stats.Locations)
			}
			time.Sleep(10 * time.Millisecond)
			if stats, err = store.GetStorageStats(ctx); err != nil {
				t.Fatal(err)
			}
		}
		want := LocationSplit{Local: FileTotals{1, 10}, Remote: FileTotals{1, 20}, Missing: FileTotals{1, 40}, Outside: FileTotals{1, 80}}
		if stats.Locations.LocationSplit != want || *stats.ByKind["videos"].Locations != want {
			t.Fatalf("split = %+v, videos = %+v", stats.Locations, stats.ByKind["videos"].Locations)
		}
		if len(stats.TopUsers) != 1 || *stats.TopUsers[0].Locations != want {
			t.Fatalf("truncated=%v users = %+v", truncated, stats.TopUsers)
		}
		if stats.DiskPath != local {
			t.Fatalf("disk path = %q", stats.DiskPath)
		}

		if err := os.RemoveAll(local); err != nil {
			t.Fatal(err)
		}
		stats, err = store.GetStorageStats(ctx)
		if err != nil || stats.Locations.LocalAvailable || stats.Locations.Remote.Count != 0 {
			t.Fatalf("files counted as remote while the local disk is gone: %+v, %v", stats.Locations, err)
		}
	}
}
