package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"

	"github.com/chenbin3625/open-Xdownload/internal/downloader"
	"github.com/chenbin3625/open-Xdownload/internal/parser"
)

func nowUTC() time.Time { return time.Now().UTC() }

// Selections are the posts picked in a preview, kept until their job is deleted. They
// live in files next to the database rather than in a table: the schema version would
// otherwise have to change, and older builds could no longer open the database. The file
// is named after the job input, so retrying a job finds the same selection.
func (s *Store) selectionDir() string {
	return filepath.Join(s.dataDir, "selections")
}

func selectionFile(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:16]) + ".json"
}

// CreateSelectedPostsJob stores the picked posts and queues the job that archives them.
func (s *Store) CreateSelectedPostsJob(ctx context.Context, key string, mode ArchiveMode, posts []parser.TweetData) (Job, error) {
	if len(posts) == 0 {
		return Job{}, ErrValidation("请至少选择一条推文")
	}
	s.selectionMu.Lock()
	defer s.selectionMu.Unlock()
	if err := s.pruneSelections(ctx); err != nil {
		return Job{}, err
	}
	payload, err := json.Marshal(posts)
	if err != nil {
		return Job{}, err
	}
	dir := s.selectionDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Job{}, err
	}
	target := filepath.Join(dir, selectionFile(key))
	temp, err := os.CreateTemp(dir, "new-*.tmp")
	if err != nil {
		return Job{}, err
	}
	defer os.Remove(temp.Name()) // no-op after the rename
	_, err = temp.Write(payload)
	if closeErr := temp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(temp.Name(), target)
	}
	if err != nil {
		return Job{}, err
	}
	job, err := s.CreateArchiveJob(ctx, JobDraft{
		Kind: JobKindSelected, Input: key, Title: fmt.Sprintf("已选 %d 条推文", len(posts)), ArchiveMode: mode,
	})
	if err != nil {
		_ = os.Remove(target)
	}
	return job, err
}

// pruneSelections removes the selections whose jobs were deleted.
func (s *Store) pruneSelections(ctx context.Context) error {
	entries, err := os.ReadDir(s.selectionDir())
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	keys := []string{}
	if err := s.db.SelectContext(ctx, &keys, `SELECT DISTINCT input FROM jobs WHERE kind = ?`, JobKindSelected); err != nil {
		return err
	}
	known := make(map[string]bool, len(keys))
	for _, key := range keys {
		known[selectionFile(key)] = true
	}
	for _, entry := range entries {
		if !entry.IsDir() && !known[entry.Name()] {
			_ = os.Remove(filepath.Join(s.selectionDir(), entry.Name()))
		}
	}
	return nil
}

// SelectedPosts returns the posts stored for a selected-posts job.
func (s *Store) SelectedPosts(key string) ([]parser.TweetData, error) {
	payload, err := os.ReadFile(filepath.Join(s.selectionDir(), selectionFile(key)))
	if err != nil {
		return nil, err
	}
	posts := []parser.TweetData{}
	return posts, json.Unmarshal(payload, &posts)
}

// TweetJobResult is what a job recorded for one post.
type TweetJobResult struct {
	TweetID     string `db:"tweet_id"`
	MediaStatus string `db:"media_status"`
	MediaError  string `db:"media_error"`
}

// JobTweetResults returns the posts a job has reached so far, by tweet ID.
func (s *Store) JobTweetResults(ctx context.Context, jobID int64) (map[string]TweetJobResult, error) {
	rows := []TweetJobResult{}
	if err := s.db.SelectContext(ctx, &rows, `SELECT tweet_id, media_status, media_error FROM tweet_jobs WHERE job_id = ?`, jobID); err != nil {
		return nil, err
	}
	results := make(map[string]TweetJobResult, len(rows))
	for _, row := range rows {
		results[row.TweetID] = row
	}
	return results, nil
}

// SavedMediaURLs reports which of the media URLs were downloaded before: true when a
// file is still there, false when every recorded file has gone. URLs never downloaded
// are left out.
func (s *Store) SavedMediaURLs(ctx context.Context, urls []string) (map[string]bool, error) {
	files, err := s.SavedMediaDownloads(ctx, urls)
	if err != nil {
		return nil, err
	}
	saved := make(map[string]bool, len(files))
	for raw, id := range files {
		saved[raw] = id > 0
	}
	return saved, nil
}

