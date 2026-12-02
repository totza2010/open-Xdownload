package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// ArchiveWatch marks a schedule target that is only archived when a light check finds
// something new, and remembers the outcome of the last check. It is stored inside the
// target list, so the table layout is unchanged.
type ArchiveWatch struct {
	// Signature identifies what the last archived state looked like.
	Signature string     `json:"signature,omitempty"`
	CheckedAt *time.Time `json:"checkedAt,omitempty"`
	// RunAt and JobID describe the last archive job this target started.
	RunAt *time.Time `json:"runAt,omitempty"`
	JobID int64      `json:"jobId,omitempty"`
	Error string     `json:"error,omitempty"`
}

// ArchiveWatchResult is the outcome of checking one target.
type ArchiveWatchResult struct {
	Signature string
	CheckedAt time.Time
	Error     string
	// Run asks for an archive job.
	Run bool
}

// WatchableJobKind reports whether a target of this kind supports a light check.
func WatchableJobKind(kind JobKind) bool {
	return kind == JobKindUser || kind == JobKindBookmarks || kind == JobKindLikes
}

// Watches reports whether the schedule only archives targets that have something new.
func (schedule ArchiveSchedule) Watches() bool {
	for _, item := range schedule.Items {
		if item.Watch != nil {
			return true
		}
	}
	return false
}

// WatchKey identifies a target inside a schedule.
func (item ArchiveScheduleItem) WatchKey() string {
	return string(item.Kind) + "\x00" + strings.ToLower(strings.TrimSpace(item.Input))
}

func validateArchiveWatch(items []ArchiveScheduleItem) error {
	if !(ArchiveSchedule{Items: items}).Watches() {
		return nil
	}
	for _, item := range items {
		if !WatchableJobKind(item.Kind) {
			return ErrValidation("「有新推文时」仅支持用户、书签与点赞目标")
		}
	}
	for index := range items {
		if items[index].Watch == nil {
			items[index].Watch = &ArchiveWatch{}
		}
	}
	return nil
}

// DeferArchiveSchedule moves a due schedule to its next time before it is checked, so
// the check itself can take a while without the schedule being picked up again.
func (s *Store) DeferArchiveSchedule(ctx context.Context, schedule ArchiveSchedule, now time.Time) error {
	next, err := nextArchiveScheduleRunFor(now, schedule)
	if err != nil {
		return err
	}
	_, err = s.RescheduleArchiveSchedule(ctx, schedule.ID, next)
	return err
}

// ApplyArchiveWatch stores check results and queues the jobs they ask for. The schedule
// is re-read inside the transaction: it may have been edited or paused during the check.
func (s *Store) ApplyArchiveWatch(ctx context.Context, id int64, results map[string]ArchiveWatchResult) (ArchiveSchedule, []Job, error) {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return ArchiveSchedule{}, nil, err
	}
	defer tx.Rollback()
	schedule := ArchiveSchedule{}
	if err := tx.GetContext(ctx, &schedule, `SELECT * FROM archive_schedules WHERE id = ? AND enabled = 1`, id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ArchiveSchedule{}, nil, nil
		}
		return ArchiveSchedule{}, nil, err
	}
	if schedule, err = hydrateArchiveSchedule(schedule); err != nil {
		return ArchiveSchedule{}, nil, err
	}
	now := nowUTC()
	drafts := []JobDraft{}
	for _, item := range schedule.Items {
		if result, ok := results[item.WatchKey()]; ok && item.Watch != nil && result.Run {
			drafts = append(drafts, JobDraft{Kind: item.Kind, Input: item.Input, Title: item.Title, ArchiveMode: item.ArchiveMode, Backfill: item.Backfill, BatchSize: item.BatchSize, Filter: item.Filter, Source: JobSourceSchedule})
		}
	}
	jobs, err := s.insertJobs(ctx, tx, drafts, "定时归档排队中", now, true)
	if err != nil {
		return ArchiveSchedule{}, nil, err
	}
	created := make(map[string]int64, len(jobs))
	jobIDs := make([]int64, 0, len(jobs))
	for _, job := range jobs {
		created[string(job.Kind)+"\x00"+strings.ToLower(job.Input)] = job.ID
		jobIDs = append(jobIDs, job.ID)
	}
	for index := range schedule.Items {
		item := &schedule.Items[index]
		result, ok := results[item.WatchKey()]
		if !ok || item.Watch == nil {
			continue
		}
		checked := result.CheckedAt
		watch := *item.Watch
		watch.CheckedAt, watch.Error = &checked, result.Error
		if jobID, ok := created[item.WatchKey()]; ok {
			watch.JobID, watch.RunAt, watch.Signature = jobID, &now, result.Signature
		}
		// When a job for this target is already active nothing was queued: keep the old
		// signature, so the next check asks again.
		item.Watch = &watch
	}
	itemsJSON, err := json.Marshal(schedule.Items)
	if err != nil {
		return ArchiveSchedule{}, nil, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE archive_schedules SET items_json = ?, updated_at = ? WHERE id = ?`, string(itemsJSON), now, id); err != nil {
		return ArchiveSchedule{}, nil, err
	}
	if len(jobs) > 0 {
		lastJobIDs, err := json.Marshal(jobIDs)
		if err != nil {
			return ArchiveSchedule{}, nil, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE archive_schedules SET last_run_at = ?, last_job_ids = ? WHERE id = ?`, now, string(lastJobIDs), id); err != nil {
			return ArchiveSchedule{}, nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return ArchiveSchedule{}, nil, err
	}
	schedule.ItemsJSON = string(itemsJSON)
	return schedule, jobs, nil
}

