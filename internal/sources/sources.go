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

// Client sends requests one at a time. Create it with New.
type Client struct {
	http      *http.Client
	userAgent string
	slot      chan struct{} // holds one token while a request or its body is open
	sleep     func(context.Context, time.Duration) error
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
	if err != nil {
		<-c.slot
		return nil, err
	}
	resp.Body = &releasingBody{ReadCloser: resp.Body, release: func() { <-c.slot }}
	return resp, nil
}

func (c *Client) get(ctx context.Context, url string, hdr http.Header, want int) (*http.Response, error) {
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
			if err := c.sleep(ctx, rateLimitWait); err != nil {
				return nil, err
			}
			if attempt == maxAttempts {
				return nil, ErrRateLimited
			}
		default:
			resp.Body.Close()
			return nil, fmt.Errorf("GET %s: status %d", url, resp.StatusCode)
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
	b.once.Do(b.release)
	return err
}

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
