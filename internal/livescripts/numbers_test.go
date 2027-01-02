package livescripts

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The fake aws answers only the calls live-numbers.sh is meant to make, and
// logs any other as UNEXPECTED, so a call that changes something fails the test.
var numberFakes = map[string]string{
	"aws": `#!/usr/bin/env bash
echo "aws $*" >>"$FAKE/calls"
case "$1 $2" in
"sts get-caller-identity") echo 123456789012 ;;
"configure get") echo us-east-2 ;;
"ec2 describe-instances") cat "$FAKE/instances" ;;
"ssm send-command")
  case "$*" in *"--document-name AWS-RunShellScript "*) ;; *) echo UNEXPECTED >>"$FAKE/calls"; exit 9 ;; esac
  for a in "$@"; do case $a in file://*) cp "${a#file://}" "$FAKE/params.json" ;; esac; done
  [ ! -f "$FAKE/refuse" ] || exit 254
  echo 11111111-2222-3333-4444-555555555555 ;;
"ssm get-command-invocation") cat "$FAKE/answer.json" ;;
*) echo UNEXPECTED >>"$FAKE/calls"; exit 9 ;;
esac
`,
	"gh": `#!/usr/bin/env bash
echo "gh $*" >>"$FAKE/calls"
case "$*" in
"run list --workflow uptime.yml "*) cat "$FAKE/uptime.json" 2>/dev/null || { echo "could not find any workflows" >&2; exit 1; } ;;
*) echo UNEXPECTED >>"$FAKE/calls"; exit 9 ;;
esac
`,
	"sleep": "#!/bin/sh\n",
}

var (
	firstSample = time.Date(2027, 1, 4, 10, 0, 0, 0, time.UTC)
	lastSample  = time.Date(2027, 1, 11, 9, 30, 0, 0, time.UTC)
)

// hostAnswer is what the host prints; a query named in without has no series.
func hostAnswer(t *testing.T, status string, without ...string) string {
	t.Helper()
	return hostAnswerWith(t, status, nil, without...)
}

