package xapi

import (
	"context"
	"encoding/json"
	"net/url"
	"testing"
)

type savedTimelineRequester func(path string, values url.Values) []byte

func (f savedTimelineRequester) GraphQL(_ context.Context, path string, values url.Values) ([]byte, error) {
	return f(path, values), nil
}

const classicEntries = `[{"type":"TimelineClearCache"},{"type":"TimelineAddEntries","entries":[
{"content":{"entryType":"TimelineTimelineItem","itemContent":{"tweet_results":{"result":{"__typename":"Tweet","rest_id":"10","core":{"user_results":{"result":{"rest_id":"1","core":{"screen_name":"alice","name":"Alice"}}}},"legacy":{"full_text":"hi","created_at":"Wed Oct 10 20:19:24 +0000 2018","conversation_id_str":"10"}}}}}},
{"content":{"entryType":"TimelineTimelineCursor","cursorType":"Bottom","value":""}}]}]`

func TestSavedTimelinesParseClassicResponses(t *testing.T) {
	var got []string
	save := func(page TweetTimelinePage) error {
		for _, tweet := range page.Tweets {
			got = append(got, tweet.ID)
		}
		return nil
	}
	requester := savedTimelineRequester(func(path string, values url.Values) []byte {
		if !json.Valid([]byte(values.Get("features"))) || !json.Valid([]byte(values.Get("variables"))) {
			t.Fatalf("%s sent invalid JSON parameters", path)
		}
		if path == LikesPath {
			return []byte(`{"data":{"user":{"result":{"timeline":{"timeline":{"instructions":` + classicEntries + `}}}}}}`)
		}
		return []byte(`{"data":{"bookmark_timeline_v2":{"timeline":{"instructions":` + classicEntries + `}}}}`)
	})
	if err := WalkBookmarks(context.Background(), requester, "all", TweetTimelineOptions{}, save); err != nil {
		t.Fatal(err)
	}
	if err := WalkLikes(context.Background(), requester, User{ID: "1"}, TweetTimelineOptions{}, save); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != "10" || got[1] != "10" {
		t.Fatalf("tweets = %v, want one from bookmarks and one from likes", got)
	}
}

func TestGenericTimelineRejectsUnknownInstructions(t *testing.T) {
	if _, _, err := extractGenericTimelineTweets([]byte(`{"a":[{"kind":"Other"}]}`), "a"); err == nil {
		t.Fatal("unknown instructions must not look like an empty timeline")
	}
}
