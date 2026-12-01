package config

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/BurntSushi/toml"
)

// configTemplate is the default configuration file template.
const configTemplate = `# ZFaktury configuration
# See https://github.com/zajca/zfaktury for documentation.

# [database]
# path = ""                        # Custom DB path (default: <data_dir>/zfaktury.db)

# [log]
# path = ""                        # Log file path (default: stderr only)
# level = "info"                   # debug, info, warn, error

# [server]
# port = 8080

# [smtp]
# host = ""
# port = 587
# username = ""
# password = ""
# from = ""
# bcc = ["me@example.com"]         # Also deliver every message to these addresses (envelope only, no Bcc header)

# [fio]
# api_token = ""

# [backup]
# destination = ""              # Backup directory (default: <data_dir>/backups)
# schedule = ""                 # Cron expression, e.g. "0 2 * * *"
# retention_count = 10          # Keep last N backups, 0 = keep all
# [backup.s3]                   # S3-compatible storage (AWS S3, MinIO, Backblaze B2, Cloudflare R2)
# endpoint = ""                 # e.g. "s3.amazonaws.com" or "https://s3.eu-central-003.backblazeb2.com" (a scheme sets use_ssl)
# region = ""                   # e.g. "eu-central-1"
# bucket = ""                   # Bucket name
# prefix = ""                   # Object key prefix, e.g. "zfaktury" (empty = bucket root)
# access_key = ""
# secret_key = ""
# use_ssl = true                # Ignored when the endpoint carries a scheme

# [ocr]
# provider = ""
# api_key = ""
# model = ""
# base_url = ""

# [epo]                           # Podatelna EPO, used by "Otevřít v EPO"; every key is optional
# base_url = "https://mojedane.gov.cz/dpr"
# allowed_host = "mojedane.gov.cz"  # Host a returned form link must point to
# timeout = "10s"
# max_request_bytes = 5242880
# max_response_bytes = 1048576

# [isds]                          # Data box recipients and the xmllint XSD check
# test_cssz_box = ""              # ISDS test box standing in for the ČSSZ e-Podání box (documented as 9tsaf6s); no default
# xsd_check_timeout = "30s"       # Optional, default 30s
# xsd_check_max_output_bytes = 65536  # Optional, default 65536
# [isds.test_tax_office_boxes]    # c_ufo code = ISDS test box of that regional tax office
# 451 = ""
`

// Config holds the application configuration loaded from config.toml.
type Config struct {
	DataDir  string         `toml:"data_dir"`
	Database DatabaseConfig `toml:"database"`
	Log      LogConfig      `toml:"log"`
	Server   ServerConfig   `toml:"server"`
	Backup   BackupConfig   `toml:"backup"`
	SMTP     SMTPConfig     `toml:"smtp"`
	FIO      FIOConfig      `toml:"fio"`
	OCR      OCRConfig      `toml:"ocr"`
	EPO      EPOConfig      `toml:"epo"`
	ISDS     ISDSConfig     `toml:"isds"`
}

// ISDSConfig holds the data box recipient and XSD check settings. The test
// boxes have no built-in values and the consumer fails when one it needs is
// missing; zero XSD check limits keep the defaults of the xsdcheck package.
type ISDSConfig struct {
	// TestCSSZBox is the ISDS test box standing in for the ČSSZ e-Podání box
	// (documented as 9tsaf6s, but it still has to be set here).
	TestCSSZBox string `toml:"test_cssz_box"`
	// TestTaxOfficeBoxes maps a c_ufo code (as a string key) to the ISDS test
	// box standing in for that regional tax office.
	TestTaxOfficeBoxes map[string]string `toml:"test_tax_office_boxes"`
	// XSDCheckTimeout bounds one xmllint run; zero keeps xsdcheck.DefaultTimeout.
	XSDCheckTimeout time.Duration `toml:"xsd_check_timeout"`
	// XSDCheckMaxOutputBytes caps the captured xmllint output; zero keeps
	// xsdcheck.DefaultMaxOutputBytes.
	XSDCheckMaxOutputBytes int `toml:"xsd_check_max_output_bytes"`
}

// EPOConfig holds Podatelna EPO settings. Zero values keep the defaults of the
// epo package.
type EPOConfig struct {
	BaseURL          string        `toml:"base_url"`
	AllowedHost      string        `toml:"allowed_host"`
	Timeout          time.Duration `toml:"timeout"`
	MaxRequestBytes  int64         `toml:"max_request_bytes"`
	MaxResponseBytes int64         `toml:"max_response_bytes"`
}

// DatabaseConfig holds database settings.
type DatabaseConfig struct {
	Path        string `toml:"path"`
	JournalMode string `toml:"journal_mode"` // wal (default) or delete
}

