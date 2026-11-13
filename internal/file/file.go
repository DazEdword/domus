// Package file provides the injectable filesystem seam used by services
// that mock filesystem failures in tests (backup.RestoreService,
// secrets.Service, deploy.SetupService, config.Store). Services that
// need it receive it here instead of calling os directly; packages whose
// tests work against real temp dirs (env, config, render, project)
// deliberately use os directly. File descriptors or modes that must be
// secured before content is written (os.CreateTemp + Chmod for secrets)
// stay on os — the seam cannot express them.
package file

import (
	"io/fs"
	"os"
)

// FileManager defines operations for file system interactions
type FileManager interface {
	MkdirAll(path string, perm os.FileMode) error
	MkdirTemp(dir, pattern string) (string, error)
	WriteFile(path string, data []byte, perm os.FileMode) error
	ReadFile(path string) ([]byte, error)
	ReadDir(path string) ([]fs.DirEntry, error)
	Stat(path string) (os.FileInfo, error)
	RemoveAll(path string) error
	CopyFile(src, dst string) error
}

// FileWrapper implements FileManager using the os package
type FileWrapper struct{}

// NewFileManager creates a new FileWrapper instance
func NewFileManager() FileManager {
	return &FileWrapper{}
}

func (f *FileWrapper) MkdirAll(path string, perm os.FileMode) error {
	return os.MkdirAll(path, perm)
}

func (f *FileWrapper) MkdirTemp(dir, pattern string) (string, error) {
	return os.MkdirTemp(dir, pattern)
}

func (f *FileWrapper) WriteFile(path string, data []byte, perm os.FileMode) error {
	return os.WriteFile(path, data, perm)
}

func (f *FileWrapper) ReadFile(path string) ([]byte, error) {
	return os.ReadFile(path)
}

func (f *FileWrapper) ReadDir(path string) ([]fs.DirEntry, error) {
	return os.ReadDir(path)
}

func (f *FileWrapper) Stat(path string) (os.FileInfo, error) {
	return os.Stat(path)
}

func (f *FileWrapper) RemoveAll(path string) error {
	return os.RemoveAll(path)
}

func (f *FileWrapper) CopyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer func() { _ = out.Close() }()

	_, err = out.ReadFrom(in)
	return err
}
