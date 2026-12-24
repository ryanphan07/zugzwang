package backup_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ryanphan07/zugzwang/internal/backup"
	"github.com/ryanphan07/zugzwang/internal/s3sink"
	"github.com/ryanphan07/zugzwang/internal/s3sink/fakes3"
	"github.com/ryanphan07/zugzwang/internal/store"
	"github.com/ryanphan07/zugzwang/internal/store/storetest"
)

// The image of the live host's Postgres and backup task.
const image = "postgres:17@sha256:00bac32e99d4924150fa2a55aa5ae7ef0cea493b04f9484af55219ca20152a57"

// dump runs dump.sh as the backup task does and returns the dump's path. The
// tests that call it use storetest, so they skip without a Postgres.
func dump(t *testing.T, conn *pgx.Conn) string {
	t.Helper()
	dir := t.TempDir()
	script, err := os.ReadFile("dump.sh")
	if err != nil {
		t.Fatal(err)
	}
	owner := strconv.Itoa(os.Getuid()) + ":" + strconv.Itoa(os.Getgid())
	out, err := exec.Command("docker", "run", "--rm", "--network", "host", "-v", dir+":/backup",
		"-e", "ZZ_DATABASE_URL="+conn.Config().ConnString(), "-e", "ZZ_CHECKSUM_SQL="+backup.ChecksumSQL,
		"-e", "ZZ_BACKUP_DIR=/backup", "-e", "ZZ_BACKUP_OWNER="+owner,
		"--entrypoint", "sh", image, "-c", string(script)).CombinedOutput()
	if err != nil {
		t.Fatalf("dump.sh: %v\n%s", err, out)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*"))
	if len(files) != 2 || !strings.HasSuffix(files[0], "Z-0005_signup_days.dump") {
		t.Fatalf("dump.sh left %v", files)
	}
	return files[0]
}

func restore(conn *pgx.Conn, src string, env ...string) (string, error) {
	cmd := exec.Command("../../scripts/restore.sh", src)
	cmd.Env = append(append(os.Environ(), "ZZ_DATABASE_URL="+conn.Config().ConnString()), env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// player signs a player in, follows their games and stores a stream position.
func player(t *testing.T, s *store.Store, conn *pgx.Conn) {
	t.Helper()
	ctx := context.Background()
	if _, err := s.SignIn(ctx, "invented", []byte("sealed token"), []byte("session hash"), time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := s.SetFollowing(ctx, "invented", true); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `INSERT INTO stream_offsets VALUES ('games', 0, 42)`); err != nil {
		t.Fatal(err)
	}
}

func TestRestoreKeepsPlayers(t *testing.T) {
	ctx := context.Background()
	s, conn := storetest.New(t)
	player(t, s, conn)
	file := dump(t, conn)

	// A migrated database with no users: what the site leaves on a new host.
	to, toConn := storetest.New(t)

	// The s3:// form, with a stand-in for the AWS CLI that copies local files.
	bin := t.TempDir()
	stub := "#!/bin/sh\n# aws s3 cp --only-show-errors s3://bucket/db/NAME DEST\nexec cp \"$ZZ_TEST_BUCKET/${4##*/}\" \"$5\"\n"
	if err := os.WriteFile(filepath.Join(bin, "aws"), []byte(stub), 0o700); err != nil {
		t.Fatal(err)
	}
	out, err := restore(toConn, "s3://zz-backup-test/db/"+filepath.Base(file),
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "ZZ_TEST_BUCKET="+filepath.Dir(file))
	if err != nil {
		t.Fatalf("restore: %v\n%s", err, out)
	}

	if id, err := to.SessionUser(ctx, []byte("session hash")); err != nil || id != "invented" {
		t.Errorf("session after restore: %q, %v", id, err)
	}
	if tok, err := to.Token(ctx, "invented"); err != nil || string(tok) != "sealed token" {
		t.Errorf("token after restore: %q, %v", tok, err)
	}
	if ids, err := to.Followed(ctx); err != nil || !slices.Equal(ids, []string{"invented"}) {
		t.Errorf("followed after restore: %v, %v", ids, err)
	}
	if offsets, err := to.StreamOffsets(ctx, "games"); err != nil || len(offsets) != 0 {
		t.Errorf("stream offsets after restore: %v, %v; they belong to the old Kafka", offsets, err)
	}
}

func TestRestoreRefusesADatabaseWithAUser(t *testing.T) {
	ctx := context.Background()
	s, conn := storetest.New(t)
	player(t, s, conn)
	file := dump(t, conn)

	to, toConn := storetest.New(t)
	if _, err := to.SignIn(ctx, "already-here", []byte("t"), []byte("other hash"), time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	out, err := restore(toConn, file)
	if err == nil || !strings.Contains(out, "refusing to restore: the target database has users") {
		t.Fatalf("restore into a used database: %v\n%s", err, out)
	}
	if id, err := to.SessionUser(ctx, []byte("other hash")); err != nil || id != "already-here" {
		t.Errorf("the target's own session after the refusal: %q, %v", id, err)
	}
	if _, err := to.Token(ctx, "invented"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the dump's player reached the target: %v", err)
	}
}

func TestRestoreNoticesAMissingRow(t *testing.T) {
	ctx := context.Background()
	s, conn := storetest.New(t)
	player(t, s, conn)
	whole := dump(t, conn)
	if _, err := conn.Exec(ctx, `DELETE FROM sessions`); err != nil {
		t.Fatal(err)
	}
	short := dump(t, conn)
	saved, err := os.ReadFile(strings.TrimSuffix(whole, ".dump") + ".tables")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(strings.TrimSuffix(short, ".dump")+".tables", saved, 0o600); err != nil {
		t.Fatal(err)
	}

	_, toConn := storetest.New(t)
	out, err := restore(toConn, short)
	if err == nil || !strings.Contains(out, "differs from the saved values in: sessions") {
		t.Fatalf("restore of a dump with a row missing: %v\n%s", err, out)
	}
}

// files writes a dump and its values as dump.sh would, without a database.
func files(t *testing.T, size int) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range map[string][]byte{
		"20261224T100000Z-0005_signup_days.dump":   []byte(strings.Repeat("d", size)),
		"20261224T100000Z-0005_signup_days.tables": []byte("users\t0\t0\n"),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func upload(t *testing.T, endpoint, dir string) error {
	t.Helper()
	to, err := s3sink.New(context.Background(), "s3://zz-backup-test/db", s3sink.Options{Region: "us-east-2", Endpoint: endpoint})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return backup.Upload(ctx, to, dir)
}

func assertEmpty(t *testing.T, dir string) {
	t.Helper()
	if left, _ := filepath.Glob(filepath.Join(dir, "*")); len(left) != 0 {
		t.Errorf("files left on the host: %v", left)
	}
}

func TestUpload(t *testing.T) {
	fake := fakes3.New(t, "zz-backup-test")
	dir := files(t, 1<<20)
	if err := upload(t, fake.URL, dir); err != nil {
		t.Fatal(err)
	}
	want := []string{"db/20261224T100000Z-0005_signup_days.tables", "db/20261224T100000Z-0005_signup_days.dump"}
	if got := fake.PutOrder(); !slices.Equal(got, want) {
		t.Errorf("uploaded %v, want %v: the dump goes last", got, want)
	}
	if body, _ := fake.Object(want[1]); len(body) != 1<<20 {
		t.Errorf("dump object has %d bytes", len(body))
	}
	assertEmpty(t, dir)
}

func TestInterruptedUploadLeavesNoDump(t *testing.T) {
	fake := fakes3.New(t, "zz-backup-test")
	target, err := url.Parse(fake.URL)
	if err != nil {
		t.Fatal(err)
	}
	// Every connection dies after 256 KiB towards the store.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			in, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer in.Close()
				out, err := net.Dial("tcp", target.Host)
				if err != nil {
					return
				}
				defer out.Close()
				go io.Copy(in, out)
				io.CopyN(out, in, 256<<10)
			}()
		}
	}()

	dir := files(t, 4<<20)
	if err := upload(t, "http://"+l.Addr().String(), dir); err == nil {
		t.Fatal("an interrupted upload reported success")
	}
	if _, ok := fake.Object("db/20261224T100000Z-0005_signup_days.dump"); ok {
		t.Error("an interrupted upload left a dump object")
	}
	assertEmpty(t, dir)
}

// A store that answers with another checksum, or none, has not confirmed the upload.
func TestUploadUnconfirmed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		w.Header().Set("x-amz-checksum-sha256", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=")
	}))
	defer srv.Close()
	if err := upload(t, srv.URL, files(t, 100)); err == nil {
		t.Fatal("a wrong checksum passed")
	}
}

func TestRecordSuccess(t *testing.T) {
	dir := t.TempDir()
	for _, at := range []int64{1_800_000_000, 1_800_086_400} { // the second replaces the first
		if err := backup.RecordSuccess(dir, time.Unix(at, 0)); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, backup.TextfileName)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		want := fmt.Sprintf("\nzugzwang_backup_last_success_timestamp_seconds %d\n", at)
		if !strings.HasSuffix(string(data), want) {
			t.Errorf("file is %q, want it to end with %q", data, want)
		}
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o644 {
			t.Errorf("node_exporter's user cannot read it: %v %v", info.Mode(), err)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*")); len(left) != 1 {
		t.Errorf("files left behind: %v", left)
	}
	if err := backup.RecordSuccess(filepath.Join(dir, "absent"), time.Now()); err == nil {
		t.Error("a missing directory is not an error")
	}
}
