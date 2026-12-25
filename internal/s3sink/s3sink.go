// Package s3sink writes a parse run's output under one S3 prefix (D45). It is
// the only code that talks to S3; tests point it at an httptest fake.
package s3sink

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/feature/s3/manager"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

// Store is what the parser needs from S3: keys are relative to the store's prefix.
type Store interface {
	// Put uploads body to prefix+name.
	Put(ctx context.Context, name string, body io.Reader) error
	// Clear deletes every object under the prefix and returns how many it deleted.
	Clear(ctx context.Context) (int, error)
}

// Options configures New. Endpoint is set only by tests (a fake S3 server):
// it switches to path-style requests and static dummy credentials.
type Options struct {
	Region   string
	Endpoint string
}

// S3 is a Store backed by one bucket and prefix.
type S3 struct {
	client   *s3.Client
	uploader *manager.Uploader
	bucket   string
	prefix   string // ends in "/"
}

// ParseURL splits s3://bucket/prefix. The prefix must be non-empty: clearing a
// whole bucket is never what a rerun means.
func ParseURL(raw string) (bucket, prefix string, err error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "s3" || u.Host == "" {
		return "", "", errors.New("output must be s3://bucket/prefix")
	}
	prefix = strings.Trim(u.Path, "/")
	if prefix == "" || strings.Contains(prefix, "//") {
		return "", "", errors.New("output must name a prefix inside the bucket, s3://bucket/prefix")
	}
	return u.Host, prefix + "/", nil
}

// New returns a Store for s3://bucket/prefix. Credentials come from the
// environment (the ECS task role on AWS) unless Options.Endpoint is set.
func New(ctx context.Context, rawURL string, opts Options) (*S3, error) {
	bucket, prefix, err := ParseURL(rawURL)
	if err != nil {
		return nil, err
	}
	var loadOpts []func(*awsconfig.LoadOptions) error
	if opts.Region != "" {
		loadOpts = append(loadOpts, awsconfig.WithRegion(opts.Region))
	}
	if opts.Endpoint != "" {
		// Tests never read the machine's shared AWS files or real credentials.
		loadOpts = append(loadOpts,
			awsconfig.WithSharedConfigFiles([]string{}),
			awsconfig.WithSharedCredentialsFiles([]string{}),
			awsconfig.WithCredentialsProvider(credentials.NewStaticCredentialsProvider("test", "test", "")))
	}
	cfg, err := awsconfig.LoadDefaultConfig(ctx, loadOpts...)
	if err != nil {
		return nil, fmt.Errorf("load AWS config: %w", err)
	}
	client := s3.NewFromConfig(cfg, func(o *s3.Options) {
		if opts.Endpoint != "" {
			o.BaseEndpoint = aws.String(opts.Endpoint)
			o.UsePathStyle = true
		}
	})
	return &S3{client: client, uploader: manager.NewUploader(client), bucket: bucket, prefix: prefix}, nil
}

// Put uploads body; large bodies go up in parts.
func (s *S3) Put(ctx context.Context, name string, body io.Reader) error {
	_, err := s.uploader.Upload(ctx, &s3.PutObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(s.prefix + name),
		Body:   body,
	})
	if err != nil {
		return fmt.Errorf("upload %s: %w", name, err)
	}
	return nil
}

// PutFile uploads a local file to any Store, then removes it, so a run's disk
// holds at most one finished part at a time.
func PutFile(ctx context.Context, st Store, name, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	err = st.Put(ctx, name, f)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Remove(path)
}

// Clear lists the prefix page by page and deletes each object, one at a time.
func (s *S3) Clear(ctx context.Context) (int, error) {
	n := 0
	pages := s3.NewListObjectsV2Paginator(s.client, &s3.ListObjectsV2Input{
		Bucket: aws.String(s.bucket),
		Prefix: aws.String(s.prefix),
	})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return n, fmt.Errorf("list output prefix: %w", err)
		}
		for _, obj := range page.Contents {
			if _, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{
				Bucket: aws.String(s.bucket),
				Key:    obj.Key,
			}); err != nil {
				return n, fmt.Errorf("delete earlier output: %w", err)
			}
			n++
		}
	}
	return n, nil
}

// PutChecked uploads f in one request and returns its size. S3 refuses a body
// that does not have the length and SHA-256 sent with it, and the checksum it
// answers with must be the same, so it needs no read permission to verify. One
// request is all or nothing: an interrupted upload leaves no object. S3 allows
// 5 GB this way.
func (s *S3) PutChecked(ctx context.Context, name string, f *os.File) (int64, error) {
	h := sha256.New()
	size, err := io.Copy(h, f)
	if err != nil {
		return 0, err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return 0, err
	}
	sum := base64.StdEncoding.EncodeToString(h.Sum(nil))
	out, err := s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:         aws.String(s.bucket),
		Key:            aws.String(s.prefix + name),
		Body:           f,
		ContentLength:  aws.Int64(size),
		ChecksumSHA256: aws.String(sum),
	})
	if err != nil {
		return 0, fmt.Errorf("upload %s: %w", name, err)
	}
	if got := aws.ToString(out.ChecksumSHA256); got != sum {
		return 0, fmt.Errorf("upload %s: S3 reports checksum %q, sent %q", name, got, sum)
	}
	return size, nil
}

// ErrNotFound is Get's error for a key that does not exist.
var ErrNotFound = errors.New("object not found")

// Get reads prefix+name whole. A missing key gives an error wrapping ErrNotFound.
func (s *S3) Get(ctx context.Context, name string) ([]byte, error) {
	out, err := s.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(s.prefix + name),
	})
	if err != nil {
		var nsk *types.NoSuchKey
		if errors.As(err, &nsk) {
			return nil, fmt.Errorf("get %s: %w", name, ErrNotFound)
		}
		return nil, fmt.Errorf("get %s: %w", name, err)
	}
	defer out.Body.Close()
	var buf bytes.Buffer
	if out.ContentLength != nil && *out.ContentLength > 0 {
		buf.Grow(int(*out.ContentLength))
	}
	if _, err := buf.ReadFrom(out.Body); err != nil {
		return nil, fmt.Errorf("get %s: %w", name, err)
	}
	return buf.Bytes(), nil
}

// List returns the names (relative to the store's prefix) of every object
// under prefix+sub, in key order.
func (s *S3) List(ctx context.Context, sub string) ([]string, error) {
	var names []string
	pages := s3.NewListObjectsV2Paginator(s.client, &s3.ListObjectsV2Input{
		Bucket: aws.String(s.bucket),
		Prefix: aws.String(s.prefix + sub),
	})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return nil, fmt.Errorf("list %s: %w", sub, err)
		}
		for _, obj := range page.Contents {
			names = append(names, strings.TrimPrefix(aws.ToString(obj.Key), s.prefix))
		}
	}
	return names, nil
}
