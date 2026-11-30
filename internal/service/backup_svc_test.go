package service

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zajca/zfaktury/internal/config"
	"github.com/zajca/zfaktury/internal/domain"
	"github.com/zajca/zfaktury/internal/repository"
	"github.com/zajca/zfaktury/internal/testutil"
)

// newBackupService creates a BackupService backed by a real test DB and local storage in a temp dir.
func newBackupService(t *testing.T, retentionCount int) *BackupService {
	t.Helper()
	db := testutil.NewTestDB(t)
	repo := repository.NewBackupHistoryRepository(db)
	dataDir := t.TempDir()
	storageDir := filepath.Join(dataDir, "backups")
	if err := os.MkdirAll(storageDir, 0o755); err != nil {
		t.Fatalf("creating storage dir: %v", err)
	}
	storage := NewLocalStorage(storageDir)
	cfg := config.BackupConfig{
		Destination:    storageDir,
		RetentionCount: retentionCount,
	}
	return NewBackupService(repo, db, cfg, dataDir, storage)
}

func TestBackupService_CreateBackup(t *testing.T) {
	svc := newBackupService(t, 10)
	ctx := context.Background()

	record, err := svc.CreateBackup(ctx, domain.BackupTriggerManual)
	if err != nil {
		t.Fatalf("CreateBackup() error: %v", err)
	}

	if record.ID == 0 {
		t.Error("expected non-zero ID")
	}
	if record.Status != domain.BackupStatusCompleted {
		t.Errorf("Status = %q, want %q", record.Status, domain.BackupStatusCompleted)
	}
	if record.Trigger != domain.BackupTriggerManual {
		t.Errorf("Trigger = %q, want %q", record.Trigger, domain.BackupTriggerManual)
	}
	if record.FileCount <= 0 {
		t.Errorf("FileCount = %d, want > 0", record.FileCount)
	}
	if record.SizeBytes <= 0 {
		t.Errorf("SizeBytes = %d, want > 0", record.SizeBytes)
	}
	if record.CompletedAt == nil {
		t.Error("expected CompletedAt to be set")
	}
	if record.DurationMs < 0 {
		t.Errorf("DurationMs = %d, want >= 0", record.DurationMs)
	}
	if record.DBMigrationVersion <= 0 {
		t.Errorf("DBMigrationVersion = %d, want > 0", record.DBMigrationVersion)
	}
}

func TestBackupService_CreateBackup_Concurrent(t *testing.T) {
	svc := newBackupService(t, 10)
	ctx := context.Background()

	// Manually set running flag to simulate a backup in progress.
	svc.running.Store(true)
	defer svc.running.Store(false)

	_, err := svc.CreateBackup(ctx, domain.BackupTriggerManual)
	if err == nil {
		t.Fatal("expected error when backup is already running")
	}
	if err.Error() != "backup is already running" {
		t.Errorf("error = %q, want %q", err.Error(), "backup is already running")
	}
}

func TestBackupService_CreateBackup_ConcurrentRealRace(t *testing.T) {
	svc := newBackupService(t, 10)
	ctx := context.Background()

	var wg sync.WaitGroup
	results := make(chan error, 2)

	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := svc.CreateBackup(ctx, domain.BackupTriggerManual)
			results <- err
		}()
	}

	wg.Wait()
	close(results)

	var errs []error
	for err := range results {
		if err != nil {
			errs = append(errs, err)
		}
	}

	// Exactly one of the two should have failed with "already running".
	if len(errs) != 1 {
		t.Errorf("expected exactly 1 error from concurrent calls, got %d", len(errs))
	}
}

func TestBackupService_ListBackups(t *testing.T) {
	svc := newBackupService(t, 10)
	ctx := context.Background()

	// Create two backups with a delay longer than 1 second so RFC3339 timestamps differ.
	_, err := svc.CreateBackup(ctx, domain.BackupTriggerManual)
	if err != nil {
		t.Fatalf("first CreateBackup() error: %v", err)
	}
	time.Sleep(1100 * time.Millisecond)
	rec2, err := svc.CreateBackup(ctx, domain.BackupTriggerScheduled)
	if err != nil {
		t.Fatalf("second CreateBackup() error: %v", err)
	}

	records, err := svc.ListBackups(ctx)
	if err != nil {
		t.Fatalf("ListBackups() error: %v", err)
	}

	if len(records) != 2 {
		t.Fatalf("expected 2 backups, got %d", len(records))
	}

	// Should be sorted by created_at DESC (newest first).
	if records[0].ID != rec2.ID {
		t.Errorf("first record ID = %d, want %d (newest)", records[0].ID, rec2.ID)
	}
}

func TestBackupService_GetBackup(t *testing.T) {
	svc := newBackupService(t, 10)
	ctx := context.Background()

	created, err := svc.CreateBackup(ctx, domain.BackupTriggerCLI)
	if err != nil {
		t.Fatalf("CreateBackup() error: %v", err)
	}

	got, err := svc.GetBackup(ctx, created.ID)
	if err != nil {
		t.Fatalf("GetBackup() error: %v", err)
	}

	if got.ID != created.ID {
		t.Errorf("ID = %d, want %d", got.ID, created.ID)
	}
	if got.Filename != created.Filename {
		t.Errorf("Filename = %q, want %q", got.Filename, created.Filename)
	}
	if got.Status != domain.BackupStatusCompleted {
		t.Errorf("Status = %q, want %q", got.Status, domain.BackupStatusCompleted)
	}
	if got.Trigger != domain.BackupTriggerCLI {
		t.Errorf("Trigger = %q, want %q", got.Trigger, domain.BackupTriggerCLI)
	}
	if got.SizeBytes != created.SizeBytes {
		t.Errorf("SizeBytes = %d, want %d", got.SizeBytes, created.SizeBytes)
	}
	if got.FileCount != created.FileCount {
		t.Errorf("FileCount = %d, want %d", got.FileCount, created.FileCount)
	}
}

func TestBackupService_GetBackup_NotFound(t *testing.T) {
	svc := newBackupService(t, 10)
	ctx := context.Background()

	_, err := svc.GetBackup(ctx, 99999)
	if err == nil {
		t.Fatal("expected error for non-existent backup")
	}
	if !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("error = %v, want ErrNotFound", err)
	}
}

func TestBackupService_DeleteBackup(t *testing.T) {
	svc := newBackupService(t, 10)
	ctx := context.Background()

	created, err := svc.CreateBackup(ctx, domain.BackupTriggerManual)
	if err != nil {
		t.Fatalf("CreateBackup() error: %v", err)
	}

	// Verify the archive file exists on disk.
	archivePath := filepath.Join(svc.cfg.Destination, created.Filename)
	if _, err := os.Stat(archivePath); err != nil {
		t.Fatalf("archive file should exist before delete: %v", err)
	}

	// Delete it.
	if err := svc.DeleteBackup(ctx, created.ID); err != nil {
		t.Fatalf("DeleteBackup() error: %v", err)
	}

	// Record should be gone.
	_, err = svc.GetBackup(ctx, created.ID)
	if !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("after delete, GetBackup() error = %v, want ErrNotFound", err)
	}

	// File should be gone.
	if _, err := os.Stat(archivePath); !os.IsNotExist(err) {
		t.Errorf("archive file should be deleted, stat error = %v", err)
	}
}

