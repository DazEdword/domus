package file

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFileWrapperMkdirAll(t *testing.T) {
	tmpDir := t.TempDir()
	testDir := filepath.Join(tmpDir, "test", "nested", "dir")

	fm := NewFileManager()
	err := fm.MkdirAll(testDir, 0755)
	require.NoError(t, err)

	info, err := os.Stat(testDir)
	require.NoError(t, err)
	assert.True(t, info.IsDir())
}

func TestFileWrapperWriteAndReadFile(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "test.txt")
	content := []byte("hello world")

	fm := NewFileManager()

	err := fm.WriteFile(testFile, content, 0644)
	require.NoError(t, err)

	readContent, err := fm.ReadFile(testFile)
	require.NoError(t, err)
	assert.Equal(t, content, readContent)
}

func TestFileWrapperStat(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := filepath.Join(tmpDir, "test.txt")

	fm := NewFileManager()

	err := fm.WriteFile(testFile, []byte("test"), 0644)
	require.NoError(t, err)

	info, err := fm.Stat(testFile)
	require.NoError(t, err)
	assert.Equal(t, "test.txt", info.Name())
	assert.Equal(t, int64(4), info.Size())
}

func TestFileWrapperStatNonExistent(t *testing.T) {
	fm := NewFileManager()

	_, err := fm.Stat("/nonexistent/file.txt")
	assert.Error(t, err)
	assert.True(t, os.IsNotExist(err))
}

func TestFileWrapperCopyFile(t *testing.T) {
	tmpDir := t.TempDir()
	srcFile := filepath.Join(tmpDir, "src.txt")
	dstFile := filepath.Join(tmpDir, "dst.txt")
	content := []byte("copy this content")

	fm := NewFileManager()

	err := fm.WriteFile(srcFile, content, 0644)
	require.NoError(t, err)

	err = fm.CopyFile(srcFile, dstFile)
	require.NoError(t, err)

	readContent, err := fm.ReadFile(dstFile)
	require.NoError(t, err)
	assert.Equal(t, content, readContent)
}

func TestFileWrapperCopyFileNonExistentSrc(t *testing.T) {
	tmpDir := t.TempDir()
	dstFile := filepath.Join(tmpDir, "dst.txt")

	fm := NewFileManager()

	err := fm.CopyFile("/nonexistent/src.txt", dstFile)
	assert.Error(t, err)
}

func TestFileWrapperMkdirTemp(t *testing.T) {
	parent := t.TempDir()
	fm := NewFileManager()

	dir, err := fm.MkdirTemp(parent, "probe-*")
	require.NoError(t, err)
	assert.DirExists(t, dir)
	assert.True(t, strings.HasPrefix(filepath.Base(dir), "probe-"))
	assert.Equal(t, parent, filepath.Dir(dir))
}

func TestFileWrapperMkdirTempEmptyParentUsesOSTempDir(t *testing.T) {
	fm := NewFileManager()

	// MkdirTemp("") must resolve to os.TempDir() — the documented stdlib
	// contract backup's restore relies on for its default TempRoot.
	dir, err := fm.MkdirTemp("", "akalule-contract-*")
	require.NoError(t, err)
	t.Cleanup(func() { _ = fm.RemoveAll(dir) })
	assert.Equal(t, os.TempDir(), filepath.Dir(dir))
}

func TestFileWrapperReadDir(t *testing.T) {
	tmpDir := t.TempDir()
	fm := NewFileManager()

	require.NoError(t, fm.WriteFile(filepath.Join(tmpDir, "a.txt"), []byte("a"), 0644))

	entries, err := fm.ReadDir(tmpDir)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "a.txt", entries[0].Name())
}

func TestFileWrapperRemoveAll(t *testing.T) {
	tmpDir := t.TempDir()
	nested := filepath.Join(tmpDir, "a", "b")
	fm := NewFileManager()

	require.NoError(t, fm.MkdirAll(nested, 0755))
	require.NoError(t, fm.RemoveAll(filepath.Join(tmpDir, "a")))
	assert.NoDirExists(t, nested)

	// Like os.RemoveAll, removing a missing path is a no-op.
	assert.NoError(t, fm.RemoveAll(filepath.Join(tmpDir, "missing")))
}

func TestMockFileManager(t *testing.T) {
	mock := NewMockFileManager()

	// Test default behavior (no-op)
	err := mock.MkdirAll("/test", 0755)
	assert.NoError(t, err)

	dir, err := mock.MkdirTemp("/test", "p-*")
	assert.NoError(t, err)
	assert.Empty(t, dir)

	err = mock.WriteFile("/test", []byte("data"), 0644)
	assert.NoError(t, err)

	data, err := mock.ReadFile("/test")
	assert.NoError(t, err)
	assert.Nil(t, data)

	entries, err := mock.ReadDir("/test")
	assert.NoError(t, err)
	assert.Nil(t, entries)

	info, err := mock.Stat("/test")
	assert.NoError(t, err)
	assert.Nil(t, info)

	err = mock.RemoveAll("/test")
	assert.NoError(t, err)

	err = mock.CopyFile("/src", "/dst")
	assert.NoError(t, err)
}

func TestMockFileManagerWithCustomFunctions(t *testing.T) {
	mock := NewMockFileManager()

	mkdirCalled := false
	mock.MkdirAllFunc = func(path string, perm os.FileMode) error {
		mkdirCalled = true
		return nil
	}

	err := mock.MkdirAll("/test", 0755)
	assert.NoError(t, err)
	assert.True(t, mkdirCalled)
}
