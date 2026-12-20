package filestore

import (
	"errors"
	"path/filepath"
	"syscall"
)

// TempDirName holds unfinished files at the top of a storage root. Keeping them out of
// the media folders lets an external uploader take those folders as they are, while the
// same filesystem still makes publishing a rename instead of a second copy.
const TempDirName = ".xdl-tmp"

// PublishVia calls write with the temporary folder of the storage root that holds dir,
// and again with dir itself when the two turn out to be on different filesystems.
// isDir reports whether a folder exists; dir may be relative to an os.Root.
func PublishVia(dir string, isDir func(string) bool, write func(tempDir string) error) error {
	if shared := nearestTempDir(dir, isDir); shared != "" {
		if err := write(shared); !errors.Is(err, syscall.EXDEV) {
			return err
		}
	}
	return write(dir)
}

func nearestTempDir(dir string, isDir func(string) bool) string {
	for {
		if candidate := filepath.Join(dir, TempDirName); isDir(candidate) {
			return candidate
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}
