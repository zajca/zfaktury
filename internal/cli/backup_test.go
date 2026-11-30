package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/zajca/zfaktury/internal/config"
	"github.com/zajca/zfaktury/internal/domain"
	"github.com/zajca/zfaktury/internal/service"
)

// fakeBackupStorage records the uploads the CLI hands to a remote backend, including
// the bytes the archive held when the upload started, so a test asserting an upload
// also asserts what was sent. The CLI tests use it instead of a live bucket.
type fakeBackupStorage struct {
	uploads   []fakeBackupUpload
	uploadErr error
}

type fakeBackupUpload struct {
	localPath string
	filename  string
	content   []byte
}

func (f *fakeBackupStorage) Upload(_ context.Context, localPath, filename string) error {
	content, err := os.ReadFile(localPath)
	if err != nil {
		return fmt.Errorf("reading uploaded archive: %w", err)
	}
	f.uploads = append(f.uploads, fakeBackupUpload{localPath: localPath, filename: filename, content: content})
	return f.uploadErr
}

func (f *fakeBackupStorage) Download(_ context.Context, _ string) (io.ReadCloser, int64, error) {
	return nil, 0, errors.New("download is not used by the backup command")
}

func (f *fakeBackupStorage) Delete(_ context.Context, _ string) error {
	return nil
}

// s3BackupConfigBlock is the [backup.s3] section used by the CLI tests. The values
// are dummies: the fake backend replaces the real client.
const s3BackupConfigBlock = `
[backup.s3]
endpoint = "s3.example.test"
region = "eu-central-1"
bucket = "test-bucket"
access_key = "test-access-key"
secret_key = "test-secret-key"
use_ssl = false
`

// writeBackupConfig writes a config file for runBackupWith and returns its path with
// the backup destination it declares.
func writeBackupConfig(t *testing.T, s3Block string) (cfgPath, destDir string) {
	t.Helper()

	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	destDir = filepath.Join(root, "backups")
	t.Setenv("ZFAKTURY_DATA_DIR", dataDir)

	content := "data_dir = \"" + dataDir + "\"\n\n[backup]\ndestination = \"" + destDir + "\"\nretention_count = 0\n" + s3Block
	cfgPath = filepath.Join(root, "config.toml")
	if err := os.WriteFile(cfgPath, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile() error: %v", err)
	}
	return cfgPath, destDir
}

// dataDirOf returns the data directory writeBackupConfig configures next to destDir.
func dataDirOf(destDir string) string {
	return filepath.Join(filepath.Dir(destDir), "data")
}

// archivesIn returns the backup archives found in dir, sorted.
func archivesIn(t *testing.T, dir string) []string {
	t.Helper()
	archives, err := filepath.Glob(filepath.Join(dir, "zfaktury-backup-*.tar.gz"))
	if err != nil {
		t.Fatalf("Glob() error: %v", err)
	}
	return archives
}

// assertCompleteArchive fails the test unless path holds a readable gzip tar with
// the files every backup archive must contain.
func assertCompleteArchive(t *testing.T, path string) {
	t.Helper()

	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%q) error: %v", path, err)
	}
	gzReader, err := gzip.NewReader(bytes.NewReader(content))
	if err != nil {
		t.Fatalf("gzip.NewReader(%q) error: %v", path, err)
	}
	defer func() { _ = gzReader.Close() }()

	var names []string
	tarReader := tar.NewReader(gzReader)
	for {
		header, err := tarReader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("tar.Next(%q) error: %v", path, err)
		}
		names = append(names, header.Name)
	}

	for _, want := range []string{"database.db", "backup-meta.json"} {
		if !slices.Contains(names, want) {
			t.Errorf("archive %s entries = %v, want %q", path, names, want)
		}
	}
}

// noRemoteBackend fails the test when runBackupWith builds the remote backend.
func noRemoteBackend(t *testing.T) backupStorageFactory {
	t.Helper()
	return func(config.S3Config) (service.BackupStorage, error) {
		t.Error("remote backend built although [backup.s3] is not configured")
		return nil, errors.New("unexpected remote backend")
	}
}

