package service

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/zajca/zfaktury/internal/config"
	"github.com/zajca/zfaktury/internal/domain"
	"github.com/zajca/zfaktury/internal/repository"
	"github.com/zajca/zfaktury/internal/version"
)

// UploadError marks a backup run that built a complete archive and then failed to
// upload it. A run that keeps a local copy leaves the archive on disk for a retry, so
// a caller can report it as kept; errors.Is(err, domain.ErrBackupUploadFailed) tells
// this failure apart from a run that never produced an archive.
type UploadError struct {
	Err error
}

// Error returns the failed step and its cause.
func (e *UploadError) Error() string { return "uploading backup archive: " + e.Err.Error() }

// Unwrap exposes the cause of the upload failure.
func (e *UploadError) Unwrap() error { return e.Err }

// Is reports the upload step through domain.ErrBackupUploadFailed. Only the sentinel
// itself matches: an error that merely wraps it addresses a different failure and
// must not be reported as a failed upload.
func (e *UploadError) Is(target error) bool { return target == domain.ErrBackupUploadFailed }

// BackupStatus holds the current state of the backup system.
type BackupStatus struct {
	IsRunning     bool
	LastBackup    *domain.BackupRecord
	NextScheduled string
}

// backupMeta is written as backup-meta.json inside each archive.
type backupMeta struct {
	AppVersion         string `json:"app_version"`
	DBMigrationVersion int64  `json:"db_migration_version"`
	CreatedAt          string `json:"created_at"`
	FileCount          int    `json:"file_count"`
	DBSizeBytes        int64  `json:"db_size_bytes"`
}

// archiveTarget describes where the service builds a backup archive, what the
// backup history records as its destination, and whether the local copy survives a
// successful upload.
type archiveTarget struct {
	dir       string
	label     string
	keepLocal bool
}

// archiveStaging is implemented by storage backends that know how an archive must
// be staged for them: where it is built and whether it is kept locally.
type archiveStaging interface {
	staging() archiveTarget
}

// BackupService handles creating, listing, and managing backup archives.
type BackupService struct {
	repo    repository.BackupHistoryRepo
	db      *sql.DB
	cfg     config.BackupConfig
	dataDir string
	storage BackupStorage
	running atomic.Bool
}

// NewBackupService creates a new BackupService.
func NewBackupService(repo repository.BackupHistoryRepo, db *sql.DB, cfg config.BackupConfig, dataDir string, storage BackupStorage) *BackupService {
	return &BackupService{
		repo:    repo,
		db:      db,
		cfg:     cfg,
		dataDir: dataDir,
		storage: storage,
	}
}

// archiveTarget resolves the archive staging layout for the configured storage
// backend.
func (s *BackupService) archiveTarget() archiveTarget {
	if staging, ok := s.storage.(archiveStaging); ok {
		return staging.staging()
	}

	// Backends that do not declare a layout keep the archive in the configured
	// destination directory.
	dir := s.cfg.Destination
	if dir == "" {
		dir = filepath.Join(s.dataDir, "backups")
	}
	return archiveTarget{dir: dir, label: dir, keepLocal: true}
}

