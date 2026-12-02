package jobs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/chenbin3625/open-Xdownload/internal/parser"
	"github.com/chenbin3625/open-Xdownload/internal/xapi"
)

const (
	// A refresh walks from the top until this many pages in a row hold nothing new.
	refreshKnownPages = 2
	refreshMaxPages   = 10
	// Writing a long list on every page would be slow; it is written at most this often
	// while loading, and always when loading ends.
	previewSaveEvery = 3 * time.Second
)

// previewCache is a saved preview list. Lists are kept as files next to the database:
// they are large, replaced as a whole, and need no queries.
type previewCache struct {
	Kind     string       `json:"kind"`
	Input    string       `json:"input"`
	SavedAt  time.Time    `json:"savedAt"`
	Cursor   string       `json:"cursor"`
	Complete bool         `json:"complete"`
	User     xapi.User    `json:"user"`
	Posts    []cachedPost `json:"posts"`
}

type cachedPost struct {
	parser.TweetData
	// GoneAt is set when a check of the whole list no longer found the post on X.
	GoneAt *time.Time `json:"goneAt,omitempty"`
}

func previewCacheKey(kind, input string) string {
	sum := sha256.Sum256([]byte(kind + "\x00" + strings.ToLower(input)))
	return hex.EncodeToString(sum[:16])
}

func (m *Manager) previewCachePath(kind, input string) string {
	return filepath.Join(m.store.DataDir(), "previews", previewCacheKey(kind, input)+".json")
}

// loadPreviewCache fills a new session from its saved list, if there is one.
func (m *Manager) loadPreviewCache(session *previewSession) (time.Time, bool) {
	raw, err := os.ReadFile(m.previewCachePath(session.kind, session.input))
	if err != nil {
		return time.Time{}, false
	}
	cache := previewCache{}
	if err := json.Unmarshal(raw, &cache); err != nil || cache.Kind != session.kind {
		return time.Time{}, false
	}
	// An empty finished list says nothing worth keeping; reading it again costs a page.
	if cache.Complete && len(cache.Posts) == 0 {
		return time.Time{}, false
	}
	session.cursor, session.complete, session.user = cache.Cursor, cache.Complete, cache.User
	for _, post := range cache.Posts {
		if _, ok := session.posts[post.ID]; post.ID == "" || ok {
			continue
		}
		session.posts[post.ID] = post.TweetData
		session.order = append(session.order, post.ID)
		if post.GoneAt != nil {
			session.gone[post.ID] = *post.GoneAt
		}
	}
	return cache.SavedAt, true
}

// savePreviewCache writes the list of a session; callers hold session.mu.
func (m *Manager) savePreviewCache(session *previewSession, force bool) error {
	now := time.Now().UTC()
	if !force && now.Sub(session.savedAt) < previewSaveEvery {
		session.unsaved = true
		return nil
	}
	session.dataMu.Lock()
	cache := previewCache{Kind: session.kind, Input: session.input, SavedAt: now, Cursor: session.cursor, Complete: session.complete, User: session.user, Posts: make([]cachedPost, 0, len(session.order))}
	for _, id := range session.order {
		post := cachedPost{TweetData: session.posts[id]}
		if at, ok := session.gone[id]; ok {
			post.GoneAt = &at
		}
		cache.Posts = append(cache.Posts, post)
	}
	session.dataMu.Unlock()
	raw, err := json.Marshal(cache)
	if err != nil {
		return err
	}
	path := m.previewCachePath(session.kind, session.input)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(path), "save-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name()) // no-op after the rename
	_, err = temp.Write(raw)
	if closeErr := temp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(temp.Name(), path)
	}
	if err == nil {
		session.savedAt, session.unsaved = now, false
	}
	return err
}

