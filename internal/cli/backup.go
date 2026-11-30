package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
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

	backupStorage, err := resolveBackupStorage(cfg.Backup.S3, destDir, newRemote)
	if err != nil {
		return err
	}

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
		fmt.Printf("  Upload:   s3://%s/%s\n", cfg.Backup.S3.Bucket, record.Filename)
	}
	fmt.Printf("  Size:     %s\n", formatBytes(record.SizeBytes))
	fmt.Printf("  Files:    %d\n", record.FileCount)
	fmt.Printf("  Duration: %s\n", duration.Round(time.Millisecond))

	return nil
}

// resolveBackupStorage picks the storage backend for a CLI backup. With [backup.s3]
// configured the archive is kept in destDir and uploaded as well, so a failed
// upload never costs the local archive; an unusable S3 configuration is an error
// instead of a silent fallback to local storage.
func resolveBackupStorage(s3 config.S3Config, destDir string, newRemote backupStorageFactory) (service.BackupStorage, error) {
	if !s3.IsConfigured() {
		return service.NewLocalStorage(destDir), nil
	}

	remote, err := newRemote(s3)
	if err != nil {
		return nil, fmt.Errorf("initialising S3 backup storage: %w", err)
	}
	return service.NewLocalAndRemoteStorage(destDir, remote), nil
}

// backupFailure adds the kept archive to a failed backup error, so the user knows
// the data is on disk even though the run failed.
func backupFailure(err error, destDir string, record *domain.BackupRecord) error {
	if record != nil && record.Filename != "" {
		archivePath := filepath.Join(destDir, record.Filename)
		if _, statErr := os.Stat(archivePath); statErr == nil {
			return fmt.Errorf("creating backup: %w; the archive was kept at %s", err, archivePath)
		}
	}
	return fmt.Errorf("creating backup: %w", err)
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
