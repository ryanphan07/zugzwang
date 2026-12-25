// Package backup uploads the database dump that dump.sh wrote and checks a
// restored database against the values saved beside it. scripts/restore.sh
// does the restore itself.
package backup

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// ChecksumSQL is the query whose rows are saved beside a dump.
//
//go:embed checksum.sql
var ChecksumSQL string

// Uploader stores one file and fails unless the store confirms its contents.
// *s3sink.S3 is one.
type Uploader interface {
	PutChecked(ctx context.Context, name string, f *os.File) (int64, error)
}

// Upload sends the one dump in dir and its .tables file, then removes both,
// whether or not it succeeded: they are a copy of the database on a disk that
// nothing else cleans. The dump goes last, so an interrupted run never leaves a
// dump without the values to check it against.
func Upload(ctx context.Context, to Uploader, dir string) error {
	dumps, err := filepath.Glob(filepath.Join(dir, "*.dump"))
	if err != nil {
		return err
	}
	if len(dumps) != 1 {
		return fmt.Errorf("want exactly one dump in the backup directory, found %d", len(dumps))
	}
	tables := strings.TrimSuffix(dumps[0], ".dump") + ".tables"
	defer os.Remove(dumps[0])
	defer os.Remove(tables)

	start := time.Now()
	var total int64
	for _, path := range []string{tables, dumps[0]} {
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		n, err := to.PutChecked(ctx, filepath.Base(path), f)
		f.Close()
		if err != nil {
			return err
		}
		total += n
	}
	slog.Info("backup uploaded", "name", filepath.Base(dumps[0]), "bytes", total, "seconds", time.Since(start).Seconds())
	return nil
}

// Check compares every table of the database at url with the saved rows of
// ChecksumSQL and returns how many tables matched.
func Check(ctx context.Context, url, saved string) (int, error) {
	if strings.TrimSpace(saved) == "" {
		return 0, errors.New("the saved values are empty")
	}
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		return 0, fmt.Errorf("connect to database: %w", err)
	}
	defer conn.Close(context.WithoutCancel(ctx))
	// The text has several statements; the last one returns the rows.
	results, err := conn.PgConn().Exec(ctx, ChecksumSQL).ReadAll()
	if err != nil {
		return 0, fmt.Errorf("checksum the tables: %w", err)
	}
	var got []string
	for _, row := range results[len(results)-1].Rows {
		got = append(got, string(row[0])+"\t"+string(row[1])+"\t"+string(row[2]))
	}
	want := strings.Split(strings.TrimSpace(saved), "\n")

	var wrong []string
	for _, line := range want {
		if !slices.Contains(got, line) {
			table, _, _ := strings.Cut(line, "\t")
			wrong = append(wrong, table)
		}
	}
	for _, line := range got {
		table, _, _ := strings.Cut(line, "\t")
		if !slices.ContainsFunc(want, func(w string) bool { return strings.HasPrefix(w, table+"\t") }) {
			wrong = append(wrong, table)
		}
	}
	if len(wrong) > 0 {
		return 0, fmt.Errorf("the restored database differs from the saved values in: %s", strings.Join(wrong, ", "))
	}
	return len(got), nil
}