// BackupConfig holds backup settings.
type BackupConfig struct {
	Destination    string   `toml:"destination"`     // Backup directory (default: DataDir/backups)
	Schedule       string   `toml:"schedule"`        // Cron expression, e.g. "0 2 * * *"
	RetentionCount int      `toml:"retention_count"` // Keep last N backups, 0 = keep all
	S3             S3Config `toml:"s3"`
}

// S3Config holds S3-compatible storage settings.
type S3Config struct {
	Endpoint  string `toml:"endpoint"`
	Region    string `toml:"region"`
	Bucket    string `toml:"bucket"`
	Prefix    string `toml:"prefix"`
	AccessKey string `toml:"access_key"`
	SecretKey string `toml:"secret_key"`
	UseSSL    bool   `toml:"use_ssl"`
}

// ObjectPrefix is a normalised object key prefix of a bucket. The zero value is the
// bucket root, so a configuration without a prefix keeps writing bare archive names.
type ObjectPrefix string

// ParseObjectPrefix normalises a configured [backup.s3] prefix: leading and trailing
// slashes are trimmed and a value that is empty afterwards means the bucket root. A
// prefix is a path inside the bucket, so everything that could escape it or break the
// key is refused rather than rewritten: a backslash, any whitespace (a leading or
// trailing space included), a control character, a ".." and a "." path element, and an
// empty path element.
//
// All key operations read the prefix through this function, so a CLI backup and a
// serve backup address the same object.
func ParseObjectPrefix(raw string) (ObjectPrefix, error) {
	prefix := strings.Trim(raw, "/")
	if prefix == "" {
		return "", nil
	}
	if strings.ContainsRune(prefix, '\\') {
		return "", fmt.Errorf("backup.s3.prefix %q must not contain a backslash", raw)
	}
	if strings.ContainsFunc(prefix, unicode.IsSpace) {
		return "", fmt.Errorf("backup.s3.prefix %q must not contain whitespace", raw)
	}
	if strings.ContainsFunc(prefix, unicode.IsControl) {
		return "", fmt.Errorf("backup.s3.prefix %q must not contain a control character", raw)
	}
	if strings.Contains(prefix, "..") {
		return "", fmt.Errorf("backup.s3.prefix %q must not contain %q", raw, "..")
	}
	// A "." element would not escape the prefix on S3, which stores the key literally,
	// but it is the shape of a relative path: two configuration values then address two
	// different keys for the same archive name.
	for _, element := range strings.Split(prefix, "/") {
		if element == "." {
			return "", fmt.Errorf("backup.s3.prefix %q must not contain a %q path element", raw, ".")
		}
	}
	if strings.Contains(prefix, "//") {
		return "", fmt.Errorf("backup.s3.prefix %q must not contain an empty path element", raw)
	}
	return ObjectPrefix(prefix), nil
}

// Key returns the bucket key an object named name is stored under: <prefix>/<name>,
// or the bare name when the prefix is the bucket root.
func (p ObjectPrefix) Key(name string) string {
	if p == "" {
		return name
	}
	return string(p) + "/" + name
}

// ObjectPrefix returns the normalised object key prefix of this configuration.
func (c *S3Config) ObjectPrefix() (ObjectPrefix, error) {
	return ParseObjectPrefix(c.Prefix)
}

// IsConfigured returns true when both Endpoint and Bucket are non-empty.
func (c *S3Config) IsConfigured() bool {
	return c.Endpoint != "" && c.Bucket != ""
}

// Validate reports a half-filled [backup.s3] section and an unusable prefix. Setting
// only one of endpoint and bucket would otherwise run a silent local-only backup on
// every path that asks IsConfigured, so both fields are named in the error instead.
// An invalid prefix is refused here as well: an object written under one key and
// deleted under another would never be cleaned up.
func (c *S3Config) Validate() error {
	var errs []string
	if (c.Endpoint == "") != (c.Bucket == "") {
		errs = append(errs, fmt.Sprintf("backup.s3.endpoint and backup.s3.bucket must both be set, got endpoint %q and bucket %q", c.Endpoint, c.Bucket))
	}
	if _, err := c.ObjectPrefix(); err != nil {
		errs = append(errs, err.Error())
	}
	if len(errs) == 0 {
		return nil
	}
	return errors.New(strings.Join(errs, "; "))
}

// LogConfig holds logging settings.
type LogConfig struct {
	Path  string `toml:"path"`  // empty = stderr only
	Level string `toml:"level"` // debug, info, warn, error (default: info)
}

// ServerConfig holds HTTP server settings.
type ServerConfig struct {
	Port int  `toml:"port"`
	Dev  bool `toml:"dev"`
}

