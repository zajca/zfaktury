package service

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
)

// fakeUpload records one Upload call of fakeRemoteStorage, including the bytes the
// archive held when the upload started.
type fakeUpload struct {
	localPath string
	filename  string
	content   []byte
}

// fakeRemoteStorage is a BackupStorage double that records calls and can be told to
// fail. Tests use it where a live bucket would be needed. Upload reads the local
// archive, so a test asserting an upload also asserts the bytes that were sent.
type fakeRemoteStorage struct {
	uploads   []fakeUpload
	uploadErr error
	deletes   []string
	deleteErr error
	objects   map[string][]byte
}

// Upload records the attempt and reports uploadErr. The local archive is read
// first, so a missing or unreadable archive fails the upload as it would for a real
// backend.
func (f *fakeRemoteStorage) Upload(_ context.Context, localPath, filename string) error {
	content, err := os.ReadFile(localPath)
	if err != nil {
		return fmt.Errorf("reading uploaded archive: %w", err)
	}
	f.uploads = append(f.uploads, fakeUpload{localPath: localPath, filename: filename, content: content})
	if f.uploadErr != nil {
		return f.uploadErr
	}
	if f.objects == nil {
		f.objects = make(map[string][]byte)
	}
	f.objects[filename] = content
	return nil
}

// Download serves the object stored in objects.
func (f *fakeRemoteStorage) Download(_ context.Context, filename string) (io.ReadCloser, int64, error) {
	content, ok := f.objects[filename]
	if !ok {
		return nil, 0, fmt.Errorf("object %q not found", filename)
	}
	return io.NopCloser(bytes.NewReader(content)), int64(len(content)), nil
}

// Delete records the attempt and then reports deleteErr.
func (f *fakeRemoteStorage) Delete(_ context.Context, filename string) error {
	f.deletes = append(f.deletes, filename)
	if f.deleteErr != nil {
		return f.deleteErr
	}
	delete(f.objects, filename)
	return nil
}
