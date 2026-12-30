package web

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

const invented = "This player is invented. The numbers show what the pages look like and are not a result."

func text(t *testing.T, resp *http.Response) string {
	t.Helper()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func checkExample(t *testing.T, page string) {
	t.Helper()
	for _, want := range []string{
		invented, lostRun, "0 from 3 games. Your ratings predicted 1.49.", affiliation,
		"<h3>Blitz ", "3 or more losses", "These numbers can hide a real drop",
		`href="/auth/login"`, `href="/findings"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	for _, unwanted := range []string{"<form", "<button", "Bullet", "http-equiv"} {
		if strings.Contains(page, unwanted) {
			t.Errorf("the page contains %q", unwanted)
		}
	}
}

// publicSite has no store, so this also shows that a signed-out visitor's page
// reads no database.
func TestExampleSignedOut(t *testing.T) {
	h, lichess := publicSite(t, nil)
	resp := ask(h, "/example", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("example = %d", resp.StatusCode)
	}
	checkExample(t, text(t, resp))
	if n := lichess.Load(); n != 0 {
		t.Errorf("the example called Lichess %d times", n)
	}
}

func TestExampleSignedIn(t *testing.T) {
	w := newWorld(t, "")
	w.get("/auth/login")
	w.profile()
	status, page := w.get("/example")
	if status != http.StatusOK {
		t.Fatalf("example = %d", status)
	}
	// The navigation is the signed-in one; the rest is everyone's.
	if !strings.Contains(page, `href="/profile"`) || strings.Contains(page, me) {
		t.Errorf("signed-in example:\n%s", page)
	}
	checkExample(t, page)
}

// The example has its own template, so the sentences it shares with the two
// signed-in pages are kept equal here.
func TestExampleSaysWhatThePagesSay(t *testing.T) {
	read := func(name string) string {
		data, err := files.ReadFile("templates/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	example := read("example.html")
	for name, starts := range map[string][]string{
		"session.html": {"{{if ge .LosingRun 2}}<p>You have lost"},
		"profile.html": {"<thead>", "{{range .Rows}}", "{{with .Note}}", "<p>Signed in as"},
	} {
		lines := strings.Split(read(name), "\n")
		for _, start := range starts {
			found := false
			for _, line := range lines {
				if !strings.HasPrefix(line, start) {
					continue
				}
				found = true
				switch start {
				case "{{if ge .LosingRun 2}}<p>You have lost":
					line = strings.TrimSuffix(strings.TrimPrefix(line, "{{if ge .LosingRun 2}}"), "{{end}}")
				case "<p>Signed in as": // the example has nobody signed in
					line = line[strings.Index(line, "Each number is"):]
				}
				if !strings.Contains(example, line) {
					t.Errorf("example.html lacks this line of %s: %q", name, line)
				}
			}
			if !found {
				t.Errorf("%s has no line starting %q", name, start)
			}
		}
	}
}

func TestLinkPreview(t *testing.T) {
	h, _ := publicSite(t, nil)
	for _, path := range []string{"/", "/about", "/findings", "/example", "/nothing-here"} {
		page := text(t, ask(h, path, nil))
		for _, want := range []string{
			`<meta name="description" content="`,
			`<meta property="og:title" content="`,
			`<meta property="og:description" content="`,
			`<meta property="og:type" content="website">`,
			`<meta property="og:image" content="https://site.test/static/preview.png">`,
			`<meta name="twitter:card" content="summary_large_image">`,
			`<link rel="icon" href="/static/favicon.svg" type="image/svg+xml">`,
		} {
			if !strings.Contains(page, want) {
				t.Errorf("%s lacks %q", path, want)
			}
		}
	}
	for path, kind := range map[string]string{"/static/preview.png": "image/png", "/static/favicon.svg": "image/svg+xml"} {
		resp := ask(h, path, nil)
		if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != kind {
			t.Errorf("%s = %d %q, want 200 %q", path, resp.StatusCode, resp.Header.Get("Content-Type"), kind)
		}
		if n := len(text(t, resp)); n >= 300_000 {
			t.Errorf("%s is %d bytes", path, n)
		}
	}
}

func TestFindingsMonthsDoNotWrap(t *testing.T) {
	h, _ := publicSite(t, nil)
	if page := text(t, ask(h, "/findings", nil)); !strings.Contains(page, `<td><span class="nowrap">2026-10</span></td>`) {
		t.Error("a month in the findings' tables may break over two lines")
	}
}