// hostAnswerWith is hostAnswer with some queries' values replaced.
func hostAnswerWith(t *testing.T, status string, replace map[string]string, without ...string) string {
	t.Helper()
	values := []struct{ name, value string }{
		{"first", fmt.Sprint(firstSample.Unix())}, {"last", fmt.Sprint(lastSample.Unix())},
		{"up_ok", "40000"}, {"up_made", "40320"}, {"requests", "900"}, {"errors", "3"}, {"errors_peak", "2"},
		{"pages", "500"}, {"pages_fast", "480"}, {"sent", "70"}, {"sent_10", "60"}, {"sent_30", "69"},
		{"caught", "0"}, {"delay", "1.2345"},
	}
	skip := map[string]bool{}
	for _, n := range without {
		skip[n] = true
	}
	var out strings.Builder
	for _, v := range values {
		if r, ok := replace[v.name]; ok {
			v.value = r
		}
		result := ""
		if !skip[v.name] {
			result = `{"metric":{},"value":[1,"` + v.value + `"]}`
		}
		fmt.Fprintf(&out, "q %s {\"status\":\"success\",\"data\":{\"resultType\":\"vector\",\"result\":[%s]}}\n", v.name, result)
	}
	alarms := `{"metric":{"alertname":"SiteErrors"},"value":[1,"2"]},{"metric":{"alertname":"NoBackup"},"value":[1,"1"]}`
	if skip["alarms"] {
		alarms = ""
	}
	fmt.Fprintf(&out, "q alarms {\"status\":\"success\",\"data\":{\"result\":[%s]}}\n", alarms)
	out.WriteString("db 12|9|4|321|7\n")
	answer, err := json.Marshal(map[string]string{
		"Status": status, "StandardOutputContent": out.String(), "StandardErrorContent": "curl: connection refused",
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(answer)
}

func numbersWorld(t *testing.T) *world {
	t.Helper()
	dir := t.TempDir()
	w := &world{t: t, repo: filepath.Join(dir, "repo"), fake: filepath.Join(dir, "fake")}
	script, err := os.ReadFile("../../scripts/live-numbers.sh")
	if err != nil {
		t.Fatal(err)
	}
	w.write(filepath.Join(w.repo, "scripts/live-numbers.sh"), string(script))
	for name, script := range numberFakes {
		w.write(filepath.Join(w.fake, "bin", name), script)
	}
	w.set("instances", "i-0abc123\n")
	w.set("answer.json", hostAnswer(t, "Success"))
	w.set("uptime.json", `[
	 {"conclusion":"success","createdAt":"2027-01-05T00:00:00Z"},
	 {"conclusion":"success","createdAt":"2027-01-06T00:00:00Z"},
	 {"conclusion":"failure","createdAt":"2027-01-07T00:00:00Z"},
	 {"conclusion":"","createdAt":"2027-01-08T00:00:00Z"},
	 {"conclusion":"success","createdAt":"2027-01-01T00:00:00Z"}]`)
	w.git(w.repo, "init", "-q", "-b", "main")
	w.git(w.repo, "add", "-A")
	w.git(w.repo, "commit", "-q", "-m", "start")
	return w
}

func (w *world) numbers(args ...string) (string, error) {
	w.t.Helper()
	cmd := exec.Command("bash", append([]string{"scripts/live-numbers.sh"}, args...)...)
	cmd.Dir, cmd.Env = w.repo, w.env()
	out, err := cmd.CombinedOutput()
	if strings.Contains(w.get("calls"), "UNEXPECTED") {
		w.t.Fatalf("a call that was not expected:\n%s", w.get("calls"))
	}
	return string(out), err
}

func wantAll(t *testing.T, out string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestLiveNumbersRows(t *testing.T) {
	w := numbersWorld(t)
	out, err := w.numbers("personal")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	head, err := exec.Command("git", "-C", w.repo, "rev-parse", "--short", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	today := time.Now().UTC().Format(time.DateOnly)
	row := func(metric, value string) string {
		return fmt.Sprintf("| Live: %s | %s | %s | `make live-numbers`, live host, 2027-01-04 10:00 to 2027-01-11 09:30 UTC | %s |",
			metric, value, today, strings.TrimSpace(string(head)))
	}
	wantAll(t, out,
		"include Ryan's own account", "include robots", "deleted their data",
		`"games found by catching up" can be too high`, "errors from just before a short period",
		"Prometheus keeps 30 days or up to 850 MB (D133)",
		row("site scrapes answered, of those made", "40000 of 40320"),
		row("requests, without GET /healthz", "at least 900"),
		row("requests answered with a 5xx, without GET /healthz", "at least 3"),
		row("pages answered within 0.25 s (without /healthz and the sign-in callback)", "at least 480 of at least 500 within 0.25 seconds"),
		row("games sent after a finished-game event", "at least 70"),
		row("games in Kafka within 10 s of their event", "at least 60 of at least 70 within 10 seconds"),
		row("games in Kafka within 30 s of their event", "at least 69 of at least 70 within 30 seconds"),
		row("games found by catching up", "at least 0"),
		row("tracker's largest delay, Kafka to Postgres", "1.2345 seconds"),
		row("alarms that fired", "NoBackup, SiteErrors"),
		row("first sign-ins in total", "12"),
		row("accounts at the time of the run", "9"),
		row("players followed at the time of the run", "4"),
		row("games scored (one per player and game)", "321"),
		row("players with at least one scored game", "7"),
		row("hourly outside checks that succeeded, of those completed", "2 of 3"),
	)
	if strings.Contains(out, "no data") {
		t.Errorf("unexpected no data:\n%s", out)
	}
	saved, err := os.ReadFile(filepath.Join(w.repo, "data/live-numbers", today+".md"))
	if err != nil || !strings.HasPrefix(out, string(saved)) {
		t.Errorf("saved file differs from the output (%v):\n%s", err, saved)
	}
	var params struct{ Commands []string }
	if err := json.Unmarshal([]byte(w.get("params.json")), &params); err != nil || len(params.Commands) != 1 {
		t.Fatalf("parameters: %v %q", err, w.get("params.json"))
	}
	wantAll(t, params.Commands[0], "days=30\n", "READ ONLY", `page!="GET /healthz"`,
		`q errors_peak "sum(max_over_time(zugzwang_site_requests_total{page!=\"GET /healthz\",status=~\"5..\"}[${days}d]))"`)
}

func TestLiveNumbersMissingSeries(t *testing.T) {
	w := numbersWorld(t)
	w.set("answer.json", hostAnswer(t, "Success", "errors", "errors_peak", "delay", "sent", "sent_10", "sent_30", "alarms"))
	out, err := w.numbers("personal", "7")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	wantAll(t, out,
		"| Live: requests answered with a 5xx, without GET /healthz | none recorded |", "no data: tracker's largest delay",
		"no data: games sent after a finished-game event", "no data: games in Kafka within 10 s",
		"| Live: alarms that fired | none recorded |")
	for _, not := range []string{"no data: requests answered with a 5xx", "| Live: tracker", "| Live: games in Kafka"} {
		if strings.Contains(out, not) {
			t.Errorf("a row without data: %q:\n%s", not, out)
		}
	}

	// Prometheus without a single sample: nothing from it is claimed.
	w.set("answer.json", hostAnswer(t, "Success", "first", "last", "up_ok", "up_made", "errors", "errors_peak", "alarms"))
	out, err = w.numbers("personal")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	wantAll(t, out, "no data: requests answered with a 5xx", "no data: site scrapes answered", "no data: alarms that fired", "no Prometheus samples in the last 30 days")
}

// The 5xx row takes the larger of the growth and the peak.
func TestLiveNumbersServerErrors(t *testing.T) {
	tests := []struct {
		name    string
		replace map[string]string
		without []string
		want    string
	}{
		{"the growth is larger", nil, nil, "at least 3"},
		{"the peak is larger", map[string]string{"errors_peak": "8"}, nil, "at least 8"},
		{"a new series' only error", map[string]string{"errors": "0", "errors_peak": "1"}, nil, "at least 1"},
		{"only the growth", nil, []string{"errors_peak"}, "at least 3"},
		{"only the peak", nil, []string{"errors"}, "at least 2"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := numbersWorld(t)
			w.set("answer.json", hostAnswerWith(t, "Success", tc.replace, tc.without...))
			out, err := w.numbers("personal")
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			wantAll(t, out, "| Live: requests answered with a 5xx, without GET /healthz | "+tc.want+" |")
		})
	}
}

func TestLiveNumbersWithoutOutsideChecks(t *testing.T) {
	for name, runs := range map[string]string{"no workflow": "", "no runs": "[]"} {
		t.Run(name, func(t *testing.T) {
			w := numbersWorld(t)
			if runs == "" {
				if err := os.Remove(filepath.Join(w.fake, "uptime.json")); err != nil {
					t.Fatal(err)
				}
			} else {
				w.set("uptime.json", runs)
			}
			out, err := w.numbers("personal")
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			wantAll(t, out, "no outside checks found", "| Live: first sign-ins in total | 12 |")
		})
	}
}

func TestLiveNumbersStops(t *testing.T) {
	tests := []struct {
		name    string
		arrange func(w *world)
		want    []string
	}{
		{"no running host", func(w *world) { w.set("instances", "") }, []string{"no running instance is tagged zz-live"}},
		{"the command cannot be sent", func(w *world) { w.set("refuse", "") }, []string{"could not send the command", "port forward"}},
		{"a failed command", func(w *world) { w.set("answer.json", hostAnswer(w.t, "Failed")) },
			[]string{"status Failed", "connection refused", "port forward", "docs/runbook.md"}},
		{"a timeout", func(w *world) { w.set("answer.json", hostAnswer(w.t, "InProgress")) },
			[]string{"no answer within 2 minutes", "status InProgress", "port forward"}},
		{"cut output", func(w *world) {
			w.set("answer.json", `{"Status":"Success","StandardOutputContent":"db 1|1|1|1|1\n"}`)
		}, []string{"incomplete"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := numbersWorld(t)
			tc.arrange(w)
			out, err := w.numbers("personal")
			exit, ok := err.(*exec.ExitError)
			if !ok || exit.ExitCode() != 1 {
				t.Fatalf("err %v, want exit 1:\n%s", err, out)
			}
			wantAll(t, out, tc.want...)
			if _, err := os.Stat(filepath.Join(w.repo, "data")); err == nil {
				t.Error("a file was saved")
			}
		})
	}
}
