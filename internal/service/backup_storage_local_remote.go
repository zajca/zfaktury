package service

import (
	"context"
	"errors"
	"fmt"
	"io"
)

// LocalAndRemoteStorage keeps every backup archive in a local directory and uploads
// a copy through a remote backend. It serves backup runs that must leave a usable
// local archive behind even when the upload succeeded, such as the CLI backup.
type LocalAndRemoteStorage struct {
	local  *LocalStorage
	remote BackupStorage
}

// NewLocalAndRemoteStorage returns storage that keeps archives in localDir and
// uploads a copy of each archive through remote.
func NewLocalAndRemoteStorage(localDir string, remote BackupStorage) *LocalAndRemoteStorage {
	return &LocalAndRemoteStorage{
		local:  NewLocalStorage(localDir),
		remote: remote,
	}
}

// LocalDir returns the directory holding the local archive copies.
func (s *LocalAndRemoteStorage) LocalDir() string {
	return s.local.destDir
}

// staging builds the archive in the local directory and keeps it after the upload.
func (s *LocalAndRemoteStorage) staging() archiveTarget {
	return archiveTarget{dir: s.LocalDir(), label: s.LocalDir(), keepLocal: true}
}

// Upload uploads the archive that was written directly into LocalDir. The local
// copy stays in place whatever the upload result is, so a failed upload leaves a
// usable archive on disk.
func (s *LocalAndRemoteStorage) Upload(ctx context.Context, localPath, filename string) error {
	return s.remote.Upload(ctx, localPath, filename)
}

// Download reads the local copy and falls back to the remote backend when the local
// archive is gone.
func (s *LocalAndRemoteStorage) Download(ctx context.Context, filename string) (io.ReadCloser, int64, error) {
	reader, size, localErr := s.local.Download(ctx, filename)
	if localErr == nil {
		return reader, size, nil
	}

	reader, size, remoteErr := s.remote.Download(ctx, filename)
	if remoteErr != nil {
		return nil, 0, fmt.Errorf("downloading backup archive: %w", errors.Join(localErr, remoteErr))
	}
	return reader, size, nil
}

// Delete removes the local copy and the remote object, reporting every failure so a
// caller that wants to retry keeps the backup record.
func (s *LocalAndRemoteStorage) Delete(ctx context.Context, filename string) error {
	return errors.Join(s.local.Delete(ctx, filename), s.remote.Delete(ctx, filename))
}
