package storage

import (
	"context"
	"net/url"
	"strings"
)

// NormalizeUserTarget reduces the spellings accepted for a user target (handle,
// @handle, profile URL) to one comparable form. Numeric IDs are kept as they are.
func NormalizeUserTarget(input string) string {
	value := strings.TrimSpace(input)
	lower := strings.ToLower(value)
	for _, host := range []string{"x.com/", "twitter.com/"} {
		if index := strings.Index(lower, host); index >= 0 {
			value = value[index+len(host):]
			break
		}
	}
	if index := strings.IndexAny(value, "/?#"); index >= 0 {
		value = value[:index]
	}
	if decoded, err := url.PathUnescape(value); err == nil {
		value = decoded
	}
	return strings.ToLower(strings.TrimPrefix(strings.TrimSpace(value), "@"))
}

// AddArchiveScheduleUser adds one account to a schedule, or replaces the settings of
// an existing entry for the same account. aliases are further names of that account
// (for example its numeric ID). Unlike UpdateArchiveSchedule it never replaces the
// whole target list, so concurrent additions are not lost, and it keeps next_run_at.
func (s *Store) AddArchiveScheduleUser(ctx context.Context, id int64, item ArchiveScheduleItem, aliases []string) (ArchiveSchedule, error) {
	item.Kind = JobKindUser
	matches := userTargetMatcher(append([]string{item.Input}, aliases...))
	return s.editArchiveScheduleItems(ctx, id, func(items []ArchiveScheduleItem) []ArchiveScheduleItem {
		result := make([]ArchiveScheduleItem, 0, len(items)+1)
		replaced := false
		for _, current := range items {
			if current.Kind != JobKindUser || !matches(current.Input) {
				result = append(result, current)
				continue
			}
			if !replaced {
				replaced = true
				updated := item
				// Keep the stored spelling: it is what earlier runs used.
				updated.Input, updated.Title = current.Input, current.Title
				updated.Backfill, updated.BatchSize = current.Backfill, current.BatchSize
				updated.Watch = current.Watch
				result = append(result, updated)
			}
		}
		if !replaced {
			result = append(result, item)
		}
		return result
	})
}

// RemoveArchiveScheduleUser removes every entry of one account from a schedule.
func (s *Store) RemoveArchiveScheduleUser(ctx context.Context, id int64, names []string) (ArchiveSchedule, error) {
	matches := userTargetMatcher(names)
	return s.editArchiveScheduleItems(ctx, id, func(items []ArchiveScheduleItem) []ArchiveScheduleItem {
		result := make([]ArchiveScheduleItem, 0, len(items))
		for _, current := range items {
			if current.Kind != JobKindUser || !matches(current.Input) {
				result = append(result, current)
			}
		}
		return result
	})
}

func userTargetMatcher(names []string) func(string) bool {
	known := map[string]bool{}
	for _, name := range names {
		if key := NormalizeUserTarget(name); key != "" {
			known[key] = true
		}
	}
	return func(input string) bool { return known[NormalizeUserTarget(input)] }
}

func (s *Store) editArchiveScheduleItems(ctx context.Context, id int64, edit func([]ArchiveScheduleItem) []ArchiveScheduleItem) (ArchiveSchedule, error) {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return ArchiveSchedule{}, err
	}
	defer tx.Rollback()

	schedule := ArchiveSchedule{}
	if err := tx.GetContext(ctx, &schedule, `SELECT * FROM archive_schedules WHERE id = ?`, id); err != nil {
		return ArchiveSchedule{}, err
	}
	if schedule, err = hydrateArchiveSchedule(schedule); err != nil {
		return ArchiveSchedule{}, err
	}
	schedule.Items = edit(schedule.Items)
	if len(schedule.Items) == 0 {
		return ArchiveSchedule{}, ErrValidation("这是计划中的最后一个目标，请改为删除或暂停该计划")
	}
	if schedule, err = prepareArchiveScheduleForSave(schedule); err != nil {
		return ArchiveSchedule{}, err
	}
	if err := tx.GetContext(ctx, &schedule, `
UPDATE archive_schedules SET items_json = ?, updated_at = ? WHERE id = ?
RETURNING *`, schedule.ItemsJSON, nowUTC(), id); err != nil {
		return ArchiveSchedule{}, err
	}
	if err := tx.Commit(); err != nil {
		return ArchiveSchedule{}, err
	}
	return hydrateArchiveSchedule(schedule)
}
