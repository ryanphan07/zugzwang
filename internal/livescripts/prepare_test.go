package livescripts

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/ryanphan07/zugzwang/internal/testflag" // -update, for go test ./internal/...
)

// The fakes keep their state in $FAKE and log every command line to
// $FAKE/calls. No real aws, terraform or gh is reached: they come first in PATH.
var fakes = map[string]string{
	"aws": `#!/usr/bin/env bash
echo "aws $*" >>"$FAKE/calls"
name= value=
args=("$@")
for i in "${!args[@]}"; do
  case ${args[i]} in
  --name) name=$(basename "${args[i + 1]}") ;;
  --value) value=${args[i + 1]} ;;
  esac
done
case "$1 $2" in
"sts get-caller-identity") echo 123456789012 ;;
"configure get") cat "$FAKE/region" 2>/dev/null ;;
"ssm get-parameter")
  cat "$FAKE/params/$name" 2>/dev/null || { echo "ParameterNotFound" >&2; exit 254; } ;;
"ssm put-parameter")
  [ "$value" = file:///dev/stdin ] || exit 9
  # AWS can quote a value it refuses.
  [ ! -f "$FAKE/refuse" ] || { echo "Value '$(cat)' failed to satisfy constraint" >&2; exit 254; }
  cat >"$FAKE/params/$name"
  echo '{"Version": 2}' ;;
*) exit 9 ;;
esac
`,
	"terraform": `#!/usr/bin/env bash
echo "terraform $*" >>"$FAKE/calls"
case $2 in
init) ;;
plan)
  for a in "$@"; do case $a in -out=*) echo saved >"${a#-out=}" ;; esac; done ;;
show)
  if [ -f "$FAKE/applied" ]; then echo '{"format_version":"1.2"}'; else cat "$FAKE/plan.json"; fi ;;
apply)
  [ "$(cat "${@: -1}")" = saved ] || exit 9 # only the plan that was shown
  touch "$FAKE/applied" ;;
*) exit 9 ;;
esac
`,
	"gh": `#!/usr/bin/env bash
echo "gh $*" >>"$FAKE/calls"
case "$1 $2" in
"pr list") cat "$FAKE/prs" ;;
"pr ready") sed -i "s/^$3 true/$3 false/" "$FAKE/prs" ;;
*) exit 9 ;;
esac
`,
}

const twoUpdates = `{"format_version":"1.2","resource_changes":[
 {"address":"aws_iam_policy.workload_boundary","change":{"actions":["update"]}},
 {"address":"aws_iam_role_policy.apply_iam","change":{"actions":["update"]}},
 {"address":"aws_s3_bucket.state","change":{"actions":["no-op"]}},
 {"address":"data.aws_partition.current","change":{"actions":["read"]}}]}`

// world is a clean clone on main with placeholders in SSM, a bootstrap that
// still needs applying and a draft pull request.
type world struct {
	t          *testing.T
	repo, fake string
}

func newWorld(t *testing.T) *world {
	t.Helper()
	dir := t.TempDir()
	w := &world{t: t, repo: filepath.Join(dir, "repo"), fake: filepath.Join(dir, "fake")}
	for _, name := range []string{"scripts/live-prepare.sh", "infra/bootstrap/expected-live-changes.txt"} {
		data, err := os.ReadFile(filepath.Join("../..", name))
		if err != nil {
			t.Fatal(err)
		}
		w.write(filepath.Join(w.repo, name), string(data))
	}
	w.write(filepath.Join(w.repo, ".gitignore"), "*.tfstate\n")
	for name, script := range fakes {
		w.write(filepath.Join(w.fake, "bin", name), script)
	}
	w.set("plan.json", twoUpdates)
	w.set("prs", "61 true OPEN\n")
	w.set("params/ZZ_PLAYER_SALT", "a-real-salt")
	w.set("params/ZZ_CONTACT_EMAIL", "someone@example.com")
	w.set("params/ZZ_TOKEN_KEY", "change-me")
	w.set("params/ZZ_POSTGRES_PASSWORD", "change-me")

	w.git(w.repo, "init", "-q", "-b", "main")
	w.git(w.repo, "add", "-A")
	w.git(w.repo, "commit", "-q", "-m", "start")
	origin := filepath.Join(dir, "origin.git")
	w.git(dir, "clone", "-q", "--bare", w.repo, origin)
	w.git(w.repo, "remote", "add", "origin", origin)
	w.write(filepath.Join(w.repo, "infra/bootstrap/terraform.tfstate"), "{}")
	return w
}

