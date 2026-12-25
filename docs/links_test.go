package docs

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode"
)

var (
	link   = regexp.MustCompile(`\]\(([^()\s]+)\)`)
	scheme = regexp.MustCompile(`^[a-z][a-z0-9+.-]*:`)
)

// anchor is the fragment GitHub gives a heading.
func anchor(heading string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(heading)) {
		switch {
		case r == ' ':
			b.WriteByte('-')
		case r == '-' || r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Every link in README.md that points into the repository leads to a file that
// exists and, if it names a heading, to a heading that file has.
func TestReadmeLinks(t *testing.T) {
	readme, err := os.ReadFile("../README.md")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, m := range link.FindAllStringSubmatch(string(readme), -1) {
		if scheme.MatchString(m[1]) {
			continue
		}
		checked++
		file, fragment, _ := strings.Cut(m[1], "#")
		if file == "" {
			file = "README.md"
		}
		path := filepath.Join("..", file)
		if _, err := os.Stat(path); err != nil {
			t.Errorf("README.md links to %s: %v", m[1], err)
			continue
		}
		if fragment == "" {
			continue
		}
		text, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for line := range strings.Lines(string(text)) {
			if strings.HasPrefix(line, "#") && anchor(strings.TrimLeft(line, "#")) == fragment {
				found = true
			}
		}
		if !found {
			t.Errorf("README.md links to %s: %s has no such heading", m[1], file)
		}
	}
	if checked == 0 {
		t.Error("found no links into the repository")
	}
}
