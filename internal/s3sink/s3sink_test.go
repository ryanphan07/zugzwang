package s3sink

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ryanphan07/zugzwang/internal/s3sink/fakes3"
	_ "github.com/ryanphan07/zugzwang/internal/testflag" // defines -update
)

func TestParseURL(t *testing.T) {
	tests := []struct {
		in             string
		bucket, prefix string
		wantErr        bool
	}{
		{in: "s3://zz-data-1/parquet/month=2026-10", bucket: "zz-data-1", prefix: "parquet/month=2026-10/"},
		{in: "s3://zz-data-1/parquet/month=2026-10/", bucket: "zz-data-1", prefix: "parquet/month=2026-10/"},
		{in: "s3://zz-data-1", wantErr: true},
		{in: "s3://zz-data-1/", wantErr: true},
		{in: "s3://zz-data-1/a//b", wantErr: true},
		{in: "https://zz-data-1/parquet", wantErr: true},
		{in: "/tmp/out", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			b, p, err := ParseURL(tt.in)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, want error %t", err, tt.wantErr)
			}
			if b != tt.bucket || p != tt.prefix {
				t.Errorf("got (%q, %q), want (%q, %q)", b, p, tt.bucket, tt.prefix)
			}
		})
	}
}

func newStore(t *testing.T, fake *fakes3.Server, prefix string) *S3 {
	t.Helper()
	st, err := New(context.Background(), "s3://"+fake.Bucket+"/"+prefix, Options{Region: "us-east-2", Endpoint: fake.URL})
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestPutFileUploadsThenRemovesLocal(t *testing.T) {
	fake := fakes3.New(t, "bkt")
	st := newStore(t, fake, "parquet/month=2026-10")
	path := filepath.Join(t.TempDir(), "part.tmp")
	want := bytes.Repeat([]byte("parquet bytes "), 1000)
	if err := os.WriteFile(path, want, 0o644); err != nil {
		t.Fatal(err)
	}

	if err := PutFile(context.Background(), st, "part-00000.parquet", path); err != nil {
		t.Fatal(err)
	}
	got, ok := fake.Object("parquet/month=2026-10/part-00000.parquet")
	if !ok || !bytes.Equal(got, want) {
		t.Fatalf("object: found %t, %d bytes, want %d bytes", ok, len(got), len(want))
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("local file still exists after upload (stat err %v)", err)
	}
}

func TestPutFileKeepsLocalOnUploadError(t *testing.T) {
	fake := fakes3.New(t, "bkt")
	st, err := New(context.Background(), "s3://other-bucket/p", Options{Region: "us-east-2", Endpoint: fake.URL})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "part.tmp")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := PutFile(context.Background(), st, "part-00000.parquet", path); err == nil {
		t.Fatal("upload to a missing bucket succeeded")
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("local file removed after a failed upload: %v", err)
	}
}

func TestClearDeletesOnlyThePrefixAcrossPages(t *testing.T) {
	fake := fakes3.New(t, "bkt")
	fake.PageSize = 2 // five objects need three list pages
	for i := range 5 {
		fake.Seed(fmt.Sprintf("parquet/month=2026-10/part-%05d.parquet", i), []byte("old"))
	}
	keep := []string{"parquet/month=2026-09/part-00000.parquet", "parquet/month=2026-100/x", "results/a"}
	for _, k := range keep {
		fake.Seed(k, []byte("other"))
	}

	n, err := newStore(t, fake, "parquet/month=2026-10").Clear(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if n != 5 || fake.Deletes() != 5 {
		t.Errorf("deleted %d (fake saw %d), want 5", n, fake.Deletes())
	}
	if got := fake.Keys(); !slices.Equal(got, keep) {
		t.Errorf("remaining keys %v, want %v", got, keep)
	}
}

func TestPutHonorsCancellation(t *testing.T) {
	fake := fakes3.New(t, "bkt")
	st := newStore(t, fake, "p")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := st.Put(ctx, "x", strings.NewReader("data")); err == nil {
		t.Fatal("Put with a cancelled context succeeded")
	}
	if len(fake.Keys()) != 0 {
		t.Errorf("objects written after cancellation: %v", fake.Keys())
	}
}

func TestGetAndListUnderThePrefix(t *testing.T) {
	fake := fakes3.New(t, "bkt")
	fake.PageSize = 2
	fake.Seed("engine/month=2026-10/sample/shards/00001.json", []byte("one"))
	fake.Seed("engine/month=2026-10/sample/shards/00000.json", []byte("zero"))
	fake.Seed("engine/month=2026-10/sample/select.json", []byte("sel"))
	fake.Seed("engine/month=2026-10/probe/shards/00000.json", []byte("p"))
	fake.Seed("engine/month=2026-09/sample/shards/00000.json", []byte("other month"))
	st := newStore(t, fake, "engine/month=2026-10")

	names, err := st.List(context.Background(), "sample/")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"sample/select.json", "sample/shards/00000.json", "sample/shards/00001.json"}
	if !slices.Equal(names, want) {
		t.Errorf("List = %v, want %v", names, want)
	}
	body, err := st.Get(context.Background(), "sample/shards/00001.json")
	if err != nil || string(body) != "one" {
		t.Errorf("Get = %q, %v", body, err)
	}
	if _, err := st.Get(context.Background(), "sample/shards/00002.json"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get of a missing key = %v, want ErrNotFound", err)
	}
}
