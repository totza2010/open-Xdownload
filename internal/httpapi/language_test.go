package httpapi

import (
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/chenbin3625/open-Xdownload/internal/parser"
	"github.com/chenbin3625/open-Xdownload/internal/storage"
)

func TestUserscriptIsTheOnlyExtensionRouteWithoutLogin(t *testing.T) {
	db, err := storage.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	handler := NewServer(db, nil, nil, nil).Routes()
	for _, test := range []struct {
		method, path string
		want         int
	}{
		{"GET", userscriptPath + "?lang=en", 200},
		{"POST", userscriptPath, 401},
		{"GET", "/api/extensions/", 401},
		{"GET", "/api/archive-schedules", 401},
	} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(test.method, test.path, nil))
		if w.Code != test.want {
			t.Errorf("%s %s = %d, want %d", test.method, test.path, w.Code, test.want)
		}
	}
}

func TestDocumentsFollowRequestedLanguage(t *testing.T) {
	han := regexp.MustCompile(`\p{Han}`)
	english := httptest.NewRequest("GET", "/?lang=en", nil)
	chinese := httptest.NewRequest("GET", "/", nil)

	script := func(target string) string {
		w := httptest.NewRecorder()
		(&Server{}).serveUserscript(w, httptest.NewRequest("GET", target, nil))
		return w.Body.String()
	}
	for target, want := range map[string]string{"/?lang=en": `"en"`, "/?lang=zh-CN": `"zh"`, "/": `"auto"`} {
		got := script(target)
		if !strings.Contains(got, "BUILT_LANGUAGE = "+want+";") || !strings.Contains(got, `DEFAULT_BASE = "http://example.com";`) {
			t.Fatalf("%s: userscript settings were not filled in", target)
		}
		if !strings.Contains(got, "// @updateURL    http://example.com"+userscriptPath+"?lang="+strings.Trim(want, `"`)+"\n") {
			t.Fatalf("%s: update address missing", target)
		}
		for _, r := range got {
			if r > 127 {
				t.Fatalf("%s: %q is not ASCII", target, r)
			}
		}
		if strings.Contains(got, "__OXD_") || !strings.HasPrefix(got, "// ==UserScript==\n") {
			t.Fatalf("%s: malformed userscript", target)
		}
	}

	tweet := storage.ArchivedTweet{}
	tweet.URL = "https://x.com/a/status/1"
	tweet.Metrics = &parser.TweetMetrics{Likes: 1}
	tweet.Poll = &parser.TweetPoll{Choices: []parser.PollChoice{{Label: "yes", Votes: 2}}}
	tweet.Tags = []storage.Tag{{Name: "tag"}}
	tweet.Downloads = []storage.DownloadRecord{{FilePath: "a.jpg"}}
	tweets := []storage.ArchivedTweet{tweet}
	for _, doc := range []string{renderTweetsMarkdown(tweets, exportLabelsFor(english)), renderTweetsHTML(tweets, exportLabelsFor(english))} {
		if han.MatchString(doc) || strings.Contains(doc, "%!") {
			t.Fatalf("unexpected English export: %s", doc)
		}
	}
	if doc := renderTweetsMarkdown(tweets, exportLabelsFor(chinese)); !strings.Contains(doc, "- **互动**: 赞 1 ·") || !strings.Contains(doc, "- yes: 2 票") {
		t.Fatalf("unexpected Chinese export: %s", doc)
	}
}
