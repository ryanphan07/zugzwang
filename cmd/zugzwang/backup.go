package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/ryanphan07/zugzwang/internal/backup"
	"github.com/ryanphan07/zugzwang/internal/config"
	"github.com/ryanphan07/zugzwang/internal/s3sink"
)

// runBackupUpload is the second container of the live host's backup task.
func runBackupUpload(ctx context.Context) error {
	cfg, err := config.Load(".env")
	if err != nil {
		return err
	}
	if cfg.BackupDir == "" || cfg.BackupBucket == "" {
		return fmt.Errorf("backup-upload: ZZ_BACKUP_DIR and ZZ_BACKUP_BUCKET must be set")
	}
	// The region and the task role come from the environment.
	to, err := s3sink.New(ctx, "s3://"+cfg.BackupBucket+"/db", s3sink.Options{})
	if err != nil {
		return err
	}
	if err := backup.Upload(ctx, to, cfg.BackupDir); err != nil {
		return fmt.Errorf("backup-upload: %w", err)
	}
	// The dump is safe in S3 by now. A failure here only means the alarm on a
	// missing backup will ring although there is one, so it fails the task too.
	if cfg.BackupMetricsDir != "" {
		if err := backup.RecordSuccess(cfg.BackupMetricsDir, time.Now()); err != nil {
			return fmt.Errorf("backup-upload: %w", err)
		}
	}
	return nil
}

func runRestoreCheck(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("restore-check", flag.ContinueOnError)
	saved := fs.String("saved", "", "the .tables file saved beside the dump")
	if err := fs.Parse(args); err != nil || *saved == "" || fs.NArg() > 0 {
		return errUsage
	}
	cfg, err := config.Load(".env")
	if err != nil {
		return err
	}
	want, err := os.ReadFile(*saved)
	if err != nil {
		return err
	}
	n, err := backup.Check(ctx, cfg.DatabaseURL, string(want))
	if err != nil {
		return fmt.Errorf("restore-check: %w", err)
	}
	fmt.Printf("tables_matched=%d\n", n)
	return nil
}