// CreateBackup performs a full backup: VACUUM INTO temp file, tar.gz archive
// containing the database, documents, tax-documents, and metadata, then
// applies retention policy.
func (s *BackupService) CreateBackup(ctx context.Context, trigger string) (*domain.BackupRecord, error) {
	if !s.running.CompareAndSwap(false, true) {
		return nil, fmt.Errorf("backup is already running")
	}
	defer s.running.Store(false)

	startTime := time.Now()

	// Resolve where the archive is built and whether it stays there after upload.
	target := s.archiveTarget()
	// A backend that keeps the archive records its directory in the history and a later
	// retention run, possibly in another process with another working directory, stats
	// that directory to decide whether the archive is still there. Resolve it once, here,
	// so a relative destination cannot point a later run at a different place, where the
	// archive would look missing, the row would be pruned and the file left behind.
	if target.keepLocal {
		absDir, err := filepath.Abs(target.dir)
		if err != nil {
			return nil, fmt.Errorf("resolving backup destination %q: %w", target.dir, err)
		}
		target.dir = absDir
		target.label = absDir
	}
	if err := os.MkdirAll(target.dir, 0o755); err != nil {
		return nil, fmt.Errorf("creating backup destination directory: %w", err)
	}

	// Generate archive filename.
	ts := startTime.Format("2006-01-02T15-04-05")
	filename := fmt.Sprintf("zfaktury-backup-%s.tar.gz", ts)

	// Create the initial record in DB.
	record := &domain.BackupRecord{
		Filename:    filename,
		Status:      domain.BackupStatusRunning,
		Trigger:     trigger,
		Destination: target.label,
		CreatedAt:   startTime,
	}
	if err := s.repo.Create(ctx, record); err != nil {
		return nil, fmt.Errorf("creating backup record: %w", err)
	}

	// Run the actual backup; on failure update the record.
	if err := s.performBackup(ctx, record, target); err != nil {
		now := time.Now()
		record.Status = domain.BackupStatusFailed
		record.ErrorMessage = err.Error()
		record.CompletedAt = &now
		record.DurationMs = now.Sub(startTime).Milliseconds()
		if updateErr := s.repo.Update(ctx, record); updateErr != nil {
			slog.Error("failed to update backup record after failure", "error", updateErr)
		}
		return record, fmt.Errorf("performing backup: %w", err)
	}

	// Mark completed.
	now := time.Now()
	record.Status = domain.BackupStatusCompleted
	record.CompletedAt = &now
	record.DurationMs = now.Sub(startTime).Milliseconds()
	if err := s.repo.Update(ctx, record); err != nil {
		return nil, fmt.Errorf("updating backup record: %w", err)
	}

	// Apply retention policy.
	if err := s.applyRetention(ctx); err != nil {
		slog.Error("failed to apply backup retention", "error", err)
	}

	slog.Info("backup completed",
		"filename", filename,
		"destination", record.Destination,
		"size_bytes", record.SizeBytes,
		"file_count", record.FileCount,
		"duration_ms", record.DurationMs,
	)

	return record, nil
}

// performBackup executes the core backup logic: vacuum, tar, archive.
func (s *BackupService) performBackup(ctx context.Context, record *domain.BackupRecord, target archiveTarget) error {
	destDir := target.dir
	filename := record.Filename

	// Get DB migration version.
	migrationVersion, err := s.getDBMigrationVersion(ctx)
	if err != nil {
		slog.Warn("failed to get DB migration version", "error", err)
	}
	record.DBMigrationVersion = migrationVersion

	// VACUUM INTO a temp database file.
	tempDBPath := filepath.Join(destDir, "backup-temp.db")
	defer func() { _ = os.Remove(tempDBPath) }()

	escapedPath := strings.ReplaceAll(tempDBPath, "'", "''")
	if _, err := s.db.ExecContext(ctx, fmt.Sprintf("VACUUM INTO '%s'", escapedPath)); err != nil {
		return fmt.Errorf("vacuum into temp db: %w", err)
	}

	// Get the vacuumed DB size.
	dbInfo, err := os.Stat(tempDBPath)
	if err != nil {
		return fmt.Errorf("stat temp db: %w", err)
	}
	dbSizeBytes := dbInfo.Size()

	// Create tar.gz archive. The archive is built into its final path and removed
	// again when the build fails, so a truncated file is never reported as kept.
	archivePath := filepath.Join(destDir, filename)
	built := false
	defer func() {
		if built {
			return
		}
		if err := os.Remove(archivePath); err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				slog.Error("failed to remove incomplete backup archive", "path", archivePath, "error", err)
			}
			return
		}
		slog.Warn("removed incomplete backup archive", "path", archivePath)
	}()

	sizeBytes, fileCount, err := s.buildArchive(archivePath, tempDBPath, record, dbSizeBytes, migrationVersion)
	if err != nil {
		return err
	}
	built = true

	record.SizeBytes = sizeBytes
	record.FileCount = fileCount

	// A remote-only backend stages the archive in a temp dir that is the only place
	// holding it. Drop the staged copy whatever the upload outcome is: a successful
	// upload has the copy in the bucket, and a failed one leaves an archive nobody can
	// reach, which would only occupy the temp dir forever. A destination that keeps a
	// local copy keeps it here, so a failed upload leaves it available for a retry.
	defer func() {
		if target.keepLocal {
			return
		}
		if err := os.Remove(archivePath); err != nil && !errors.Is(err, fs.ErrNotExist) {
			slog.Warn("failed to remove staged backup archive", "path", archivePath, "error", err)
		}
	}()

	// Upload to storage backend. A failed upload returns before a kept local archive
	// is touched, so the archive stays available for a retry.
	if err := s.storage.Upload(ctx, archivePath, filename); err != nil {
		return &UploadError{Err: err}
	}

	return nil
}