func TestRunBackupUploadsToS3AndKeepsArchive(t *testing.T) {
	backupOutput = ""
	cfgPath, destDir := writeBackupConfig(t, s3BackupConfigBlock)

	remote := &fakeBackupStorage{}
	var gotS3 config.S3Config
	calls := 0

	err := runBackupWith(cfgPath, func(s3 config.S3Config) (service.BackupStorage, error) {
		calls++
		gotS3 = s3
		return remote, nil
	})
	if err != nil {
		t.Fatalf("runBackupWith() error: %v", err)
	}

	if calls != 1 {
		t.Errorf("remote backend builds = %d, want 1", calls)
	}
	if gotS3.Endpoint != "s3.example.test" || gotS3.Bucket != "test-bucket" {
		t.Errorf("remote config = %+v, want the [backup.s3] section", gotS3)
	}

	archives := archivesIn(t, destDir)
	if len(archives) != 1 {
		t.Fatalf("kept archives = %v, want exactly one local archive", archives)
	}
	if len(remote.uploads) != 1 {
		t.Fatalf("remote uploads = %d, want 1", len(remote.uploads))
	}

	upload := remote.uploads[0]
	if upload.localPath != archives[0] {
		t.Errorf("uploaded local path = %q, want %q", upload.localPath, archives[0])
	}
	if upload.filename != filepath.Base(archives[0]) {
		t.Errorf("uploaded filename = %q, want %q", upload.filename, filepath.Base(archives[0]))
	}

	kept, err := os.ReadFile(archives[0])
	if err != nil {
		t.Fatalf("ReadFile() error: %v", err)
	}
	if !bytes.Equal(upload.content, kept) {
		t.Errorf("uploaded %d bytes, want the %d bytes of the archive on disk", len(upload.content), len(kept))
	}
	assertCompleteArchive(t, archives[0])
}

func TestRunBackupUploadFailureKeepsArchiveAndReturnsError(t *testing.T) {
	backupOutput = ""
	cfgPath, destDir := writeBackupConfig(t, s3BackupConfigBlock)

	uploadErr := errors.New("bucket unreachable")
	err := runBackupWith(cfgPath, func(config.S3Config) (service.BackupStorage, error) {
		return &fakeBackupStorage{uploadErr: uploadErr}, nil
	})
	if err == nil {
		t.Fatal("runBackupWith() = nil error, want a failed upload to fail the command")
	}
	if !errors.Is(err, uploadErr) {
		t.Errorf("error = %v, want it to wrap %v", err, uploadErr)
	}

	archives := archivesIn(t, destDir)
	if len(archives) != 1 {
		t.Fatalf("kept archives = %v, want the archive of the failed upload on disk", archives)
	}
	if !strings.Contains(err.Error(), "the archive was kept at") {
		t.Errorf("error = %q, want it to report the kept archive", err)
	}
	if !strings.Contains(err.Error(), archives[0]) {
		t.Errorf("error = %q, want it to name the kept archive %q", err, archives[0])
	}
	assertCompleteArchive(t, archives[0])
}

func TestRunBackupWithoutS3ConfigUsesLocalStorage(t *testing.T) {
	backupOutput = ""
	cfgPath, destDir := writeBackupConfig(t, "")

	if err := runBackupWith(cfgPath, noRemoteBackend(t)); err != nil {
		t.Fatalf("runBackupWith() error: %v", err)
	}

	archives := archivesIn(t, destDir)
	if len(archives) != 1 {
		t.Fatalf("kept archives = %v, want exactly one local archive", archives)
	}
}

func TestRunBackupS3InitFailureKeepsLocalArchive(t *testing.T) {
	backupOutput = ""
	cfgPath, destDir := writeBackupConfig(t, s3BackupConfigBlock)

	// An unreachable bucket fails the first upload. The run must still leave its
	// complete local archive behind and say so.
	initErr := errors.New("bucket does not exist")
	err := runBackupWith(cfgPath, func(config.S3Config) (service.BackupStorage, error) {
		return nil, initErr
	})
	if !errors.Is(err, initErr) {
		t.Fatalf("runBackupWith() error = %v, want it to wrap %v", err, initErr)
	}

	archives := archivesIn(t, destDir)
	if len(archives) != 1 {
		t.Fatalf("kept archives = %v, want the complete local archive of the run", archives)
	}
	assertCompleteArchive(t, archives[0])

	if !strings.Contains(err.Error(), "the archive was kept at") {
		t.Errorf("error = %q, want it to report the archive as kept", err)
	}
	if !strings.Contains(err.Error(), archives[0]) {
		t.Errorf("error = %q, want it to name the kept archive %q", err, archives[0])
	}
	if !strings.Contains(err.Error(), "[backup.s3]") {
		t.Errorf("error = %q, want it to point at [backup.s3]", err)
	}
}

