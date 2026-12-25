package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// A process that was killed is not alive, even before it is collected.
func TestAliveSeesAKilledProcess(t *testing.T) {
	cmd := exec.Command("sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	running := alive(cmd.Process.Pid)
	if !running() {
		t.Error("a running process is not alive")
	}
	cmd.Process.Kill()
	for running() { // a zombie until Wait; the test times out if it stays alive
	}
	cmd.Wait()
}

// The script's .env step, in a copy of the repository that holds only the script.
func TestPlayCheckScriptPreparesEnv(t *testing.T) {
	script, err := os.ReadFile("../../scripts/play-check.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, env, answer string
		ok                bool
		created           []string
	}{
		{"no email", "ZZ_CONTACT_EMAIL=you@example.com\n", "y\n", false, nil},
		{"refused", "ZZ_CONTACT_EMAIL=dev@zugzwang.test\n", "n\n", false, nil},
		{"both created", "ZZ_CONTACT_EMAIL=dev@zugzwang.test\nZZ_PLAYER_SALT=change-me\nZZ_TOKEN_KEY=\n", "y\n", true, []string{"ZZ_TOKEN_KEY", "ZZ_PLAYER_SALT"}},
		{"both there", "ZZ_CONTACT_EMAIL=dev@zugzwang.test\nexport ZZ_PLAYER_SALT=\"mine\"\nZZ_TOKEN_KEY=mine\n", "", true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.Mkdir(filepath.Join(dir, "scripts"), 0o755); err != nil {
				t.Fatal(err)
			}
			for path, data := range map[string][]byte{"scripts/play-check.sh": script, ".env": []byte(tc.env)} {
				if err := os.WriteFile(filepath.Join(dir, path), data, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command("bash", filepath.Join(dir, "scripts/play-check.sh"), "--env-only")
			cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
			cmd.Stdin = strings.NewReader(tc.answer)
			out, err := cmd.CombinedOutput()
			if (err == nil) != tc.ok {
				t.Fatalf("error = %v:\n%s", err, out)
			}
			after, err := os.ReadFile(filepath.Join(dir, ".env"))
			if err != nil {
				t.Fatal(err)
			}
			if len(tc.created) == 0 && string(after) != tc.env {
				t.Error(".env changed")
			}
			for _, key := range tc.created {
				found := regexp.MustCompile(`(?m)^`+key+`=(.*)$`).FindAllStringSubmatch(string(after), -1)
				if len(found) != 1 || len(found[0][1]) != 44 { // 32 bytes of base64
					t.Errorf("%s was not written once with 32 random bytes", key)
				} else if strings.Contains(string(out), found[0][1]) {
					t.Errorf("%s was printed", key)
				}
			}
		})
	}
}
