package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"github.com/zajca/zfaktury/internal/config"
)

// S3Storage stores backup archives in an S3-compatible bucket.
type S3Storage struct {
	client *minio.Client
	bucket string
	// prefix is the normalised object key prefix; the zero value is the bucket root.
	prefix config.ObjectPrefix
}

// keyFor returns the bucket key of an archive name. Upload, download and delete all
// address the bucket through it, so a configured prefix cannot leave an operation
// behind at the bucket root: an object written under <prefix>/<name> and deleted under
// <name> would never be removed by retention.
func (s *S3Storage) keyFor(name string) string {
	return s.prefix.Key(name)
}

// parseS3Endpoint normalizes a configured S3 endpoint into the host[:port] form the
// minio client expects and decides whether the connection uses TLS.
//
// A leading "https://" or "http://" is stripped and wins over useSSL, so an
// endpoint copied from a provider console works as is. An endpoint without a
// scheme keeps the configured useSSL. Anything beyond the host (path, query,
// fragment) is rejected because the client only accepts a host and an optional
// port.
func parseS3Endpoint(raw string, useSSL bool) (endpoint string, secure bool, err error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", false, fmt.Errorf("s3 endpoint is empty")
	}

	secure = useSSL
	if rest, ok := strings.CutPrefix(value, "https://"); ok {
		value, secure = rest, true
	} else if rest, ok := strings.CutPrefix(value, "http://"); ok {
		value, secure = rest, false
	}

	if value == "" {
		return "", false, fmt.Errorf("s3 endpoint %q has no host", raw)
	}
	if strings.ContainsAny(value, "/?#") {
		return "", false, fmt.Errorf("s3 endpoint %q must be a host with an optional port, without a path", raw)
	}

	return value, secure, nil
}

// NewS3Storage creates an S3Storage, verifies the bucket exists, and returns it.
func NewS3Storage(cfg config.S3Config) (*S3Storage, error) {
	// The prefix is normalised once, here, so every key operation of this storage uses
	// the same value and a bad prefix fails before any network call.
	prefix, err := cfg.ObjectPrefix()
	if err != nil {
		return nil, fmt.Errorf("creating S3 client: %w", err)
	}

	endpoint, secure, err := parseS3Endpoint(cfg.Endpoint, cfg.UseSSL)
	if err != nil {
		return nil, fmt.Errorf("creating S3 client: %w", err)
	}

	client, err := minio.New(endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4(cfg.AccessKey, cfg.SecretKey, ""),
		Secure: secure,
		Region: cfg.Region,
	})
	if err != nil {
		return nil, fmt.Errorf("creating S3 client: %w", err)
	}

	exists, err := client.BucketExists(context.Background(), cfg.Bucket)
	if err != nil {
		return nil, fmt.Errorf("checking S3 bucket existence: %w", err)
	}
	if !exists {
		return nil, fmt.Errorf("S3 bucket %q does not exist", cfg.Bucket)
	}

	return &S3Storage{
		client: client,
		bucket: cfg.Bucket,
		prefix: prefix,
	}, nil
}

// staging stages the archive in the system temp dir and drops the local copy once
// the run is over: the bucket holds the only copy.
func (s *S3Storage) staging() archiveTarget {
	return archiveTarget{dir: os.TempDir(), label: remoteOnlyDestinationLabel}
}

// Upload puts the local archive file into S3.
func (s *S3Storage) Upload(ctx context.Context, localPath, filename string) error {
	_, err := s.client.FPutObject(ctx, s.bucket, s.keyFor(filename), localPath, minio.PutObjectOptions{
		ContentType: "application/gzip",
	})
	if err != nil {
		return fmt.Errorf("uploading to S3: %w", err)
	}
	return nil
}

// Download returns a reader for the S3 object and its size.
func (s *S3Storage) Download(ctx context.Context, filename string) (io.ReadCloser, int64, error) {
	obj, err := s.client.GetObject(ctx, s.bucket, s.keyFor(filename), minio.GetObjectOptions{})
	if err != nil {
		return nil, 0, fmt.Errorf("getting S3 object: %w", err)
	}

	info, err := obj.Stat()
	if err != nil {
		_ = obj.Close()
		return nil, 0, fmt.Errorf("stat S3 object: %w", err)
	}

	return obj, info.Size, nil
}

// Delete removes the object from S3 and reports a key without an object as
// ErrArchiveNotFound.
//
// The object is checked with a HEAD first because S3 answers DeleteObject for a key
// that does not exist with 204, exactly as it answers a delete that removed the object.
// Without the check a delete of a key the archive is not stored under would look like a
// success: a pre-prefix object at the bucket root, or one moved by hand, would stay in
// the bucket while the caller dropped its record and logged a deletion that never
// happened.
func (s *S3Storage) Delete(ctx context.Context, filename string) error {
	key := s.keyFor(filename)
	if _, err := s.client.StatObject(ctx, s.bucket, key, minio.StatObjectOptions{}); err != nil {
		if isS3NotFound(err) {
			return fmt.Errorf("deleting S3 object %q: %w", key, ErrArchiveNotFound)
		}
		return fmt.Errorf("checking S3 object %q before deleting: %w", key, err)
	}

	if err := s.client.RemoveObject(ctx, s.bucket, key, minio.RemoveObjectOptions{}); err != nil {
		return fmt.Errorf("deleting S3 object %q: %w", key, err)
	}
	return nil
}

// isS3NotFound reports whether err is the bucket's way of saying the key holds no
// object. A missing key answers NoSuchKey, and a 404 without a decodable body falls back
// to the same meaning through its status code.
func isS3NotFound(err error) bool {
	var resp minio.ErrorResponse
	if errors.As(err, &resp) {
		return resp.Code == "NoSuchKey" || resp.StatusCode == http.StatusNotFound
	}
	return false
}
