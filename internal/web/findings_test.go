package web

import (
	"html"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/ryanphan07/zugzwang/docs"
)

// publicSite has no database, so a 200 here needs no sign-in. A document the
// converter does not fully know fails in New, and so here.
func TestFindingsPage(t *testing.T) {
	h, _ := publicSite(t, nil)
	resp := ask(h, "/findings", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/findings = %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	page := string(body)

	headings := 0
	for line := range strings.Lines(docs.Findings) {
		if !strings.HasPrefix(line, "#") {
			continue
		}
		headings++
		title := strings.TrimSpace(strings.TrimLeft(line, "#"))
		if !strings.Contains(page, ">"+html.EscapeString(title)+"</h") {
			t.Errorf("the page lacks the heading %q", title)
		}
	}
	if headings == 0 {
		t.Error("found no headings in the document")
	}
	if !strings.Contains(page, `<figure class="chart">`+"\n"+docs.Chart) {
		t.Error("the page lacks the chart")
	}
	if !strings.Contains(page, "<footer><span>Zugzwang is not affiliated with Chess.com or Lichess.</span>") {
		t.Error("the page lacks the footer's not-affiliated line")
	}
	if strings.Contains(page, `href="analysis-plan.md`) || strings.Contains(page, `href="../`) {
		t.Error("the page has a relative link, which the site cannot serve")
	}
}

func TestPagesLinkToFindings(t *testing.T) {
	h, _ := publicSite(t, nil)
	for _, path := range []string{"/", "/about"} {
		body, err := io.ReadAll(ask(h, path, nil).Body)
		if err != nil {
			t.Fatal(err)
		}
		// Once in the page's text and once in the footer.
		if n := strings.Count(string(body), `href="/findings"`); n != 2 {
			t.Errorf("%s links to /findings %d times, want 2", path, n)
		}
	}
}

func TestFindingsLink(t *testing.T) {
	for in, want := range map[string]string{
		"analysis-plan.md":          repository + "docs/analysis-plan.md",
		"../METRICS.md":             repository + "METRICS.md",
		"../METRICS.md#research":    repository + "METRICS.md#research",
		"https://lichess.org/about": "https://lichess.org/about",
		"#results":                  "#results",
	} {
		if got := findingsLink(in); got != want {
			t.Errorf("findingsLink(%q) = %q, want %q", in, got, want)
		}
	}
}
