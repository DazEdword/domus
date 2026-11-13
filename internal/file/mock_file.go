package file

import (
	"io/fs"
	"os"
)

// MockFileManager is a mock implementation of FileManager for testing
type MockFileManager struct {
	MkdirAllFunc  func(path string, perm os.FileMode) error
	MkdirTempFunc func(dir, pattern string) (string, error)
	WriteFileFunc func(path string, data []byte, perm os.FileMode) error
	ReadFileFunc  func(path string) ([]byte, error)
	ReadDirFunc   func(path string) ([]fs.DirEntry, error)
	StatFunc      func(path string) (os.FileInfo, error)
	RemoveAllFunc func(path string) error
	CopyFileFunc  func(src, dst string) error
}

// NewMockFileManager creates a new MockFileManager instance
func NewMockFileManager() *MockFileManager {
	return &MockFileManager{}
}

func (m *MockFileManager) MkdirAll(path string, perm os.FileMode) error {
	if m.MkdirAllFunc != nil {
		return m.MkdirAllFunc(path, perm)
	}
	return nil
}

func (m *MockFileManager) MkdirTemp(dir, pattern string) (string, error) {
	if m.MkdirTempFunc != nil {
		return m.MkdirTempFunc(dir, pattern)
	}
	return "", nil
}

func (m *MockFileManager) WriteFile(path string, data []byte, perm os.FileMode) error {
	if m.WriteFileFunc != nil {
		return m.WriteFileFunc(path, data, perm)
	}
	return nil
}

func (m *MockFileManager) ReadFile(path string) ([]byte, error) {
	if m.ReadFileFunc != nil {
		return m.ReadFileFunc(path)
	}
	return nil, nil
}

func (m *MockFileManager) ReadDir(path string) ([]fs.DirEntry, error) {
	if m.ReadDirFunc != nil {
		return m.ReadDirFunc(path)
	}
	return nil, nil
}

func (m *MockFileManager) Stat(path string) (os.FileInfo, error) {
	if m.StatFunc != nil {
		return m.StatFunc(path)
	}
	return nil, nil
}

func (m *MockFileManager) RemoveAll(path string) error {
	if m.RemoveAllFunc != nil {
		return m.RemoveAllFunc(path)
	}
	return nil
}

func (m *MockFileManager) CopyFile(src, dst string) error {
	if m.CopyFileFunc != nil {
		return m.CopyFileFunc(src, dst)
	}
	return nil
}
