package service

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/zajca/zfaktury/internal/config"
	"github.com/zajca/zfaktury/internal/domain"
	"github.com/zajca/zfaktury/internal/repository"
	"github.com/zajca/zfaktury/internal/testutil"
)

// TestS3Storage_DeleteReportsMissingKey pins the reason S3Storage.Delete checks the
// object before removing it: S3 answers DeleteObject for a key that does not exist with
// 204, the same answer a delete that removed the object gets. Without the check the
// call would report a deletion of an archive that is still in the bucket, under another
// key.
func TestS3Storage_DeleteReportsMissingKey(t *testing.T) {
	standIn := newS3StandIn(t, "test-bucket")
	storage := newS3StorageForTest(t, standIn, "zfaktury")

	// The archive sits at the bucket root, where a run from before the prefix was
	// configured left it.
	standIn.putObject(testS3ArchiveName, []byte("archive bytes"))

	err := storage.Delete(context.Background(), testS3ArchiveName)
	if !errors.Is(err, ErrArchiveNotFound) {
		t.Fatalf("Delete() error = %v, want it to match ErrArchiveNotFound", err)
	}

	// The check has to look at the prefixed key, the one every other key operation uses.
	assertS3Keys(t, standIn, http.MethodHead, []string{"zfaktury/" + testS3ArchiveName})
	if got := standIn.keys(http.MethodDelete); len(got) != 0 {
		t.Errorf("DELETE requests addressed %v, want none for a key that holds no object", got)
	}
	if !standIn.hasObject(testS3ArchiveName) {
		t.Error("the object at the bucket root was removed, want it untouched")
	}
}

// TestS3Storage_DeleteReportsFailedCheck keeps a failure that is not a missing key
// apart from one that is: a bucket that refuses the check must not be read as "there is
// no archive", otherwise retention would keep a record for the wrong reason and hide
// a broken credential.
func TestS3Storage_DeleteReportsFailedCheck(t *testing.T) {
	// The bucket answers the constructor and refuses every object request.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/test-bucket" && r.URL.Path != "/test-bucket/" {
			writeS3StandInError(w, http.StatusForbidden, "AccessDenied", "Access Denied.")
			return
		}
		if r.Method == http.MethodGet {
			w.Header().Set("Content-Type", "application/xml")
			_, _ = io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?><LocationConstraint xmlns="http://s3.amazonaws.com/doc/2006-03-01/">eu-central-1</LocationConstraint>`)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)

	storage, err := NewS3Storage(testS3Config(server.URL))
	if err != nil {
		t.Fatalf("NewS3Storage() error: %v", err)
	}

	err = storage.Delete(context.Background(), testS3ArchiveName)
	if err == nil {
		t.Fatal("Delete() = nil, want the refused check reported")
	}
	if errors.Is(err, ErrArchiveNotFound) {
		t.Errorf("Delete() error = %v, want a refusal that is not ErrArchiveNotFound", err)
	}
}

// TestS3Storage_RetentionKeepsRecordWhoseArchiveIsMissing is the regression guard for
// the retention pass over a row whose archive is not where the record says it is: S3
// answered the delete of the absent prefixed key with 204, so retention dropped the
// record and logged a deletion although the object still lay at the bucket root. The
// row has to stay, nothing may be logged as deleted, and the pass must not fail.
func TestS3Storage_RetentionKeepsRecordWhoseArchiveIsMissing(t *testing.T) {
	standIn := newS3StandIn(t, "test-bucket")
	storage := newS3StorageForTest(t, standIn, "zfaktury")
	db := testutil.NewTestDB(t)
	repo := repository.NewBackupHistoryRepository(db)
	ctx := context.Background()

	const (
		olderName = "zfaktury-backup-2026-11-28T02-00-00.tar.gz"
		newerName = "zfaktury-backup-2026-11-29T02-00-00.tar.gz"
	)
	for _, name := range []string{olderName, newerName} {
		record := &domain.BackupRecord{
			Filename:    name,
			Status:      domain.BackupStatusCompleted,
			Trigger:     domain.BackupTriggerCLI,
			Destination: remoteOnlyDestinationLabel,
		}
		if err := repo.Create(ctx, record); err != nil {
			t.Fatalf("creating backup record %q: %v", name, err)
		}
		// created_at holds seconds; ordering the two rows needs distinct ones.
		time.Sleep(1100 * time.Millisecond)
	}

	// Only the newer archive is stored under the prefix; the older one lies at the bucket
	// root, where a run from before the prefix was configured put it.
	standIn.putObject("zfaktury/"+newerName, []byte("new archive"))
	standIn.putObject(olderName, []byte("old archive"))

	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	svc := NewBackupService(repo, db, config.BackupConfig{RetentionCount: 1}, t.TempDir(), storage)
	if err := svc.applyRetention(ctx); err != nil {
		t.Fatalf("applyRetention() error: %v, want a missing archive to leave the pass successful", err)
	}

	if got := standIn.keys(http.MethodDelete); len(got) != 0 {
		t.Errorf("DELETE requests addressed %v, want none for an archive the storage did not find", got)
	}
	if !standIn.hasObject(olderName) {
		t.Error("the archive at the bucket root was removed, want it untouched")
	}
	if !standIn.hasObject("zfaktury/" + newerName) {
		t.Error("the newest archive was removed, want it kept by the retention window")
	}

	records, err := repo.List(ctx)
	if err != nil {
		t.Fatalf("List() error: %v", err)
	}
	if len(records) != 2 {
		t.Fatalf("records = %d, want both kept: a record whose archive is not at the expected key must survive", len(records))
	}

	// The log line has to name what happened, and no deletion may be reported.
	out := logs.String()
	if strings.Contains(out, "retention: deleted old backup") {
		t.Errorf("logs = %q, want no deleted backup: nothing was removed", out)
	}
	if !strings.Contains(out, "not at the expected key") {
		t.Errorf("logs = %q, want the line to say the archive is not at the expected key", out)
	}
}
