package cli

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zajca/zfaktury/internal/config"
	"github.com/zajca/zfaktury/internal/service"
)

// fakeBackupStorage records the uploads the CLI hands to a remote backend. The CLI
// tests use it instead of a live bucket.
type fakeBackupStorage struct {
	uploads   []fakeBackupUpload
	uploadErr error
}

type fakeBackupUpload struct {
	localPath string
	filename  string
}

func (f *fakeBackupStorage) Upload(_ context.Context, localPath, filename string) error {
	f.uploads = append(f.uploads, fakeBackupUpload{localPath: localPath, filename: filename})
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

// archivesIn returns the backup archives found in dir, sorted.
func archivesIn(t *testing.T, dir string) []string {
	t.Helper()
	archives, err := filepath.Glob(filepath.Join(dir, "zfaktury-backup-*.tar.gz"))
	if err != nil {
		t.Fatalf("Glob() error: %v", err)
	}
	return archives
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
	if !strings.Contains(err.Error(), archives[0]) {
		t.Errorf("error = %q, want it to name the kept archive %q", err, archives[0])
	}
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

func TestRunBackupS3InitFailureFailsBeforeBackup(t *testing.T) {
	backupOutput = ""
	cfgPath, destDir := writeBackupConfig(t, s3BackupConfigBlock)

	initErr := errors.New("bucket does not exist")
	err := runBackupWith(cfgPath, func(config.S3Config) (service.BackupStorage, error) {
		return nil, initErr
	})
	if !errors.Is(err, initErr) {
		t.Fatalf("runBackupWith() error = %v, want it to wrap %v", err, initErr)
	}

	if archives := archivesIn(t, destDir); len(archives) != 0 {
		t.Errorf("archives = %v, want no backup when S3 storage cannot be built", archives)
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
