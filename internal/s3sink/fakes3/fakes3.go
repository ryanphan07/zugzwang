// Package fakes3 is an in-memory S3 for tests: path-style PutObject,
// GetObject, ListObjectsV2 (paged) and DeleteObject on one bucket. It never reaches AWS.
package fakes3

import (
	"bufio"
	"crypto/sha256"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// Server records objects by key.
type Server struct {
	URL    string
	Bucket string
	// PageSize caps keys per list page, so tests exercise continuation tokens.
	PageSize int

	mu      sync.Mutex
	objects map[string][]byte
	puts    []string // keys in the order they were put
	deletes int
}

// New starts a fake for bucket; it stops when the test ends.
func New(t testing.TB, bucket string) *Server {
	s := &Server{Bucket: bucket, PageSize: 1000, objects: map[string][]byte{}}
	ts := httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(ts.Close)
	s.URL = ts.URL
	return s
}

// Seed stores an object directly, as if an earlier run had written it.
func (s *Server) Seed(key string, body []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.objects[key] = body
}

// Object returns a stored object's body.
func (s *Server) Object(key string) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.objects[key]
	return b, ok
}

// Keys returns every stored key, sorted.
func (s *Server) Keys() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	keys := make([]string, 0, len(s.objects))
	for k := range s.objects {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// PutOrder returns the keys in upload order.
func (s *Server) PutOrder() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.puts...)
}

// Deletes counts DeleteObject calls.
func (s *Server) Deletes() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.deletes
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	bucket, key, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if bucket != s.Bucket {
		http.Error(w, "NoSuchBucket", http.StatusNotFound)
		return
	}
	switch {
	case r.Method == http.MethodPut && key != "" && r.URL.Query().Get("uploadId") == "":
		body, err := readBody(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		sum := sha256.Sum256(body)
		got := base64.StdEncoding.EncodeToString(sum[:])
		if sent := r.Header.Get("x-amz-checksum-sha256"); sent != "" {
			if sent != got {
				http.Error(w, "BadDigest", http.StatusBadRequest)
				return
			}
			w.Header().Set("x-amz-checksum-sha256", got)
		}
		s.mu.Lock()
		s.objects[key] = body
		s.puts = append(s.puts, key)
		s.mu.Unlock()
		w.Header().Set("ETag", `"fake"`)
	case r.Method == http.MethodGet && key != "":
		body, ok := s.Object(key)
		if !ok {
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `<Error><Code>NoSuchKey</Code><Message>The specified key does not exist.</Message></Error>`)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		_, _ = w.Write(body)
	case r.Method == http.MethodDelete && key != "":
		s.mu.Lock()
		delete(s.objects, key)
		s.deletes++
		s.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodGet && key == "" && r.URL.Query().Get("list-type") == "2":
		s.list(w, r)
	default:
		http.Error(w, "not implemented by fakes3: "+r.Method+" "+r.URL.String(), http.StatusNotImplemented)
	}
}

// readBody accepts plain bodies and the SDK's aws-chunked encoding (a hex size
// line, the data, and a trailer carrying the checksum).
func readBody(r *http.Request) ([]byte, error) {
	if !strings.Contains(r.Header.Get("Content-Encoding"), "aws-chunked") {
		return io.ReadAll(r.Body)
	}
	br := bufio.NewReader(r.Body)
	var out []byte
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return nil, fmt.Errorf("chunk header: %w", err)
		}
		sizeHex, _, _ := strings.Cut(strings.TrimSpace(line), ";")
		n, err := strconv.ParseInt(sizeHex, 16, 64)
		if err != nil {
			return nil, fmt.Errorf("chunk size: %w", err)
		}
		if n == 0 {
			return out, nil // the trailer follows; the fake does not check it
		}
		buf := make([]byte, n+2) // data and CRLF
		if _, err := io.ReadFull(br, buf); err != nil {
			return nil, fmt.Errorf("chunk data: %w", err)
		}
		out = append(out, buf[:n]...)
	}
}

type listResult struct {
	XMLName               xml.Name `xml:"ListBucketResult"`
	Name                  string   `xml:"Name"`
	Prefix                string   `xml:"Prefix"`
	KeyCount              int      `xml:"KeyCount"`
	IsTruncated           bool     `xml:"IsTruncated"`
	NextContinuationToken string   `xml:"NextContinuationToken,omitempty"`
	Contents              []struct {
		Key  string `xml:"Key"`
		Size int    `xml:"Size"`
	} `xml:"Contents"`
}

func (s *Server) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	prefix, after := q.Get("prefix"), q.Get("continuation-token")
	var keys []string
	for _, k := range s.Keys() {
		if strings.HasPrefix(k, prefix) && k > after {
			keys = append(keys, k)
		}
	}
	res := listResult{Name: s.Bucket, Prefix: prefix}
	if len(keys) > s.PageSize {
		keys = keys[:s.PageSize]
		res.IsTruncated = true
		res.NextContinuationToken = keys[len(keys)-1]
	}
	for _, k := range keys {
		b, _ := s.Object(k)
		res.Contents = append(res.Contents, struct {
			Key  string `xml:"Key"`
			Size int    `xml:"Size"`
		}{k, len(b)})
	}
	res.KeyCount = len(res.Contents)
	w.Header().Set("Content-Type", "application/xml")
	_ = xml.NewEncoder(w).Encode(res)
}
