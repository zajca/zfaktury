package service

import (
	"bytes"
	"context"
	"fmt"
	"io"
)

// fakeUpload records one Upload call of fakeRemoteStorage.
type fakeUpload struct {
	localPath string
	filename  string
}

// fakeRemoteStorage is a BackupStorage double that records calls and can be told to
// fail. Tests use it where a live bucket would be needed.
type fakeRemoteStorage struct {
	uploads   []fakeUpload
	uploadErr error
	deletes   []string
	deleteErr error
	objects   map[string][]byte
}

// Upload records the attempt and then reports uploadErr.
func (f *fakeRemoteStorage) Upload(_ context.Context, localPath, filename string) error {
	f.uploads = append(f.uploads, fakeUpload{localPath: localPath, filename: filename})
	if f.uploadErr != nil {
		return f.uploadErr
	}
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
