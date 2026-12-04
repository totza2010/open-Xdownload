package jobs

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chenbin3625/open-Xdownload/internal/config"
	"github.com/chenbin3625/open-Xdownload/internal/parser"
	"github.com/chenbin3625/open-Xdownload/internal/storage"
	"github.com/chenbin3625/open-Xdownload/internal/xapi"
)

// Preview sources. They list posts only; nothing is downloaded until a selection is queued.
const (
	PreviewBookmarks  = "bookmarks"
	PreviewLikes      = "likes"
	PreviewUserMedia  = "user_media"
	PreviewUserTweets = "user_tweets"
)

const (
	previewTTL         = 2 * time.Hour
	previewPageTimeout = 50 * time.Second
	maxPreviewSessions = 12
	maxPreviewPosts    = 10000
	// Small batches keep the per-post status of a preview current.
	selectedBatchSize   = 5
	savedListKnownPages = 2
)

var errPreviewPageDone = errors.New("preview page captured")

// errSavedListKnown ends a saved-list walk once it only meets posts collected before.
var errSavedListKnown = errors.New("saved list already collected")

type previewSession struct {
	// mu serializes page fetches and guards the paging state.
	mu       sync.Mutex
	kind     string
	input    string
	user     xapi.User
	cursor   string
	complete bool
	// emptyPages counts consecutive pages without new posts: X keeps returning a cursor
	// at the end of a list.
	emptyPages int
	// savedAt and unsaved track writing the list to its file.
	savedAt time.Time
	unsaved bool
	// scanning is set while the whole list is walked again; seen collects what the walk
	// met and lastSeen is where new posts go.
	scanning bool
	seen     map[string]bool
	lastSeen string
	// dataMu guards everything below, so reading never waits for a page fetch.
	dataMu sync.Mutex
	posts  map[string]parser.TweetData
	order  []string
	gone   map[string]time.Time
	jobs   []previewJob
	// used is guarded by previewStore.mu.
	used time.Time
}

type previewStore struct {
	mu       sync.Mutex
	sessions map[string]*previewSession
}

// PreviewPost is one listed post plus what is already stored locally.
type PreviewPost struct {
	parser.TweetData
	// SavedMedia counts the media of this post that are already downloaded.
	SavedMedia int `json:"savedMedia"`
	// MissingMedia counts media that were downloaded but whose files are gone.
	MissingMedia int `json:"missingMedia"`
	// Archived reports whether the text of this post is already archived.
	Archived bool `json:"archived"`
	// GoneAt is set when the last check of the whole list no longer found the post on X.
	GoneAt *time.Time `json:"goneAt,omitempty"`
	// LocalMedia maps a media ID to the download record of its file on this server, so
	// the page can show the stored copy instead of fetching it from X again.
	LocalMedia map[string]int64 `json:"localMedia,omitempty"`
	// Ignored is set for a post on the ignore list; IgnoredMedia lists ignored media IDs.
	Ignored      bool     `json:"ignored,omitempty"`
	IgnoredMedia []string `json:"ignoredMedia,omitempty"`
}

// PreviewPage is the result of loading one more page of a preview.
type PreviewPage struct {
	ID       string        `json:"id"`
	Items    []PreviewPost `json:"items"`
	Complete bool          `json:"complete"`
	// Profile is set on the first page of an account preview.
	Profile *PreviewProfile `json:"profile,omitempty"`
	// Replace says Items is the whole list rather than posts to add.
	Replace bool `json:"replace,omitempty"`
	// SavedAt is when a saved list shown again was last updated; NewCount is how many
	// posts the refresh found on top, RefreshError why it could not look.
	SavedAt      *time.Time `json:"savedAt,omitempty"`
	NewCount     int        `json:"newCount"`
	RefreshError string     `json:"refreshError,omitempty"`
}

// PreviewProfile describes the previewed account.
type PreviewProfile struct {
	ID          string `json:"id"`
	ScreenName  string `json:"screenName"`
	Name        string `json:"name"`
	AvatarURL   string `json:"avatarUrl"`
	BannerURL   string `json:"bannerUrl"`
	Description string `json:"description"`
	Location    string `json:"location"`
	Website     string `json:"website"`
	JoinedAt    string `json:"joinedAt"`
	Posts       int    `json:"posts"`
	Following   int    `json:"following"`
	Followers   int    `json:"followers"`
	Media       int    `json:"media"`
	Protected   bool   `json:"protected"`
}