func TestBackupService_GetBackupReader(t *testing.T) {
	svc := newBackupService(t, 10)
	ctx := context.Background()

	created, err := svc.CreateBackup(ctx, domain.BackupTriggerManual)
	if err != nil {
		t.Fatalf("CreateBackup() error: %v", err)
	}

	reader, size, filename, err := svc.GetBackupReader(ctx, created.ID)
	if err != nil {
		t.Fatalf("GetBackupReader() error: %v", err)
	}
	defer reader.Close()

	if filename != created.Filename {
		t.Errorf("filename = %q, want %q", filename, created.Filename)
	}
	if size <= 0 {
		t.Errorf("size = %d, want > 0", size)
	}
	if size != created.SizeBytes {
		t.Errorf("size = %d, want %d (matching record)", size, created.SizeBytes)
	}

	// Read all data and verify it's valid gzip.
	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("ReadAll() error: %v", err)
	}
	if int64(len(data)) != size {
		t.Errorf("read %d bytes, expected %d", len(data), size)
	}

	// Verify the content is valid gzip/tar by extracting it.
	gzReader, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("gzip.NewReader() error: %v", err)
	}
	defer gzReader.Close()

	tarReader := tar.NewReader(gzReader)
	var fileNames []string
	for {
		header, err := tarReader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("tar.Next() error: %v", err)
		}
		fileNames = append(fileNames, header.Name)
	}

	if len(fileNames) == 0 {
		t.Error("expected at least one file in the archive")
	}

	// Should contain database.db and backup-meta.json at minimum.
	hasDB := false
	hasMeta := false
	for _, name := range fileNames {
		if name == "database.db" {
			hasDB = true
		}
		if name == "backup-meta.json" {
			hasMeta = true
		}
	}
	if !hasDB {
		t.Error("archive missing database.db")
	}
	if !hasMeta {
		t.Error("archive missing backup-meta.json")
	}
}

func TestBackupService_RetentionPolicy(t *testing.T) {
	svc := newBackupService(t, 2)
	ctx := context.Background()

	// Create 3 backups; retention is 2, so the oldest should be deleted.
	for i := 0; i < 3; i++ {
		time.Sleep(10 * time.Millisecond) // Ensure distinct timestamps.
		_, err := svc.CreateBackup(ctx, domain.BackupTriggerManual)
		if err != nil {
			t.Fatalf("CreateBackup() #%d error: %v", i+1, err)
		}
	}

	records, err := svc.ListBackups(ctx)
	if err != nil {
		t.Fatalf("ListBackups() error: %v", err)
	}

	if len(records) != 2 {
		t.Errorf("expected 2 backups after retention, got %d", len(records))
	}
}

func TestBackupService_DirExists(t *testing.T) {
	dir := t.TempDir()

	if !dirExists(dir) {
		t.Error("dirExists() = false for existing directory")
	}

	if dirExists(filepath.Join(dir, "nonexistent")) {
		t.Error("dirExists() = true for non-existent path")
	}

	// Create a file (not a directory) and verify it returns false.
	filePath := filepath.Join(dir, "afile.txt")
	if err := os.WriteFile(filePath, []byte("data"), 0o644); err != nil {
		t.Fatalf("WriteFile() error: %v", err)
	}
	if dirExists(filePath) {
		t.Error("dirExists() = true for a regular file")
	}
}

func TestBackupService_AddFileToTar(t *testing.T) {
	dir := t.TempDir()
	srcPath := filepath.Join(dir, "testfile.txt")
	content := []byte("hello tar world")
	if err := os.WriteFile(srcPath, content, 0o644); err != nil {
		t.Fatalf("WriteFile() error: %v", err)
	}

	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)

	if err := addFileToTar(tw, srcPath, "archived/testfile.txt"); err != nil {
		t.Fatalf("addFileToTar() error: %v", err)
	}
	tw.Close()

	// Read back from the tar.
	tr := tar.NewReader(&buf)
	header, err := tr.Next()
	if err != nil {
		t.Fatalf("tar.Next() error: %v", err)
	}
	if header.Name != "archived/testfile.txt" {
		t.Errorf("header.Name = %q, want %q", header.Name, "archived/testfile.txt")
	}
	if header.Size != int64(len(content)) {
		t.Errorf("header.Size = %d, want %d", header.Size, len(content))
	}

	got, err := io.ReadAll(tr)
	if err != nil {
		t.Fatalf("ReadAll() error: %v", err)
	}
	if !bytes.Equal(got, content) {
		t.Errorf("content = %q, want %q", got, content)
	}
}

func TestBackupService_AddBytesToTar(t *testing.T) {
	data := []byte(`{"key": "value"}`)

	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)

	if err := addBytesToTar(tw, data, "meta.json"); err != nil {
		t.Fatalf("addBytesToTar() error: %v", err)
	}
	tw.Close()

	tr := tar.NewReader(&buf)
	header, err := tr.Next()
	if err != nil {
		t.Fatalf("tar.Next() error: %v", err)
	}
	if header.Name != "meta.json" {
		t.Errorf("header.Name = %q, want %q", header.Name, "meta.json")
	}
	if header.Size != int64(len(data)) {
		t.Errorf("header.Size = %d, want %d", header.Size, len(data))
	}

	got, err := io.ReadAll(tr)
	if err != nil {
		t.Fatalf("ReadAll() error: %v", err)
	}
	if !bytes.Equal(got, data) {
		t.Errorf("content = %q, want %q", got, data)
	}
}

func TestBackupService_AddDirToTar(t *testing.T) {
	dir := t.TempDir()

	// Create a subdirectory with files.
	subdir := filepath.Join(dir, "docs")
	if err := os.MkdirAll(subdir, 0o755); err != nil {
		t.Fatalf("MkdirAll() error: %v", err)
	}
	for _, name := range []string{"a.txt", "b.txt"} {
		if err := os.WriteFile(filepath.Join(subdir, name), []byte("content-"+name), 0o644); err != nil {
			t.Fatalf("WriteFile() error: %v", err)
		}
	}

	// Create a nested subdirectory with a file.
	nested := filepath.Join(subdir, "nested")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatalf("MkdirAll() error: %v", err)
	}
	if err := os.WriteFile(filepath.Join(nested, "c.txt"), []byte("nested-c"), 0o644); err != nil {
		t.Fatalf("WriteFile() error: %v", err)
	}

	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)

	count, err := addDirToTar(tw, subdir, "documents")
	if err != nil {
		t.Fatalf("addDirToTar() error: %v", err)
	}
	tw.Close()

	if count != 3 {
		t.Errorf("addDirToTar() count = %d, want 3", count)
	}

	// Verify all entries in the tar.
	tr := tar.NewReader(&buf)
	var names []string
	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("tar.Next() error: %v", err)
		}
		names = append(names, header.Name)
	}

	expected := []string{"documents/a.txt", "documents/b.txt", "documents/nested/c.txt"}
	if len(names) != len(expected) {
		t.Fatalf("tar entries = %v, want %v", names, expected)
	}
	for i, name := range names {
		if name != expected[i] {
			t.Errorf("entry[%d] = %q, want %q", i, name, expected[i])
		}
	}
}

