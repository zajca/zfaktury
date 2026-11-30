package service

import (
	"context"
	"errors"
	"io"
)

// ErrArchiveNotFound reports that storage holds no archive under the key a record
// names, so a delete removed nothing. Callers tell "nothing was there" from "the delete
// failed" with errors.Is.
//
// A backend that cannot see the difference reports a missing archive as a success, and
// retention then drops the record although the archive still sits somewhere else in the
// bucket: a delete of a key nothing is stored under must never be logged as a deletion.
var ErrArchiveNotFound = errors.New("backup archive not found in storage")

// BackupStorage abstracts backup archive storage (local filesystem or S3-compatible).
type BackupStorage interface {
	// Upload copies the archive from localPath into storage under filename.
	Upload(ctx context.Context, localPath, filename string) error
	// Download returns a reader for the stored archive and its size.
	Download(ctx context.Context, filename string) (io.ReadCloser, int64, error)
	// Delete removes the archive from storage. A backend that can tell a missing archive
	// from a failed delete reports ErrArchiveNotFound; one that cannot leaves a missing
	// archive alone and reports nothing.
	Delete(ctx context.Context, filename string) error
}