func previewProfile(user xapi.User) *PreviewProfile {
	if user.ID == "" {
		return nil
	}
	return &PreviewProfile{
		ID: user.ID, ScreenName: user.ScreenName, Name: user.Name, AvatarURL: user.AvatarURL, BannerURL: user.BannerURL,
		Description: user.Description, Location: user.Location, Website: user.Website, JoinedAt: user.JoinedAt,
		Posts: user.StatusesCount, Following: user.FriendsCount, Followers: user.FollowersCount, Media: user.MediaCount, Protected: user.Protected,
	}
}

// StartPreview opens a preview and loads its first page.
func (m *Manager) StartPreview(ctx context.Context, kind, input string) (PreviewPage, error) {
	kind, input = strings.TrimSpace(kind), strings.TrimSpace(input)
	switch kind {
	case PreviewBookmarks:
		input = strings.TrimPrefix(input, "folder:")
	case PreviewLikes:
		input = storage.NormalizeUserTarget(input)
	case PreviewUserMedia, PreviewUserTweets:
		input = storage.NormalizeUserTarget(input)
		if input == "" {
			return PreviewPage{}, storage.ErrValidation("请输入要预览的用户")
		}
	default:
		return PreviewPage{}, storage.ErrValidation("不支持的预览来源")
	}
	id, err := randomHex(16)
	if err != nil {
		return PreviewPage{}, err
	}
	session := &previewSession{kind: kind, input: input, posts: map[string]parser.TweetData{}, gone: map[string]time.Time{}}
	var page PreviewPage
	savedAt, ok := time.Time{}, false
	if openID, open := m.previews.find(kind, input); open != nil {
		id, session = openID, open
		session.mu.Lock()
		savedAt, ok = session.savedAt, true
		if savedAt.IsZero() {
			savedAt = time.Now().UTC()
		}
		session.mu.Unlock()
	} else {
		savedAt, ok = m.loadPreviewCache(session)
	}
	if ok {
		// A saved list shows at once; only its top is fetched again.
		session.mu.Lock()
		added, refreshErr := m.refreshTop(ctx, session)
		if refreshErr != nil {
			page.RefreshError = previewError(refreshErr).Error()
		}
		if added > 0 {
			_ = m.savePreviewCache(session, true)
		}
		session.mu.Unlock()
		items, err := m.describePreviewPosts(ctx, session.orderedPosts(), session.goneTimes())
		if err != nil {
			return PreviewPage{}, err
		}
		page.Items, page.Complete, page.Replace, page.SavedAt, page.NewCount = items, session.complete, true, &savedAt, added
	} else {
		first, err := m.loadPreviewPage(ctx, session)
		if err != nil {
			return PreviewPage{}, err
		}
		page = first
	}
	// A previewed account is one the user is interested in.
	if user := session.user; user.ID != "" && user.ScreenName != "" {
		if _, err := m.store.UpsertUser(ctx, storageUser(user)); err != nil {
			return PreviewPage{}, err
		}
	}
	m.previews.put(id, session, func(evicted *previewSession) {
		evicted.mu.Lock()
		defer evicted.mu.Unlock()
		if evicted.unsaved {
			_ = m.savePreviewCache(evicted, true)
		}
	})
	page.ID, page.Profile = id, previewProfile(session.user)
	return page, nil
}

// MorePreview loads the next page of an open preview.
func (m *Manager) MorePreview(ctx context.Context, id string) (PreviewPage, error) {
	session, err := m.previews.get(id)
	if err != nil {
		return PreviewPage{}, err
	}
	page, err := m.loadPreviewPage(ctx, session)
	page.ID = id
	return page, err
}

