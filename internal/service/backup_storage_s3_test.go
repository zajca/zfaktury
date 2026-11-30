package service

import (
	"strings"
	"testing"

	"github.com/zajca/zfaktury/internal/config"
)

// testS3Config builds an S3 config with dummy values; the tests never reach a
// bucket.
func testS3Config(endpoint string) config.S3Config {
	return config.S3Config{
		Endpoint:  endpoint,
		Region:    "eu-central-1",
		Bucket:    "test-bucket",
		AccessKey: "test-access-key",
		SecretKey: "test-secret-key",
		UseSSL:    true,
	}
}

func TestParseS3Endpoint(t *testing.T) {
	tests := []struct {
		name         string
		endpoint     string
		useSSL       bool
		wantEndpoint string
		wantSecure   bool
		wantErr      bool
	}{
		{
			name:         "https scheme is stripped and enables TLS",
			endpoint:     "https://s3.eu-central-003.backblazeb2.com",
			useSSL:       false,
			wantEndpoint: "s3.eu-central-003.backblazeb2.com",
			wantSecure:   true,
		},
		{
			name:         "http scheme is stripped and disables TLS",
			endpoint:     "http://minio.example.com:9000",
			useSSL:       true,
			wantEndpoint: "minio.example.com:9000",
			wantSecure:   false,
		},
		{
			name:         "bare host keeps TLS on",
			endpoint:     "s3.amazonaws.com",
			useSSL:       true,
			wantEndpoint: "s3.amazonaws.com",
			wantSecure:   true,
		},
		{
			name:         "bare host with port keeps TLS off",
			endpoint:     "minio.example.com:9000",
			useSSL:       false,
			wantEndpoint: "minio.example.com:9000",
			wantSecure:   false,
		},
		{
			name:         "surrounding whitespace is trimmed",
			endpoint:     "  https://s3.example.com  ",
			useSSL:       false,
			wantEndpoint: "s3.example.com",
			wantSecure:   true,
		},
		{name: "empty endpoint", endpoint: "", useSSL: true, wantErr: true},
		{name: "blank endpoint", endpoint: "   ", useSSL: true, wantErr: true},
		{name: "scheme without a host", endpoint: "https://", useSSL: true, wantErr: true},
		{name: "host with a path", endpoint: "https://s3.example.com/bucket", wantErr: true},
		{name: "host with a trailing slash", endpoint: "https://s3.example.com/", wantErr: true},
		{name: "host with a query", endpoint: "s3.example.com?region=eu", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			endpoint, secure, err := parseS3Endpoint(tt.endpoint, tt.useSSL)

			if tt.wantErr {
				if err == nil {
					t.Fatalf("parseS3Endpoint(%q, %t) = (%q, %t, nil), want an error", tt.endpoint, tt.useSSL, endpoint, secure)
				}
				return
			}

			if err != nil {
				t.Fatalf("parseS3Endpoint(%q, %t) error: %v", tt.endpoint, tt.useSSL, err)
			}
			if endpoint != tt.wantEndpoint {
				t.Errorf("endpoint = %q, want %q", endpoint, tt.wantEndpoint)
			}
			if secure != tt.wantSecure {
				t.Errorf("secure = %t, want %t", secure, tt.wantSecure)
			}
		})
	}
}

func TestNewS3Storage_RejectsEndpointWithPath(t *testing.T) {
	// The endpoint is validated before the client is built, so no bucket and no
	// network are needed.
	storage, err := NewS3Storage(testS3Config("https://s3.example.com/bucket"))
	if err == nil {
		t.Fatal("NewS3Storage() = nil error for an endpoint with a path")
	}
	if storage != nil {
		t.Errorf("NewS3Storage() storage = %v, want nil", storage)
	}
	if !strings.Contains(err.Error(), "s3 endpoint") {
		t.Errorf("error = %q, want it to name the s3 endpoint", err)
	}
}
