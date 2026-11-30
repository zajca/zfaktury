package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zajca/zfaktury/internal/config"
	"github.com/zajca/zfaktury/internal/domain"
	"github.com/zajca/zfaktury/internal/repository"
	"github.com/zajca/zfaktury/internal/testutil"
)

// testS3ArchiveName is the archive name the S3 key tests store; the prefix must only
// ever be added in front of it.
const testS3ArchiveName = "zfaktury-backup-2026-11-30T20-43-10.tar.gz"

// s3StandIn is an httptest endpoint that answers like a path-style S3 bucket and
// records the method and the path of every request. A test reads the recorded keys
// back, so the key the storage addresses is asserted on the wire instead of against a
// double of the storage itself.
type s3StandIn struct {
	server   *httptest.Server
	bucket   string
	mu       sync.Mutex
	objects  map[string][]byte
	requests []string
}

// newS3StandIn starts a stand-in bucket that lives as long as the test.
func newS3StandIn(t *testing.T, bucket string) *s3StandIn {
	t.Helper()

	standIn := &s3StandIn{bucket: bucket, objects: make(map[string][]byte)}
	standIn.server = httptest.NewServer(http.HandlerFunc(standIn.handle))
	t.Cleanup(standIn.server.Close)
	return standIn
}

// putObject seeds an object the storage can download.
func (s *s3StandIn) putObject(key string, content []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.objects[key] = content
}

// hasObject reports whether the bucket still holds the key.
func (s *s3StandIn) hasObject(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.objects[key]
	return ok
}

// allRequests returns the recorded requests for a failure message.
func (s *s3StandIn) allRequests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.requests)
}

// keys returns the object keys addressed by the given method, in request order.
func (s *s3StandIn) keys(method string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	var keys []string
	for _, request := range s.requests {
		requestMethod, path, _ := strings.Cut(request, " ")
		if requestMethod != method {
			continue
		}
		if key, ok := strings.CutPrefix(path, "/"+s.bucket+"/"); ok && key != "" {
			keys = append(keys, key)
		}
	}
	return keys
}

