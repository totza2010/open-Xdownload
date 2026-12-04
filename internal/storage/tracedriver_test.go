package storage

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/chenbin3625/open-Xdownload/internal/perf"
)

// Every query of a request reaches its trace through the wrapped driver.
func TestTracedDriverCountsRequestQueries(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "trace.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx, trace := perf.WithTrace(context.Background())
	if _, err := store.ListPreviewAccounts(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateJob(ctx, JobKindMediaURL, "https://example.com/a.jpg", "a"); err != nil {
		t.Fatal(err)
	}
	snapshot := trace.Snapshot()
	if snapshot.Queries < 3 || snapshot.SlowestSQL == "" {
		t.Fatalf("trace = %+v", snapshot)
	}
	if stats := store.DBStats(); stats.OpenConnections == 0 {
		t.Fatalf("pool stats = %+v", stats)
	}
}
