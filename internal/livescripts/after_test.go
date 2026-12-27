package livescripts

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const runbookSection = "The check after a deploy failed"

// afterApply runs live-after-apply.sh beside a fake live-check.sh, with fake
// terraform and curl. /healthz answers ok from the call numbered healthyFrom on.
func afterApply(t *testing.T, outputs string, healthyFrom, checkExit int, wait string) (summary, calls string, err error) {
	t.Helper()
	dir := t.TempDir()
	w := &world{t: t, repo: dir, fake: filepath.Join(dir, "fake")}
	script, err := os.ReadFile("../../scripts/live-after-apply.sh")
	if err != nil {
		t.Fatal(err)
	}
	w.write(filepath.Join(dir, "scripts/live-after-apply.sh"), string(script))
	w.write(filepath.Join(dir, "scripts/live-check.sh"), `#!/usr/bin/env bash
echo "live-check $*" >>"$FAKE/calls"
echo "PASS  from the fake check"
exit `+strconv.Itoa(checkExit)+"\n")
	w.set("bin/terraform", `#!/usr/bin/env bash
echo "terraform $*" >>"$FAKE/calls"
cat "$FAKE/outputs"
`)
	w.set("bin/curl", `#!/usr/bin/env bash
echo "curl ${@: -1}" >>"$FAKE/calls"
[ "$(grep -c '^curl ' "$FAKE/calls")" -ge `+strconv.Itoa(healthyFrom)+` ] || exit 7
echo ok
`)
	w.set("outputs", outputs)

	cmd := exec.Command("bash", "scripts/live-after-apply.sh", wait, "0")
	cmd.Dir = dir
	cmd.Env = append(w.env(), "GITHUB_STEP_SUMMARY="+filepath.Join(w.fake, "summary"))
	out, err := cmd.CombinedOutput()
	if strings.Contains(string(out), "a-sensitive-value") {
		t.Errorf("another output was printed:\n%s", out)
	}
	return w.get("summary"), w.get("calls"), err
}

func TestLiveAfterApply(t *testing.T) {
	const on = `{"live_site_url":{"value":"https://d1.example.net"},"other":{"value":"a-sensitive-value"}}`
	tests := []struct {
		name                   string
		outputs                string
		healthyFrom, checkExit int
		wait                   string
		fails, checked         bool
		want                   []string
	}{
		{name: "switched off", outputs: `{"other":{"value":"a-sensitive-value"}}`, healthyFrom: 1, wait: "60"},
		{name: "answers at once", outputs: on, healthyFrom: 1, wait: "60", checked: true,
			want: []string{"https://d1.example.net", "PASS  from the fake check"}},
		{name: "answers later", outputs: on, healthyFrom: 4, wait: "60", checked: true,
			want: []string{"https://d1.example.net"}},
		{name: "never answers", outputs: on, healthyFrom: 1 << 30, wait: "0", fails: true,
			want: []string{"https://d1.example.net", "did not answer", runbookSection}},
		{name: "the check fails", outputs: on, healthyFrom: 1, checkExit: 1, wait: "60", fails: true, checked: true,
			want: []string{"https://d1.example.net", "found problems", runbookSection}},
		{name: "unreadable outputs", outputs: "no json", healthyFrom: 1, wait: "60", fails: true,
			want: []string{runbookSection}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			summary, calls, err := afterApply(t, tc.outputs, tc.healthyFrom, tc.checkExit, tc.wait)
			if (err != nil) != tc.fails {
				t.Fatalf("err %v, want failure %v\n%s", err, tc.fails, summary)
			}
			if got := strings.Contains(calls, "live-check https://d1.example.net\n"); got != tc.checked {
				t.Errorf("live-check ran: %v, want %v\n%s", got, tc.checked, calls)
			}
			for _, want := range tc.want {
				if !strings.Contains(summary, want) {
					t.Errorf("summary lacks %q:\n%s", want, summary)
				}
			}
			if len(tc.want) == 0 && (summary != "" || strings.Contains(calls, "curl")) {
				t.Errorf("switched off, but summary %q and calls:\n%s", summary, calls)
			}
		})
	}
}

// The step is in the apply job, after the apply, and the section it names exists.
func TestLiveAfterApplyIsWired(t *testing.T) {
	workflow, err := os.ReadFile("../../.github/workflows/terraform.yml")
	if err != nil {
		t.Fatal(err)
	}
	_, after, found := strings.Cut(string(workflow), "terraform apply -no-color tfplan\n")
	if !found || !strings.Contains(after, "run: bash ../../scripts/live-after-apply.sh\n") {
		t.Error("terraform.yml does not run live-after-apply.sh after the apply")
	}
	runbook, err := os.ReadFile("../../docs/runbook.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(runbook), "\n## "+runbookSection+"\n") {
		t.Errorf("docs/runbook.md has no section %q", runbookSection)
	}
}