// buildArchive writes the tar.gz archive of the vacuumed database, the documents,
// the tax documents and the backup metadata to archivePath. It returns the archive
// size and the number of files it holds. The file is only complete when no error is
// returned; removing a partial archive is the caller's job.
func (s *BackupService) buildArchive(archivePath, tempDBPath string, record *domain.BackupRecord, dbSizeBytes, migrationVersion int64) (sizeBytes int64, fileCount int, err error) {
	archiveFile, err := os.Create(archivePath)
	if err != nil {
		return 0, 0, fmt.Errorf("creating archive file: %w", err)
	}
	defer func() { _ = archiveFile.Close() }()

	gzWriter := gzip.NewWriter(archiveFile)
	tarWriter := tar.NewWriter(gzWriter)

	// Add database.db to archive.
	if err := addFileToTar(tarWriter, tempDBPath, "database.db"); err != nil {
		return 0, 0, fmt.Errorf("adding database to archive: %w", err)
	}
	fileCount++

	// Add documents/ directory if it exists.
	documentsDir := filepath.Join(s.dataDir, "documents")
	if dirExists(documentsDir) {
		count, err := addDirToTar(tarWriter, documentsDir, "documents")
		if err != nil {
			return 0, 0, fmt.Errorf("adding documents to archive: %w", err)
		}
		fileCount += count
	}

	// Add tax-documents/ directory if it exists.
	taxDocsDir := filepath.Join(s.dataDir, "tax-documents")
	if dirExists(taxDocsDir) {
		count, err := addDirToTar(tarWriter, taxDocsDir, "tax-documents")
		if err != nil {
			return 0, 0, fmt.Errorf("adding tax-documents to archive: %w", err)
		}
		fileCount += count
	}

	// Create and add backup-meta.json.
	meta := backupMeta{
		AppVersion:         version.Version,
		DBMigrationVersion: migrationVersion,
		CreatedAt:          record.CreatedAt.Format(time.RFC3339),
		FileCount:          fileCount,
		DBSizeBytes:        dbSizeBytes,
	}
	metaBytes, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return 0, 0, fmt.Errorf("marshalling backup meta: %w", err)
	}
	if err := addBytesToTar(tarWriter, metaBytes, "backup-meta.json"); err != nil {
		return 0, 0, fmt.Errorf("adding meta to archive: %w", err)
	}
	fileCount++

	// Close writers to flush all data before getting file size.
	if err := tarWriter.Close(); err != nil {
		return 0, 0, fmt.Errorf("closing tar writer: %w", err)
	}
	if err := gzWriter.Close(); err != nil {
		return 0, 0, fmt.Errorf("closing gzip writer: %w", err)
	}
	if err := archiveFile.Close(); err != nil {
		return 0, 0, fmt.Errorf("closing archive file: %w", err)
	}

	archiveInfo, err := os.Stat(archivePath)
	if err != nil {
		return 0, 0, fmt.Errorf("stat archive: %w", err)
	}

	return archiveInfo.Size(), fileCount, nil
}

// ListBackups returns all backup records ordered by created_at DESC.
func (s *BackupService) ListBackups(ctx context.Context) ([]domain.BackupRecord, error) {
	records, err := s.repo.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing backups: %w", err)
	}
	return records, nil
}

// GetBackup returns a single backup record by ID.
func (s *BackupService) GetBackup(ctx context.Context, id int64) (*domain.BackupRecord, error) {
	record, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("fetching backup: %w", err)
	}
	return record, nil
}

// DeleteBackup removes the archive from storage and deletes the DB record.
func (s *BackupService) DeleteBackup(ctx context.Context, id int64) error {
	record, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return fmt.Errorf("fetching backup for deletion: %w", err)
	}

	// Remove the archive from storage (best-effort).
	if err := s.storage.Delete(ctx, record.Filename); err != nil {
		slog.Warn("failed to remove backup archive", "filename", record.Filename, "error", err)
	}

	if err := s.repo.Delete(ctx, id); err != nil {
		return fmt.Errorf("deleting backup record: %w", err)
	}

	slog.Info("backup deleted", "id", id, "filename", record.Filename)
	return nil
}

