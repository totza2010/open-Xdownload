package jobs

import (
	"context"
	"database/sql"
	"errors"

	"github.com/chenbin3625/open-Xdownload/internal/parser"
	"github.com/chenbin3625/open-Xdownload/internal/storage"
)

// Download states of a previewed post.
const (
	PostQueued      = "queued"
	PostDownloading = "downloading"
	PostDone        = "done"
	PostFailed      = "failed"
	PostCanceled    = "canceled"
)

// previewJob links a queued download to the posts it was created for.
type previewJob struct {
	id       int64
	tweetIDs []string
}

// PreviewJobStatus sums up one download started from a preview.
type PreviewJobStatus struct {
	ID      int64             `json:"id"`
	Status  storage.JobStatus `json:"status"`
	Message string            `json:"message"`
	Total   int               `json:"total"`
	Done    int               `json:"done"`
	Failed  int               `json:"failed"`
}

// PreviewPostStatus is the current state of one post that was sent to download.
type PreviewPostStatus struct {
	ID           string `json:"id"`
	State        string `json:"state"`
	Error        string `json:"error,omitempty"`
	SavedMedia   int    `json:"savedMedia"`
	MissingMedia int    `json:"missingMedia"`
	Archived     bool   `json:"archived"`
	// LocalMedia maps media IDs to the stored files, as on PreviewPost.
	LocalMedia map[string]int64 `json:"localMedia,omitempty"`
}

type PreviewStatus struct {
	Jobs  []PreviewJobStatus  `json:"jobs"`
	Posts []PreviewPostStatus `json:"posts"`
}

// PreviewStatus reports the downloads started from a preview, post by post.
func (m *Manager) PreviewStatus(ctx context.Context, id string) (PreviewStatus, error) {
	session, err := m.previews.get(id)
	if err != nil {
		return PreviewStatus{}, err
	}
	// Copy what is needed: a page fetch may hold the session for a while.
	session.dataMu.Lock()
	queued := append([]previewJob(nil), session.jobs...)
	posts := make([]parser.TweetData, 0)
	seen := map[string]bool{}
	for _, job := range queued {
		for _, tweetID := range job.tweetIDs {
			if post, ok := session.posts[tweetID]; ok && !seen[tweetID] {
				seen[tweetID] = true
				posts = append(posts, post)
			}
		}
	}
	session.dataMu.Unlock()

	result := PreviewStatus{Jobs: []PreviewJobStatus{}, Posts: []PreviewPostStatus{}}
	states := map[string]PreviewPostStatus{}
	for _, entry := range queued {
		job, err := m.store.GetJob(ctx, entry.id)
		if errors.Is(err, sql.ErrNoRows) {
			continue // deleted in the task center
		}
		if err != nil {
			return PreviewStatus{}, err
		}
		results, err := m.store.JobTweetResults(ctx, entry.id)
		if err != nil {
			return PreviewStatus{}, err
		}
		summary := PreviewJobStatus{ID: job.ID, Status: job.Status, Message: job.Message, Total: len(entry.tweetIDs)}
		for _, tweetID := range entry.tweetIDs {
			row, ok := results[tweetID]
			state := postState(job, row.MediaStatus, ok)
			switch state {
			case PostDone:
				summary.Done++
			case PostFailed, PostCanceled:
				summary.Failed++
			}
			// Later downloads of the same post replace the earlier state.
			states[tweetID] = PreviewPostStatus{ID: tweetID, State: state, Error: row.MediaError}
		}
		result.Jobs = append(result.Jobs, summary)
	}
	described, err := m.describePreviewPosts(ctx, posts, nil)
	if err != nil {
		return PreviewStatus{}, err
	}
	for _, post := range described {
		status := states[post.ID]
		status.ID, status.SavedMedia, status.MissingMedia, status.Archived = post.ID, post.SavedMedia, post.MissingMedia, post.Archived
		status.LocalMedia = post.LocalMedia
		result.Posts = append(result.Posts, status)
	}
	return result, nil
}

// postState derives the state of a post from its job and from the result row the job
// writes when it reaches that post.
func postState(job storage.Job, mediaStatus string, reached bool) string {
	if reached {
		switch mediaStatus {
		case "completed", "not_requested":
			return PostDone
		case "failed", "partial":
			return PostFailed
		}
	}
	switch job.Status {
	case storage.JobCanceled:
		return PostCanceled
	case storage.JobFailed, storage.JobCompleted, storage.JobCompletedWithErrors:
		return PostFailed
	}
	if reached && job.Status == storage.JobDownloading {
		return PostDownloading
	}
	return PostQueued
}