// SMTPConfig holds email sending settings.
type SMTPConfig struct {
	Host     string `toml:"host"`
	Port     int    `toml:"port"`
	Username string `toml:"username"`
	Password string `toml:"password"`
	From     string `toml:"from"`
	// Bcc lists extra envelope recipients every sent message is delivered to.
	// The addresses never appear in a message header, so the other recipients
	// cannot see them.
	Bcc []string `toml:"bcc"`
}

// FIOConfig holds FIO Bank API settings.
type FIOConfig struct {
	APIToken string `toml:"api_token"`
}

// OCRConfig holds OCR service settings.
type OCRConfig struct {
	Provider string `toml:"provider"`
	APIKey   string `toml:"api_key"`
	Model    string `toml:"model"`
	BaseURL  string `toml:"base_url"`
}

// defaultDataDir returns the default data directory (~/.zfaktury).
func defaultDataDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("getting home directory: %w", err)
	}
	return filepath.Join(home, ".zfaktury"), nil
}

// ExpandHome replaces a leading ~ with the user's home directory.
func ExpandHome(path string) string {
	if path == "" || !strings.HasPrefix(path, "~") {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	return filepath.Join(home, path[1:])
}

// DefaultConfigPath returns the default config file path (~/.zfaktury/config.toml).
func DefaultConfigPath() (string, error) {
	dataDir, err := defaultDataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dataDir, "config.toml"), nil
}

// WriteTemplate creates a config file with commented-out defaults at the given path.
// Parent directories are created if needed.
func WriteTemplate(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("creating config directory: %w", err)
	}
	if err := os.WriteFile(path, []byte(configTemplate), 0o644); err != nil {
		return fmt.Errorf("writing config template: %w", err)
	}
	return nil
}

// Resolve determines the config file path and creates a template if needed.
// If explicit is non-empty, it is used as the config path. When the file does not exist:
//   - if initConfig is true, a template is created
//   - otherwise an error is returned suggesting --init-config
//
// If explicit is empty, the default path is used and a template is created
// automatically if it does not exist.
func Resolve(explicit string, initConfig bool) (string, error) {
	if explicit != "" {
		path := ExpandHome(explicit)
		if _, err := os.Stat(path); os.IsNotExist(err) {
			if !initConfig {
				return "", fmt.Errorf("config file not found: %s\nUse --init-config to create a default config file", path)
			}
			if err := WriteTemplate(path); err != nil {
				return "", fmt.Errorf("creating config file: %w", err)
			}
			slog.Info("created default config file", "path", path)
		}
		return path, nil
	}

	path, err := DefaultConfigPath()
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(path); os.IsNotExist(err) {
		if err := WriteTemplate(path); err != nil {
			return "", fmt.Errorf("creating config file: %w", err)
		}
		slog.Info("created default config file", "path", path)
	}
	return path, nil
}

// Load reads configuration from the given configPath.
// The config file must exist -- call WriteTemplate first if needed.
// If DataDir is not set, it defaults to ~/.zfaktury.
// The DataDir is created if it does not exist.
func Load(configPath string) (*Config, error) {
	dataDir, err := defaultDataDir()
	if err != nil {
		return nil, err
	}

	cfg := &Config{
		DataDir: dataDir,
		Server: ServerConfig{
			Port: 8080,
		},
		Backup: BackupConfig{
			S3: S3Config{
				UseSSL: true,
			},
		},
	}

	// Allow overriding data dir via environment variable
	if envDir := os.Getenv("ZFAKTURY_DATA_DIR"); envDir != "" {
		cfg.DataDir = envDir
	}

	// Ensure data directory exists
	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		return nil, fmt.Errorf("creating data directory %s: %w", cfg.DataDir, err)
	}

	configPath = ExpandHome(configPath)

	if _, err := toml.DecodeFile(configPath, cfg); err != nil {
		return nil, fmt.Errorf("reading config file %s: %w", configPath, err)
	}

	cfg.DataDir = ExpandHome(cfg.DataDir)
	cfg.Database.Path = ExpandHome(cfg.Database.Path)
	cfg.Log.Path = ExpandHome(cfg.Log.Path)
	cfg.Backup.Destination = ExpandHome(cfg.Backup.Destination)

	slog.Info("config loaded", "path", configPath, "data_dir", cfg.DataDir)
	return cfg, nil
}

// BackupDestination returns the backup directory path.
// If Backup.Destination is set, it is used directly.
// Otherwise defaults to DataDir/backups.
func (c *Config) BackupDestination() string {
	if c.Backup.Destination != "" {
		return c.Backup.Destination
	}
	return filepath.Join(c.DataDir, "backups")
}

// DatabasePath returns the path to the SQLite database file.
// If Database.Path is set in config, it is used directly.
// Otherwise defaults to DataDir/zfaktury.db.
func (c *Config) DatabasePath() string {
	if c.Database.Path != "" {
		return c.Database.Path
	}
	return filepath.Join(c.DataDir, "zfaktury.db")
}
