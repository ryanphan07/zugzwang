package reconcile

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
)

// budget counts the bytes and requests a run spends on Hugging Face and refuses
// any read that would pass the cap.
type budget struct {
	client   Getter
	cap      int64
	used     int64
	requests int
}

// read reads at most limit bytes of r into memory, charged to the budget.
func (b *budget) read(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit))
	b.used += int64(len(data))
	if b.used > b.cap {
		return nil, ErrCap
	}
	return data, err
}

// rangeFile is an io.ReaderAt over one remote file. Each read the cache cannot
// serve becomes one HTTP range request, so callers prefetch whole sections (the
// footer, a column chunk) to keep requests few.
type rangeFile struct {
	ctx   context.Context
	b     *budget
	url   string
	size  int64
	spans []span
}

type span struct {
	off  int64
	data []byte
}

func (f *rangeFile) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 || off >= f.size {
		return 0, io.EOF
	}
	n := int64(len(p))
	if off+n > f.size {
		n = f.size - off
	}
	for _, s := range f.spans {
		if off >= s.off && off+n <= s.off+int64(len(s.data)) {
			copy(p, s.data[off-s.off:off-s.off+n])
			return eofIfShort(int(n), len(p))
		}
	}
	if err := f.prefetch(off, n); err != nil {
		return 0, err
	}
	return f.ReadAt(p, off)
}

func eofIfShort(n, want int) (int, error) {
	if n < want {
		return n, io.EOF
	}
	return n, nil
}

// prefetch downloads [off, off+n) in one range request and caches it.
func (f *rangeFile) prefetch(off, n int64) error {
	if n <= 0 || off < 0 || off+n > f.size {
		return fmt.Errorf("range %d+%d outside a file of %d bytes", off, n, f.size)
	}
	if f.b.used+n > f.b.cap {
		return ErrCap
	}
	f.b.requests++
	resp, err := f.b.client.GetRange(f.ctx, f.url, off, off+n-1)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := f.b.read(resp.Body, n)
	if err != nil {
		return err
	}
	if int64(len(data)) != n {
		return fmt.Errorf("range %d+%d: got %d bytes", off, n, len(data))
	}
	f.spans = append(f.spans, span{off, data})
	return nil
}

// prefetchFooter reads the 8-byte trailer (footer length and "PAR1"), then the
// footer and trailer in one request, and the 4-byte leading magic.
func (f *rangeFile) prefetchFooter() error {
	if err := f.prefetch(f.size-8, 8); err != nil {
		return err
	}
	tail := f.spans[len(f.spans)-1].data
	if string(tail[4:]) != "PAR1" {
		return fmt.Errorf("not a Parquet file")
	}
	footer := int64(binary.LittleEndian.Uint32(tail[:4]))
	if footer+12 > f.size {
		return fmt.Errorf("footer length %d exceeds the file", footer)
	}
	if err := f.prefetch(f.size-8-footer, footer+8); err != nil {
		return err
	}
	return f.prefetch(0, 4)
}
