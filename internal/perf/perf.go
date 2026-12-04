// Package perf records where a request spends its time, so that a slow page can be
// explained from the server log: how many database queries ran, how long they took,
// and which one was the slowest. Queries reach the trace through the request context.
package perf

import (
	"context"
	"log"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Settings, read once from the environment:
//
//	OPEN_XDOWNLOAD_SLOW_REQUEST_MS  requests slower than this are logged (default 1000, 0 = off)
//	OPEN_XDOWNLOAD_SLOW_QUERY_MS    queries slower than this are logged (default 500, 0 = off)
//	OPEN_XDOWNLOAD_REQUEST_LOG=all  log every request, not only slow ones
var (
	SlowRequest = envMillis("OPEN_XDOWNLOAD_SLOW_REQUEST_MS", time.Second)
	SlowQuery   = envMillis("OPEN_XDOWNLOAD_SLOW_QUERY_MS", 500*time.Millisecond)
	LogAll      = strings.EqualFold(strings.TrimSpace(os.Getenv("OPEN_XDOWNLOAD_REQUEST_LOG")), "all")
)

func envMillis(name string, fallback time.Duration) time.Duration {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return fallback
	}
	ms, err := strconv.Atoi(value)
	if err != nil || ms < 0 {
		return fallback
	}
	return time.Duration(ms) * time.Millisecond
}

// Trace collects the database work of one request.
type Trace struct {
	mu         sync.Mutex
	queries    int
	dbTime     time.Duration
	slowest    time.Duration
	slowestSQL string
	errors     int
}

type traceKey struct{}

// WithTrace returns a context that collects the queries run with it.
func WithTrace(ctx context.Context) (context.Context, *Trace) {
	trace := &Trace{}
	return context.WithValue(ctx, traceKey{}, trace), trace
}

func fromContext(ctx context.Context) *Trace {
	if ctx == nil {
		return nil
	}
	trace, _ := ctx.Value(traceKey{}).(*Trace)
	return trace
}

// Snapshot is a copy of a trace's totals.
type Snapshot struct {
	Queries    int
	DBTime     time.Duration
	Slowest    time.Duration
	SlowestSQL string
	Errors     int
}

func (t *Trace) Snapshot() Snapshot {
	if t == nil {
		return Snapshot{}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return Snapshot{Queries: t.queries, DBTime: t.dbTime, Slowest: t.slowest, SlowestSQL: t.slowestSQL, Errors: t.errors}
}

// Database totals across the whole process, for the periodic log line.
var (
	totalQueries atomic.Int64
	totalDBNanos atomic.Int64
)

// ObserveQuery records one query: in the request's trace when there is one, and in the
// log when it is slow on its own (also for background jobs, which have no request).
func ObserveQuery(ctx context.Context, query string, took time.Duration, err error) {
	totalQueries.Add(1)
	totalDBNanos.Add(int64(took))
	trace := fromContext(ctx)
	if trace != nil {
		trace.mu.Lock()
		trace.queries++
		trace.dbTime += took
		if err != nil {
			trace.errors++
		}
		if took > trace.slowest {
			trace.slowest, trace.slowestSQL = took, query
		}
		trace.mu.Unlock()
	}
	if SlowQuery > 0 && took >= SlowQuery {
		origin := "job"
		if trace != nil {
			origin = "request"
		}
		status := "ok"
		if err != nil {
			status = "error: " + err.Error()
		}
		log.Printf("perf: slow query %s (%s, %s): %s", took.Round(time.Millisecond), origin, status, ShortSQL(query))
	}
}

// Totals reports every query observed since start.
func Totals() (int64, time.Duration) {
	return totalQueries.Load(), time.Duration(totalDBNanos.Load())
}

// ShortSQL flattens a query to one line short enough for a log.
func ShortSQL(query string) string {
	query = strings.Join(strings.Fields(query), " ")
	if len(query) > 160 {
		query = query[:157] + "..."
	}
	return query
}