func TestBackupService_CreateBackup_WithDocuments(t *testing.T) {
	svc := newBackupService(t, 10)
	ctx := context.Background()

	// Create documents directory with a file in the data dir.
	docsDir := filepath.Join(svc.dataDir, "documents")
	if err := os.MkdirAll(docsDir, 0o755); err != nil {
		t.Fatalf("MkdirAll() error: %v", err)
	}
	if err := os.WriteFile(filepath.Join(docsDir, "invoice.pdf"), []byte("fake-pdf"), 0o644); err != nil {
		t.Fatalf("WriteFile() error: %v", err)
	}

	record, err := svc.CreateBackup(ctx, domain.BackupTriggerManual)
	if err != nil {
		t.Fatalf("CreateBackup() error: %v", err)
	}

	// database.db + invoice.pdf + backup-meta.json = 3
	if record.FileCount < 3 {
		t.Errorf("FileCount = %d, want >= 3 (db + document + meta)", record.FileCount)
	}
}

// newBackupServiceWithStorage builds a BackupService over a real test DB that stages
// archives into destDir and uploads through the given storage backend.
func newBackupServiceWithStorage(t *testing.T, retentionCount int, destDir string, storage BackupStorage) *BackupService {
	t.Helper()
	db := testutil.NewTestDB(t)
	cfg := config.BackupConfig{
		Destination:    destDir,
		RetentionCount: retentionCount,
	}
	return NewBackupService(repository.NewBackupHistoryRepository(db), db, cfg, t.TempDir(), storage)
}

