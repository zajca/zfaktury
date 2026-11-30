package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseObjectPrefix(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		want    ObjectPrefix
		wantErr string // substring of the error message; empty means no error
	}{
		{name: "empty is the bucket root", raw: "", want: ""},
		{name: "a single slash is the bucket root", raw: "/", want: ""},
		{name: "only slashes are the bucket root", raw: "///", want: ""},
		{name: "plain prefix", raw: "zfaktury", want: "zfaktury"},
		{name: "surrounding slashes are trimmed", raw: "/zfaktury/", want: "zfaktury"},
		{name: "multi-level prefix", raw: "a/b", want: "a/b"},
		{name: "multi-level prefix with a trailing slash", raw: "a/b/", want: "a/b"},
		{
			name:    "surrounding spaces are refused, not trimmed",
			raw:     " a ",
			wantErr: `backup.s3.prefix " a " must not contain whitespace`,
		},
		{
			name:    "inner space is refused",
			raw:     "my prefix",
			wantErr: `backup.s3.prefix "my prefix" must not contain whitespace`,
		},
		{
			name:    "tab is refused",
			raw:     "\t",
			wantErr: `backup.s3.prefix "\t" must not contain whitespace`,
		},
		{
			name:    "trailing tab is refused",
			raw:     "zfaktury\t",
			wantErr: `must not contain whitespace`,
		},
		{
			name:    "parent directory is refused",
			raw:     "..",
			wantErr: `backup.s3.prefix ".." must not contain ".."`,
		},
		{
			name:    "parent element inside a path is refused",
			raw:     "a/../b",
			wantErr: `must not contain ".."`,
		},
		{
			name:    "a name merely holding two dots is refused too",
			raw:     "a/b..c",
			wantErr: `must not contain ".."`,
		},
		{
			name:    "current directory is refused",
			raw:     ".",
			wantErr: `backup.s3.prefix "." must not contain a "." path element`,
		},
		{
			name:    "current element inside a path is refused",
			raw:     "a/./b",
			wantErr: `must not contain a "." path element`,
		},
		{
			name:    "leading current element is refused",
			raw:     "./zfaktury",
			wantErr: `must not contain a "." path element`,
		},
		{
			name:    "backslash is refused",
			raw:     `a\b`,
			wantErr: `backup.s3.prefix "a\\b" must not contain a backslash`,
		},
		{
			name:    "empty path element is refused",
			raw:     "a//b",
			wantErr: `must not contain an empty path element`,
		},
		{
			name:    "control character is refused",
			raw:     "a\x00b",
			wantErr: `must not contain a control character`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseObjectPrefix(tt.raw)

			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("ParseObjectPrefix(%q) = %q, want an error", tt.raw, got)
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("ParseObjectPrefix(%q) error = %q, want it to contain %q", tt.raw, err, tt.wantErr)
				}
				if !strings.Contains(err.Error(), "backup.s3.prefix") {
					t.Errorf("ParseObjectPrefix(%q) error = %q, want it to name backup.s3.prefix", tt.raw, err)
				}
				return
			}

			if err != nil {
				t.Fatalf("ParseObjectPrefix(%q) error: %v", tt.raw, err)
			}
			if got != tt.want {
				t.Errorf("ParseObjectPrefix(%q) = %q, want %q", tt.raw, got, tt.want)
			}
		})
	}
}

func TestObjectPrefixKey(t *testing.T) {
	const name = "zfaktury-backup-2026-11-30T20-43-10.tar.gz"

	tests := []struct {
		name   string
		prefix ObjectPrefix
		want   string
	}{
		{name: "bucket root keeps the bare name", prefix: "", want: name},
		{name: "single-level prefix", prefix: "zfaktury", want: "zfaktury/" + name},
		{name: "multi-level prefix", prefix: "a/b", want: "a/b/" + name},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.prefix.Key(name); got != tt.want {
				t.Errorf("ObjectPrefix(%q).Key(%q) = %q, want %q", tt.prefix, name, got, tt.want)
			}
		})
	}
}

func TestS3ConfigValidate_Prefix(t *testing.T) {
	configured := func(prefix string) S3Config {
		return S3Config{Endpoint: "s3.example.test", Bucket: "test-bucket", Prefix: prefix}
	}

	valid := []struct {
		name string
		s3   S3Config
	}{
		{name: "no prefix", s3: configured("")},
		{name: "single-level prefix", s3: configured("zfaktury")},
		{name: "prefix with slashes", s3: configured("/zfaktury/")},
		{name: "multi-level prefix", s3: configured("a/b")},
		{name: "prefix on an unconfigured section", s3: S3Config{Prefix: "zfaktury"}},
	}
	for _, tt := range valid {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.s3.Validate(); err != nil {
				t.Errorf("Validate() error = %v, want nil", err)
			}
		})
	}

	invalid := []struct {
		name string
		s3   S3Config
	}{
		{name: "parent directory", s3: configured("../zfaktury")},
		{name: "current directory element", s3: configured("zfaktury/./archives")},
		{name: "backslash", s3: configured(`zfaktury\archives`)},
		{name: "space", s3: configured("z faktury")},
	}
	for _, tt := range invalid {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.s3.Validate()
			if err == nil {
				t.Fatal("Validate() = nil, want the unusable prefix refused")
			}
			if !strings.Contains(err.Error(), "backup.s3.prefix") {
				t.Errorf("Validate() = %q, want it to name backup.s3.prefix", err)
			}
		})
	}
}

func TestS3ConfigValidate_ReportsHalfFilledSectionAndBadPrefixTogether(t *testing.T) {
	s3 := S3Config{Endpoint: "s3.example.test", Prefix: "a b"}

	err := s3.Validate()
	if err == nil {
		t.Fatal("Validate() = nil, want both problems reported")
	}
	for _, want := range []string{"backup.s3.endpoint", "backup.s3.bucket", "backup.s3.prefix"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("Validate() = %q, want it to name %s", err, want)
		}
	}
}

func TestConfigValidate_RejectsUnusableS3Prefix(t *testing.T) {
	// serve rejects the configuration through Config.Validate before the storage is
	// built, so an object is never written under a prefix no key operation can address.
	cfg := validConfig()
	cfg.Backup.S3 = S3Config{Endpoint: "s3.example.test", Bucket: "test-bucket", Prefix: "zfaktury/archives/../old"}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() = nil, want the unusable prefix refused")
	}
	if !strings.Contains(err.Error(), "backup.s3.prefix") {
		t.Errorf("Validate() = %q, want it to name backup.s3.prefix", err)
	}
}

func TestLoad_S3Prefix(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.toml")
	content := `
data_dir = "` + dir + `"

[backup.s3]
endpoint = "s3.example.test"
bucket = "test-bucket"
prefix = "/zfaktury/"
`
	if err := os.WriteFile(cfgPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	if got := cfg.Backup.S3.Prefix; got != "/zfaktury/" {
		t.Errorf("Prefix = %q, want the configured value %q kept as written", got, "/zfaktury/")
	}

	prefix, err := cfg.Backup.S3.ObjectPrefix()
	if err != nil {
		t.Fatalf("ObjectPrefix() error: %v", err)
	}
	if prefix != "zfaktury" {
		t.Errorf("ObjectPrefix() = %q, want %q", prefix, "zfaktury")
	}
}
