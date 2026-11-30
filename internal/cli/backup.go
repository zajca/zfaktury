package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/zajca/zfaktury/internal/config"
	"github.com/zajca/zfaktury/internal/database"
	"github.com/zajca/zfaktury/internal/domain"
	"github.com/zajca/zfaktury/internal/repository"
	"github.com/zajca/zfaktury/internal/service"
)

var backupOutput string

func init() {
	backupCmd.Flags().StringVarP(&backupOutput, "output", "o", "", "Override backup destination directory")
	rootCmd.AddCommand(backupCmd)
}

var backupCmd = &cobra.Command{
	Use:   "backup",
	Short: "Create a backup of the database and documents",
	Long:  "Create a compressed backup archive containing the SQLite database and all uploaded documents. When [backup.s3] is configured the archive is also uploaded to the bucket and the local copy is kept.",
	RunE: func(cmd *cobra.Command, args []string) error {
		return runBackup()
	},
}

// backupStorageFactory builds the remote (S3-compatible) backup backend.
type backupStorageFactory func(config.S3Config) (service.BackupStorage, error)

func runBackup() error {
	return runBackupWith(configFile, func(s3 config.S3Config) (service.BackupStorage, error) {
		return service.NewS3Storage(s3)
	})
}

// runBackupWith creates a backup from the config at cfgPath. newRemote builds the
// remote backend when [backup.s3] is configured; tests substitute it so they do not
// need a live bucket.
func runBackupWith(cfgPath string, newRemote backupStorageFactory) error {
	cfgPath, err := config.Resolve(cfgPath, false)
	if err != nil {
		return err
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		return fmt.Errorf("loading config: %w", err)
	}

	// A half-filled [backup.s3] is a configuration error, not a silent local-only
	// run. serve rejects it through the same check in Config.Validate.
	if err := cfg.Backup.S3.Validate(); err != nil {
		return fmt.Errorf("validating backup configuration: %w", err)
	}

	// The object key prefix is normalised here once and handed to the storage the same
	// way serve hands it over, so the Upload line reports the key the archive really
	// sits under, prefix included.
	s3Prefix, err := cfg.Backup.S3.ObjectPrefix()
	if err != nil {
		return fmt.Errorf("validating backup configuration: %w", err)
	}

	db, err := database.New(cfg)
	if err != nil {
		return fmt.Errorf("opening database: %w", err)
	}
	defer func() { _ = db.Close() }()

	if err := database.Migrate(db); err != nil {
		return fmt.Errorf("running migrations: %w", err)
	}

	// Override backup config with CLI flags.
	backupCfg := cfg.Backup
	if backupOutput != "" {
		backupCfg.Destination = backupOutput
	}

	// The CLI always writes the archive to a local destination, resolved from
	// --output or the config; with [backup.s3] configured the same archive is
	// uploaded as well.
	destDir := backupCfg.Destination
	if destDir == "" {
		destDir = cfg.BackupDestination()
	}
	backupCfg.Destination = destDir

	backupStorage := resolveBackupStorage(cfg.Backup.S3, destDir, newRemote)

	backupHistoryRepo := repository.NewBackupHistoryRepository(db)
	backupSvc := service.NewBackupService(backupHistoryRepo, db, backupCfg, cfg.DataDir, backupStorage)

	start := time.Now()
	fmt.Println("Creating backup...")

	record, err := backupSvc.CreateBackup(context.Background(), domain.BackupTriggerCLI)
	if err != nil {
		return backupFailure(err, destDir, record)
	}

	duration := time.Since(start)

	fmt.Printf("\nBackup completed successfully!\n")
	fmt.Printf("  File:     %s\n", filepath.Join(destDir, record.Filename))
	if cfg.Backup.S3.IsConfigured() {
		fmt.Printf("  Upload:   s3://%s/%s\n", cfg.Backup.S3.Bucket, s3Prefix.Key(record.Filename))
	}
	fmt.Printf("  Size:     %s\n", formatBytes(record.SizeBytes))
	fmt.Printf("  Files:    %d\n", record.FileCount)
	fmt.Printf("  Duration: %s\n", duration.Round(time.Millisecond))

	return nil
}

