package sources

import (
	"context"
	"errors"
	"net/http"
)

// ErrNotModified means the server answered 304: the resource still has the ETag
// that was sent.
var ErrNotModified = errors.New("not modified (304)")

// GetIfChanged is Get with If-None-Match, so an unchanged resource costs a 304
// and not a download. An empty etag asks unconditionally. It goes through do, so
// the one request slot, the User-Agent and the 429 pause are Get's.
func (c *Client) GetIfChanged(ctx context.Context, url, etag string) (*http.Response, error) {
	var hdr http.Header
	if etag != "" {
		hdr = http.Header{"If-None-Match": {etag}}
	}
	resp, err := c.do(ctx, url, hdr, http.StatusOK)
	var status *StatusError
	if errors.As(err, &status) && status.Code == http.StatusNotModified {
		return nil, ErrNotModified
	}
	return resp, err
}