// SavedMediaDownloads maps each media URL downloaded before to the record of a file that
// is still there (the newest one), or to 0 when every recorded file has gone. URLs never
// downloaded are left out.
func (s *Store) SavedMediaDownloads(ctx context.Context, urls []string) (map[string]int64, error) {
	saved := map[string]int64{}
	byKey := map[string][]string{}
	for _, raw := range urls {
		if key := downloader.MediaIdentity(raw); key != "" {
			byKey[key] = append(byKey[key], raw)
		}
	}
	keys := make([]string, 0, len(byKey))
	for key := range byKey {
		keys = append(keys, key)
	}
	type stored struct {
		ID       int64  `db:"id"`
		MediaKey string `db:"media_key"`
		FilePath string `db:"file_path"`
	}
	present := map[string]int64{}
	checked, exists := map[string]bool{}, map[string]bool{}
	for len(keys) > 0 {
		size := min(len(keys), 400)
		query, args, err := sqlx.In(`SELECT id, media_key, file_path FROM downloads WHERE file_path <> '' AND media_key IN (?) ORDER BY id DESC`, keys[:size])
		if err != nil {
			return nil, err
		}
		keys = keys[size:]
		rows := []stored{}
		if err := s.db.SelectContext(ctx, &rows, s.db.Rebind(query), args...); err != nil {
			return nil, err
		}
		for _, row := range rows {
			if _, ok := present[row.MediaKey]; !ok {
				present[row.MediaKey] = 0
			}
			if present[row.MediaKey] > 0 {
				continue
			}
			// Several records can share one file: look at each file once.
			if !checked[row.FilePath] {
				checked[row.FilePath] = true
				exists[row.FilePath] = storedFileExists(row.FilePath)
			}
			if exists[row.FilePath] {
				present[row.MediaKey] = row.ID
			}
		}
	}
	for key, id := range present {
		for _, raw := range byKey[key] {
			saved[raw] = id
		}
	}
	return saved, nil
}

func storedFileExists(path string) bool {
	if strings.Contains(path, "://") {
		return true
	}
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Size() > 0
}

// ArchivedTweetIDs reports which of the tweets are already in the archive.
func (s *Store) ArchivedTweetIDs(ctx context.Context, ids []string) (map[string]bool, error) {
	return s.knownSet(ctx, `SELECT tweet_id FROM tweet_jobs WHERE body_status = 'archived' AND tweet_id IN (?)`, ids)
}

// TimelineMemberIDs reports which of the tweets an earlier job of the same saved list
// (bookmarks, likes) already collected. excludeJobID is the running job itself.
func (s *Store) TimelineMemberIDs(ctx context.Context, kind JobKind, input string, excludeJobID int64, ids []string) (map[string]bool, error) {
	return s.knownSet(ctx, `
SELECT DISTINCT tj.tweet_id FROM tweet_jobs tj JOIN jobs j ON j.id = tj.job_id
WHERE j.kind = ? AND j.input = ? AND j.id <> ? AND tj.tweet_id IN (?)`, ids, kind, input, excludeJobID)
}

func (s *Store) knownSet(ctx context.Context, query string, ids []string, args ...any) (map[string]bool, error) {
	found, err := s.selectKnown(ctx, query, ids, args...)
	if err != nil {
		return nil, err
	}
	known := make(map[string]bool, len(found))
	for _, id := range found {
		known[id] = true
	}
	return known, nil
}

// selectKnown runs an IN query in chunks; values bind to the last placeholder.
func (s *Store) selectKnown(ctx context.Context, query string, values []string, args ...any) ([]string, error) {
	result := []string{}
	for len(values) > 0 {
		size := min(len(values), 400)
		chunk := make([]string, 0, size)
		for _, value := range values[:size] {
			chunk = append(chunk, strings.TrimSpace(value))
		}
		values = values[size:]
		expanded, bound, err := sqlx.In(query, append(append([]any{}, args...), chunk)...)
		if err != nil {
			return nil, err
		}
		found := []string{}
		if err := s.db.SelectContext(ctx, &found, s.db.Rebind(expanded), bound...); err != nil {
			return nil, err
		}
		result = append(result, found...)
	}
	return result, nil
}