// DownloadPreview queues a job for the selected posts of a preview.
func (m *Manager) DownloadPreview(ctx context.Context, id string, tweetIDs []string, mode storage.ArchiveMode) (storage.Job, error) {
	if !mode.Valid() {
		return storage.Job{}, storage.ErrValidation("无效的归档模式")
	}
	session, err := m.previews.get(id)
	if err != nil {
		return storage.Job{}, err
	}
	session.dataMu.Lock()
	posts := make([]parser.TweetData, 0, len(tweetIDs))
	picked := make([]string, 0, len(tweetIDs))
	seen := map[string]bool{}
	for _, tweetID := range tweetIDs {
		if post, ok := session.posts[tweetID]; ok && !seen[tweetID] {
			seen[tweetID] = true
			posts = append(posts, post)
			picked = append(picked, tweetID)
		}
	}
	label := session.kind
	if session.input != "" {
		label += " " + session.input
	}
	session.dataMu.Unlock()
	suffix, err := randomHex(4)
	if err != nil {
		return storage.Job{}, err
	}
	job, err := m.store.CreateSelectedPostsJob(ctx, label+" #"+suffix, mode, posts)
	if err != nil {
		return storage.Job{}, err
	}
	session.dataMu.Lock()
	session.jobs = append(session.jobs, previewJob{id: job.ID, tweetIDs: picked})
	session.dataMu.Unlock()
	m.publishJob(ctx, "job.created", job)
	m.Notify()
	return job, nil
}

// loadPreviewPage reuses the archive walkers and stops them after one page.
func (m *Manager) loadPreviewPage(ctx context.Context, session *previewSession) (PreviewPage, error) {
	session.mu.Lock()
	defer session.mu.Unlock()
	if session.complete {
		return PreviewPage{Items: []PreviewPost{}, Complete: true}, nil
	}
	if len(session.posts) >= maxPreviewPosts {
		return PreviewPage{}, storage.ErrValidation(fmt.Sprintf("一次预览最多 %d 条推文，请先下载已选内容", maxPreviewPosts))
	}
	tweets, next, complete, err := m.fetchPreviewPage(ctx, session)
	if err != nil {
		return PreviewPage{}, err
	}
	session.cursor = next
	session.complete = complete || next == ""
	fresh := session.mergePage(tweets)
	if len(tweets) == 0 {
		session.emptyPages++
	} else {
		session.emptyPages = 0
	}
	session.complete = session.complete || session.emptyPages >= xapi.MaxConsecutiveEmptyPages
	if session.scanning && session.complete {
		session.finishRecheck()
		if err := m.savePreviewCache(session, true); err != nil {
			return PreviewPage{}, err
		}
		items, err := m.describePreviewPosts(ctx, session.orderedPosts(), session.goneTimes())
		if err != nil {
			return PreviewPage{}, err
		}
		return PreviewPage{Items: items, Complete: true, Replace: true}, nil
	}
	if err := m.savePreviewCache(session, session.complete || session.savedAt.IsZero()); err != nil {
		return PreviewPage{}, err
	}
	items, err := m.describePreviewPosts(ctx, fresh, nil)
	if err != nil {
		return PreviewPage{}, err
	}
	return PreviewPage{Items: items, Complete: session.complete}, nil
}

// fetchPreviewPage reads the page at the session cursor; callers hold session.mu.
func (m *Manager) fetchPreviewPage(ctx context.Context, session *previewSession) ([]parser.TweetData, string, bool, error) {
	cfg, err := m.store.GetConfig(ctx)
	if err != nil {
		return nil, "", false, err
	}
	pool, err := m.XSource(ctx, cfg)
	if err != nil {
		return nil, "", false, previewError(err)
	}
	// Report a rate limit at once instead of holding the request until it clears.
	walkCtx, cancel := context.WithTimeout(xapi.WithYieldToScheduler(ctx), previewPageTimeout)
	defer cancel()
	var tweets []parser.TweetData
	var next string
	captured, complete := false, false
	capture := func(page []parser.TweetData, cursor string, done bool) error {
		if !captured {
			captured, tweets, next, complete = true, page, cursor, done
		}
		return errPreviewPageDone
	}
	if err := m.walkPreview(walkCtx, pool, cfg, session, capture); !captured {
		if err != nil {
			return nil, "", false, previewError(err)
		}
		complete = true
	}
	return tweets, next, complete, nil
}

