package storage

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	remoteFoundTTL    = time.Hour
	remoteMissingTTL  = 5 * time.Minute
	remoteScanWorkers = 4
)

// FileTotals counts files and their recorded size.
type FileTotals struct {
	Count int   `json:"count"`
	Bytes int64 `json:"bytes"`
}

// LocationSplit says where stored files are. Missing files are in neither place, which
// also happens while the remote is not mounted; Pending ones have not been looked up yet.
type LocationSplit struct {
	Local   FileTotals `json:"local"`
	Remote  FileTotals `json:"remote"`
	Missing FileTotals `json:"missing"`
	Pending FileTotals `json:"pending"`
	// Outside counts files stored outside the union path, such as S3 assets.
	Outside FileTotals `json:"outside"`
}

// StorageLocations is the split for the whole library and the paths it was made with.
type StorageLocations struct {
	LocationSplit
	UnionPath string `json:"unionPath"`
	LocalPath string `json:"localPath"`
	// LocalAvailable is false when the local folder cannot be read; nothing is split then,
	// because every file would look as if it had been moved to the remote.
	LocalAvailable bool `json:"localAvailable"`
	Checking       bool `json:"checking"`
}

func (split *LocationSplit) add(location fileLocation, bytes int64) {
	totals := &split.Pending
	switch location {
	case locationLocal:
		totals = &split.Local
	case locationRemote:
		totals = &split.Remote
	case locationMissing:
		totals = &split.Missing
	case locationOutside:
		totals = &split.Outside
	}
	totals.Count++
	totals.Bytes += bytes
}

type fileLocation int

const (
	locationPending fileLocation = iota
	locationLocal
	locationRemote
	locationMissing
	locationOutside
)

type storedFile struct {
	path  string
	bytes int64
	user  string
}

// fileLocator maps a path under the union to the same file on the local disk.
type fileLocator struct {
	union, local string
	available    bool
}

// newFileLocator returns nil when the two paths are not configured.
func newFileLocator(union, local string) *fileLocator {
	if union == "" || local == "" {
		return nil
	}
	info, err := os.Stat(local)
	return &fileLocator{union: union, local: local, available: err == nil && info.IsDir()}
}

// localState reports whether path is under the union and whether the local disk has it.
func (l *fileLocator) localState(path string) (inUnion, onLocal bool) {
	rel, err := filepath.Rel(l.union, path)
	if err != nil || !filepath.IsLocal(rel) {
		return false, false
	}
	_, err = os.Lstat(filepath.Join(l.local, rel))
	return true, err == nil
}

// validateLocationPaths accepts both paths empty (no split) or two existing folders.
func validateLocationPaths(union, local string) error {
	if union == "" && local == "" {
		return nil
	}
	if union == "" || local == "" {
		return ErrValidation("合并目录与本地磁盘目录必须同时填写")
	}
	if !filepath.IsAbs(union) || !filepath.IsAbs(local) {
		return ErrValidation("合并目录与本地磁盘目录必须是绝对路径")
	}
	if union == local {
		return ErrValidation("合并目录与本地磁盘目录不能相同")
	}
	for _, dir := range []string{union, local} {
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			return ErrValidation("目录不存在或无法读取: " + dir)
		}
	}
	return nil
}

func (s *Store) splitLocations(ctx context.Context, locator *fileLocator, files []storedFile, stats *StorageStats) {
	byUser := make(map[string]*LocationSplit, len(stats.TopUsers))
	for i := range stats.TopUsers {
		split := &LocationSplit{}
		stats.TopUsers[i].Locations = split
		byUser[strings.ToLower(stats.TopUsers[i].ScreenName)] = split
	}
	byKind := map[string]*LocationSplit{}
	for kind, totals := range stats.ByKind {
		totals.Locations = &LocationSplit{}
		byKind[kind] = totals.Locations
		stats.ByKind[kind] = totals
	}
	lookups := []string{}
	for _, file := range files {
		if ctx.Err() != nil {
			return
		}
		location := locationOutside
		if inUnion, onLocal := locator.localState(file.path); onLocal {
			location = locationLocal
		} else if inUnion {
			var fresh bool
			if location, fresh = s.remoteFiles.lookup(file.path); !fresh {
				lookups = append(lookups, file.path)
			}
		}
		stats.Locations.add(location, file.bytes)
		byKind[classifyLibraryKind(file.path)].add(location, file.bytes)
		if split := byUser[strings.ToLower(file.user)]; split != nil {
			split.add(location, file.bytes)
		}
	}
	stats.Locations.Checking = s.remoteFiles.refresh(lookups)
}

// remoteFileIndex looks files up through the union in the background. Listing a folder
// for the first time is a request to the remote, too slow for thousands of folders
// inside one page load. An expired answer stays in use until the new one is in.
type remoteFileIndex struct {
	mu      sync.Mutex
	found   map[string]remoteFileState
	running bool
}

type remoteFileState struct {
	present   bool
	checkedAt time.Time
}

func (index *remoteFileIndex) lookup(path string) (location fileLocation, fresh bool) {
	index.mu.Lock()
	defer index.mu.Unlock()
	state, ok := index.found[path]
	if !ok {
		return locationPending, false
	}
	if state.present {
		return locationRemote, time.Since(state.checkedAt) < remoteFoundTTL
	}
	return locationMissing, time.Since(state.checkedAt) < remoteMissingTTL
}

// refresh starts looking the paths up, unless a run is already going, and reports
// whether one is.
func (index *remoteFileIndex) refresh(paths []string) bool {
	index.mu.Lock()
	defer index.mu.Unlock()
	if index.running || len(paths) == 0 {
		return index.running
	}
	index.running = true
	go index.scan(paths)
	return true
}

func (index *remoteFileIndex) scan(paths []string) {
	defer func() {
		index.mu.Lock()
		index.running = false
		index.mu.Unlock()
	}()
	byDir := map[string][]string{}
	for _, path := range paths {
		dir := filepath.Dir(path)
		byDir[dir] = append(byDir[dir], path)
	}
	dirs := make(chan string)
	var workers sync.WaitGroup
	for range remoteScanWorkers {
		workers.Go(func() {
			for dir := range dirs {
				index.record(dir, byDir[dir])
			}
		})
	}
	for dir := range byDir {
		dirs <- dir
	}
	close(dirs)
	workers.Wait()
}

// record lists the folder once instead of asking about each file in it.
func (index *remoteFileIndex) record(dir string, paths []string) {
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		log.Printf("storage: list %s: %v", dir, err)
	}
	names := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		names[entry.Name()] = struct{}{}
	}
	now := time.Now()
	index.mu.Lock()
	defer index.mu.Unlock()
	if index.found == nil {
		index.found = map[string]remoteFileState{}
	}
	for _, path := range paths {
		_, present := names[filepath.Base(path)]
		index.found[path] = remoteFileState{present: present, checkedAt: now}
	}
}
