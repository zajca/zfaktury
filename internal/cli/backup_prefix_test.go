package cli

import (
	"io"
	"os"
	"strings"
	"testing"

	"github.com/zajca/zfaktury/internal/config"
	"github.com/zajca/zfaktury/internal/service"
)

// captureBackupStdout runs fn with os.Stdout redirected into a pipe and returns what
// the run wrote. The backup command prints its summary with fmt.Printf, so the upload
// line is only visible through os.Stdout.
func captureBackupStdout(t *testing.T, fn func()) string {
	t.Helper()

	readEnd, writeEnd, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe() error: %v", err)
	}
	original := os.Stdout
	os.Stdout = writeEnd
	t.Cleanup(func() { os.Stdout = original })

	fn()

	if err := writeEnd.Close(); err != nil {
		t.Fatalf("closing the stdout pipe: %v", err)
	}
	os.Stdout = original

	out, err := io.ReadAll(readEnd)
	if err != nil {
		t.Fatalf("reading the captured stdout: %v", err)
	}
	if err := readEnd.Close(); err != nil {
		t.Fatalf("closing the read end of the stdout pipe: %v", err)
	}
	return string(out)
}

func TestRunBackupReportsPrefixedUploadKey(t *testing.T) {
	backupOutput = ""
	// A surrounding slashes value is what a hand-written config often holds; the line
	// must report the normalised key.
	cfgPath, _ := writeBackupConfig(t, s3BackupConfigBlock+"prefix = \"/zfaktury/\"\n")

	remote := &fakeBackupStorage{}
	out := captureBackupStdout(t, func() {
		err := runBackupWith(cfgPath, func(config.S3Config) (service.BackupStorage, error) {
			return remote, nil
		})
		if err != nil {
			t.Fatalf("runBackupWith() error: %v", err)
		}
	})

	if len(remote.uploads) != 1 {
		t.Fatalf("remote uploads = %d, want 1", len(remote.uploads))
	}
	want := "Upload:   s3://test-bucket/zfaktury/" + remote.uploads[0].filename
	if !strings.Contains(out, want) {
		t.Errorf("stdout = %q, want the upload line %q", out, want)
	}
}

func TestRunBackupRejectsInvalidS3Prefix(t *testing.T) {
	backupOutput = ""
	cfgPath, destDir := writeBackupConfig(t, s3BackupConfigBlock+"prefix = \"a/../b\"\n")

	err := runBackupWith(cfgPath, noRemoteBackend(t))
	if err == nil {
		t.Fatal("runBackupWith() = nil error, want the unusable prefix refused")
	}
	if !strings.Contains(err.Error(), "backup.s3.prefix") {
		t.Errorf("error = %q, want it to name backup.s3.prefix", err)
	}
	if archives := archivesIn(t, destDir); len(archives) != 0 {
		t.Errorf("archives = %v, want none for an invalid configuration", archives)
	}
}