func (m *Manager) walkPreview(ctx context.Context, pool xapi.Source, cfg config.AppConfig, session *previewSession, capture func([]parser.TweetData, string, bool) error) error {
	parseOpts := parserOptionsFromConfig(cfg)
	parseOpts.RequireRelated = true
	options := xapi.TweetTimelineOptions{Cursor: session.cursor, Parse: parseOpts}
	save := func(page xapi.TweetTimelinePage) error { return capture(page.Tweets, page.Cursor, page.Complete) }

	needsUser := session.kind == PreviewUserMedia || session.kind == PreviewUserTweets ||
		(session.kind == PreviewLikes && session.input != "" && !strings.EqualFold(session.input, "self"))
	if needsUser && session.user.ID == "" {
		user, err := pool.GetUserByInput(ctx, session.input)
		if err != nil {
			return err
		}
		session.user = user
	}
	switch session.kind {
	case PreviewUserMedia:
		_, err := pool.WalkUserMedia(ctx, session.user, xapi.UserMediaTimelineOptions{Cursor: session.cursor, Parse: parseOpts}, func(page xapi.UserMediaTimelinePage) error {
			return capture(page.Tweets, page.Cursor, page.Complete)
		})
		return err
	case PreviewUserTweets:
		return pool.WalkUserTweets(ctx, session.user, options, save)
	}
	extended, ok := pool.(xapi.ExtendedSource)
	if !ok {
		return errors.New("当前数据源不支持预览")
	}
	if session.kind == PreviewLikes {
		return extended.WalkLikes(ctx, session.user, options, save)
	}
	return extended.WalkBookmarks(ctx, session.input, options, save)
}

func (m *Manager) describePreviewPosts(ctx context.Context, tweets []parser.TweetData, gone map[string]time.Time) ([]PreviewPost, error) {
	ids, urls := []string{}, []string{}
	for _, tweet := range tweets {
		ids = append(ids, tweet.ID)
		for _, media := range tweet.Media {
			if mediaURL := bestMediaURL(media); mediaURL != "" {
				urls = append(urls, mediaURL)
			}
		}
	}
	archived, err := m.store.ArchivedTweetIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	saved, err := m.store.SavedMediaDownloads(ctx, urls)
	if err != nil {
		return nil, err
	}
	ignoredTweets, ignoredMedia, err := m.store.IgnoredSets(ctx, ids, urls)
	if err != nil {
		return nil, err
	}
	items := make([]PreviewPost, 0, len(tweets))
	for _, tweet := range tweets {
		item := PreviewPost{TweetData: tweet, Archived: archived[tweet.ID], Ignored: ignoredTweets[tweet.ID]}
		if at, ok := gone[tweet.ID]; ok {
			item.GoneAt = &at
		}
		for _, media := range tweet.Media {
			mediaURL := bestMediaURL(media)
			if ignoredMedia[mediaURL] && media.ID != "" {
				item.IgnoredMedia = append(item.IgnoredMedia, media.ID)
			}
			id, ok := saved[mediaURL]
			switch {
			case ok && id > 0:
				item.SavedMedia++
				if media.ID != "" {
					if item.LocalMedia == nil {
						item.LocalMedia = map[string]int64{}
					}
					item.LocalMedia[media.ID] = id
				}
			case ok:
				item.MissingMedia++
			}
		}
		items = append(items, item)
	}
	return items, nil
}

func previewError(err error) error {
	var userFacing *storage.UserFacingError
	if errors.As(err, &userFacing) {
		return err
	}
	status := http.StatusBadGateway
	if _, limited := xapi.RateLimitRetryAt(err); limited {
		status = http.StatusTooManyRequests
	} else if errors.Is(err, context.DeadlineExceeded) {
		status = http.StatusGatewayTimeout
	}
	return &storage.UserFacingError{Status: status, Message: strings.TrimSpace(err.Error()), Cause: err}
}

// put stores a session and drops old ones; flush gets each dropped session, after the
// store is unlocked, so that what it has not written yet is not lost.
func (p *previewStore) put(id string, session *previewSession, flush func(*previewSession)) {
	p.mu.Lock()
	if p.sessions == nil {
		p.sessions = map[string]*previewSession{}
	}
	now := time.Now()
	session.used = now
	p.sessions[id] = session
	dropped := []*previewSession{}
	for len(p.sessions) > 0 {
		oldest := ""
		for key, item := range p.sessions {
			if now.Sub(item.used) > previewTTL {
				dropped = append(dropped, item)
				delete(p.sessions, key)
			} else if oldest == "" || item.used.Before(p.sessions[oldest].used) {
				oldest = key
			}
		}
		if len(p.sessions) <= maxPreviewSessions {
			break
		}
		dropped = append(dropped, p.sessions[oldest])
		delete(p.sessions, oldest)
	}
	p.mu.Unlock()
	for _, item := range dropped {
		if item != session {
			flush(item)
		}
	}
}

// find returns the open session for a list, if any.
func (p *previewStore) find(kind, input string) (string, *previewSession) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for id, session := range p.sessions {
		if session.kind == kind && strings.EqualFold(session.input, input) && time.Since(session.used) <= previewTTL {
			session.used = time.Now()
			return id, session
		}
	}
	return "", nil
}