func TestRunBackupBuildFailureLeavesNoArchive(t *testing.T) {
	backupOutput = ""
	cfgPath, destDir := writeBackupConfig(t, "")

	// An unreadable document aborts the archive build. The run must remove the
	// truncated file and say that no archive was created.
	docsDir := filepath.Join(dataDirOf(destDir), "documents")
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

	err := runBackupWith(cfgPath, noRemoteBackend(t))
	if err == nil {
		t.Fatal("runBackupWith() = nil error, want the unreadable document to fail the run")
	}
	if !strings.Contains(err.Error(), "no archive was created") {
		t.Errorf("error = %q, want it to say that no archive was created", err)
	}
	if strings.Contains(err.Error(), "kept") {
		t.Errorf("error = %q, want no kept-archive claim for a failed build", err)
	}

	if archives := archivesIn(t, destDir); len(archives) != 0 {
		t.Errorf("archives = %v, want none: the partial archive must be removed", archives)
	}
	if _, statErr := os.Stat(filepath.Join(destDir, "backup-temp.db")); !os.IsNotExist(statErr) {
		t.Errorf("backup-temp.db must be removed, stat error = %v", statErr)
	}
}

func TestRunBackupRejectsHalfFilledS3Config(t *testing.T) {
	tests := []struct {
		name  string
		block string
	}{
		{
			name:  "endpoint without bucket",
			block: "\n[backup.s3]\nendpoint = \"s3.example.test\"\n",
		},
		{
			name:  "bucket without endpoint",
			block: "\n[backup.s3]\nbucket = \"test-bucket\"\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			backupOutput = ""
			cfgPath, destDir := writeBackupConfig(t, tt.block)

			built := 0
			err := runBackupWith(cfgPath, func(config.S3Config) (service.BackupStorage, error) {
				built++
				return &fakeBackupStorage{}, nil
			})
			if err == nil {
				t.Fatal("runBackupWith() = nil error, want a validation error")
			}
			for _, field := range []string{"backup.s3.endpoint", "backup.s3.bucket"} {
				if !strings.Contains(err.Error(), field) {
					t.Errorf("error = %q, want it to name %s", err, field)
				}
			}
			if built != 0 {
				t.Errorf("remote backend builds = %d, want no run with a half-filled [backup.s3]", built)
			}
			if archives := archivesIn(t, destDir); len(archives) != 0 {
				t.Errorf("archives = %v, want none for an invalid configuration", archives)
			}
		})
	}
}

func TestBackupFailureWording(t *testing.T) {
	uploadErr := fmt.Errorf("uploading: %w", domain.ErrBackupUploadFailed)
	destDir := t.TempDir()
	keptPath := filepath.Join(destDir, "zfaktury-backup-2026-01-02T03-04-05.tar.gz")
	if err := os.WriteFile(keptPath, []byte("archive"), 0o644); err != nil {
		t.Fatalf("WriteFile() error: %v", err)
	}

	tests := []struct {
		name    string
		err     error
		record  *domain.BackupRecord
		want    string
		notWant string
	}{
		{
			name:    "build failure reports no archive",
			err:     errors.New("adding documents to archive: permission denied"),
			record:  &domain.BackupRecord{Filename: "zfaktury-backup-2026-01-02T03-04-05.tar.gz"},
			want:    "no archive was created",
			notWant: "kept",
		},
		{
			name:   "failed upload reports the kept archive",
			err:    uploadErr,
			record: &domain.BackupRecord{Filename: filepath.Base(keptPath)},
			want:   "the archive was kept at " + keptPath,
		},
		{
			name:   "failed upload without the archive reports no kept archive",
			err:    uploadErr,
			record: &domain.BackupRecord{Filename: "zfaktury-backup-2026-01-02T03-04-06.tar.gz"},
			want:   "the archive was not kept",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := backupFailure(tt.err, destDir, tt.record)
			if !strings.Contains(got.Error(), tt.want) {
				t.Errorf("backupFailure() = %q, want it to contain %q", got, tt.want)
			}
			if tt.notWant != "" && strings.Contains(got.Error(), tt.notWant) {
				t.Errorf("backupFailure() = %q, want no %q", got, tt.notWant)
			}
			if !errors.Is(got, tt.err) {
				t.Errorf("backupFailure() = %v, want it to wrap %v", got, tt.err)
			}
		})
	}
}

func TestRunBackupOutputFlagOverridesDestination(t *testing.T) {
	backupOutput = ""
	cfgPath, destDir := writeBackupConfig(t, "")
	outDir := filepath.Join(filepath.Dir(destDir), "flag-output")
	backupOutput = outDir
	t.Cleanup(func() { backupOutput = "" })

	if err := runBackupWith(cfgPath, noRemoteBackend(t)); err != nil {
		t.Fatalf("runBackupWith() error: %v", err)
	}

	if archives := archivesIn(t, outDir); len(archives) != 1 {
		t.Errorf("archives in --output dir = %v, want exactly one", archives)
	}
	if archives := archivesIn(t, destDir); len(archives) != 0 {
		t.Errorf("archives in configured dir = %v, want none", archives)
	}
}
