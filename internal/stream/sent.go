package stream

import (
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/ryanphan07/zugzwang/internal/features"
)

// Sent reads a record of the topic for a caller that only looks: whose it is and
// the row it carries. It reports false for a record the tracker would reject as
// unreadable.
func Sent(r *kgo.Record) (userID, site string, row features.Row, ok bool) {
	m, reason := decode(r)
	if reason != "" {
		return "", "", features.Row{}, false
	}
	return m.UserID, m.Site, *m.Row, true
}
