package service

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

const testArchiveName = "zfaktury-backup-2026-01-02T03-04-05.tar.gz"

func TestLocalAndRemoteStorage_UploadKeepsLocalCopy(t *testing.T) {
	dir := t.TempDir()
	remote := &fakeRemoteStorage{}
	storage := NewLocalAndRemoteStorage(dir, remote)

	path := filepath.Join(dir, testArchiveName)
	if err := os.WriteFile(path, []byte("archive-bytes"), 0o644); err != nil {
		t.Fatalf("WriteFile() error: %v", err)
	}

	if err := storage.Upload(context.Background(), path, testArchiveName); err != nil {
		t.Fatalf("Upload() error: %v", err)
	}

	if len(remote.uploads) != 1 {
		t.Fatalf("remote uploads = %d, want 1", len(remote.uploads))
	}
	if got := remote.uploads[0]; got.localPath != path || got.filename != testArchiveName {
		t.Errorf("upload = %+v, want {localPath: %q, filename: %q}", got, path, testArchiveName)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("local archive must survive a successful upload: %v", err)
	}
}

func TestLocalAndRemoteStorage_UploadFailureKeepsLocalCopy(t *testing.T) {
	dir := t.TempDir()
	uploadErr := errors.New("bucket unreachable")
	remote := &fakeRemoteStorage{uploadErr: uploadErr}
	storage := NewLocalAndRemoteStorage(dir, remote)

	path := filepath.Join(dir, testArchiveName)
	if err := os.WriteFile(path, []byte("archive-bytes"), 0o644); err != nil {
		t.Fatalf("WriteFile() error: %v", err)
	}

	err := storage.Upload(context.Background(), path, testArchiveName)
	if !errors.Is(err, uploadErr) {
		t.Fatalf("Upload() error = %v, want it to wrap %v", err, uploadErr)
	}
	if _, statErr := os.Stat(path); statErr != nil {
		t.Errorf("local archive must survive a failed upload: %v", statErr)
	}
}

func TestLocalAndRemoteStorage_DownloadPrefersLocalCopy(t *testing.T) {
	dir := t.TempDir()
	remote := &fakeRemoteStorage{
		objects: map[string][]byte{testArchiveName: []byte("remote-copy")},
	}
	storage := NewLocalAndRemoteStorage(dir, remote)

	localContent := []byte("local-copy")
	if err := os.WriteFile(filepath.Join(dir, testArchiveName), localContent, 0o644); err != nil {
		t.Fatalf("WriteFile() error: %v", err)
	}

	reader, size, err := storage.Download(context.Background(), testArchiveName)
	if err != nil {
		t.Fatalf("Download() error: %v", err)
	}
	defer func() { _ = reader.Close() }()

	content, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("ReadAll() error: %v", err)
	}
	if string(content) != string(localContent) {
		t.Errorf("content = %q, want the local copy %q", content, localContent)
	}
	if size != int64(len(localContent)) {
		t.Errorf("size = %d, want %d", size, len(localContent))
	}
}

func TestLocalAndRemoteStorage_DownloadFallsBackToRemote(t *testing.T) {
	dir := t.TempDir()
	remoteContent := []byte("remote-copy")
	remote := &fakeRemoteStorage{
		objects: map[string][]byte{testArchiveName: remoteContent},
	}
	storage := NewLocalAndRemoteStorage(dir, remote)

	reader, size, err := storage.Download(context.Background(), testArchiveName)
	if err != nil {
		t.Fatalf("Download() error: %v", err)
	}
	defer func() { _ = reader.Close() }()

	content, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("ReadAll() error: %v", err)
	}
	if string(content) != string(remoteContent) {
		t.Errorf("content = %q, want the remote copy %q", content, remoteContent)
	}
	if size != int64(len(remoteContent)) {
		t.Errorf("size = %d, want %d", size, len(remoteContent))
	}
}

func TestLocalAndRemoteStorage_DownloadMissingEverywhere(t *testing.T) {
	storage := NewLocalAndRemoteStorage(t.TempDir(), &fakeRemoteStorage{})

	reader, _, err := storage.Download(context.Background(), testArchiveName)
	if err == nil {
		_ = reader.Close()
		t.Fatal("Download() = nil error for an archive that exists nowhere")
	}
}

func TestLocalAndRemoteStorage_DeleteRemovesBothCopies(t *testing.T) {
	dir := t.TempDir()
	remote := &fakeRemoteStorage{objects: map[string][]byte{testArchiveName: []byte("remote")}}
	storage := NewLocalAndRemoteStorage(dir, remote)

	path := filepath.Join(dir, testArchiveName)
	if err := os.WriteFile(path, []byte("local"), 0o644); err != nil {
		t.Fatalf("WriteFile() error: %v", err)
	}

	if err := storage.Delete(context.Background(), testArchiveName); err != nil {
		t.Fatalf("Delete() error: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("local archive still exists, stat error = %v", err)
	}
	if len(remote.deletes) != 1 || remote.deletes[0] != testArchiveName {
		t.Errorf("remote deletes = %v, want [%s]", remote.deletes, testArchiveName)
	}
}

func TestLocalAndRemoteStorage_DeleteReportsRemoteFailure(t *testing.T) {
	dir := t.TempDir()
	deleteErr := errors.New("delete denied")
	remote := &fakeRemoteStorage{deleteErr: deleteErr}
	storage := NewLocalAndRemoteStorage(dir, remote)

	err := storage.Delete(context.Background(), testArchiveName)
	if !errors.Is(err, deleteErr) {
		t.Fatalf("Delete() error = %v, want it to wrap %v", err, deleteErr)
	}
}

func TestLocalAndRemoteStorage_LocalDir(t *testing.T) {
	dir := t.TempDir()
	if got := NewLocalAndRemoteStorage(dir, &fakeRemoteStorage{}).LocalDir(); got != dir {
		t.Errorf("LocalDir() = %q, want %q", got, dir)
	}
}
