package filestore

import (
	"errors"
	"path/filepath"
	"reflect"
	"syscall"
	"testing"
)

func TestPublishViaUsesTheRootTempDirAndFallsBackAcrossFilesystems(t *testing.T) {
	shared := filepath.Join("root", TempDirName)
	dir := filepath.Join("root", "video", "alice")
	hasShared := func(path string) bool { return path == shared }
	for _, tc := range []struct {
		name  string
		isDir func(string) bool
		err   error
		want  []string
	}{
		{"shared", hasShared, nil, []string{shared}},
		{"other filesystem", hasShared, syscall.EXDEV, []string{shared, dir}},
		{"other error", hasShared, errors.New("disk full"), []string{shared}},
		{"no temp dir", func(string) bool { return false }, nil, []string{dir}},
	} {
		var got []string
		_ = PublishVia(dir, tc.isDir, func(tempDir string) error {
			got = append(got, tempDir)
			return tc.err
		})
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: wrote to %v, want %v", tc.name, got, tc.want)
		}
	}
}
