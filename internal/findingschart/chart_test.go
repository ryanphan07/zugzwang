package findingschart

import (
	"encoding/xml"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	_ "github.com/ryanphan07/zugzwang/internal/testflag"
)

func file(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile("../../" + path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestCommittedPictureMatchesTheNumbers(t *testing.T) {
	want, err := Render(file(t, "METRICS.md"), file(t, "docs/findings.md"))
	if err != nil {
		t.Fatal(err)
	}
	if file(t, "docs/img/findings.svg") != want {
		t.Fatal("docs/img/findings.svg is out of date: run go run ./cmd/findingschart")
	}
}

func TestPictureIsSmallAndSelfContained(t *testing.T) {
	svg := file(t, "docs/img/findings.svg")
	if len(svg) >= 30_000 {
		t.Errorf("the picture is %d bytes, want under 30 KB", len(svg))
	}
	// The namespace is a name that nothing fetches.
	rest := strings.Replace(svg, `xmlns="http://www.w3.org/2000/svg"`, "", 1)
	for _, banned := range []string{"<script", "<style", " style=", "href", "url(", "http:", "https:", "@import"} {
		if strings.Contains(rest, banned) {
			t.Errorf("the picture contains %q", banned)
		}
	}
	d := xml.NewDecoder(strings.NewReader(svg))
	for {
		if _, err := d.Token(); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
	}
}

const floorLine = "be at least 0.01 of a game's score (the floor)"

func rows(h1 string) string {
	var b strings.Builder
	for _, month := range []string{"Discovery 2026-10", "Holdout 2026-11"} {
		b.WriteString("| " + month + ": H1 | " + h1 + " | x |\n")
		b.WriteString("| " + month + ": H2 | estimate -0.002; 95% CI [-0.003, -0.001]; se 1 | x |\n")
	}
	return b.String()
}

func TestRender(t *testing.T) {
	good := rows("estimate -9.5E-4; 95% CI [-0.0012, -0.0007]; se 1")
	svg, err := Render(good, floorLine)
	if err != nil {
		t.Fatal(err)
	}
	// -9.5E-4 a game is -0.095 points per 100: 360 units cover -1.2 to 0.2.
	if !strings.Contains(svg, `<circle cx="304.1"`) {
		t.Error("the first dot is not where its estimate puts it")
	}

	for name, in := range map[string]struct{ metrics, findings string }{
		"no floor":         {good, "no floor here"},
		"missing row":      {"", floorLine},
		"repeated row":     {good + good, floorLine},
		"unreadable":       {rows("estimate -; 95% CI [-0.0012, -0.0007]; se 1"), floorLine},
		"past the floor":   {rows("estimate -0.011; 95% CI [-0.012, -0.0105]; se 1"), floorLine},
		"interval above 0": {rows("estimate -0.0001; 95% CI [-0.0003, 0.0001]; se 1"), floorLine},
	} {
		if _, err := Render(in.metrics, in.findings); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}