func (p *previewStore) get(id string) (*previewSession, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	session, ok := p.sessions[id]
	if !ok || time.Since(session.used) > previewTTL {
		delete(p.sessions, id)
		return nil, storage.ErrNotFound("预览已过期，请重新获取", nil)
	}
	session.used = time.Now()
	return session, nil
}

func randomHex(size int) (string, error) {
	raw := make([]byte, size)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

// processSelected archives the posts picked in a preview. Archive filters do not apply:
// the user chose these posts explicitly.
func (m *Manager) processSelected(ctx context.Context, saveCtx context.Context, job storage.Job) {
	cfg, err := m.store.GetConfig(saveCtx)
	if err != nil {
		m.fail(saveCtx, job, "", err)
		return
	}
	cfg.ArchiveFilter = nil
	job.Filter, job.FilterJSON = nil, ""
	posts, err := m.store.SelectedPosts(job.Input)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			err = errors.New("所选推文已不存在，请重新预览并选择")
		}
		m.fail(saveCtx, job, "", err)
		return
	}
	job.Status = storage.JobDownloading
	job.Progress = 0.05
	m.save(saveCtx, job)
	stats := archiveStats{}
	authors := map[string]bool{}
	for _, post := range posts {
		authors[post.Author.ID] = true
	}
	stats.Users = len(authors)
	for start := 0; start < len(posts); start += selectedBatchSize {
		if m.jobCanceled(ctx, saveCtx, job.ID) {
			m.handleInterrupt(ctx, saveCtx, job)
			return
		}
		batch := posts[start:min(start+selectedBatchSize, len(posts))]
		part, err := m.archiveTweetsBatch(ctx, saveCtx, job, cfg, xapi.User{}, storage.UserEntity{}, filepath.Clean(cfg.DownloadDir), batch, nil)
		if err != nil {
			if m.jobCanceled(ctx, saveCtx, job.ID) {
				m.handleInterrupt(ctx, saveCtx, job)
				return
			}
			m.fail(saveCtx, job, "", err)
			return
		}
		stats.merge(part)
		done := start + len(batch)
		job.Progress = min(0.95, 0.05+0.9*float64(done)/float64(len(posts)))
		job.Message = fmt.Sprintf("已处理 %d 条推文，下载 %d 个媒体", done, stats.Downloaded)
		m.save(saveCtx, job)
	}
	m.completeArchive(saveCtx, job, stats, 0)
}

// sinceStopID turns the start date of the effective filter into the tweet ID that marks
// it, so timelines can stop there instead of paging through posts the filter drops.
func sinceStopID(cfg config.AppConfig, job storage.Job) string {
	filter := effectiveFilter(cfg, job)
	if filter == nil || filter.SinceDate == "" {
		return ""
	}
	since, err := time.Parse("2006-01-02", filter.SinceDate)
	if err != nil {
		return ""
	}
	// X IDs are snowflakes: milliseconds since 2010-11-04T01:42:54.657Z, shifted by 22 bits.
	millis := since.UnixMilli() - 1288834974657
	if millis <= 0 {
		return ""
	}
	return strconv.FormatInt(millis<<22, 10)
}

func newerStopID(a, b string) string {
	if a == "" || newerTweetID(b, a) {
		return b
	}
	return a
}

// savedListGuard stops an incremental bookmarks/likes run after consecutive pages that
// hold only posts an earlier run collected. Those lists are ordered by when a post was
// saved, so comparing tweet IDs would skip older posts that were saved recently.
func (m *Manager) savedListGuard(saveCtx context.Context, job storage.Job) func(xapi.TweetTimelinePage) (bool, error) {
	knownPages := 0
	return func(page xapi.TweetTimelinePage) (bool, error) {
		ids := make([]string, 0, len(page.Tweets))
		for _, tweet := range page.Tweets {
			ids = append(ids, tweet.ID)
		}
		if len(ids) == 0 {
			return false, nil
		}
		known, err := m.store.TimelineMemberIDs(saveCtx, job.Kind, job.Input, job.ID, ids)
		if err != nil {
			return false, err
		}
		if len(known) == len(ids) {
			knownPages++
		} else {
			knownPages = 0
		}
		return knownPages >= savedListKnownPages, nil
	}
}