// GetBackupReader returns a reader for the backup archive, its size, and filename.
func (s *BackupService) GetBackupReader(ctx context.Context, id int64) (io.ReadCloser, int64, string, error) {
	record, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, 0, "", fmt.Errorf("fetching backup for download: %w", err)
	}

	reader, size, err := s.storage.Download(ctx, record.Filename)
	if err != nil {
		return nil, 0, "", fmt.Errorf("downloading backup archive: %w", err)
	}

	return reader, size, record.Filename, nil
}

// GetStatus returns the current backup system status.
func (s *BackupService) GetStatus(ctx context.Context) (*BackupStatus, error) {
	status := &BackupStatus{
		IsRunning: s.running.Load(),
	}

	// Get last backup.
	records, err := s.repo.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing backups for status: %w", err)
	}
	if len(records) > 0 {
		status.LastBackup = &records[0]
	}

	// NextScheduled is set from config schedule if present.
	if s.cfg.Schedule != "" {
		status.NextScheduled = s.cfg.Schedule
	}

	return status, nil
}

// IsRunning returns true if a backup is currently in progress.
func (s *BackupService) IsRunning() bool {
	return s.running.Load()
}

// getDBMigrationVersion queries goose for the latest applied migration version.
func (s *BackupService) getDBMigrationVersion(ctx context.Context) (int64, error) {
	var v int64
	err := s.db.QueryRowContext(ctx, "SELECT MAX(version_id) FROM goose_db_version WHERE is_applied = 1").Scan(&v)
	if err != nil {
		return 0, fmt.Errorf("querying migration version: %w", err)
	}
	return v, nil
}

// applyRetention deletes the oldest backups beyond the configured retention count and
// prunes the records that hold no archive at all.
func (s *BackupService) applyRetention(ctx context.Context) error {
	if s.cfg.RetentionCount <= 0 {
		return nil
	}

	records, err := s.repo.List(ctx)
	if err != nil {
		return fmt.Errorf("listing backups for retention: %w", err)
	}

	// A record consumes a retention slot only when an archive for it can still exist.
	// A failed run that left no archive holds no data a window has to protect, and
	// letting it take a slot would push a real backup out of the window. A running run
	// is left alone: the run that owns it, or a later pass once it finished, settles the
	// row, and while it runs it holds nothing this pass may count or prune.
	window := make([]domain.BackupRecord, 0, len(records))
	var prunable []domain.BackupRecord
	for _, r := range records {
		if r.Status == domain.BackupStatusRunning {
			continue
		}
		if recordHasArchive(r) {
			window = append(window, r)
			continue
		}
		prunable = append(prunable, r)
	}

	// Records are ordered by created_at DESC from the repo, so the newest archives
	// keep their slots and the oldest ones are dropped.
	if len(window) > s.cfg.RetentionCount {
		for _, r := range window[s.cfg.RetentionCount:] {
			// Remove the archive first: a record whose archive is still in storage must
			// survive, otherwise the next run has nothing left to retry.
			if err := s.storage.Delete(ctx, r.Filename); err != nil {
				if errors.Is(err, ErrArchiveNotFound) {
					// S3 answers a delete of a missing key with 204, so a backend that checks
					// first reports it here instead. Nothing was removed, so the record stays
					// and must not be logged as a deleted backup.
					slog.Warn("retention: the archive is not at the expected key, keeping the record",
						"id", r.ID, "filename", r.Filename, "error", err)
					continue
				}
				slog.Error("retention: failed to delete backup archive, keeping the record",
					"id", r.ID, "filename", r.Filename, "error", err)
				continue
			}
			if err := s.repo.Delete(ctx, r.ID); err != nil {
				slog.Error("retention: failed to delete backup record", "id", r.ID, "error", err)
				continue
			}
			slog.Info("retention: deleted old backup", "id", r.ID, "filename", r.Filename)
		}
	}

	// Prune the records whose archive is gone. Their storage delete is best effort:
	// there is nothing left to remove, so a backend error must not fail the run or
	// keep the row in the history.
	for _, r := range prunable {
		if err := s.storage.Delete(ctx, r.Filename); err != nil {
			slog.Warn("retention: no archive to delete for a pruned record",
				"id", r.ID, "filename", r.Filename, "error", err)
		}
		if err := s.repo.Delete(ctx, r.ID); err != nil {
			slog.Error("retention: failed to delete record without an archive", "id", r.ID, "error", err)
			continue
		}
		slog.Info("retention: pruned record without an archive",
			"id", r.ID, "filename", r.Filename, "status", r.Status, "destination", r.Destination)
	}

	return nil
}

