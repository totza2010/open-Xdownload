package xscrape

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"sync"
	"testing"

	"github.com/chenbin3625/open-Xdownload/internal/xapi"
)

func TestGraphQL404TriesFallbackQueryIDs(t *testing.T) {
	working := xapi.FallbackQueryIDs["Likes"][0]
	var mu sync.Mutex
	accept := true
	h := newHarness(t, func(h *testHarness, w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.URL.Path == "/":
			writeJSON(w, http.StatusOK, "<html></html>")
		case accept && r.URL.Path == xapi.GraphQLPath(working, "Likes"):
			writeJSON(w, http.StatusOK, `{"data":{"ok":true}}`)
		default:
			writeJSON(w, http.StatusNotFound, `{"message":"Query not found"}`)
		}
	})
	h.account("token-1", "ct0-1", "")
	if _, err := h.source().GraphQL(context.Background(), xapi.LikesPath, url.Values{}); err != nil {
		t.Fatalf("fallback id was not used: %v", err)
	}
	if got := h.engine.queryIDs.operationID("Likes"); got != working {
		t.Fatalf("current id = %q, want %q to be remembered", got, working)
	}

	mu.Lock()
	accept = false
	mu.Unlock()
	if _, err := h.source().GraphQL(context.Background(), xapi.LikesPath, url.Values{}); !errors.Is(err, xapi.ErrQueryIDStale) {
		t.Fatalf("error = %v, want ErrQueryIDStale once every id is rejected", err)
	}
}
