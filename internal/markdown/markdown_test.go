package markdown

import (
	"strings"
	"testing"
)

func same(target string) string { return target }

func TestToHTML(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"headings", "# One\n## Two\n### Three", "<h1>One</h1>\n<h2>Two</h2>\n<h3>Three</h3>\n"},
		{"paragraph lines join", "a <1 & b\nc\n\nd", "<p>a &lt;1 &amp; b c</p>\n<p>d</p>\n"},
		{"inline", "**bold `x_y`** and [a `b`](c.md?d&e)", "<p><strong>bold <code>x_y</code></strong> and <a href=\"c.md?d&amp;e\">a <code>b</code></a></p>\n"},
		{"list after a paragraph", "text:\n- one\n- two\n\n1. three", "<p>text:</p>\n<ul>\n<li>one</li>\n<li>two</li>\n</ul>\n<ol>\n<li>three</li>\n</ol>\n"},
		{"table", "| name | value |\n| --- | --- |\n| 2026-10 | -0.5 [-1, 0] |", "<div class=\"scroll\">\n<table>\n" +
			"<thead><tr><th scope=\"col\">name</th><th scope=\"col\" class=\"num\">value</th></tr></thead>\n<tbody>\n" +
			"<tr><td>2026-10</td><td class=\"num\">-0.5 [-1, 0]</td></tr>\n</tbody>\n</table>\n</div>\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ToHTML(tt.in, same)
			if err != nil || got != tt.want {
				t.Errorf("ToHTML(%q) = %q, %v; want %q", tt.in, got, err, tt.want)
			}
		})
	}
}

func TestToHTMLRefusesWhatItDoesNotKnow(t *testing.T) {
	for _, in := range []string{
		"```\ncode\n```", "> quote", "#### deep", "---", "* star list", "  indented", "- a\n  - nested",
		"- a\nrunning on", "an *emphasis*", "an _emphasis_", "~~struck~~", "![image](a.png)", "a <br> tag",
		"<!-- comment -->", "a &amp; entity", `an \* escape`, "[reference][1]", "[1]: a.md", "one ` backtick",
		"**open", "Title\n===", "| no divider |\n| row |", "| a |\n| :--- |\n| b |", "| a |\n| --- |\n| b | c |",
		"| a |\n| --- |\n| b", "[spaced](a b)",
	} {
		if got, err := ToHTML(in, same); err == nil {
			t.Errorf("ToHTML(%q) = %q, want an error", in, got)
		} else if strings.TrimSpace(err.Error()) == "" {
			t.Errorf("ToHTML(%q): empty error", in)
		}
	}
}
