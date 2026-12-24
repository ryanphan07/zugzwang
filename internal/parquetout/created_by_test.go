package parquetout

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/parquet-go/parquet-go"
)

func TestCreatedByVersionMatchesGoMod(t *testing.T) {
	mod, err := os.ReadFile("../../go.mod")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^\s*github\.com/parquet-go/parquet-go v(\S+)`).FindSubmatch(mod)
	if m == nil {
		t.Fatal("parquet-go is not in go.mod")
	}
	if got := string(m[1]); got != parquetGoVersion {
		t.Errorf("go.mod has parquet-go %s, parquetGoVersion is %s", got, parquetGoVersion)
	}
}

func TestWrittenFileCreatedBy(t *testing.T) {
	dir := t.TempDir()
	w, err := New[struct{ N int64 }](dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Abort()
	if err := w.Commit(); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(filepath.Join(dir, partName(0)))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	pf, err := parquet.OpenFile(f, info.Size())
	if err != nil {
		t.Fatal(err)
	}
	want := "github.com/parquet-go/parquet-go version " + parquetGoVersion + "(build )"
	if got := pf.Metadata().CreatedBy; got != want {
		t.Errorf("created_by = %q, want %q", got, want)
	}
}
