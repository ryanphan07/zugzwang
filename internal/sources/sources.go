// Package sources is the only way this project talks to Chess.com or Lichess:
// one request at a time, an identifying User-Agent, and a 60 s wait after a 429.
package sources

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/ryanphan07/zugzwang/internal/version"
)

const (
	rateLimitWait = 60 * time.Second
	maxAttempts   = 3
)

// ErrRateLimited means every attempt was answered with 429.
var ErrRateLimited = errors.New("rate limited (429) on every attempt")

// StatusError is an unexpected HTTP status, so callers can tell a 5xx from a 4xx.
type StatusError struct {
	URL  string
	Code int
}

func (e *StatusError) Error() string { return fmt.Sprintf("GET %s: status %d", e.URL, e.Code) }

// Client sends requests one at a time. Create it with New.
type Client struct {
	http      *http.Client
	userAgent string
	slot      chan struct{} // holds one token while a request or its body is open
	sleep     func(context.Context, time.Duration) error
	// limited is set by a 429 and cleared once a 60 s wait has finished. Only the
	// slot's holder touches it. A request cancelled mid-wait leaves it set, so the
	// next request waits instead of following the 429 too soon.
	limited bool
}

// New returns a client whose User-Agent names the project and the contact email.
func New(contactEmail string) *Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DisableCompression = true // keep Content-Length equal to the file's size
	t.ResponseHeaderTimeout = time.Minute
	return &Client{
		// No overall timeout: a download streams for minutes. Cancel through the context.
		http:      &http.Client{Transport: t},
		userAgent: fmt.Sprintf("Zugzwang/%s (contact: %s)", version.Version, contactEmail),
		slot:      make(chan struct{}, 1),
		sleep:     sleep,
	}
}

// WithSleep replaces how the client waits after a 429. Tests in other packages
// use it to record the 60 s wait instead of sleeping.
func (c *Client) WithSleep(f func(context.Context, time.Duration) error) *Client {
	c.sleep = f
	return c
}

// Get returns a 200 response. The caller must close the body, which frees the
// client for the next request.
func (c *Client) Get(ctx context.Context, url string) (*http.Response, error) {
	return c.do(ctx, url, nil, http.StatusOK)
}

// GetAccept is Get with an Accept header, for APIs that serve several formats.
func (c *Client) GetAccept(ctx context.Context, url, accept string) (*http.Response, error) {
	return c.do(ctx, url, http.Header{"Accept": {accept}}, http.StatusOK)
}

// GetAuthorized is GetAccept with a player's OAuth token, for a request that
// Lichess serves faster to a signed-in caller. No error holds the token: they
// name the URL and the status only, and net/http leaves an Authorization value
// out of its own.
func (c *Client) GetAuthorized(ctx context.Context, url, accept, token string) (*http.Response, error) {
	return c.do(ctx, url, http.Header{"Accept": {accept}, "Authorization": {"Bearer " + token}}, http.StatusOK)
}

// GetRange returns bytes [start, end] of url (both inclusive) as a 206 response.
// A server that ignores the range and answers 200 is refused, so a range request
// can never turn into a full download. The caller must close the body.
func (c *Client) GetRange(ctx context.Context, url string, start, end int64) (*http.Response, error) {
	if start < 0 || end < start {
		return nil, fmt.Errorf("invalid range %d-%d", start, end)
	}
	return c.do(ctx, url, http.Header{"Range": {fmt.Sprintf("bytes=%d-%d", start, end)}}, http.StatusPartialContent)
}

func (c *Client) do(ctx context.Context, url string, hdr http.Header, want int) (*http.Response, error) {
	select {
	case c.slot <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	resp, err := c.get(ctx, url, hdr, want)
	return c.hold(resp, err)
}

// hold keeps the slot until the response body is closed, or frees it on an error.
func (c *Client) hold(resp *http.Response, err error) (*http.Response, error) {
	if err != nil {
		<-c.slot
		return nil, err
	}
	resp.Body = &releasingBody{ReadCloser: resp.Body, release: func() { <-c.slot }}
	return resp, nil
}

// wait sleeps 60 s if the last response was a 429 nobody has waited out yet.
func (c *Client) wait(ctx context.Context) error {
	if !c.limited {
		return nil
	}
	if err := c.sleep(ctx, rateLimitWait); err != nil {
		return err
	}
	c.limited = false
	return nil
}

// RoundTrip makes Client an http.RoundTripper, so golang.org/x/oauth2 and the
// account calls (D79) share the one slot, the User-Agent and the 429 pause with
// the imports. It sends req once: a 429 goes back to the caller, because a
// person is waiting on the page, and the next request waits the 60 s. The slot
// is held until the response body is closed.
func (c *Client) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx := req.Context()
	select {
	case c.slot <- struct{}{}:
	case <-ctx.Done():
		closeBody(req)
		return nil, ctx.Err()
	}
	if err := c.wait(ctx); err != nil {
		closeBody(req)
		return c.hold(nil, err)
	}
	out := req.Clone(ctx) // a RoundTripper must not change the caller's request
	out.Header.Set("User-Agent", c.userAgent)
	resp, err := c.http.Transport.RoundTrip(out)
	if err == nil && resp.StatusCode == http.StatusTooManyRequests {
		c.limited = true
	}
	return c.hold(resp, err)
}

// Stream is RoundTrip for a response that stays open for hours, such as
// Lichess's event stream. The request is sent in the one slot, after any 429
// pause, and the slot is freed as soon as the headers are in, so reading the
// stream holds up no other request. The caller must close the body.
func (c *Client) Stream(req *http.Request) (*http.Response, error) {
	resp, err := c.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	resp.Body.(*releasingBody).free() // hold, above, always returns this type
	return resp, nil
}

// closeBody honours the RoundTripper contract: the body is closed even on errors.
func closeBody(req *http.Request) {
	if req.Body != nil {
		req.Body.Close()
	}
}

func (c *Client) get(ctx context.Context, url string, hdr http.Header, want int) (*http.Response, error) {
	if err := c.wait(ctx); err != nil {
		return nil, err
	}
	for attempt := 1; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return nil, err
		}
		for k, v := range hdr {
			req.Header[k] = v
		}
		req.Header.Set("User-Agent", c.userAgent)
		resp, err := c.http.Do(req)
		if err != nil {
			return nil, err
		}
		switch resp.StatusCode {
		case want:
			return resp, nil
		case http.StatusTooManyRequests:
			resp.Body.Close()
			// Wait even after the last attempt, so a rerun cannot follow too soon.
			c.limited = true
			if err := c.wait(ctx); err != nil {
				return nil, err
			}
			if attempt == maxAttempts {
				return nil, ErrRateLimited
			}
		default:
			resp.Body.Close()
			return nil, &StatusError{URL: url, Code: resp.StatusCode}
		}
	}
}

type releasingBody struct {
	io.ReadCloser
	once    sync.Once
	release func()
}

func (b *releasingBody) Close() error {
	err := b.ReadCloser.Close()
	b.free()
	return err
}

// free releases the slot, once.
func (b *releasingBody) free() { b.once.Do(b.release) }

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
