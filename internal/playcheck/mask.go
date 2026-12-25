package playcheck

import (
	"regexp"
	"strings"
)

var secrets = []struct {
	re   *regexp.Regexp
	with string
}{
	{regexp.MustCompile(`(?i)bearer\s+[^\s"']+`), "Bearer <token>"},
	{regexp.MustCompile(`\bli[a-z]_[A-Za-z0-9_-]+`), "<token>"},
	{regexp.MustCompile(`\b(game|game_id|id)=[A-Za-z0-9]{8,12}\b`), "$1=<game>"},
	{regexp.MustCompile(`/game/export/[A-Za-z0-9]+`), "/game/export/<game>"},
	{regexp.MustCompile(`lichess\.org/[A-Za-z0-9]{8,12}\b`), "lichess.org/<game>"},
	{regexp.MustCompile(`/api/games/user/[^?\s"']+`), "/api/games/user/<player>"},
	{regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`), "<email>"},
}

// Mask removes from a log line anything that could be a token, a game ID, an
// email address or one of the names.
func Mask(line string, names ...string) string {
	for _, s := range secrets {
		line = s.re.ReplaceAllString(line, s.with)
	}
	for _, n := range names {
		if strings.TrimSpace(n) != "" {
			line = regexp.MustCompile(`(?i)`+regexp.QuoteMeta(n)).ReplaceAllString(line, "<player>")
		}
	}
	return line
}

// Tail is the last 20 lines of a log, masked.
func Tail(log []byte, names ...string) []string {
	lines := strings.Split(strings.TrimRight(string(log), "\n"), "\n")
	lines = lines[max(0, len(lines)-20):]
	for i := range lines {
		lines[i] = Mask(lines[i], names...)
	}
	return lines
}