func (w *world) write(path, data string) {
	w.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o755); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) set(name, data string) { w.write(filepath.Join(w.fake, name), data) }

func (w *world) get(name string) string {
	data, _ := os.ReadFile(filepath.Join(w.fake, name))
	return string(data)
}

func (w *world) env() []string {
	return []string{
		"PATH=" + filepath.Join(w.fake, "bin") + ":" + os.Getenv("PATH"),
		"FAKE=" + w.fake, "HOME=" + w.fake,
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
		"AWS_CONFIG_FILE=/dev/null", "AWS_SHARED_CREDENTIALS_FILE=/dev/null",
	}
}

func (w *world) git(dir string, args ...string) {
	w.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir, cmd.Env = dir, w.env()
	if out, err := cmd.CombinedOutput(); err != nil {
		w.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// run runs `bash <bash options> live-prepare.sh <args>` with answer on stdin.
func (w *world) run(answer string, bashAndArgs ...string) (string, error) {
	w.t.Helper()
	var args []string
	for len(bashAndArgs) > 0 && bashAndArgs[0] == "-x" {
		args, bashAndArgs = append(args, "-x"), bashAndArgs[1:]
	}
	args = append(append(args, "scripts/live-prepare.sh"), bashAndArgs...)
	cmd := exec.Command("bash", args...)
	cmd.Dir, cmd.Env, cmd.Stdin = w.repo, w.env(), strings.NewReader(answer)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// changed lists the calls that change something in AWS or GitHub.
func (w *world) changed() []string {
	var calls []string
	for _, line := range strings.Split(w.get("calls"), "\n") {
		if strings.Contains(line, " apply ") || strings.Contains(line, "put-parameter") || strings.HasPrefix(line, "gh pr ready") {
			calls = append(calls, line)
		}
	}
	return calls
}

func TestLivePrepareRunsOnceThenDoesNothing(t *testing.T) {
	w := newWorld(t)
	// bash -x: even a trace must not print the secrets.
	out, err := w.run("yes\n", "-x", "personal")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	key, password := w.get("params/ZZ_TOKEN_KEY"), w.get("params/ZZ_POSTGRES_PASSWORD")
	if len(key) != 44 || len(password) != 64 || strings.ContainsAny(key+password, "\n ") {
		t.Fatalf("stored lengths %d and %d, want 44 base64 and 64 hex characters with no newline", len(key), len(password))
	}
	for _, secret := range []string{key, password, "a-real-salt"} {
		if strings.Contains(out, secret) || strings.Contains(w.get("calls"), secret) {
			t.Fatal("a secret is in the output or on a command line")
		}
	}
	for _, want := range []string{"READY", "Merge pull request #61", "Confirm subscription"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if got := w.changed(); len(got) != 4 {
		t.Fatalf("want one apply, two secrets and one gh pr ready, got %q", got)
	}

	w.set("calls", "")
	out, err = w.run("", "personal")
	if err != nil {
		t.Fatalf("second run: %v\n%s", err, out)
	}
	if got := w.changed(); len(got) != 0 {
		t.Fatalf("second run changed something: %q", got)
	}
	if w.get("params/ZZ_TOKEN_KEY") != key || w.get("params/ZZ_POSTGRES_PASSWORD") != password {
		t.Fatal("second run replaced a secret")
	}
}

func TestLivePrepareDryRunChangesNothing(t *testing.T) {
	w := newWorld(t)
	out, err := w.run("yes\n", "--dry-run", "personal")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got := w.changed(); len(got) != 0 {
		t.Fatalf("dry run changed something: %q", got)
	}
	for _, want := range []string{
		"aws_iam_role_policy.apply_iam update", "would ask for yes", "would make /zz/ZZ_TOKEN_KEY",
		"would make /zz/ZZ_POSTGRES_PASSWORD", "would run: gh pr ready 61", "nothing was changed",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestLivePrepareStops(t *testing.T) {
	plan := func(change string) string {
		return `{"format_version":"1.2","resource_changes":[` + change + `]}`
	}
	tests := []struct {
		name    string
		arrange func(w *world)
		answer  string
		want    string
		changes int // calls that change something before it stops
	}{
		{name: "a resource the change should not touch", want: "not the expected one", arrange: func(w *world) {
			w.set("plan.json", plan(`{"address":"aws_iam_role.plan","change":{"actions":["update"]}}`))
		}},
		{name: "an expected resource, replaced instead of updated", want: "not the expected one", arrange: func(w *world) {
			w.set("plan.json", plan(`{"address":"aws_iam_role_policy.apply_iam","change":{"actions":["delete","create"]}}`))
		}},
		{name: "a changed output", want: "not the expected one", arrange: func(w *world) {
			w.set("plan.json", `{"format_version":"1.2","output_changes":{"apply_role_arn":{"actions":["update"]}}}`)
		}},
		{name: "a plan that cannot be read", want: "cannot read the plan", arrange: func(w *world) {
			w.set("plan.json", `{}`)
		}},
		{name: "no state file", want: "terraform.tfstate is not here", arrange: func(w *world) {
			if err := os.Remove(filepath.Join(w.repo, "infra/bootstrap/terraform.tfstate")); err != nil {
				w.t.Fatal(err)
			}
		}},
		{name: "not on main", want: "not on main", arrange: func(w *world) {
			w.git(w.repo, "switch", "-q", "-c", "other")
		}},
		{name: "a dirty tree", want: "has changes", arrange: func(w *world) {
			w.write(filepath.Join(w.repo, "new-file"), "x")
		}},
		{name: "an old main", want: "not the same as origin/main", arrange: func(w *world) {
			w.git(w.repo, "commit", "-q", "--allow-empty", "-m", "newer")
			w.git(w.repo, "push", "-q", "origin", "main")
			w.git(w.repo, "reset", "-q", "--hard", "HEAD~1")
		}},
		{name: "another region", want: "the region is eu-west-1", arrange: func(w *world) {
			w.set("region", "eu-west-1\n")
		}},
		{name: "no yes", answer: "y\n", want: "did not type yes"},
		{name: "no answer at all", answer: "", want: "did not type yes"},
		{name: "the main stack not applied", answer: "yes\n", changes: 1, want: "approve the Terraform run", arrange: func(w *world) {
			if err := os.Remove(filepath.Join(w.fake, "params/ZZ_TOKEN_KEY")); err != nil {
				w.t.Fatal(err)
			}
		}},
		{name: "no salt yet", answer: "yes\n", changes: 1, want: "ZZ_PLAYER_SALT still holds the placeholder", arrange: func(w *world) {
			w.set("params/ZZ_PLAYER_SALT", "change-me")
		}},
		{name: "a refused secret is not quoted", answer: "yes\n", changes: 2, want: "could not store", arrange: func(w *world) {
			w.set("refuse", "")
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t)
			if tc.arrange != nil {
				tc.arrange(w)
			}
			out, err := w.run(tc.answer, "personal")
			if err == nil {
				t.Fatalf("it did not stop:\n%s", out)
			}
			if !strings.Contains(out, tc.want) {
				t.Errorf("output lacks %q:\n%s", tc.want, out)
			}
			if got := w.changed(); len(got) != tc.changes {
				t.Errorf("changes before stopping: %q, want %d", got, tc.changes)
			}
			if strings.Contains(out, "failed to satisfy") {
				t.Errorf("AWS's error text, which can hold the value, was printed:\n%s", out)
			}
		})
	}
}

func TestLivePrepareWithoutTheSwitchOnPullRequest(t *testing.T) {
	tests := []struct{ name, prs, want string }{
		{"none yet", "", "no open pull request from z3-s03o-switch-on"},
		{"already merged", "61 false MERGED\n", "#61 is already merged"},
		{"already out of draft", "61 false OPEN\n", "already out of draft"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t)
			w.set("prs", tc.prs)
			out, err := w.run("yes\n", "personal")
			if err != nil || !strings.Contains(out, tc.want) {
				t.Fatalf("err %v, output lacks %q:\n%s", err, tc.want, out)
			}
			if strings.Contains(w.get("calls"), "gh pr ready") {
				t.Error("gh pr ready was called")
			}
		})
	}
}