func TestBackupService_ArchiveTarget(t *testing.T) {
	dataDir := t.TempDir()
	destDir := filepath.Join(t.TempDir(), "backups")
	remote := &fakeRemoteStorage{}

	tests := []struct {
		name    string
		storage BackupStorage
		cfg     config.BackupConfig
		want    archiveTarget
	}{
		{
			name:    "local storage builds in its own directory",
			storage: NewLocalStorage(destDir),
			cfg:     config.BackupConfig{Destination: "/ignored"},
			want:    archiveTarget{dir: destDir, label: destDir, keepLocal: true},
		},
		{
			name:    "s3 storage stages in the temp dir and drops the local copy",
			storage: &S3Storage{},
			cfg:     config.BackupConfig{Destination: destDir},
			want:    archiveTarget{dir: os.TempDir(), label: "s3", keepLocal: false},
		},
		{
			name:    "local and remote storage keeps its local directory",
			storage: NewLocalAndRemoteStorage(destDir, remote),
			cfg:     config.BackupConfig{Destination: "/ignored"},
			want:    archiveTarget{dir: destDir, label: destDir, keepLocal: true},
		},
		{
			name:    "backend without a layout uses the configured destination",
			storage: remote,
			cfg:     config.BackupConfig{Destination: destDir},
			want:    archiveTarget{dir: destDir, label: destDir, keepLocal: true},
		},
		{
			name:    "backend without a layout falls back to the data directory",
			storage: remote,
			want: archiveTarget{
				dir:       filepath.Join(dataDir, "backups"),
				label:     filepath.Join(dataDir, "backups"),
				keepLocal: true,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := NewBackupService(nil, nil, tt.cfg, dataDir, tt.storage)
			if got := svc.archiveTarget(); got != tt.want {
				t.Errorf("archiveTarget() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestBackupService_CreateBackup_UploadsAndKeepsLocalArchive(t *testing.T) {
	destDir := filepath.Join(t.TempDir(), "backups")
	remote := &fakeRemoteStorage{}
	svc := newBackupServiceWithStorage(t, 10, destDir, NewLocalAndRemoteStorage(destDir, remote))
	ctx := context.Background()

	record, err := svc.CreateBackup(ctx, domain.BackupTriggerCLI)
	if err != nil {
		t.Fatalf("CreateBackup() error: %v", err)
	}

	if record.Status != domain.BackupStatusCompleted {
		t.Errorf("Status = %q, want %q", record.Status, domain.BackupStatusCompleted)
	}
	if record.Destination != destDir {
		t.Errorf("Destination = %q, want %q", record.Destination, destDir)
	}

	archivePath := filepath.Join(destDir, record.Filename)
	info, err := os.Stat(archivePath)
	if err != nil {
		t.Fatalf("local archive must be kept after the upload: %v", err)
	}
	if info.Size() != record.SizeBytes {
		t.Errorf("archive size = %d, want %d", info.Size(), record.SizeBytes)
	}

	if len(remote.uploads) != 1 {
		t.Fatalf("remote uploads = %d, want 1", len(remote.uploads))
	}
	if got := remote.uploads[0]; got.localPath != archivePath || got.filename != record.Filename {
		t.Errorf("upload = %+v, want {localPath: %q, filename: %q}", got, archivePath, record.Filename)
	}
	if !bytes.Equal(remote.uploads[0].content, readFile(t, archivePath)) {
		t.Errorf("uploaded %d bytes, want the %d bytes of the archive on disk", len(remote.uploads[0].content), len(readFile(t, archivePath)))
	}
	assertCompleteArchive(t, archivePath)
}

func TestBackupService_CreateBackup_UploadFailureKeepsArchiveAndRecord(t *testing.T) {
	destDir := filepath.Join(t.TempDir(), "backups")
	uploadErr := errors.New("bucket unreachable")
	remote := &fakeRemoteStorage{uploadErr: uploadErr}
	svc := newBackupServiceWithStorage(t, 10, destDir, NewLocalAndRemoteStorage(destDir, remote))
	ctx := context.Background()

	record, err := svc.CreateBackup(ctx, domain.BackupTriggerCLI)
	if err == nil {
		t.Fatal("CreateBackup() = nil error, want the upload failure")
	}
	if !errors.Is(err, uploadErr) {
		t.Errorf("error = %v, want it to wrap %v", err, uploadErr)
	}
	if record == nil {
		t.Fatal("CreateBackup() record = nil, want the failed record")
	}
	if record.Status != domain.BackupStatusFailed {
		t.Errorf("Status = %q, want %q", record.Status, domain.BackupStatusFailed)
	}
	if !strings.Contains(record.ErrorMessage, uploadErr.Error()) {
		t.Errorf("ErrorMessage = %q, want it to mention %q", record.ErrorMessage, uploadErr)
	}
	if !errors.Is(err, domain.ErrBackupUploadFailed) {
		t.Errorf("error = %v, want it to match domain.ErrBackupUploadFailed", err)
	}

	archivePath := filepath.Join(destDir, record.Filename)
	if _, statErr := os.Stat(archivePath); statErr != nil {
		t.Errorf("archive must stay on disk after a failed upload: %v", statErr)
	}
	assertCompleteArchive(t, archivePath)

	stored, err := svc.GetBackup(ctx, record.ID)
	if err != nil {
		t.Fatalf("GetBackup() error: %v", err)
	}
	if stored.Status != domain.BackupStatusFailed {
		t.Errorf("stored Status = %q, want %q", stored.Status, domain.BackupStatusFailed)
	}
}

func TestBackupService_RetentionKeepsRecordWhenArchiveDeleteFails(t *testing.T) {
	destDir := filepath.Join(t.TempDir(), "backups")
	deleteErr := errors.New("delete denied")
	remote := &fakeRemoteStorage{deleteErr: deleteErr}
	svc := newBackupServiceWithStorage(t, 1, destDir, NewLocalAndRemoteStorage(destDir, remote))
	ctx := context.Background()

	first, err := svc.CreateBackup(ctx, domain.BackupTriggerCLI)
	if err != nil {
		t.Fatalf("first CreateBackup() error: %v", err)
	}

	// Distinct created_at seconds keep the retention order deterministic.
	time.Sleep(1100 * time.Millisecond)
	if _, err := svc.CreateBackup(ctx, domain.BackupTriggerCLI); err != nil {
		t.Fatalf("second CreateBackup() error: %v", err)
	}

	records, err := svc.ListBackups(ctx)
	if err != nil {
		t.Fatalf("ListBackups() error: %v", err)
	}
	if len(records) != 2 {
		t.Fatalf("records = %d, want 2: the record of a failed archive delete must be kept", len(records))
	}

	// Once the delete works, the next run retries and drops the old backup.
	remote.deleteErr = nil
	time.Sleep(1100 * time.Millisecond)
	newest, err := svc.CreateBackup(ctx, domain.BackupTriggerCLI)
	if err != nil {
		t.Fatalf("third CreateBackup() error: %v", err)
	}

	records, err = svc.ListBackups(ctx)
	if err != nil {
		t.Fatalf("ListBackups() error: %v", err)
	}
	if len(records) != 1 {
		t.Fatalf("records = %d, want 1 after the retried cleanup", len(records))
	}
	if records[0].ID != newest.ID {
		t.Errorf("remaining record ID = %d, want the newest %d", records[0].ID, newest.ID)
	}
	if !slices.Contains(remote.deletes, first.Filename) {
		t.Errorf("remote deletes = %v, want the kept record's archive %s", remote.deletes, first.Filename)
	}
}

func TestBackupService_CreateBackup_BuildFailureLeavesNoArchive(t *testing.T) {
	svc := newBackupService(t, 10)
	ctx := context.Background()

	// An unreadable document aborts the archive build halfway through, the case in
	// which the run must not leave a truncated archive behind.
	docsDir := filepath.Join(svc.dataDir, "documents")
	if err := os.MkdirAll(docsDir, 0o755); err != nil {
		t.Fatalf("MkdirAll() error: %v", err)
	}
	docPath := filepath.Join(docsDir, "invoice.pdf")
	if err := os.WriteFile(docPath, []byte("fake-pdf"), 0o644); err != nil {
		t.Fatalf("WriteFile() error: %v", err)
	}
	if err := os.Chmod(docPath, 0o000); err != nil {
		t.Fatalf("Chmod() error: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(docPath, 0o600) })
	if os.Geteuid() == 0 {
		t.Skip("root reads the document regardless of its permissions")
	}

	record, err := svc.CreateBackup(ctx, domain.BackupTriggerCLI)
	if err == nil {
		t.Fatal("CreateBackup() = nil error, want the unreadable document to fail the run")
	}
	if !errors.Is(err, fs.ErrPermission) {
		t.Errorf("error = %v, want a permission failure", err)
	}
	if errors.Is(err, domain.ErrBackupUploadFailed) {
		t.Errorf("error = %v, want a build failure that is not reported as a failed upload", err)
	}
	if record == nil {
		t.Fatal("CreateBackup() record = nil, want the failed record")
	}
	if record.Status != domain.BackupStatusFailed {
		t.Errorf("Status = %q, want %q", record.Status, domain.BackupStatusFailed)
	}
	if record.SizeBytes != 0 {
		t.Errorf("SizeBytes = %d, want 0 for an archive that was never built", record.SizeBytes)
	}

	archives, err := filepath.Glob(filepath.Join(svc.cfg.Destination, "zfaktury-backup-*.tar.gz"))
	if err != nil {
		t.Fatalf("Glob() error: %v", err)
	}
	if len(archives) != 0 {
		t.Errorf("archives = %v, want none: a partial archive must be removed", archives)
	}
	if _, statErr := os.Stat(filepath.Join(svc.cfg.Destination, "backup-temp.db")); !os.IsNotExist(statErr) {
		t.Errorf("backup-temp.db must be removed, stat error = %v", statErr)
	}
}

func TestBackupService_RetentionPrunesFailedUploads(t *testing.T) {
	destDir := filepath.Join(t.TempDir(), "backups")
	uploadErr := errors.New("bucket unreachable")
	remote := &fakeRemoteStorage{uploadErr: uploadErr}
	svc := newBackupServiceWithStorage(t, 1, destDir, NewLocalAndRemoteStorage(destDir, remote))
	ctx := context.Background()

	// Three runs whose upload fails, each of them keeping its complete local archive.
	for i := 1; i <= 3; i++ {
		if _, err := svc.CreateBackup(ctx, domain.BackupTriggerCLI); !errors.Is(err, uploadErr) {
			t.Fatalf("CreateBackup() #%d error = %v, want it to wrap %v", i, err, uploadErr)
		}
		time.Sleep(1100 * time.Millisecond) // Distinct created_at seconds keep the order deterministic.
	}

	// The next successful run applies retention over every record whose archive can
	// exist on disk, including the three failed uploads.
	remote.uploadErr = nil
	newest, err := svc.CreateBackup(ctx, domain.BackupTriggerCLI)
	if err != nil {
		t.Fatalf("successful CreateBackup() error: %v", err)
	}

	archives, err := filepath.Glob(filepath.Join(destDir, "zfaktury-backup-*.tar.gz"))
	if err != nil {
		t.Fatalf("Glob() error: %v", err)
	}
	if len(archives) != 1 {
		t.Fatalf("archives = %v, want exactly one after retention", archives)
	}
	if got := filepath.Base(archives[0]); got != newest.Filename {
		t.Errorf("surviving archive = %q, want the newest %q", got, newest.Filename)
	}

	records, err := svc.ListBackups(ctx)
	if err != nil {
		t.Fatalf("ListBackups() error: %v", err)
	}
	if len(records) != 1 {
		t.Fatalf("records = %d, want 1 after retention", len(records))
	}
	if records[0].ID != newest.ID {
		t.Errorf("surviving record ID = %d, want the newest %d", records[0].ID, newest.ID)
	}
}

// TestBackupService_RetentionKeepsArchivesOverBuildFailures reproduces the reviewer's
// probe: with retention 2, one real archive plus two build-failure rows, a successful
// run must leave the real archive alone. The build-failure rows took retention slots
// before this rule, so the run deleted the only real backup.
func TestBackupService_RetentionKeepsArchivesOverBuildFailures(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads the document regardless of its permissions")
	}

	svc := newBackupService(t, 2)
	ctx := context.Background()

	first, err := svc.CreateBackup(ctx, domain.BackupTriggerCLI)
	if err != nil {
		t.Fatalf("first CreateBackup() error: %v", err)
	}
	time.Sleep(1100 * time.Millisecond) // Distinct created_at seconds keep the order deterministic.

	// Two runs whose archive build fails: an unreadable document aborts the build and the
	// deferred cleanup removes the partial file, so each row records a failure without an
	// archive. They are newer than the real archive, which is what makes them dangerous.
	docPath := filepath.Join(svc.dataDir, "documents", "invoice.pdf")
	if err := os.MkdirAll(filepath.Dir(docPath), 0o755); err != nil {
		t.Fatalf("MkdirAll() error: %v", err)
	}
	if err := os.WriteFile(docPath, []byte("fake-pdf"), 0o644); err != nil {
		t.Fatalf("WriteFile() error: %v", err)
	}
	if err := os.Chmod(docPath, 0o000); err != nil {
		t.Fatalf("Chmod() error: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(docPath, 0o600) })

	for i := 1; i <= 2; i++ {
		record, err := svc.CreateBackup(ctx, domain.BackupTriggerCLI)
		if err == nil {
			t.Fatalf("failing run #%d = nil error, want the unreadable document to abort it", i)
		}
		if record == nil {
			t.Fatalf("failing run #%d record = nil, want the failed record", i)
		}
		if record.SizeBytes != 0 {
			t.Errorf("failing run #%d SizeBytes = %d, want 0 for an archive that was never built", i, record.SizeBytes)
		}
	}
	if err := os.Chmod(docPath, 0o600); err != nil {
		t.Fatalf("Chmod() error: %v", err)
	}
	time.Sleep(1100 * time.Millisecond)

	newest, err := svc.CreateBackup(ctx, domain.BackupTriggerCLI)
	if err != nil {
		t.Fatalf("successful CreateBackup() error: %v", err)
	}

	// Both failed rows hold no archive and are pruned, so the window of 2 covers the two
	// completed archives. The two newest completed archives are the ones that survive:
	// the failed rows sit between them in the history, and a run that pushed a real
	// backup out would leave only the newest file here.
	want := []string{
		filepath.Join(svc.cfg.Destination, first.Filename),
		filepath.Join(svc.cfg.Destination, newest.Filename),
	}
	slices.Sort(want)
	if got := archivesIn(t, svc.cfg.Destination); !slices.Equal(got, want) {
		t.Errorf("archives = %v, want %v", got, want)
	}

	records := listRecords(t, svc)
	if len(records) != 2 {
		t.Fatalf("records = %d, want the 2 completed ones after the failed rows are pruned", len(records))
	}
	if records[0].ID != newest.ID || records[1].ID != first.ID {
		t.Errorf("records = %d, %d, want the completed %d, %d", records[0].ID, records[1].ID, newest.ID, first.ID)
	}
}

// TestBackupService_RetentionPrunesFailedRemoteOnlyRows covers a failed upload in the
// serve S3 layout: the staged archive never became an object and is removed at the end
// of the run, so the record has nothing to protect and must not take a retention slot.
func TestBackupService_RetentionPrunesFailedRemoteOnlyRows(t *testing.T) {
	stageDir := filepath.Join(t.TempDir(), "stage")
	if err := os.MkdirAll(stageDir, 0o755); err != nil {
		t.Fatalf("MkdirAll() error: %v", err)
	}
	uploadErr := errors.New("bucket unreachable")
	remote := &stagingRemoteStorage{dir: stageDir}
	remote.uploadErr = uploadErr
	svc := newBackupServiceWithStorage(t, 2, filepath.Join(t.TempDir(), "backups"), remote)
	ctx := context.Background()

	var failed []*domain.BackupRecord
	for i := 1; i <= 2; i++ {
		record, err := svc.CreateBackup(ctx, domain.BackupTriggerCLI)
		if !errors.Is(err, uploadErr) {
			t.Fatalf("failing run #%d error = %v, want it to wrap %v", i, err, uploadErr)
		}
		if record.Destination != remoteOnlyDestinationLabel {
			t.Fatalf("failing run #%d Destination = %q, want %q", i, record.Destination, remoteOnlyDestinationLabel)
		}
		// Nobody can reach a staged archive whose upload failed, so it must not stay in
		// the temp dir.
		if _, statErr := os.Stat(filepath.Join(stageDir, record.Filename)); !os.IsNotExist(statErr) {
			t.Fatalf("failing run #%d left the staged archive behind, stat error = %v", i, statErr)
		}
		failed = append(failed, record)
		time.Sleep(1100 * time.Millisecond) // Distinct created_at seconds keep the order deterministic.
	}

	// The bucket holds no object for the failed rows, so their storage delete fails and
	// that has to stay best effort: the rows are pruned and the run still succeeds.
	remote.deleteErr = errors.New("no such object")
	remote.uploadErr = nil
	newest, err := svc.CreateBackup(ctx, domain.BackupTriggerCLI)
	if err != nil {
		t.Fatalf("successful CreateBackup() error: %v, want the prune to stay best effort", err)
	}

	records := listRecords(t, svc)
	if len(records) != 1 {
		t.Fatalf("records = %d, want only the completed run after the pruning", len(records))
	}
	if records[0].ID != newest.ID {
		t.Errorf("surviving record ID = %d, want the newest %d", records[0].ID, newest.ID)
	}
	for _, r := range failed {
		if !slices.Contains(remote.deletes, r.Filename) {
			t.Errorf("remote deletes = %v, want an attempt for the pruned %s", remote.deletes, r.Filename)
		}
	}
	if entries, readErr := os.ReadDir(stageDir); readErr != nil {
		t.Fatalf("ReadDir() error: %v", readErr)
	} else if len(entries) != 0 {
		t.Errorf("staged entries = %v, want none left in the stage dir", entries)
	}
}

// TestBackupService_RetentionKeepsCompletedRemoteOnlyRows covers the serve S3 layout on
// the happy path: the bucket holds the archive, so a completed record must hold a
// retention slot and the oldest object is the one that ages out.
func TestBackupService_RetentionKeepsCompletedRemoteOnlyRows(t *testing.T) {
	stageDir := filepath.Join(t.TempDir(), "stage")
	if err := os.MkdirAll(stageDir, 0o755); err != nil {
		t.Fatalf("MkdirAll() error: %v", err)
	}
	remote := &stagingRemoteStorage{dir: stageDir}
	svc := newBackupServiceWithStorage(t, 2, filepath.Join(t.TempDir(), "backups"), remote)
	ctx := context.Background()

	var runs []*domain.BackupRecord
	for i := 1; i <= 3; i++ {
		record, err := svc.CreateBackup(ctx, domain.BackupTriggerCLI)
		if err != nil {
			t.Fatalf("CreateBackup() #%d error: %v", i, err)
		}
		runs = append(runs, record)
		time.Sleep(1100 * time.Millisecond) // Distinct created_at seconds keep the order deterministic.
	}

	records := listRecords(t, svc)
	if len(records) != 2 {
		t.Fatalf("records = %d, want the 2 newest completed runs", len(records))
	}
	if records[0].ID != runs[2].ID || records[1].ID != runs[1].ID {
		t.Errorf("records = %d, %d, want the newest two %d, %d", records[0].ID, records[1].ID, runs[2].ID, runs[1].ID)
	}
	if _, ok := remote.objects[runs[0].Filename]; ok {
		t.Errorf("object %q still in the bucket, want the oldest one removed", runs[0].Filename)
	}
	if len(remote.objects) != 2 {
		t.Errorf("bucket objects = %d, want 2", len(remote.objects))
	}
	if !slices.Contains(remote.deletes, runs[0].Filename) {
		t.Errorf("remote deletes = %v, want %s", remote.deletes, runs[0].Filename)
	}
}

// TestBackupService_RetentionPrunesRecordWhoseArchiveDisappeared covers a failed upload
// whose kept archive was removed later: the row still describes a file that is gone, so
// it must not hold a slot that a real archive needs.
func TestBackupService_RetentionPrunesRecordWhoseArchiveDisappeared(t *testing.T) {
	destDir := filepath.Join(t.TempDir(), "backups")
	uploadErr := errors.New("bucket unreachable")
	remote := &fakeRemoteStorage{}
	svc := newBackupServiceWithStorage(t, 2, destDir, NewLocalAndRemoteStorage(destDir, remote))
	ctx := context.Background()

	older, err := svc.CreateBackup(ctx, domain.BackupTriggerCLI)
	if err != nil {
		t.Fatalf("first CreateBackup() error: %v", err)
	}
	time.Sleep(1100 * time.Millisecond)
	newer, err := svc.CreateBackup(ctx, domain.BackupTriggerCLI)
	if err != nil {
		t.Fatalf("second CreateBackup() error: %v", err)
	}
	time.Sleep(1100 * time.Millisecond)

	// A failed upload keeps its complete local archive; remove the file afterwards while
	// the record stays, as a manual cleanup of the destination would.
	remote.uploadErr = uploadErr
	failedRun, err := svc.CreateBackup(ctx, domain.BackupTriggerCLI)
	if !errors.Is(err, uploadErr) {
		t.Fatalf("failing CreateBackup() error = %v, want it to wrap %v", err, uploadErr)
	}
	failedPath := filepath.Join(destDir, failedRun.Filename)
	if _, statErr := os.Stat(failedPath); statErr != nil {
		t.Fatalf("failed upload must keep its archive: %v", statErr)
	}
	if err := os.Remove(failedPath); err != nil {
		t.Fatalf("Remove() error: %v", err)
	}

	if err := svc.applyRetention(ctx); err != nil {
		t.Fatalf("applyRetention() error: %v", err)
	}

	// The vanished row is pruned and the window of 2 holds both real archives. A row that
	// still took a slot would have pushed the older completed archive out.
	records := listRecords(t, svc)
	if len(records) != 2 {
		t.Fatalf("records = %d, want the 2 completed ones after the pruning", len(records))
	}
	if records[0].ID != newer.ID || records[1].ID != older.ID {
		t.Errorf("records = %d, %d, want %d, %d", records[0].ID, records[1].ID, newer.ID, older.ID)
	}
	if got := archivesIn(t, destDir); len(got) != 2 {
		t.Errorf("archives = %v, want both completed archives kept", got)
	}
}

// TestBackupService_RetentionIgnoresRunningRows reproduces the reviewer's probe with X a
// stale running row, the row a run leaves behind when it dies between the record insert
// and the update. With retention 2, the completed runs A and B before it and C after it,
// the window must still hold the two newest completed archives and X must stay untouched,
// instead of B and A being deleted to make room for a run that holds no archive.
func TestBackupService_RetentionIgnoresRunningRows(t *testing.T) {
	svc := newBackupService(t, 2)
	ctx := context.Background()

	if _, err := svc.CreateBackup(ctx, domain.BackupTriggerCLI); err != nil {
		t.Fatalf("first CreateBackup() error: %v", err)
	}
	time.Sleep(1100 * time.Millisecond) // Distinct created_at seconds keep the order deterministic.
	second, err := svc.CreateBackup(ctx, domain.BackupTriggerCLI)
	if err != nil {
		t.Fatalf("second CreateBackup() error: %v", err)
	}
	time.Sleep(1100 * time.Millisecond)

	// Nothing marks a stale running row: the status is written once, when the run starts.
	stale := &domain.BackupRecord{
		Filename:    "zfaktury-backup-2020-01-02T03-04-05.tar.gz",
		Status:      domain.BackupStatusRunning,
		Trigger:     domain.BackupTriggerCLI,
		Destination: svc.cfg.Destination,
	}
	if err := svc.repo.Create(ctx, stale); err != nil {
		t.Fatalf("creating the running record: %v", err)
	}
	time.Sleep(1100 * time.Millisecond)

	newest, err := svc.CreateBackup(ctx, domain.BackupTriggerCLI)
	if err != nil {
		t.Fatalf("last CreateBackup() error: %v", err)
	}

	// The two newest completed archives keep the window; the oldest completed one is the
	// only archive the run may delete.
	want := []string{
		filepath.Join(svc.cfg.Destination, second.Filename),
		filepath.Join(svc.cfg.Destination, newest.Filename),
	}
	slices.Sort(want)
	if got := archivesIn(t, svc.cfg.Destination); !slices.Equal(got, want) {
		t.Errorf("archives = %v, want the two newest completed %v", got, want)
	}

	records := listRecords(t, svc)
	if len(records) != 3 {
		t.Fatalf("records = %d, want the two completed rows and the running one", len(records))
	}
	if records[0].ID != newest.ID || records[1].ID != stale.ID || records[2].ID != second.ID {
		t.Errorf("records = %d, %d, %d, want %d, %d, %d",
			records[0].ID, records[1].ID, records[2].ID, newest.ID, stale.ID, second.ID)
	}
	if records[1].Status != domain.BackupStatusRunning {
		t.Errorf("running record Status = %q, want it left at %q", records[1].Status, domain.BackupStatusRunning)
	}
}

// TestBackupService_RetentionPrunesLegacyPartialArchive reproduces the same probe with X a
// failed row from a build before the partial-archive cleanup: a truncated file sits at its
// path and the row recorded no archive size. It must take no slot from the completed pair,
// and the truncated file goes with the row.
func TestBackupService_RetentionPrunesLegacyPartialArchive(t *testing.T) {
	svc := newBackupService(t, 2)
	ctx := context.Background()

	if _, err := svc.CreateBackup(ctx, domain.BackupTriggerCLI); err != nil {
		t.Fatalf("first CreateBackup() error: %v", err)
	}
	time.Sleep(1100 * time.Millisecond) // Distinct created_at seconds keep the order deterministic.
	second, err := svc.CreateBackup(ctx, domain.BackupTriggerCLI)
	if err != nil {
		t.Fatalf("second CreateBackup() error: %v", err)
	}
	time.Sleep(1100 * time.Millisecond)

	// A build failure from before this change: the run died after creating the archive
	// file, left 12 bytes of it and recorded no size. Nothing about it is restorable.
	partialName := "zfaktury-backup-2020-01-02T03-04-06.tar.gz"
	partialPath := filepath.Join(svc.cfg.Destination, partialName)
	if err := os.WriteFile(partialPath, []byte("truncated-12"), 0o644); err != nil {
		t.Fatalf("WriteFile() error: %v", err)
	}
	legacy := &domain.BackupRecord{
		Filename:     partialName,
		Status:       domain.BackupStatusFailed,
		Trigger:      domain.BackupTriggerCLI,
		Destination:  svc.cfg.Destination,
		ErrorMessage: "adding documents to archive: permission denied",
	}
	if err := svc.repo.Create(ctx, legacy); err != nil {
		t.Fatalf("creating the failed record: %v", err)
	}
	time.Sleep(1100 * time.Millisecond)

	newest, err := svc.CreateBackup(ctx, domain.BackupTriggerCLI)
	if err != nil {
		t.Fatalf("last CreateBackup() error: %v", err)
	}

	want := []string{
		filepath.Join(svc.cfg.Destination, second.Filename),
		filepath.Join(svc.cfg.Destination, newest.Filename),
	}
	slices.Sort(want)
	if got := archivesIn(t, svc.cfg.Destination); !slices.Equal(got, want) {
		t.Errorf("archives = %v, want the two completed %v with the truncated file pruned", got, want)
	}
	if _, statErr := os.Stat(partialPath); !os.IsNotExist(statErr) {
		t.Errorf("truncated file must be pruned with its row, stat error = %v", statErr)
	}

	records := listRecords(t, svc)
	if len(records) != 2 {
		t.Fatalf("records = %d, want the 2 completed ones after the legacy row is pruned", len(records))
	}
	if records[0].ID != newest.ID || records[1].ID != second.ID {
		t.Errorf("records = %d, %d, want %d, %d", records[0].ID, records[1].ID, newest.ID, second.ID)
	}
}

// TestBackupService_RetentionKeepsRelativeDestinationArchive pins a destination given as a
// relative path, the CLI --output case. The run records it absolute, so a retention pass
// that happens in another working directory still finds the kept archive on disk. A check
// against that directory would miss it, prune the row and leave the file behind.
func TestBackupService_RetentionKeepsRelativeDestinationArchive(t *testing.T) {
	workDir := t.TempDir()
	t.Chdir(workDir)

	uploadErr := errors.New("bucket unreachable")
	remote := &fakeRemoteStorage{}
	svc := newBackupServiceWithStorage(t, 2, "backups", NewLocalAndRemoteStorage("backups", remote))
	ctx := context.Background()

	completed, err := svc.CreateBackup(ctx, domain.BackupTriggerCLI)
	if err != nil {
		t.Fatalf("completed CreateBackup() error: %v", err)
	}
	time.Sleep(1100 * time.Millisecond) // Distinct created_at seconds keep the order deterministic.

	// A failed upload keeps a complete local archive, so its row holds a retention slot.
	remote.uploadErr = uploadErr
	failedRun, err := svc.CreateBackup(ctx, domain.BackupTriggerCLI)
	if !errors.Is(err, uploadErr) {
		t.Fatalf("failing CreateBackup() error = %v, want it to wrap %v", err, uploadErr)
	}
	destDir, err := filepath.Abs("backups")
	if err != nil {
		t.Fatalf("Abs() error: %v", err)
	}
	if failedRun.Destination != destDir {
		t.Errorf("Destination = %q, want the absolute %q", failedRun.Destination, destDir)
	}
	failedPath := filepath.Join(destDir, failedRun.Filename)
	if _, statErr := os.Stat(failedPath); statErr != nil {
		t.Fatalf("failed upload must keep its archive: %v", statErr)
	}

	// The retention pass happens in another working directory, as a later CLI run or a
	// scheduled run of the app does.
	t.Chdir(t.TempDir())
	if err := svc.applyRetention(ctx); err != nil {
		t.Fatalf("applyRetention() error: %v", err)
	}

	records := listRecords(t, svc)
	if len(records) != 2 {
		t.Fatalf("records = %d, want the failed row kept beside the completed one", len(records))
	}
	if records[0].ID != failedRun.ID || records[1].ID != completed.ID {
		t.Errorf("records = %d, %d, want %d, %d", records[0].ID, records[1].ID, failedRun.ID, completed.ID)
	}
	if _, statErr := os.Stat(failedPath); statErr != nil {
		t.Errorf("kept archive must stay on disk: %v", statErr)
	}
	if got := archivesIn(t, destDir); len(got) != 2 {
		t.Errorf("archives = %v, want the kept and the completed archive", got)
	}
}

// TestUploadErrorIs pins the sentinel match to the sentinel itself. A target that wraps
// the sentinel describes a different failure and must not be reported as a failed upload.
func TestUploadErrorIs(t *testing.T) {
	cause := errors.New("bucket unreachable")
	uploadErr := &UploadError{Err: cause}

	if !errors.Is(uploadErr, domain.ErrBackupUploadFailed) {
		t.Error("errors.Is(uploadErr, domain.ErrBackupUploadFailed) = false, want true")
	}
	wrapped := fmt.Errorf("creating backup: %w", domain.ErrBackupUploadFailed)
	if errors.Is(uploadErr, wrapped) {
		t.Error("errors.Is(uploadErr, a target wrapping the sentinel) = true, want false")
	}
	if !errors.Is(uploadErr, cause) {
		t.Error("errors.Is(uploadErr, cause) = false, want the unwrap chain to expose the cause")
	}
}

func TestRecordHasArchive(t *testing.T) {
	dir := t.TempDir()
	content := []byte("archive")
	archive := filepath.Join(dir, "zfaktury-backup-2026-01-02T03-04-05.tar.gz")
	if err := os.WriteFile(archive, content, 0o644); err != nil {
		t.Fatalf("WriteFile() error: %v", err)
	}
	filename := filepath.Base(archive)
	sizeBytes := int64(len(content))

	// A legacy build failure left an empty file at the path.
	emptyName := "zfaktury-backup-2026-01-02T03-04-07.tar.gz"
	if err := os.WriteFile(filepath.Join(dir, emptyName), nil, 0o644); err != nil {
		t.Fatalf("WriteFile() error: %v", err)
	}

	tests := []struct {
		name   string
		record domain.BackupRecord
		want   bool
	}{
		{
			name:   "completed local record",
			record: domain.BackupRecord{Filename: filename, Status: domain.BackupStatusCompleted, Destination: dir},
			want:   true,
		},
		{
			name:   "completed remote-only record",
			record: domain.BackupRecord{Filename: filename, Status: domain.BackupStatusCompleted, Destination: remoteOnlyDestinationLabel},
			want:   true,
		},
		{
			name:   "failed upload that kept its local archive",
			record: domain.BackupRecord{Filename: filename, Status: domain.BackupStatusFailed, Destination: dir, SizeBytes: sizeBytes},
			want:   true,
		},
		{
			name:   "failed build without an archive",
			record: domain.BackupRecord{Filename: "zfaktury-backup-2026-01-02T03-04-06.tar.gz", Status: domain.BackupStatusFailed, Destination: dir},
			want:   false,
		},
		{
			name:   "failed build that left an empty file",
			record: domain.BackupRecord{Filename: emptyName, Status: domain.BackupStatusFailed, Destination: dir, SizeBytes: sizeBytes},
			want:   false,
		},
		{
			name:   "failed record without a recorded archive size",
			record: domain.BackupRecord{Filename: filename, Status: domain.BackupStatusFailed, Destination: dir},
			want:   false,
		},
		{
			name:   "failed remote-only run",
			record: domain.BackupRecord{Filename: filename, Status: domain.BackupStatusFailed, Destination: remoteOnlyDestinationLabel, SizeBytes: sizeBytes},
			want:   false,
		},
		{
			name:   "failed record without a destination",
			record: domain.BackupRecord{Filename: filename, Status: domain.BackupStatusFailed},
			want:   false,
		},
		{
			name:   "running record is not an archive holder",
			record: domain.BackupRecord{Filename: filename, Status: domain.BackupStatusRunning, Destination: dir, SizeBytes: sizeBytes},
			want:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := recordHasArchive(tt.record); got != tt.want {
				t.Errorf("recordHasArchive(%+v) = %v, want %v", tt.record, got, tt.want)
			}
		})
	}
}

// stagingRemoteStorage uploads through the fake remote and drops the local archive
// after a successful upload, like S3Storage does. Tests use it so the keepLocal=false
// path runs without a live bucket.
type stagingRemoteStorage struct {
	fakeRemoteStorage
	dir string
}

func (s *stagingRemoteStorage) staging() archiveTarget {
	return archiveTarget{dir: s.dir, label: "s3", keepLocal: false}
}

func TestBackupService_CreateBackup_RemovesStagedArchiveForRemoteOnlyStorage(t *testing.T) {
	stageDir := filepath.Join(t.TempDir(), "stage")
	if err := os.MkdirAll(stageDir, 0o755); err != nil {
		t.Fatalf("MkdirAll() error: %v", err)
	}
	remote := &stagingRemoteStorage{dir: stageDir}
	svc := newBackupServiceWithStorage(t, 10, filepath.Join(t.TempDir(), "backups"), remote)
	ctx := context.Background()

	record, err := svc.CreateBackup(ctx, domain.BackupTriggerCLI)
	if err != nil {
		t.Fatalf("CreateBackup() error: %v", err)
	}
	if record.Status != domain.BackupStatusCompleted {
		t.Errorf("Status = %q, want %q", record.Status, domain.BackupStatusCompleted)
	}
	if record.Destination != "s3" {
		t.Errorf("Destination = %q, want %q", record.Destination, "s3")
	}

	if len(remote.uploads) != 1 {
		t.Fatalf("remote uploads = %d, want 1", len(remote.uploads))
	}
	upload := remote.uploads[0]
	if upload.filename != record.Filename {
		t.Errorf("uploaded filename = %q, want %q", upload.filename, record.Filename)
	}
	if len(upload.content) == 0 {
		t.Error("uploaded archive content is empty")
	}
	if got := remote.objects[record.Filename]; !bytes.Equal(got, upload.content) {
		t.Errorf("stored object = %d bytes, want the %d uploaded bytes", len(got), len(upload.content))
	}
	assertCompleteArchiveContent(t, upload.content)

	if _, statErr := os.Stat(upload.localPath); !os.IsNotExist(statErr) {
		t.Errorf("staged archive must be removed after a successful upload, stat error = %v", statErr)
	}
}

// archivesIn lists the backup archives held by dir.
func archivesIn(t *testing.T, dir string) []string {
	t.Helper()
	archives, err := filepath.Glob(filepath.Join(dir, "zfaktury-backup-*.tar.gz"))
	if err != nil {
		t.Fatalf("Glob() error: %v", err)
	}
	return archives
}

// listRecords returns the backup history as the service reports it.
func listRecords(t *testing.T, svc *BackupService) []domain.BackupRecord {
	t.Helper()
	records, err := svc.ListBackups(context.Background())
	if err != nil {
		t.Fatalf("ListBackups() error: %v", err)
	}
	return records
}

// readFile fails the test when path cannot be read.
func readFile(t *testing.T, path string) []byte {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%q) error: %v", path, err)
	}
	return content
}

// archiveEntries returns the file names held by a backup archive and fails the test
// when the archive is not a readable gzip tar.
func archiveEntries(t *testing.T, path string) []string {
	t.Helper()
	return archiveEntryNames(t, readFile(t, path))
}

// archiveEntryNames returns the file names held by an archive held in memory.
func archiveEntryNames(t *testing.T, content []byte) []string {
	t.Helper()
	gzReader, err := gzip.NewReader(bytes.NewReader(content))
	if err != nil {
		t.Fatalf("gzip.NewReader() error: %v", err)
	}
	defer func() { _ = gzReader.Close() }()

	var names []string
	tarReader := tar.NewReader(gzReader)
	for {
		header, err := tarReader.Next()
		if errors.Is(err, io.EOF) {
			return names
		}
		if err != nil {
			t.Fatalf("tar.Next() error: %v", err)
		}
		names = append(names, header.Name)
	}
}

// assertCompleteArchive fails the test unless path holds a gzip tar with the files
// every backup archive must contain.
func assertCompleteArchive(t *testing.T, path string) {
	t.Helper()
	assertEntryNames(t, path, archiveEntries(t, path))
}

// assertCompleteArchiveContent fails the test unless content holds a gzip tar with
// the files every backup archive must contain.
func assertCompleteArchiveContent(t *testing.T, content []byte) {
	t.Helper()
	assertEntryNames(t, "in-memory archive", archiveEntryNames(t, content))
}

// assertEntryNames fails the test when a required archive entry is missing.
func assertEntryNames(t *testing.T, label string, names []string) {
	t.Helper()
	for _, want := range []string{"database.db", "backup-meta.json"} {
		if !slices.Contains(names, want) {
			t.Errorf("%s entries = %v, want %q", label, names, want)
		}
	}
}
