package perf

import (
	"bytes"
	"context"
	"database/sql"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	previous, flags := log.Writer(), log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	t.Cleanup(func() { log.SetOutput(previous); log.SetFlags(flags) })
	return &buf
}

func withSettings(t *testing.T, slowRequest, slowQuery time.Duration, all bool) {
	t.Helper()
	oldRequest, oldQuery, oldAll := SlowRequest, SlowQuery, LogAll
	SlowRequest, SlowQuery, LogAll = slowRequest, slowQuery, all
	t.Cleanup(func() { SlowRequest, SlowQuery, LogAll = oldRequest, oldQuery, oldAll })
}

func TestSlowRequestIsLoggedWithItsQueries(t *testing.T) {
	withSettings(t, 20*time.Millisecond, time.Hour, false)
	buf := captureLog(t)
	handler := Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ObserveQuery(r.Context(), "SELECT 1", 3*time.Millisecond, nil)
		ObserveQuery(r.Context(), "SELECT  *\n FROM tweets", 9*time.Millisecond, nil)
		time.Sleep(30 * time.Millisecond)
		w.WriteHeader(http.StatusTeapot)
		_, _ = w.Write([]byte("hello"))
	}), func() sql.DBStats { return sql.DBStats{OpenConnections: 8, InUse: 8} })
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/preview/accounts?x=1", nil))

	line := buf.String()
	for _, want := range []string{"slow request GET /api/preview/accounts?x=1 418", "bytes=5B", "queries=2 time=12ms", `slowest=9ms "SELECT * FROM tweets"`, "open=8 in-use=8"} {
		if !strings.Contains(line, want) {
			t.Fatalf("log %q is missing %q", line, want)
		}
	}
}

func TestFastRequestsAndEventStreamAreNotLogged(t *testing.T) {
	withSettings(t, time.Second, time.Hour, false)
	buf := captureLog(t)
	handler := Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}), nil)
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/config", nil))
	if buf.Len() != 0 {
		t.Fatalf("fast request logged: %q", buf.String())
	}

	withSettings(t, time.Nanosecond, time.Hour, true)
	Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}), nil).
		ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/events", nil))
	if buf.Len() != 0 {
		t.Fatalf("event stream logged: %q", buf.String())
	}
}

func TestSlowQueryIsLoggedOutsideRequests(t *testing.T) {
	withSettings(t, time.Second, 10*time.Millisecond, false)
	buf := captureLog(t)
	ObserveQuery(context.Background(), "UPDATE jobs SET status = ?", 50*time.Millisecond, nil)
	ObserveQuery(context.Background(), "SELECT 1", time.Millisecond, nil)
	if got := buf.String(); !strings.Contains(got, "slow query 50ms (job, ok): UPDATE jobs SET status = ?") || strings.Contains(got, "SELECT 1") {
		t.Fatalf("log = %q", got)
	}
}
