package web

import (
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"path"
	"regexp"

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

// chartLine is the one line of the document that shows the chart.
var chartLine = regexp.MustCompile(`(?m)^!\[[^\]]*\]\(img/findings\.svg\)$`)

// monthCell is a table cell holding only a month, which a narrow screen would
// otherwise break after its hyphen.
var monthCell = regexp.MustCompile(`(<t[dh][^>]*>)(\d{4}-\d{2})(</t[dh]>)`)

// findingsHTML converts the embedded document. The chart goes into the page
// itself, so it needs no route of its own and no change to the content security
// policy: it uses no style and loads nothing.
func findingsHTML() (template.HTML, error) {
	parts := chartLine.Split(docs.Findings, -1)
	if len(parts) != 2 {
		return "", fmt.Errorf("the document shows the chart %d times, want once", len(parts)-1)
	}
	for i, part := range parts {
		out, err := markdown.ToHTML(part, findingsLink)
		if err != nil {
			return "", err
		}
		parts[i] = monthCell.ReplaceAllString(out, `$1<span class="nowrap">$2</span>$3`)
	}
	// The converter escapes all text, and the document and chart are part of
	// the build.
	return template.HTML(parts[0] + `<figure class="chart">` + "\n" + docs.Chart + "</figure>\n" + parts[1]), nil
}

func (s *site) showFindings(w http.ResponseWriter, r *http.Request) {
	user, err := s.user(r)
	if err != nil {
		s.broken(w, "read session", err)
		return
	}
	s.render(w, http.StatusOK, "findings", page{Title: "Zugzwang findings", SignedIn: user != "", Data: s.findings})
}