// refreshTop adds what appeared at the top of a saved list since it was saved, walking
// down until it only meets known posts. Older pages continue from the saved cursor.
// Callers hold session.mu.
func (m *Manager) refreshTop(ctx context.Context, session *previewSession) (int, error) {
	cursor, complete := session.cursor, session.complete
	defer func() { session.cursor, session.complete = cursor, complete }()
	session.cursor = ""
	added := []string{}
	knownPages := 0
	for page := 0; page < refreshMaxPages; page++ {
		tweets, next, done, err := m.fetchPreviewPage(ctx, session)
		if err != nil {
			session.dataMu.Lock()
			session.order = append(added, session.order...)
			session.dataMu.Unlock()
			return len(added), err
		}
		fresh := 0
		session.dataMu.Lock()
		for _, tweet := range tweets {
			if _, ok := session.posts[tweet.ID]; tweet.ID == "" || ok {
				continue
			}
			session.posts[tweet.ID] = tweet
			added = append(added, tweet.ID)
			fresh++
		}
		session.dataMu.Unlock()
		if fresh == 0 {
			knownPages++
		} else {
			knownPages = 0
		}
		if done || next == "" || len(tweets) == 0 || knownPages >= refreshKnownPages {
			break
		}
		session.cursor = next
	}
	session.dataMu.Lock()
	session.order = append(added, session.order...)
	session.dataMu.Unlock()
	return len(added), nil
}

// RecheckPreview walks a saved list again from the top. Posts the walk no longer meets
// stay in the list, marked as gone from X, so whatever was downloaded keeps its post.
func (m *Manager) RecheckPreview(id string) error {
	session, err := m.previews.get(id)
	if err != nil {
		return err
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	session.cursor, session.complete, session.emptyPages = "", false, 0
	session.scanning, session.seen, session.lastSeen = true, map[string]bool{}, ""
	return nil
}

// mergePage adds a fetched page to the list; callers hold session.mu. It returns the posts
// that are new to the list. While rechecking, new posts go where the walk met them.
func (session *previewSession) mergePage(tweets []parser.TweetData) []parser.TweetData {
	session.dataMu.Lock()
	defer session.dataMu.Unlock()
	fresh := []parser.TweetData{}
	for _, tweet := range tweets {
		if tweet.ID == "" {
			continue
		}
		_, known := session.posts[tweet.ID]
		if session.scanning {
			session.seen[tweet.ID] = true
		}
		if known {
			session.lastSeen = tweet.ID
			continue
		}
		session.posts[tweet.ID] = tweet
		fresh = append(fresh, tweet)
		if !session.scanning {
			session.order = append(session.order, tweet.ID)
			continue
		}
		position := 0
		if session.lastSeen != "" {
			for index, id := range session.order {
				if id == session.lastSeen {
					position = index + 1
					break
				}
			}
		}
		session.order = append(session.order[:position], append([]string{tweet.ID}, session.order[position:]...)...)
		session.lastSeen = tweet.ID
	}
	return fresh
}

// finishRecheck marks what a full walk did not meet; callers hold session.mu.
func (session *previewSession) finishRecheck() {
	session.dataMu.Lock()
	defer session.dataMu.Unlock()
	now := time.Now().UTC()
	for _, id := range session.order {
		if session.seen[id] {
			delete(session.gone, id)
		} else if _, ok := session.gone[id]; !ok {
			session.gone[id] = now
		}
	}
	session.scanning, session.seen, session.lastSeen = false, nil, ""
}

func (session *previewSession) orderedPosts() []parser.TweetData {
	session.dataMu.Lock()
	defer session.dataMu.Unlock()
	posts := make([]parser.TweetData, 0, len(session.order))
	for _, id := range session.order {
		posts = append(posts, session.posts[id])
	}
	return posts
}

func (session *previewSession) goneTimes() map[string]time.Time {
	session.dataMu.Lock()
	defer session.dataMu.Unlock()
	gone := make(map[string]time.Time, len(session.gone))
	for id, at := range session.gone {
		gone[id] = at
	}
	return gone
}
