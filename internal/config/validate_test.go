package config

import (
	"strings"
	"testing"
)

func validConfig() *Config {
	return &Config{
		Server: ServerConfig{Port: 8080},
	}
}

func TestValidate_ValidConfig(t *testing.T) {
	cfg := validConfig()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
}

func TestValidate_PortZeroIsValid(t *testing.T) {
	cfg := validConfig()
	cfg.Server.Port = 0
	if err := cfg.Validate(); err != nil {
		t.Fatalf("expected port 0 to be valid (random port), got: %v", err)
	}
}

func TestValidate_InvalidPort(t *testing.T) {
	for _, port := range []int{-1, 65536, 100000} {
		cfg := validConfig()
		cfg.Server.Port = port
		err := cfg.Validate()
		if err == nil {
			t.Fatalf("expected error for port %d, got nil", port)
		}
		if !strings.Contains(err.Error(), "server.port must be 0-65535") {
			t.Fatalf("unexpected error message: %v", err)
		}
	}
}

func TestValidate_SMTPHostWithoutPort(t *testing.T) {
	cfg := validConfig()
	cfg.SMTP.Host = "smtp.example.com"
	cfg.SMTP.Port = 0
	err := cfg.Validate()
	if err == nil {
		t.Fatal("expected error for SMTP host without port, got nil")
	}
	if !strings.Contains(err.Error(), "smtp.port is required when smtp.host is set") {
		t.Fatalf("unexpected error message: %v", err)
	}
}

func TestValidate_SMTPHostWithPort(t *testing.T) {
	cfg := validConfig()
	cfg.SMTP.Host = "smtp.example.com"
	cfg.SMTP.Port = 587
	if err := cfg.Validate(); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
}

func TestValidate_SMTPBccValid(t *testing.T) {
	cfg := validConfig()
	cfg.SMTP.Bcc = []string{"copy@example.com", "archive@example.com"}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("expected a valid BCC list to pass, got: %v", err)
	}
}

func TestValidate_SMTPBccEmpty(t *testing.T) {
	cfg := validConfig()
	cfg.SMTP.Bcc = []string{}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("expected an empty BCC list to pass, got: %v", err)
	}
}

func TestValidate_SMTPBccInvalid(t *testing.T) {
	// A configured address would otherwise reach RCPT TO and fail every send, so
	// it is refused at startup.
	invalid := []string{"nobody", "a@", "a@b@c", "Bcc Person <copy@example.com>", " copy@example.com "}
	for _, addr := range invalid {
		t.Run(addr, func(t *testing.T) {
			cfg := validConfig()
			cfg.SMTP.Bcc = []string{"copy@example.com", addr}

			err := cfg.Validate()
			if err == nil {
				t.Fatal("expected a validation error, got nil")
			}
			if !strings.Contains(err.Error(), "smtp.bcc") {
				t.Errorf("error does not name smtp.bcc: %v", err)
			}
			if strings.Contains(err.Error(), strings.TrimSpace(addr)) {
				t.Errorf("error echoes the offending value: %v", err)
			}
		})
	}
}

func TestValidate_OCRProviderWithoutAPIKey(t *testing.T) {
	cfg := validConfig()
	cfg.OCR.Provider = "openai"
	cfg.OCR.APIKey = ""
	err := cfg.Validate()
	if err == nil {
		t.Fatal("expected error for OCR provider without API key, got nil")
	}
	if !strings.Contains(err.Error(), "ocr.api_key is required when ocr.provider is set") {
		t.Fatalf("unexpected error message: %v", err)
	}
}

func TestValidate_OCRProviderWithAPIKey(t *testing.T) {
	cfg := validConfig()
	cfg.OCR.Provider = "openai"
	cfg.OCR.APIKey = "sk-test"
	if err := cfg.Validate(); err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
}

func TestValidate_MultipleErrors(t *testing.T) {
	cfg := &Config{
		Server: ServerConfig{Port: -1},
		SMTP:   SMTPConfig{Host: "smtp.example.com", Port: 0},
		OCR:    OCRConfig{Provider: "openai", APIKey: ""},
	}
	err := cfg.Validate()
	if err == nil {
		t.Fatal("expected error for multiple validation failures, got nil")
	}
	msg := err.Error()
	if !strings.Contains(msg, "server.port must be 0-65535") {
		t.Fatalf("missing port error in: %s", msg)
	}
	if !strings.Contains(msg, "smtp.port is required") {
		t.Fatalf("missing SMTP error in: %s", msg)
	}
	if !strings.Contains(msg, "ocr.api_key is required") {
		t.Fatalf("missing OCR error in: %s", msg)
	}
}

func TestS3ConfigValidate(t *testing.T) {
	valid := []struct {
		name string
		s3   S3Config
	}{
		{"unconfigured", S3Config{}},
		{"complete", S3Config{Endpoint: "s3.example.test", Bucket: "test-bucket"}},
	}
	for _, tt := range valid {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.s3.Validate(); err != nil {
				t.Errorf("Validate() error = %v, want nil", err)
			}
		})
	}

	// A half-filled [backup.s3] would otherwise run a silent local-only backup.
	halfFilled := []struct {
		name string
		s3   S3Config
	}{
		{"endpoint without bucket", S3Config{Endpoint: "s3.example.test"}},
		{"bucket without endpoint", S3Config{Bucket: "test-bucket"}},
	}
	for _, tt := range halfFilled {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.s3.Validate()
			if err == nil {
				t.Fatal("Validate() = nil, want a validation error")
			}
			for _, field := range []string{"backup.s3.endpoint", "backup.s3.bucket"} {
				if !strings.Contains(err.Error(), field) {
					t.Errorf("Validate() = %q, want it to name %s", err, field)
				}
			}
			if tt.s3.IsConfigured() {
				t.Error("IsConfigured() = true, want false for a half-filled section")
			}
		})
	}
}

func TestValidate_HalfFilledS3Config(t *testing.T) {
	// serve rejects the configuration through Config.Validate.
	cfg := validConfig()
	cfg.Backup.S3.Endpoint = "s3.example.test"

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() = nil, want the half-filled [backup.s3] rejected")
	}
	for _, field := range []string{"backup.s3.endpoint", "backup.s3.bucket"} {
		if !strings.Contains(err.Error(), field) {
			t.Errorf("Validate() = %q, want it to name %s", err, field)
		}
	}
}