// remoteOnlyDestinationLabel is the destination a backend records when it stages the
// archive outside the destination directory and keeps no local copy. S3Storage is the
// backend that does this today, for a serve run.
const remoteOnlyDestinationLabel = "s3"

// localArchivePath returns the path where the record's archive would sit on the local
// file system and whether the record has a local copy at all.
//
// A destination that keeps the archive records a directory, the CLI layout included,
// so the archive belongs at <destination>/<filename> whether the upload succeeded or
// not. A remote-only backend records remoteOnlyDestinationLabel instead of a
// directory: it stages the archive in a temporary directory and removes it at the end
// of the run either way, so no local archive outlives the run and neither the record
// nor the file system can be trusted to hold one.
func localArchivePath(r domain.BackupRecord) (string, bool) {
	if r.Destination == "" || r.Destination == remoteOnlyDestinationLabel {
		return "", false
	}
	return filepath.Join(r.Destination, r.Filename), true
}

// recordHasArchive reports whether an archive for the record can still exist. A
// completed record always has one, in its destination directory or in the bucket. A
// failed record holds a restorable one only when the run got as far as writing an
// archive: the record must carry its size and the local destination must still hold
// that file, which is the case for a failed upload in the CLI layout. A build that
// failed before writing an archive records no size, and a build from before the
// partial-archive cleanup left a truncated file behind at the path: neither is a
// backup. A running record is not an archive holder either - a killed run and a
// concurrent run leave the same status behind - so it takes no slot; applyRetention
// leaves its row to the run that owns it.
func recordHasArchive(r domain.BackupRecord) bool {
	if r.Status == domain.BackupStatusCompleted {
		return true
	}
	if r.Status != domain.BackupStatusFailed {
		return false
	}
	if r.SizeBytes <= 0 {
		return false
	}

	path, local := localArchivePath(r)
	if !local {
		return false
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	return info.Size() > 0
}

// addFileToTar adds a single file to the tar archive under the given archive name.
func addFileToTar(tw *tar.Writer, filePath, archiveName string) error {
	f, err := os.Open(filePath)
	if err != nil {
		return fmt.Errorf("opening %s: %w", filePath, err)
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil {
		return fmt.Errorf("stat %s: %w", filePath, err)
	}

	header := &tar.Header{
		Name:    archiveName,
		Size:    info.Size(),
		Mode:    int64(info.Mode()),
		ModTime: info.ModTime(),
	}
	if err := tw.WriteHeader(header); err != nil {
		return fmt.Errorf("writing tar header for %s: %w", archiveName, err)
	}
	if _, err := io.Copy(tw, f); err != nil {
		return fmt.Errorf("writing tar content for %s: %w", archiveName, err)
	}
	return nil
}

// addBytesToTar adds in-memory bytes to the tar archive under the given archive name.
func addBytesToTar(tw *tar.Writer, data []byte, archiveName string) error {
	header := &tar.Header{
		Name:    archiveName,
		Size:    int64(len(data)),
		Mode:    0o644,
		ModTime: time.Now(),
	}
	if err := tw.WriteHeader(header); err != nil {
		return fmt.Errorf("writing tar header for %s: %w", archiveName, err)
	}
	if _, err := tw.Write(data); err != nil {
		return fmt.Errorf("writing tar content for %s: %w", archiveName, err)
	}
	return nil
}

// addDirToTar recursively adds all files in a directory to the tar archive
// under the given archive prefix. Returns the number of files added.
func addDirToTar(tw *tar.Writer, dirPath, archivePrefix string) (int, error) {
	count := 0

	// Collect entries first and sort for deterministic output.
	var entries []string
	err := filepath.WalkDir(dirPath, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		entries = append(entries, path)
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("walking directory %s: %w", dirPath, err)
	}

	sort.Strings(entries)

	for _, path := range entries {
		relPath, err := filepath.Rel(dirPath, path)
		if err != nil {
			return 0, fmt.Errorf("computing relative path for %s: %w", path, err)
		}
		archiveName := filepath.Join(archivePrefix, relPath)
		// Normalize to forward slashes for tar.
		archiveName = filepath.ToSlash(archiveName)

		if err := addFileToTar(tw, path, archiveName); err != nil {
			return 0, err
		}
		count++
	}

	return count, nil
}

// dirExists checks whether a directory exists.
func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