// handle answers a path-style bucket: the bucket itself, then the object under the
// rest of the path.
func (s *s3StandIn) handle(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.requests = append(s.requests, r.Method+" "+r.URL.Path)
	s.mu.Unlock()

	bucketPath := "/" + s.bucket
	if r.URL.Path == bucketPath || r.URL.Path == bucketPath+"/" {
		// BucketExists asks with HEAD; a location lookup asks with GET.
		if r.Method == http.MethodGet {
			w.Header().Set("Content-Type", "application/xml")
			_, _ = io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?><LocationConstraint xmlns="http://s3.amazonaws.com/doc/2006-03-01/">eu-central-1</LocationConstraint>`)
			return
		}
		w.WriteHeader(http.StatusOK)
		return
	}

	key, ok := strings.CutPrefix(r.URL.Path, bucketPath+"/")
	if !ok {
		writeS3StandInError(w, http.StatusNotFound, "NoSuchBucket", "The specified bucket does not exist.")
		return
	}

	s.mu.Lock()
	content, exists := s.objects[key]
	s.mu.Unlock()

	switch r.Method {
	case http.MethodPut:
		body, err := io.ReadAll(r.Body)
		if err != nil {
			writeS3StandInError(w, http.StatusBadRequest, "IncompleteBody", "The request body could not be read.")
			return
		}
		s.putObject(key, body)
		w.Header().Set("ETag", `"00000000000000000000000000000000"`)
		w.WriteHeader(http.StatusOK)
	case http.MethodGet, http.MethodHead:
		if !exists {
			writeS3StandInError(w, http.StatusNotFound, "NoSuchKey", "The specified key does not exist.")
			return
		}
		w.Header().Set("ETag", `"00000000000000000000000000000000"`)
		w.Header().Set("Content-Type", "application/gzip")
		w.Header().Set("Last-Modified", time.Now().UTC().Format(http.TimeFormat))
		w.Header().Set("Content-Length", strconv.Itoa(len(content)))
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusOK)
			return
		}
		_, _ = w.Write(content)
	case http.MethodDelete:
		s.mu.Lock()
		delete(s.objects, key)
		s.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	default:
		writeS3StandInError(w, http.StatusMethodNotAllowed, "MethodNotAllowed", "The specified method is not allowed.")
	}
}

// writeS3StandInError writes the S3 error body the minio client decodes.
func writeS3StandInError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?><Error><Code>`+code+`</Code><Message>`+message+`</Message></Error>`)
}

// newS3StorageForTest builds the real S3Storage against the stand-in, so the test
// covers the constructor, the prefix normalisation and the key minio puts on the wire.
func newS3StorageForTest(t *testing.T, standIn *s3StandIn, prefix string) *S3Storage {
	t.Helper()

	cfg := testS3Config(standIn.server.URL)
	cfg.Prefix = prefix
	storage, err := NewS3Storage(cfg)
	if err != nil {
		t.Fatalf("NewS3Storage(prefix %q) error: %v", prefix, err)
	}
	return storage
}

// assertS3Keys fails the test unless the method addressed exactly the want keys.
func assertS3Keys(t *testing.T, standIn *s3StandIn, method string, want []string) {
	t.Helper()

	got := standIn.keys(method)
	if !slices.Equal(got, want) {
		t.Errorf("%s requests addressed keys %v, want %v; all requests: %v", method, got, want, standIn.allRequests())
	}
}

func TestS3Storage_UploadAddressesPrefixedKey(t *testing.T) {
	standIn := newS3StandIn(t, "test-bucket")
	// Surrounding slashes are the shape a hand-written config often has.
	storage := newS3StorageForTest(t, standIn, "/zfaktury/")

	localPath := filepath.Join(t.TempDir(), testS3ArchiveName)
	if err := os.WriteFile(localPath, []byte("archive bytes"), 0o644); err != nil {
		t.Fatalf("WriteFile() error: %v", err)
	}

	if err := storage.Upload(context.Background(), localPath, testS3ArchiveName); err != nil {
		t.Fatalf("Upload() error: %v", err)
	}

	assertS3Keys(t, standIn, http.MethodPut, []string{"zfaktury/" + testS3ArchiveName})
}

func TestS3Storage_DownloadAddressesPrefixedKey(t *testing.T) {
	standIn := newS3StandIn(t, "test-bucket")
	storage := newS3StorageForTest(t, standIn, "zfaktury")
	standIn.putObject("zfaktury/"+testS3ArchiveName, []byte("archive bytes"))

	reader, size, err := storage.Download(context.Background(), testS3ArchiveName)
	if err != nil {
		t.Fatalf("Download() error: %v", err)
	}
	defer func() { _ = reader.Close() }()

	content, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("ReadAll() error: %v", err)
	}
	if string(content) != "archive bytes" {
		t.Errorf("downloaded %q, want the object stored under the prefixed key", content)
	}
	if size != int64(len(content)) {
		t.Errorf("Download() size = %d, want %d", size, len(content))
	}

	// Stat reads the object with HEAD, the body with GET; both address the prefixed key.
	assertS3Keys(t, standIn, http.MethodHead, []string{"zfaktury/" + testS3ArchiveName})
	assertS3Keys(t, standIn, http.MethodGet, []string{"zfaktury/" + testS3ArchiveName})
}

func TestS3Storage_DeleteAddressesPrefixedKey(t *testing.T) {
	standIn := newS3StandIn(t, "test-bucket")
	storage := newS3StorageForTest(t, standIn, "/a/b/")
	standIn.putObject("a/b/"+testS3ArchiveName, []byte("archive bytes"))

	if err := storage.Delete(context.Background(), testS3ArchiveName); err != nil {
		t.Fatalf("Delete() error: %v", err)
	}

	assertS3Keys(t, standIn, http.MethodDelete, []string{"a/b/" + testS3ArchiveName})
	if standIn.hasObject("a/b/" + testS3ArchiveName) {
		t.Error("object still stored under the prefixed key, want it deleted")
	}
}

