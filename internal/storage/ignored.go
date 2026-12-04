package storage

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/chenbin3625/open-Xdownload/internal/downloader"
	"github.com/jmoiron/sqlx"
)

// The ignore list holds posts and media the user deleted and does not want back: archive
// jobs (schedules included) skip them, so an automatic run does not download them again.
// A post is keyed by its ID, a media file by its media identity (downloader.MediaIdentity).
const (
	IgnoredTweet = "tweet"
	IgnoredMedia = "media"
)

// IgnoredItem is one entry of the ignore list, with enough to recognise it in a list.
type IgnoredItem struct {
	Kind       string    `db:"kind" json:"kind"`
	Key        string    `db:"item_key" json:"key"`
	TweetID    string    `db:"tweet_id" json:"tweetId"`
	AuthorID   string    `db:"author_id" json:"authorId"`
	ScreenName string    `db:"screen_name" json:"screenName"`
	MediaURL   string    `db:"media_url" json:"mediaUrl"`
	PreviewURL string    `db:"preview_url" json:"previewUrl"`
	Text       string    `db:"text" json:"text"`
	CreatedAt  time.Time `db:"created_at" json:"createdAt"`
}

func (s *Store) addIgnored(ctx context.Context, items []IgnoredItem) (int, error) {
	if len(items) == 0 {
		return 0, nil
	}
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	now := time.Now().UTC()
	added := 0
	for _, item := range items {
		if strings.TrimSpace(item.Key) == "" {
			continue
		}
		if len(item.Text) > 280 {
			item.Text = item.Text[:280]
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO ignored_items
			(kind, item_key, tweet_id, author_id, screen_name, media_url, preview_url, text, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(kind, item_key) DO NOTHING`,
			item.Kind, item.Key, item.TweetID, item.AuthorID, item.ScreenName, item.MediaURL, item.PreviewURL, item.Text, now)
		if err != nil {
			return 0, err
		}
		if n, err := res.RowsAffected(); err == nil {
			added += int(n)
		}
	}
	// A failed post that is now ignored must not come back through the retry queue.
	for _, item := range items {
		if item.Kind == IgnoredTweet {
			if _, err := tx.ExecContext(ctx, `DELETE FROM failed_tweets WHERE tweet_id = ?`, item.Key); err != nil {
				return 0, err
			}
		}
	}
	return added, tx.Commit()
}

// IgnoreTweets adds posts to the ignore list. Call it before deleting them: the entry keeps
// the author and text from the archive so the list stays readable.
func (s *Store) IgnoreTweets(ctx context.Context, tweetIDs []string) (int, error) {
	items := []IgnoredItem{}
	seen := map[string]bool{}
	for _, raw := range tweetIDs {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		item := IgnoredItem{Kind: IgnoredTweet, Key: id, TweetID: id}
		var row struct {
			AuthorID   string `db:"author_id"`
			ScreenName string `db:"screen_name"`
			Body       string `db:"body"`
		}
		err := s.db.GetContext(ctx, &row, `SELECT author_id, screen_name, body FROM tweets WHERE id = ?`, id)
		if err != nil && err != sql.ErrNoRows {
			return 0, err
		}
		item.AuthorID, item.ScreenName, item.Text = row.AuthorID, row.ScreenName, row.Body
		_ = s.db.GetContext(ctx, &item.PreviewURL, `SELECT preview_url FROM downloads WHERE tweet_id = ? AND preview_url <> '' ORDER BY id LIMIT 1`, id)
		items = append(items, item)
	}
	return s.addIgnored(ctx, items)
}

// IgnoreDownloads adds the media of these download records to the ignore list. Call it
// before deleting them.
func (s *Store) IgnoreDownloads(ctx context.Context, ids []int64) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	query, args, err := sqlx.In(`SELECT d.media_key, d.media_url, d.preview_url, d.tweet_id,
		COALESCE(t.author_id, '') AS author_id, COALESCE(t.screen_name, '') AS screen_name, COALESCE(t.body, '') AS body
		FROM downloads d LEFT JOIN tweets t ON t.id = d.tweet_id WHERE d.id IN (?)`, ids)
	if err != nil {
		return 0, err
	}
	rows := []struct {
		MediaKey   string `db:"media_key"`
		MediaURL   string `db:"media_url"`
		PreviewURL string `db:"preview_url"`
		TweetID    string `db:"tweet_id"`
		AuthorID   string `db:"author_id"`
		ScreenName string `db:"screen_name"`
		Body       string `db:"body"`
	}{}
	if err := s.db.SelectContext(ctx, &rows, s.db.Rebind(query), args...); err != nil {
		return 0, err
	}
	items := make([]IgnoredItem, 0, len(rows))
	for _, row := range rows {
		key := row.MediaKey
		if key == "" {
			key = downloader.MediaIdentity(row.MediaURL)
		}
		items = append(items, IgnoredItem{Kind: IgnoredMedia, Key: key, TweetID: row.TweetID, AuthorID: row.AuthorID,
			ScreenName: row.ScreenName, MediaURL: row.MediaURL, PreviewURL: row.PreviewURL, Text: row.Body})
	}
	return s.addIgnored(ctx, items)
}

// IgnoredSets reports which of the posts and media URLs are on the ignore list.
func (s *Store) IgnoredSets(ctx context.Context, tweetIDs []string, mediaURLs []string) (tweets map[string]bool, media map[string]bool, err error) {
	tweets, err = s.knownSet(ctx, `SELECT item_key FROM ignored_items WHERE kind = ? AND item_key IN (?)`, tweetIDs, IgnoredTweet)
	if err != nil {
		return nil, nil, err
	}
	byKey := map[string][]string{}
	keys := []string{}
	for _, raw := range mediaURLs {
		key := downloader.MediaIdentity(raw)
		if key == "" {
			continue
		}
		if _, ok := byKey[key]; !ok {
			keys = append(keys, key)
		}
		byKey[key] = append(byKey[key], raw)
	}
	found, err := s.knownSet(ctx, `SELECT item_key FROM ignored_items WHERE kind = ? AND item_key IN (?)`, keys, IgnoredMedia)
	if err != nil {
		return nil, nil, err
	}
	media = map[string]bool{}
	for key := range found {
		for _, raw := range byKey[key] {
			media[raw] = true
		}
	}
	return tweets, media, nil
}

// ListIgnored lists the ignore list, newest first.
func (s *Store) ListIgnored(ctx context.Context) ([]IgnoredItem, error) {
	items := []IgnoredItem{}
	err := s.db.SelectContext(ctx, &items, `SELECT * FROM ignored_items ORDER BY created_at DESC, item_key`)
	return items, err
}

// Unignore takes an entry off the ignore list; the next run may download it again.
func (s *Store) Unignore(ctx context.Context, kind, key string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM ignored_items WHERE kind = ? AND item_key = ?`, kind, key)
	return err
}

// FillIgnoredTweet completes an ignored post with what the caller knows of it, for a post
// that was never archived: only empty fields are filled.
func (s *Store) FillIgnoredTweet(ctx context.Context, item IgnoredItem) error {
	text := item.Text
	if len(text) > 280 {
		text = text[:280]
	}
	_, err := s.db.ExecContext(ctx, `UPDATE ignored_items SET
		author_id = CASE WHEN author_id = '' THEN ? ELSE author_id END,
		screen_name = CASE WHEN screen_name = '' THEN ? ELSE screen_name END,
		preview_url = CASE WHEN preview_url = '' THEN ? ELSE preview_url END,
		text = CASE WHEN text = '' THEN ? ELSE text END
		WHERE kind = ? AND item_key = ?`,
		item.AuthorID, item.ScreenName, item.PreviewURL, text, IgnoredTweet, strings.TrimSpace(item.TweetID))
	return err
}
