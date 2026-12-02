package xapi

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func fullMediaTweetEntry(id, author string) string {
	tweet := fmt.Sprintf(`{"__typename":"Tweet","rest_id":%q,"legacy":{"full_text":"photo","created_at":"Tue Nov 10 12:00:00 +0000 2026","extended_entities":{"media":[{"id_str":"m-%s","type":"photo","media_url_https":"https://pbs.twimg.com/media/%s.jpg"}]}},"core":{"user_results":{"result":{"rest_id":%q,"core":{"screen_name":"author","name":"Author"}}}}}`, id, id, id, author)
	return `{"content":{"__typename":"TimelineTimelineItem","content":{"__typename":"TimelineTweet","tweet_results":{"result":` + tweet + `}}}}`
}

func postsCursorEntry(value string) string {
	return `{"content":{"__typename":"TimelineTimelineCursor","cursor_type":"Bottom","value":"` + value + `"}}`
}

// X sends an empty media timeline for some accounts flagged as sensitive while their
// posts still load: the media then comes from the posts timeline, and the cursor says
// so, so that a later run continues there.
func TestWalkUserMediaFallsBackToPostsWhenMediaTimelineIsEmpty(t *testing.T) {
	requester := &fakeRequester{pages: []string{
		mediaPage(nil, "media-2"),
		fullTweetPage(`[{"__typename":"TimelineAddEntries","entries":[` + fullMediaTweetEntry("105", "42") + `,` + fullTweetEntry("104", "42") + `,` + postsCursorEntry("posts-2") + `]}]`),
		fullTweetPage(`[{"__typename":"TimelineAddEntries","entries":[` + postsCursorEntry("posts-2") + `]}]`),
	}}
	user := User{ID: "42", ScreenName: "author", MediaCount: 3}
	var pages []UserMediaTimelinePage
	stats, err := WalkUserMediaPages(context.Background(), requester, user, UserMediaTimelineOptions{}, func(page UserMediaTimelinePage) error {
		pages = append(pages, page)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 || len(pages[0].Tweets) != 1 || pages[0].Tweets[0].ID != "105" || pages[0].Cursor != "posts:posts-2" || pages[0].Complete {
		t.Fatalf("first page = %+v", pages)
	}
	if !pages[1].Complete || len(pages[1].Tweets) != 0 {
		t.Fatalf("last page = %+v", pages[1])
	}
	if stats.Requests != 3 || stats.LastSeenTweetID != "105" {
		t.Fatalf("stats = %+v", stats)
	}

	resumed := &fakeRequester{pages: []string{fullTweetPage(`[{"__typename":"TimelineAddEntries","entries":[` + fullMediaTweetEntry("101", "42") + `]}]`)}}
	pages = nil
	if _, err := WalkUserMediaPages(context.Background(), resumed, user, UserMediaTimelineOptions{Cursor: "posts:posts-2"}, func(page UserMediaTimelinePage) error {
		pages = append(pages, page)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(resumed.path, "UserTweets") || !strings.Contains(resumed.values.Get("variables"), `"cursor":"posts-2"`) {
		t.Fatalf("resume asked %s %s", resumed.path, resumed.values.Get("variables"))
	}
	if len(pages) != 1 || len(pages[0].Tweets) != 1 || !pages[0].Complete {
		t.Fatalf("resumed pages = %+v", pages)
	}
}

// An account that really has no media keeps the single request.
func TestWalkUserMediaWithoutMediaDoesNotReadPosts(t *testing.T) {
	requester := &fakeRequester{pages: []string{mediaPage(nil, "")}}
	if _, err := WalkUserMediaPages(context.Background(), requester, User{ID: "42", ScreenName: "author"}, UserMediaTimelineOptions{}, func(UserMediaTimelinePage) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if requester.calls != 1 || strings.Contains(requester.path, "UserTweets") {
		t.Fatalf("calls = %d path = %s", requester.calls, requester.path)
	}
}

func TestWalkUserTweetsLearnsMissingRelayProvider(t *testing.T) {
	const name = "brandnewtestonlyrelayprovider"
	t.Cleanup(func() {
		userTweetsProviders.Lock()
		delete(userTweetsProviders.flags, name)
		userTweetsProviders.Unlock()
	})
	requester := &fakeRequester{
		pages: []string{"", fullTweetPage(`[{"__typename":"TimelineAddEntries","entries":[` + fullTweetEntry("103", "42") + `]}]`)},
		errs:  []error{errors.New(`X API 请求失败: HTTP 422 {"errors":[{"message":"must be defined","path":["variable","__relay_internal__pv__` + name + `"]}]}`)},
	}
	var pages []TweetTimelinePage
	err := WalkUserTweets(context.Background(), requester, User{ID: "42", ScreenName: "author"}, TweetTimelineOptions{}, func(page TweetTimelinePage) error {
		pages = append(pages, page)
		return nil
	})
	if err != nil || requester.calls != 2 || len(pages) != 1 {
		t.Fatalf("err = %v calls = %d pages = %+v", err, requester.calls, pages)
	}
	if !strings.Contains(requester.values.Get("variables"), `"__relay_internal__pv__`+name+`":false`) {
		t.Fatalf("retry did not send the learned flag: %s", requester.values.Get("variables"))
	}
}

// Without withV2Timeline X answers under "timeline": the flag hid the media of some
// accounts flagged as sensitive.
func TestWalkUserMediaReadsPlainTimelineLayout(t *testing.T) {
	plain := strings.Replace(mediaPage([]string{"300"}, ""), `"timeline_v2"`, `"timeline"`, 1)
	requester := &fakeRequester{pages: []string{plain}}
	var pages []UserMediaTimelinePage
	if _, err := WalkUserMediaPages(context.Background(), requester, User{ID: "u1", ScreenName: "u", MediaCount: 1}, UserMediaTimelineOptions{}, func(page UserMediaTimelinePage) error {
		pages = append(pages, page)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(pages) != 1 || len(pages[0].Tweets) != 1 || pages[0].Tweets[0].ID != "300" || requester.calls != 1 {
		t.Fatalf("pages = %+v calls = %d", pages, requester.calls)
	}
	if strings.Contains(requester.values.Get("variables"), "withV2Timeline") {
		t.Fatalf("media request still asks for the V2 layout: %s", requester.values.Get("variables"))
	}
}