// TestS3Storage_EmptyPrefixAddressesBareName pins the backwards compatible case: a
// configuration without a prefix keeps writing and reading the bare archive name.
func TestS3Storage_EmptyPrefixAddressesBareName(t *testing.T) {
	standIn := newS3StandIn(t, "test-bucket")
	storage := newS3StorageForTest(t, standIn, "")
	ctx := context.Background()

	localPath := filepath.Join(t.TempDir(), testS3ArchiveName)
	if err := os.WriteFile(localPath, []byte("archive bytes"), 0o644); err != nil {
		t.Fatalf("WriteFile() error: %v", err)
	}
	if err := storage.Upload(ctx, localPath, testS3ArchiveName); err != nil {
		t.Fatalf("Upload() error: %v", err)
	}
	assertS3Keys(t, standIn, http.MethodPut, []string{testS3ArchiveName})

	standIn.putObject(testS3ArchiveName, []byte("archive bytes"))
	reader, _, err := storage.Download(ctx, testS3ArchiveName)
	if err != nil {
		t.Fatalf("Download() error: %v", err)
	}
	if _, err := io.Copy(io.Discard, reader); err != nil {
		t.Fatalf("reading downloaded object: %v", err)
	}
	if err := reader.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}
	assertS3Keys(t, standIn, http.MethodHead, []string{testS3ArchiveName})
	assertS3Keys(t, standIn, http.MethodGet, []string{testS3ArchiveName})

	if err := storage.Delete(ctx, testS3ArchiveName); err != nil {
		t.Fatalf("Delete() error: %v", err)
	}
	assertS3Keys(t, standIn, http.MethodDelete, []string{testS3ArchiveName})
	if standIn.hasObject(testS3ArchiveName) {
		t.Error("object still stored under the bare name, want it deleted")
	}
}

func TestNewS3Storage_RejectsInvalidPrefix(t *testing.T) {
	// The prefix is normalised before the client is built, so no network is needed.
	cfg := testS3Config("s3.example.test")
	cfg.Prefix = "a/../b"

	storage, err := NewS3Storage(cfg)
	if err == nil {
		t.Fatal("NewS3Storage() = nil error for a prefix holding \"..\"")
	}
	if storage != nil {
		t.Errorf("NewS3Storage() storage = %v, want nil", storage)
	}
	if !strings.Contains(err.Error(), "backup.s3.prefix") {
		t.Errorf("error = %q, want it to name backup.s3.prefix", err)
	}
}

// TestS3Storage_RetentionDeletesPrefixedKey is the regression guard for a retention
// pass that deletes a bare filename while the upload wrote a prefixed key. Such a
// delete removes nothing, so the archive stays in the bucket and the row is dropped
// from the history instead of the object being aged out.
func TestS3Storage_RetentionDeletesPrefixedKey(t *testing.T) {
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
	standIn.putObject("zfaktury/"+olderName, []byte("old archive"))
	standIn.putObject("zfaktury/"+newerName, []byte("new archive"))

	svc := NewBackupService(repo, db, config.BackupConfig{RetentionCount: 1}, t.TempDir(), storage)
	if err := svc.applyRetention(ctx); err != nil {
		t.Fatalf("applyRetention() error: %v", err)
	}

	// The delete must address the object the upload wrote, not the archive name.
	assertS3Keys(t, standIn, http.MethodDelete, []string{"zfaktury/" + olderName})
	if standIn.hasObject("zfaktury/" + olderName) {
		t.Error("the aged-out archive is still in the bucket")
	}
	if !standIn.hasObject("zfaktury/" + newerName) {
		t.Error("the newest archive was removed, want it kept by the retention window")
	}

	records, err := repo.List(ctx)
	if err != nil {
		t.Fatalf("List() error: %v", err)
	}
	if len(records) != 1 || records[0].Filename != newerName {
		t.Fatalf("records = %v, want only %q left", records, newerName)
	}
}
