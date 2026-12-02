package jobs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"runtime/debug"
	"sort"
	"strings"
	"time"

	"github.com/chenbin3625/open-Xdownload/internal/config"
	"github.com/chenbin3625/open-Xdownload/internal/notify"
	"github.com/chenbin3625/open-Xdownload/internal/parser"
	"github.com/chenbin3625/open-Xdownload/internal/storage"
	"github.com/chenbin3625/open-Xdownload/internal/xapi"
)

const (
	watchCheckTimeout = 15 * time.Minute
	// Counters can hide a change (one post deleted, one added), so every target is
	// archived at least this often.
	watchMaxAge = 24 * time.Hour
	// A failed archive job is started again even when nothing new was found.
	watchRetryAfter    = time.Hour
	watchSignatureIDs  = 20
	watchUnknownCounts = "unknown"
)

// startWatchCheck checks a due schedule in the background. It reports whether the
// schedule was taken over.
func (m *Manager) startWatchCheck(ctx context.Context, schedule storage.ArchiveSchedule, now time.Time) bool {
	if !schedule.Watches() {
		return false
	}
	if err := m.store.DeferArchiveSchedule(ctx, schedule, now); err != nil {
		log.Printf("archive schedule %d: defer check: %v", schedule.ID, err)
		return true
	}
	m.watchMu.Lock()
	if m.watching == nil {
		m.watching = map[int64]bool{}
	}
	busy := m.watching[schedule.ID]
	m.watching[schedule.ID] = true
	m.watchMu.Unlock()
	if busy {
		return true
	}
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer func() {
			if value := recover(); value != nil {
				log.Printf("archive schedule check panic: %v\n%s", value, debug.Stack())
			}
			m.watchMu.Lock()
			delete(m.watching, schedule.ID)
			m.watchMu.Unlock()
		}()
		if err := m.checkWatchedSchedule(ctx, schedule); err != nil && ctx.Err() == nil {
			log.Printf("archive schedule %d: check for new posts: %v", schedule.ID, err)
		}
	}()
	return true
}

// checkWatchedSchedule looks at every target of a schedule and queues archive jobs for
// those with something new.
func (m *Manager) checkWatchedSchedule(ctx context.Context, schedule storage.ArchiveSchedule) error {
	cfg, err := m.store.GetConfig(ctx)
	if err != nil {
		return err
	}
	pool, err := m.XSource(ctx, cfg)
	if err != nil {
		return err
	}
	items := append([]storage.ArchiveScheduleItem(nil), schedule.Items...)
	// Longest unchecked first: a rate limit ends the round early, the rest goes next time.
	sort.SliceStable(items, func(i, j int) bool { return watchCheckedAt(items[i]).Before(watchCheckedAt(items[j])) })

	checkCtx, cancel := context.WithTimeout(xapi.WithYieldToScheduler(ctx), watchCheckTimeout)
	defer cancel()
	results := map[string]storage.ArchiveWatchResult{}
	for _, item := range items {
		if checkCtx.Err() != nil {
			break
		}
		if item.Watch == nil {
			continue
		}
		signature, err := m.watchSignature(checkCtx, pool, cfg, item)
		if err != nil {
			if _, limited := xapi.RateLimitRetryAt(err); limited || checkCtx.Err() != nil {
				break
			}
			results[item.WatchKey()] = storage.ArchiveWatchResult{CheckedAt: time.Now().UTC(), Error: strings.TrimSpace(err.Error())}
			continue
		}
		now := time.Now().UTC()
		results[item.WatchKey()] = storage.ArchiveWatchResult{Signature: signature, CheckedAt: now, Run: m.watchNeedsRun(checkCtx, *item.Watch, signature, now)}
	}
	if ctx.Err() != nil || len(results) == 0 {
		return ctx.Err()
	}
	updated, created, err := m.store.ApplyArchiveWatch(ctx, schedule.ID, results)
	if err != nil || updated.ID == 0 {
		return err
	}
	m.publish(Event{Type: "archive_schedule.updated", Payload: updated})
	if len(created) == 0 {
		return nil
	}
	m.publishJobsCreated(ctx, created)
	m.publish(Event{Type: "archive_schedule.ran", Payload: map[string]any{"id": schedule.ID, "jobCount": len(created)}})
	m.emitNotification(notify.Event{
		Type:     "schedule.ran",
		Title:    fmt.Sprintf("定时计划已触发：%s", schedule.Name),
		Message:  fmt.Sprintf("已入队 %d 个归档任务", len(created)),
		Severity: "info",
		Data:     map[string]any{"scheduleId": schedule.ID, "jobCount": len(created)},
	})
	m.Notify()
	return nil
}

func watchCheckedAt(item storage.ArchiveScheduleItem) time.Time {
	if item.Watch == nil || item.Watch.CheckedAt == nil {
		return time.Time{}
	}
	return *item.Watch.CheckedAt
}

func (m *Manager) watchNeedsRun(ctx context.Context, watch storage.ArchiveWatch, signature string, now time.Time) bool {
	if watch.Signature == "" || watch.RunAt == nil || signature != watch.Signature {
		return true
	}
	age := now.Sub(*watch.RunAt)
	if age >= watchMaxAge {
		return true
	}
	if watch.JobID != 0 && age >= watchRetryAfter {
		job, err := m.store.GetJob(ctx, watch.JobID)
		return err == nil && job.Status == storage.JobFailed
	}
	return false
}

// watchSignature describes the current state of a target with a single request: the post
// counters of an account, or the newest entries of the bookmarks or likes.
func (m *Manager) watchSignature(ctx context.Context, pool xapi.Source, cfg config.AppConfig, item storage.ArchiveScheduleItem) (string, error) {
	if item.Kind == storage.JobKindUser {
		user, err := pool.GetUserByInput(ctx, storage.NormalizeUserTarget(item.Input))
		if err != nil {
			return "", err
		}
		if _, err := m.store.UpsertUser(ctx, storageUser(user)); err != nil {
			return "", err
		}
		if user.MediaCount == 0 && user.StatusesCount == 0 {
			return watchUnknownCounts, nil
		}
		if !item.ArchiveMode.IncludesTweets() {
			return fmt.Sprintf("media:%d", user.MediaCount), nil
		}
		return fmt.Sprintf("posts:%d media:%d", user.StatusesCount, user.MediaCount), nil
	}
	kind := PreviewBookmarks
	if item.Kind == storage.JobKindLikes {
		kind = PreviewLikes
	}
	input := strings.TrimPrefix(strings.TrimSpace(item.Input), "folder:")
	var ids []string
	captured := false
	err := m.walkPreview(ctx, pool, cfg, &previewSession{kind: kind, input: input}, func(page []parser.TweetData, _ string, _ bool) error {
		captured = true
		for _, tweet := range page[:min(len(page), watchSignatureIDs)] {
			ids = append(ids, tweet.ID)
		}
		return errPreviewPageDone
	})
	if !captured && err != nil && !errors.Is(err, errPreviewPageDone) {
		return "", err
	}
	sum := sha256.Sum256([]byte(strings.Join(ids, ",")))
	return "list:" + hex.EncodeToString(sum[:8]), nil
}
