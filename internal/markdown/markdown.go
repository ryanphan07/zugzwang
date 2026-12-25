// Package markdown turns the small part of Markdown that docs/findings.md uses
// into HTML: headings, paragraphs, lists, tables, bold, code spans and links.
// Anything else is an error, so a page can never show unconverted markup.
package markdown

import (
	"fmt"
	"html"
	"regexp"
	"strings"
)

var (
	heading = regexp.MustCompile(`^(#{1,3}) (.+)$`)
	bullet  = regexp.MustCompile(`^- (.+)$`)
	ordered = regexp.MustCompile(`^[0-9]+\. (.+)$`)
	divider = regexp.MustCompile(`^\|( *-{3,} *\|)+$`)
	// A number, with an optional interval or error in brackets after it.
	number = regexp.MustCompile(`^[+-]?[0-9][0-9.,]*( [\[(].*)?$`)
	// Block syntax the converter does not know.
	unknown = regexp.MustCompile("^([ \t]|>|```|~~~|#{4}|[*+] |-{3,}|={3,}|\\[[^\\]]*\\]:)")
	// A link, a code span or bold text: the inline syntax the converter knows.
	inline = regexp.MustCompile("`([^`]+)`|\\[([^\\]]+)\\]\\(([^()\\s]+)\\)|\\*\\*([^*]+)\\*\\*")
	// What may not be left in plain text: emphasis, images, references, raw
	// HTML, entities, escapes, a lone backtick, and half a link. Brackets alone
	// are plain text: the intervals use them.
	leftover = regexp.MustCompile("[*_`\\\\]|\\][(\\[]|\\[\\^|~~|<[A-Za-z/!]|&#?[A-Za-z0-9]+;|!$")
)

// ToHTML converts src. link maps each link's target to the address to use.
func ToHTML(src string, link func(string) string) (string, error) {
	c := converter{link: link}
	lines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	for i := 0; i < len(lines); i++ {
		line := strings.TrimRight(lines[i], " ")
		switch {
		case line == "":
			c.end()
		case unknown.MatchString(line):
			c.fail("unknown syntax: %q", line)
		case heading.MatchString(line):
			c.end()
			m := heading.FindStringSubmatch(line)
			tag := fmt.Sprintf("h%d", len(m[1]))
			c.element(tag, "", m[2])
			c.out.WriteByte('\n')
		case bullet.MatchString(line):
			c.item("ul", bullet.FindStringSubmatch(line)[1])
		case ordered.MatchString(line):
			c.item("ol", ordered.FindStringSubmatch(line)[1])
		case strings.HasPrefix(line, "|"):
			c.end()
			end := i
			for end < len(lines) && strings.HasPrefix(lines[end], "|") {
				end++
			}
			c.table(lines[i:end])
			i = end - 1
		case c.list != "":
			c.fail("text directly after a list: %q", line)
		default:
			c.paragraph = append(c.paragraph, line)
		}
		if c.err != nil {
			return "", fmt.Errorf("line %d: %w", i+1, c.err)
		}
	}
	c.end()
	if c.err != nil {
		return "", c.err
	}
	return c.out.String(), nil
}

type converter struct {
	link      func(string) string
	out       strings.Builder
	paragraph []string
	list      string // "ul" or "ol" while one is open
	err       error  // the first one
}

func (c *converter) fail(format string, args ...any) {
	if c.err == nil {
		c.err = fmt.Errorf(format, args...)
	}
}

// end closes the open paragraph or list.
func (c *converter) end() {
	if len(c.paragraph) > 0 {
		c.element("p", "", strings.Join(c.paragraph, " "))
		c.out.WriteByte('\n')
		c.paragraph = nil
	}
	if c.list != "" {
		c.out.WriteString("</" + c.list + ">\n")
		c.list = ""
	}
}

func (c *converter) item(list, text string) {
	if c.list != list {
		c.end()
		c.list = list
		c.out.WriteString("<" + list + ">\n")
	}
	c.element("li", "", text)
	c.out.WriteByte('\n')
}

func (c *converter) element(tag, attributes, text string) {
	c.out.WriteString("<" + tag + attributes + ">")
	c.text(text)
	c.out.WriteString("</" + tag + ">")
}

// table writes a header row, its divider and the rows under it. A column is
// right-aligned if its first row holds a number.
func (c *converter) table(lines []string) {
	if len(lines) < 3 || !divider.MatchString(strings.TrimRight(lines[1], " ")) {
		c.fail("a table needs a header, a divider without colons and a row: %q", lines[0])
		return
	}
	rows := make([][]string, 0, len(lines)-1)
	for i, line := range lines {
		if i == 1 {
			continue
		}
		line = strings.TrimRight(line, " ")
		if len(line) < 2 || !strings.HasSuffix(line, "|") {
			c.fail("table row does not end with |: %q", line)
			return
		}
		cells := strings.Split(line[1:len(line)-1], "|")
		if len(rows) > 0 && len(cells) != len(rows[0]) {
			c.fail("table row has %d cells, the header %d: %q", len(cells), len(rows[0]), line)
			return
		}
		rows = append(rows, cells)
	}
	class := make([]string, len(rows[0]))
	for i, cell := range rows[1] {
		if number.MatchString(strings.TrimSpace(cell)) {
			class[i] = ` class="num"`
		}
	}
	c.out.WriteString("<div class=\"scroll\">\n<table>\n<thead><tr>")
	for i, cell := range rows[0] {
		c.element("th", ` scope="col"`+class[i], strings.TrimSpace(cell))
	}
	c.out.WriteString("</tr></thead>\n<tbody>\n")
	for _, row := range rows[1:] {
		c.out.WriteString("<tr>")
		for i, cell := range row {
			c.element("td", class[i], strings.TrimSpace(cell))
		}
		c.out.WriteString("</tr>\n")
	}
	c.out.WriteString("</tbody>\n</table>\n</div>\n")
}

// text writes one run of inline Markdown, escaped.
func (c *converter) text(s string) {
	at := 0
	for _, m := range inline.FindAllStringSubmatchIndex(s, -1) {
		c.plain(s[at:m[0]])
		at = m[1]
		switch {
		case m[2] >= 0:
			c.out.WriteString("<code>" + html.EscapeString(s[m[2]:m[3]]) + "</code>")
		case m[4] >= 0:
			c.element("a", ` href="`+html.EscapeString(c.link(s[m[6]:m[7]]))+`"`, s[m[4]:m[5]])
		default:
			c.element("strong", "", s[m[8]:m[9]])
		}
	}
	c.plain(s[at:])
}

func (c *converter) plain(s string) {
	if found := leftover.FindString(s); found != "" {
		c.fail("unknown inline syntax %q in %q", found, s)
	}
	c.out.WriteString(html.EscapeString(s))
}