// PreviewAccount is an account worth previewing: downloaded from, previewed, archived or
// on a schedule.
type PreviewAccount struct {
	UserID     string     `json:"userId"`
	ScreenName string     `json:"screenName"`
	Name       string     `json:"name"`
	AvatarURL  string     `json:"avatarUrl"`
	MediaCount int        `json:"mediaCount"`
	TotalBytes int64      `json:"totalBytes"`
	LatestAt   *time.Time `json:"latestAt,omitempty"`
	Scheduled  bool       `json:"scheduled"`
}

// ListPreviewAccounts lists every account with downloaded media (whole accounts as well as
// single posts), every account seen in full, and those on a schedule.
func (s *Store) ListPreviewAccounts(ctx context.Context) ([]PreviewAccount, error) {
	users := []User{}
	if err := s.db.SelectContext(ctx, &users, `SELECT * FROM users WHERE screen_name <> '' ORDER BY updated_at DESC`); err != nil {
		return nil, err
	}
	authors, err := s.downloadedAuthors(ctx)
	if err != nil {
		return nil, err
	}
	schedules, err := s.ListArchiveSchedules(ctx)
	if err != nil {
		return nil, err
	}

	accounts := []*PreviewAccount{}
	byID, byName := map[string]*PreviewAccount{}, map[string]*PreviewAccount{}
	// find returns the entry of an account, adding it when it is new. An account keeps its
	// ID when it is renamed, so the ID decides.
	find := func(id, screenName string) *PreviewAccount {
		name := strings.ToLower(screenName)
		if id != "" && byID[id] != nil {
			return byID[id]
		}
		account := byName[name]
		if account == nil || (id != "" && account.UserID != "" && account.UserID != id) {
			account = &PreviewAccount{UserID: id, ScreenName: screenName}
			accounts = append(accounts, account)
		}
		if account.UserID == "" {
			account.UserID = id
		}
		if id != "" {
			byID[id] = account
		}
		byName[name] = account
		return account
	}
	for _, user := range users {
		account := find(user.ID, user.ScreenName)
		account.Name, account.AvatarURL = user.Name, user.AvatarURL
		seen := user.UpdatedAt
		account.LatestAt = &seen
	}
	for _, author := range authors {
		account := find(author.AuthorID, author.ScreenName)
		if account.Name == "" {
			account.Name = author.Name
		}
		if account.AvatarURL == "" {
			account.AvatarURL = author.AvatarURL
		}
		account.MediaCount, account.TotalBytes = author.Files, author.Bytes
		if latest, err := time.Parse(time.RFC3339Nano, author.LatestAt); err == nil {
			account.LatestAt = &latest
		}
	}
	for _, schedule := range schedules {
		for _, item := range schedule.Items {
			key := NormalizeUserTarget(item.Input)
			if item.Kind != JobKindUser || key == "" {
				continue
			}
			account := byID[key]
			if account == nil {
				account = find("", key)
			}
			account.Scheduled = true
		}
	}
	result := make([]PreviewAccount, 0, len(accounts))
	for _, account := range accounts {
		result = append(result, *account)
	}
	return result, nil
}

type downloadedAuthor struct {
	AuthorID   string `db:"author_id"`
	ScreenName string `db:"screen_name"`
	Name       string `db:"author_name"`
	AvatarURL  string `db:"avatar_url"`
	Files      int    `db:"files"`
	Bytes      int64  `db:"bytes"`
	LatestAt   string `db:"latest_at"`
}

// downloadedAuthors sums the downloaded files per post author. A file shared by several
// posts of one author counts once; the newest post provides the current name and picture.
func (s *Store) downloadedAuthors(ctx context.Context) ([]downloadedAuthor, error) {
	authors := []downloadedAuthor{}
	err := s.db.SelectContext(ctx, &authors, `
WITH files AS (
	SELECT t.author_id, d.file_path, MAX(d.bytes) AS bytes, MAX(d.created_at) AS created_at
	FROM downloads d JOIN tweets t ON t.id = d.tweet_id
	WHERE d.file_path <> '' AND t.author_id <> ''
	GROUP BY t.author_id, d.file_path
), totals AS (
	SELECT author_id, COUNT(*) AS files, SUM(bytes) AS bytes, MAX(created_at) AS latest_at
	FROM files GROUP BY author_id
)
SELECT totals.author_id, t.screen_name, t.author_name,
	COALESCE(json_extract(t.payload, '$.author.avatarUrl'), '') AS avatar_url,
	totals.files, totals.bytes, CAST(totals.latest_at AS TEXT) AS latest_at
FROM totals JOIN tweets t ON t.id = (
	SELECT id FROM tweets WHERE author_id = totals.author_id ORDER BY published_at DESC, id DESC LIMIT 1
)
WHERE t.screen_name <> ''`)
	return authors, err
}