// resolveBackupStorage picks the storage backend for a CLI backup. With [backup.s3]
// configured the archive is kept in destDir and uploaded as well, so a failed
// upload never costs the local archive.
func resolveBackupStorage(s3 config.S3Config, destDir string, newRemote backupStorageFactory) service.BackupStorage {
	if !s3.IsConfigured() {
		return service.NewLocalStorage(destDir)
	}
	return service.NewLocalAndRemoteStorage(destDir, &deferredRemoteStorage{cfg: s3, build: newRemote})
}

// deferredRemoteStorage builds the remote backend on its first use instead of at
// startup. Every backup therefore writes its complete local archive before it
// depends on the network: an unreachable bucket, a rotated key or a bucket typo
// costs the upload only, never the local backup.
type deferredRemoteStorage struct {
	build  backupStorageFactory
	cfg    config.S3Config
	remote service.BackupStorage
	err    error
	once   sync.Once
}

// resolve builds the remote backend once and returns its result.
func (d *deferredRemoteStorage) resolve() (service.BackupStorage, error) {
	d.once.Do(func() {
		d.remote, d.err = d.build(d.cfg)
		if d.err != nil {
			d.err = fmt.Errorf("could not initialize S3 backup storage, check [backup.s3]: %w", d.err)
		}
	})
	return d.remote, d.err
}

// Upload builds the remote backend if needed and uploads the archive.
func (d *deferredRemoteStorage) Upload(ctx context.Context, localPath, filename string) error {
	remote, err := d.resolve()
	if err != nil {
		return err
	}
	return remote.Upload(ctx, localPath, filename)
}

// Download builds the remote backend if needed and reads the object.
func (d *deferredRemoteStorage) Download(ctx context.Context, filename string) (io.ReadCloser, int64, error) {
	remote, err := d.resolve()
	if err != nil {
		return nil, 0, err
	}
	return remote.Download(ctx, filename)
}

// Delete builds the remote backend if needed and removes the object.
func (d *deferredRemoteStorage) Delete(ctx context.Context, filename string) error {
	remote, err := d.resolve()
	if err != nil {
		return err
	}
	return remote.Delete(ctx, filename)
}

// backupFailure explains a failed backup run. A complete archive stays on disk only
// when the run got as far as the upload; a run that failed while building the
// archive removed the partial file, so the message says that no archive was
// created.
func backupFailure(err error, destDir string, record *domain.BackupRecord) error {
	if !errors.Is(err, domain.ErrBackupUploadFailed) {
		return fmt.Errorf("creating backup: %w; no archive was created", err)
	}
	if record == nil || record.Filename == "" {
		return fmt.Errorf("creating backup: %w; the archive was not kept", err)
	}
	archivePath := filepath.Join(destDir, record.Filename)
	if _, statErr := os.Stat(archivePath); statErr != nil {
		return fmt.Errorf("creating backup: %w; the archive was not kept", err)
	}
	return fmt.Errorf("creating backup: %w; the archive was kept at %s", err, archivePath)
}

// formatBytes formats a byte count into a human-readable string.
func formatBytes(b int64) string {
	const (
		kb = 1024
		mb = kb * 1024
		gb = mb * 1024
	)

	switch {
	case b >= gb:
		return fmt.Sprintf("%.1f GB", float64(b)/float64(gb))
	case b >= mb:
		return fmt.Sprintf("%.1f MB", float64(b)/float64(mb))
	case b >= kb:
		return fmt.Sprintf("%.1f KB", float64(b)/float64(kb))
	default:
		return fmt.Sprintf("%d B", b)
	}
}
