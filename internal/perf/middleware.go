package perf

import (
	"database/sql"
	"fmt"
	"log"
	"net/http"
	"runtime"
	"strings"
	"sync/atomic"
	"time"
)

// stillRunningAfter is when a request that has not finished is logged once while it runs,
// so a request that never ends still leaves a line.
const stillRunningAfter = 5 * time.Second

var inFlight atomic.Int64

// Middleware logs slow requests (and every request with OPEN_XDOWNLOAD_REQUEST_LOG=all)
// with where the time went:
//
//	perf: slow request GET /api/preview/accounts 200 15.8s first-byte=15.79s bytes=2.1kB
//	  db: queries=4 time=12ms slowest=8ms "WITH files AS ..."
//	  pool: waited=+3 for +15.5s open=8 in-use=8 idle=0 | in-flight=24 goroutines=120
//
// Time not spent in queries nor waiting for a connection was spent in Go code, in the
// file system, or reaching X.
func Middleware(next http.Handler, dbStats func() sql.DBStats) http.Handler {
	if SlowRequest == 0 && !LogAll {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The event stream stays open for as long as the page does.
		if r.URL.Path == "/api/events" {
			next.ServeHTTP(w, r)
			return
		}
		start := time.Now()
		concurrent := inFlight.Add(1)
		defer inFlight.Add(-1)
		var before sql.DBStats
		if dbStats != nil {
			before = dbStats()
		}
		ctx, trace := WithTrace(r.Context())
		recorder := &statusRecorder{ResponseWriter: w, status: http.StatusOK}

		var watchdog *time.Timer
		if SlowRequest > 0 {
			watchdog = time.AfterFunc(stillRunningAfter, func() {
				log.Printf("perf: still running %s %s after %s%s", r.Method, r.URL.Path, time.Since(start).Round(time.Millisecond), details(trace.Snapshot(), before, dbStats, concurrent, recorder))
			})
		}
		next.ServeHTTP(recorder, r.WithContext(ctx))
		if watchdog != nil {
			watchdog.Stop()
		}

		took := time.Since(start)
		if !LogAll && took < SlowRequest {
			return
		}
		label := "request"
		if took >= SlowRequest && SlowRequest > 0 {
			label = "slow request"
		}
		firstByte := "-"
		if !recorder.firstWrite.IsZero() {
			firstByte = recorder.firstWrite.Sub(start).Round(time.Millisecond).String()
		}
		log.Printf("perf: %s %s %s %d %s first-byte=%s bytes=%s%s", label, r.Method, r.URL.RequestURI(), recorder.status, took.Round(time.Millisecond), firstByte, formatBytes(recorder.bytes), details(trace.Snapshot(), before, dbStats, concurrent, recorder))
	})
}

func details(snapshot Snapshot, before sql.DBStats, dbStats func() sql.DBStats, concurrent int64, _ *statusRecorder) string {
	var b strings.Builder
	fmt.Fprintf(&b, "\n  db: queries=%d time=%s", snapshot.Queries, snapshot.DBTime.Round(time.Millisecond))
	if snapshot.Errors > 0 {
		fmt.Fprintf(&b, " errors=%d", snapshot.Errors)
	}
	if snapshot.Queries > 0 {
		fmt.Fprintf(&b, " slowest=%s %q", snapshot.Slowest.Round(time.Millisecond), ShortSQL(snapshot.SlowestSQL))
	}
	if dbStats != nil {
		after := dbStats()
		// The pool counters are for the whole process: other requests and jobs waited too.
		fmt.Fprintf(&b, "\n  pool: waited=+%d for +%s open=%d in-use=%d idle=%d (at start: in-use=%d)",
			after.WaitCount-before.WaitCount, (after.WaitDuration - before.WaitDuration).Round(time.Millisecond),
			after.OpenConnections, after.InUse, after.Idle, before.InUse)
	}
	fmt.Fprintf(&b, " | in-flight=%d (at start %d) goroutines=%d", inFlight.Load(), concurrent, runtime.NumGoroutine())
	return b.String()
}

func formatBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1fMB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1fkB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%dB", n)
	}
}

type statusRecorder struct {
	http.ResponseWriter
	status     int
	bytes      int64
	firstWrite time.Time
	wrote      bool
}

func (s *statusRecorder) WriteHeader(status int) {
	if !s.wrote {
		s.wrote, s.status = true, status
		if s.firstWrite.IsZero() {
			s.firstWrite = time.Now()
		}
	}
	s.ResponseWriter.WriteHeader(status)
}

func (s *statusRecorder) Write(data []byte) (int, error) {
	if s.firstWrite.IsZero() {
		s.firstWrite = time.Now()
	}
	s.wrote = true
	n, err := s.ResponseWriter.Write(data)
	s.bytes += int64(n)
	return n, err
}

func (s *statusRecorder) Flush() {
	if flusher, ok := s.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

// Unwrap lets http.ResponseController reach the connection beneath.
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }
