package web

import (
	"net/http"
	"strings"
	"testing"
)

// The first page is what a stranger reads before trusting the site with a
// sign-in, so its texts are checked word for word.
const (
	signInLink  = `href="/auth/login">Sign in with Lichess</a>`
	profileLink = `href="/profile">Open your profile</a>`
	sessionLink = `href="/session">Open this session</a>`
)

var signedOutTexts = []string{
	"<h1>How do you score after a loss?</h1>",
	"Sign in with Lichess and see your results next to what your ratings predicted: after losing streaks, after quick rematches, and during tonight's session.",
	signInLink,
	"Free. No password: you sign in on lichess.org.",
	`No Lichess account? <a href="/example">See an example</a>`,
	"<h2>Example</h2>",
	"0 from 3 games. Your ratings predicted 1.49.",
	"Three losses in a row feel like tilt. The page also shows how often such a run happens by chance.",
	"<h2>What happens when you sign in</h2>",
	"<li>Lichess asks if Zugzwang may read your incoming challenges. That is the smallest permission that lets it notice when a game ends. It cannot play or change anything for you.</li>",
	"<li>Your rated games are imported. With many games this can take several minutes, and you can close the page.</li>",
	"<li>Only you can see your profile. One button deletes your data and ends the access.</li>",
	`<a href="/about">How the numbers work</a>`,
}

func TestHomePageSignedOut(t *testing.T) {
	w := newWorld(t, "")
	resp, err := w.browser.Get(w.url + "/")
	status, page := w.body(resp, err) // also checks the affiliation line
	if status != http.StatusOK {
		t.Fatalf("home = %d", status)
	}
	for _, want := range signedOutTexts {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	for _, unwanted := range []string{profileLink, sessionLink} {
		if strings.Contains(page, unwanted) {
			t.Errorf("the page contains %q", unwanted)
		}
	}
	button := strings.Index(page, signInLink)
	for _, later := range []string{"<h2>Example</h2>", "<ul>"} {
		if i := strings.Index(page, later); button < 0 || i < button {
			t.Errorf("the sign-in button does not come before %q", later)
		}
	}
	const csp = "default-src 'none'; style-src 'self'; img-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"
	if got := resp.Header.Get("Content-Security-Policy"); got != csp {
		t.Errorf("Content-Security-Policy = %q", got)
	}
	if !strings.Contains(page, `<meta name="viewport" content="width=device-width, initial-scale=1">`) {
		t.Error("the page has no viewport tag")
	}
	// No script, no inline style, and nothing loaded from or linked to another site.
	// The preview picture's tag is the one full address, and it is the site's own.
	rest := strings.Replace(page, `<meta property="og:image" content="`+w.url+`/static/preview.png">`, "", 1)
	for _, unwanted := range []string{"<script", "<style", "style=", `="http://`, `="https://`, `="//`} {
		if strings.Contains(rest, unwanted) {
			t.Errorf("the page contains %q", unwanted)
		}
	}
}

func TestHomePageSignedIn(t *testing.T) {
	w := newWorld(t, "")
	w.get("/auth/login")
	w.profile()
	status, page := w.get("/")
	if status != http.StatusOK {
		t.Fatalf("home = %d", status)
	}
	for _, want := range []string{"<h1>How do you score after a loss?</h1>", profileLink, sessionLink} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	for _, unwanted := range []string{"Sign in with Lichess", "Example", "What happens when you sign in"} {
		if strings.Contains(page, unwanted) {
			t.Errorf("the page contains %q", unwanted)
		}
	}
}

func TestProfileLinksToSession(t *testing.T) {
	w := newWorld(t, "")
	w.get("/auth/login")
	const want = `The range is a 95% interval.</p>
<p>Playing now? <a href="/session">Follow this session</a></p>`
	if page := w.profile(); !strings.Contains(page, want) {
		t.Error("the profile lacks the link to the session page under its first paragraph")
	}
}
