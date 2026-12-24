// Package parquetout writes rows to a directory of Parquet files. A run's files
// appear only on Commit and replace the previous run's, so rerunning on the same
// input adds no rows and a failed run changes nothing.
package parquetout

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/parquet-go/parquet-go"
)

const (
	// DefaultRowsPerFile is where a new part file starts.
	DefaultRowsPerFile = 1_000_000
	rowsPerGroup       = 200_000 // bounds the writer's memory
	batchRows          = 1024
	partPattern        = "part-*.parquet"
	// parquetGoVersion is the parquet-go version in go.mod. It goes into each
	// file's created_by, which parquet-go would otherwise take from the binary's
	// build info: test binaries differ between Go releases, and so would the
	// fixtures.
	parquetGoVersion = "0.25.1"
)

// Writer writes rows of type T (the parser's features.Row, the labeler's
// labels.Row). It is not safe for concurrent use. Call Commit on success and
// Abort (a no-op after Commit) otherwise.
type Writer[T any] struct {
	dir     string
	perFile int
	file    *os.File
	pw      *parquet.GenericWriter[T]
	batch   []T
	inFile  int      // rows already in, or batched for, the open file
	temps   []string // finished and open temporary files, in order
	parts   int      // part files started so far
	// publish, if set, takes each finished part as soon as it is closed
	// (NewStreaming); it owns the temporary file from then on.
	publish func(name, tempPath string) error
}

// New creates dir if needed. rowsPerFile <= 0 means DefaultRowsPerFile.
func New[T any](dir string, rowsPerFile int) (*Writer[T], error) {
	if rowsPerFile <= 0 {
		rowsPerFile = DefaultRowsPerFile
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create output directory: %w", err)
	}
	return &Writer[T]{dir: dir, perFile: rowsPerFile}, nil
}

// NewStreaming is New for output that leaves the machine part by part (D45):
// each finished part goes to publish with its final name, and the directory
// holds at most one part at a time. Commit publishes the last part; there is
// no swap, so the caller must clear the destination before the run and mark
// it complete after Commit.
func NewStreaming[T any](dir string, rowsPerFile int, publish func(name, tempPath string) error) (*Writer[T], error) {
	w, err := New[T](dir, rowsPerFile)
	if err != nil {
		return nil, err
	}
	w.publish = publish
	return w, nil
}

// Write adds rows, starting new part files as they fill.
func (w *Writer[T]) Write(rows []T) error {
	for _, r := range rows {
		if w.file != nil && w.inFile == w.perFile {
			if err := w.closeFile(); err != nil {
				return err
			}
		}
		if w.file == nil {
			if err := w.openFile(); err != nil {
				return err
			}
		}
		w.batch = append(w.batch, r)
		w.inFile++
		if len(w.batch) >= batchRows {
			if err := w.flush(); err != nil {
				return err
			}
		}
	}
	return nil
}

// Commit finishes the last file, removes earlier part files from the directory
// and gives this run's files their final names. With no rows it writes one empty
// file, so the output is still a readable dataset.
func (w *Writer[T]) Commit() error {
	if w.file == nil && w.parts == 0 {
		if err := w.openFile(); err != nil {
			return err
		}
	}
	if w.file != nil {
		if err := w.closeFile(); err != nil {
			return err
		}
	}
	if w.publish != nil {
		return nil
	}
	// shortcut: a crash during this swap leaves partial output (rerun fixes it);
	// swap whole directories if another job ever reads while a parse runs.
	old, err := filepath.Glob(filepath.Join(w.dir, partPattern))
	if err != nil {
		return err
	}
	for _, path := range old {
		if err := os.Remove(path); err != nil {
			return fmt.Errorf("remove earlier output: %w", err)
		}
	}
	for i, temp := range w.temps {
		if err := os.Rename(temp, filepath.Join(w.dir, partName(i))); err != nil {
			return fmt.Errorf("publish output: %w", err)
		}
	}
	w.temps = nil
	return nil
}

// Abort discards everything this run wrote.
func (w *Writer[T]) Abort() {
	if w.file != nil {
		w.file.Close()
		w.file = nil
	}
	for _, temp := range w.temps {
		os.Remove(temp)
	}
	w.temps = nil
}

func partName(i int) string { return fmt.Sprintf("part-%05d.parquet", i) }

func (w *Writer[T]) openFile() error {
	// The leading dot hides unfinished files from Spark.
	temp := filepath.Join(w.dir, "."+partName(w.parts)+".tmp")
	f, err := os.Create(temp)
	if err != nil {
		return fmt.Errorf("create output file: %w", err)
	}
	w.file, w.inFile = f, 0
	w.temps = append(w.temps, temp)
	w.parts++
	w.pw = parquet.NewGenericWriter[T](f,
		parquet.Compression(&parquet.Zstd),
		parquet.MaxRowsPerRowGroup(rowsPerGroup),
		parquet.CreatedBy("github.com/parquet-go/parquet-go", parquetGoVersion, ""))
	return nil
}

func (w *Writer[T]) flush() error {
	if _, err := w.pw.Write(w.batch); err != nil {
		return fmt.Errorf("write rows: %w", err)
	}
	w.batch = w.batch[:0]
	return nil
}

func (w *Writer[T]) closeFile() error {
	err := w.flush()
	err = errors.Join(err, w.pw.Close(), w.file.Close())
	w.file = nil
	if err != nil {
		return fmt.Errorf("finish output file: %w", err)
	}
	if w.publish == nil {
		return nil
	}
	temp := w.temps[len(w.temps)-1]
	w.temps = w.temps[:len(w.temps)-1]
	if err := w.publish(partName(w.parts-1), temp); err != nil {
		os.Remove(temp)
		return fmt.Errorf("publish part: %w", err)
	}
	return nil
}
