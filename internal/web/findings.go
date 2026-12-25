package web

import (
	"html/template"
	"net/http"
	"net/url"
	"path"

	"github.com/ryanphan07/zugzwang/docs"
	"github.com/ryanphan07/zugzwang/internal/markdown"
)

// repository is where a link from the findings to another file of this
// repository leads: the site serves only the findings themselves.
const repository = "https://github.com/ryanphan07/zugzwang/blob/main/"

// findingsLink turns a target written relative to docs/ into an address.
func findingsLink(target string) string {
	u, err := url.Parse(target)
	if err != nil || u.IsAbs() || u.Path == "" {
		return target
	}
	to := repository + path.Join("docs", u.Path)
	if u.Fragment != "" {
		to += "#" + u.EscapedFragment()
	}
	return to
}

// findingsHTML converts the embedded document.
func findingsHTML() (template.HTML, error) {
	out, err := markdown.ToHTML(docs.Findings, findingsLink)
	// The converter escapes all text, and the document is part of the build.
	return template.HTML(out), err
}

func (s *site) showFindings(w http.ResponseWriter, r *http.Request) {
	user, err := s.user(r)
	if err != nil {
		s.broken(w, "read session", err)
		return
	}
	s.render(w, http.StatusOK, "findings", page{Title: "Zugzwang findings", SignedIn: user != "", Data: s.findings})
}
