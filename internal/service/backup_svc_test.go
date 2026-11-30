package service

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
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
