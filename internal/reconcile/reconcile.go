// Package reconcile checks the parser's per-day game counts against Lichess's
// Hugging Face copy of the same monthly database (D35). It reads only Parquet
// footers and, where a row group spans more than one day, that row group's
// UTCDate column: never a whole file.
package reconcile

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/parquet-go/parquet-go"
	"github.com/parquet-go/parquet-go/format"

	"github.com/ryanphan07/zugzwang/internal/parse"
	"github.com/ryanphan07/zugzwang/internal/sample"
)

// Defaults for the Hugging Face dataset.
const (
	HFBaseURL  = "https://huggingface.co"
	Dataset    = "Lichess/standard-chess-games"
	DefaultCap = 200 << 20 // bytes transferred from Hugging Face per run (D35)
	dateColumn = "UTCDate"
	dateLayout = "2006.01.02" // the PGN UTCDate form the parser counts by
)

// Errors a caller can tell apart.
var (
	ErrMismatch = errors.New("parser and Hugging Face counts differ")
	ErrNoMonth  = errors.New("hugging face has no files for this month")
	ErrCap      = errors.New("transfer cap reached before every day was counted")
)

// Getter is the part of sources.Client this package needs.
type Getter interface {
	Get(ctx context.Context, url string) (*http.Response, error)
	GetRange(ctx context.Context, url string, start, end int64) (*http.Response, error)
}

// Options selects the month, the parse output and the transfer cap.
type Options struct {
	Month   string // YYYY-MM
	InDir   string // a parse OUT directory, holding parse.StatsFile
	BaseURL string // empty means HFBaseURL
	Cap     int64  // <= 0 means DefaultCap
}

// Day is one compared date.
type Day struct {
	Date   string // YYYY.MM.DD
	Parser int    // games the parser read with this UTCDate, before drops
	HF     int    // rows with this UTCDate in the Hugging Face month
}

// Match reports whether the two counts are equal.
func (d Day) Match() bool { return d.Parser == d.HF }

// Report is the outcome of a run. It holds counts and file names only.
type Report struct {
	Days           []Day
	ParserUndated  int            // games the parser read with no readable UTCDate
	ParserOther    map[string]int // parser dates outside the month
	FilesListed    int
	FilesRead      []string // file names whose footer was read
	RowGroupsRead  int      // row groups whose UTCDate column was read (spanning days)
	OutOfOrder     int      // row groups starting before an earlier one ended
	BytesRead      int64
	Requests       int
	StoppedEarly   bool // a row group starting after the last compared day was reached
	HFNullDates    int  // rows with a null UTCDate in the row groups counted
	CompareFirst   string
	CompareLast    string
	TransferCapped bool
}

// Run compares every date of opts.Month that the parser read. It returns
// ErrMismatch, with the full report, when any day differs.
func Run(ctx context.Context, client Getter, opts Options) (Report, error) {
	first, err := time.Parse("2006-01", opts.Month)
	if err != nil {
		return Report{}, errors.New("month must be YYYY-MM")
	}
	if opts.Month == sample.HoldoutMonth {
		return Report{}, fmt.Errorf("%s is the holdout month (D23); it is not reconciled before the Z2 holdout run", sample.HoldoutMonth)
	}
	if opts.BaseURL == "" {
		opts.BaseURL = HFBaseURL
	}
	if opts.Cap <= 0 {
		opts.Cap = DefaultCap
	}

	rep, want, err := parserCounts(opts.InDir, first)
	if err != nil {
		return rep, err
	}
	lo, hi := want[0], want[len(want)-1]
	rep.CompareFirst, rep.CompareLast = fmtDay(lo), fmtDay(hi)

	b := &budget{client: client, cap: opts.Cap}
	hf, err := hfCounts(ctx, b, opts, first, lo, hi, &rep)
	rep.BytesRead, rep.Requests = b.used, b.requests
	if errors.Is(err, ErrCap) {
		rep.TransferCapped = true
	}
	if err != nil {
		return rep, err
	}
	for _, d := range want {
		rep.Days[d-lo].HF = hf[d]
	}
	for _, d := range rep.Days {
		if !d.Match() {
			return rep, ErrMismatch
		}
	}
	return rep, nil
}

// parserCounts reads the parse stats and returns the compared days (as days
// since the Unix epoch, sorted and contiguous from the first to the last).
func parserCounts(inDir string, month time.Time) (Report, []int32, error) {
	rep := Report{ParserOther: map[string]int{}}
	data, err := os.ReadFile(filepath.Join(inDir, parse.StatsFile))
	if err != nil {
		return rep, nil, fmt.Errorf("read parse stats (rerun make parse to write %s): %w", parse.StatsFile, err)
	}
	var st struct {
		ByDate map[string]int `json:"games_read_by_utc_date"`
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return rep, nil, fmt.Errorf("read parse stats: %w", err)
	}
	counts := map[int32]int{}
	for date, n := range st.ByDate {
		t, err := time.Parse(dateLayout, date)
		switch {
		case err != nil:
			rep.ParserUndated += n
		case t.Year() != month.Year() || t.Month() != month.Month():
			rep.ParserOther[date] += n
		default:
			counts[epochDay(t)] += n
		}
	}
	if len(counts) == 0 {
		return rep, nil, errors.New("the parse stats hold no games dated in this month")
	}
	var days []int32
	for d := range counts {
		days = append(days, d)
	}
	sort.Slice(days, func(i, j int) bool { return days[i] < days[j] })
	var all []int32
	for d := days[0]; d <= days[len(days)-1]; d++ { // a missing day inside the range compares as 0
		all = append(all, d)
		rep.Days = append(rep.Days, Day{Date: fmtDay(d), Parser: counts[d]})
	}
	return rep, all, nil
}

// hfCounts walks the month's files in name order and counts rows per day in
// [lo, hi], stopping at the first row group that starts after hi.
func hfCounts(ctx context.Context, b *budget, opts Options, month time.Time, lo, hi int32, rep *Report) (map[int32]int, error) {
	files, err := listFiles(ctx, b, opts.BaseURL, month)
	if err != nil {
		return nil, err
	}
	rep.FilesListed = len(files)
	counts := map[int32]int{}
	var seenMax int32 = -1 << 31
	for _, hfFile := range files {
		rf := &rangeFile{ctx: ctx, b: b, size: hfFile.Size,
			url: fmt.Sprintf("%s/datasets/%s/resolve/main/%s", opts.BaseURL, Dataset, hfFile.Path)}
		if err := rf.prefetchFooter(); err != nil {
			return nil, fmt.Errorf("%s: %w", hfFile.Path, err)
		}
		f, err := parquet.OpenFile(rf, hfFile.Size, parquet.SkipPageIndex(true), parquet.SkipBloomFilters(true))
		if err != nil {
			return nil, fmt.Errorf("%s: open footer: %w", hfFile.Path, err)
		}
		rep.FilesRead = append(rep.FilesRead, hfFile.Path[strings.LastIndexByte(hfFile.Path, '/')+1:])
		leaf, ok := f.Schema().Lookup(dateColumn)
		if !ok {
			return nil, fmt.Errorf("%s: no %s column", hfFile.Path, dateColumn)
		}
		md := f.Metadata()
		for i, rg := range f.RowGroups() {
			meta := md.RowGroups[i].Columns[leaf.ColumnIndex].MetaData
			minD, maxD, hasStats := dateStats(meta.Statistics)
			if hasStats {
				if minD < seenMax {
					rep.OutOfOrder++
				}
				seenMax = max(seenMax, maxD)
				if maxD < lo {
					continue
				}
				if minD > hi {
					rep.StoppedEarly = true
					return counts, nil
				}
				if minD == maxD {
					counts[minD] += int(md.RowGroups[i].NumRows - meta.Statistics.NullCount)
					rep.HFNullDates += int(meta.Statistics.NullCount)
					continue
				}
			}
			// The row group spans days, or has no statistics: count its dates.
			start := meta.DataPageOffset
			if meta.DictionaryPageOffset > 0 && meta.DictionaryPageOffset < start {
				start = meta.DictionaryPageOffset
			}
			if err := rf.prefetch(start, meta.TotalCompressedSize); err != nil {
				return nil, fmt.Errorf("%s: %w", hfFile.Path, err)
			}
			nulls, err := countDates(rg.ColumnChunks()[leaf.ColumnIndex], lo, hi, counts)
			if err != nil {
				return nil, fmt.Errorf("%s row group %d: %w", hfFile.Path, i, err)
			}
			rep.HFNullDates += nulls
			rep.RowGroupsRead++
		}
	}
	return counts, nil
}

type treeEntry struct {
	Type string `json:"type"`
	Path string `json:"path"`
	Size int64  `json:"size"`
}

// listFiles lists the month's Parquet files with the Hub's tree API.
func listFiles(ctx context.Context, b *budget, base string, month time.Time) ([]treeEntry, error) {
	u := fmt.Sprintf("%s/api/datasets/%s/tree/main/data/year=%d/month=%02d", base, Dataset, month.Year(), int(month.Month()))
	b.requests++
	resp, err := b.client.Get(ctx, u)
	if err != nil {
		if strings.Contains(err.Error(), "status 404") {
			return nil, ErrNoMonth
		}
		return nil, fmt.Errorf("list files: %w", err)
	}
	defer resp.Body.Close()
	body, err := b.read(resp.Body, 1<<20)
	if err != nil {
		return nil, fmt.Errorf("list files: %w", err)
	}
	var entries []treeEntry
	if err := json.Unmarshal(body, &entries); err != nil {
		return nil, fmt.Errorf("list files: %w", err)
	}
	var files []treeEntry
	for _, e := range entries {
		if e.Type == "file" && strings.HasSuffix(e.Path, ".parquet") && e.Size > 12 {
			files = append(files, e)
		}
	}
	if len(files) == 0 {
		return nil, ErrNoMonth
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, nil
}

// dateStats decodes a date32 column's row-group minimum and maximum.
func dateStats(s format.Statistics) (lo, hi int32, ok bool) {
	minV, maxV := s.MinValue, s.MaxValue
	if len(minV) != 4 || len(maxV) != 4 {
		minV, maxV = s.Min, s.Max // the deprecated fields, still signed order for INT32
	}
	if len(minV) != 4 || len(maxV) != 4 {
		return 0, 0, false
	}
	return int32(binary.LittleEndian.Uint32(minV)), int32(binary.LittleEndian.Uint32(maxV)), true
}

// countDates adds the chunk's dates in [lo, hi] to counts and returns its nulls.
func countDates(chunk parquet.ColumnChunk, lo, hi int32, counts map[int32]int) (int, error) {
	pages := chunk.Pages()
	defer pages.Close()
	nulls := 0
	buf := make([]parquet.Value, 4096)
	for {
		page, err := pages.ReadPage()
		if errors.Is(err, io.EOF) {
			return nulls, nil
		}
		if err != nil {
			return nulls, err
		}
		values := page.Values()
		for {
			n, err := values.ReadValues(buf)
			for _, v := range buf[:n] {
				switch d := v.Int32(); {
				case v.IsNull():
					nulls++
				case d >= lo && d <= hi:
					counts[d]++
				}
			}
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				parquet.Release(page)
				return nulls, err
			}
		}
		parquet.Release(page)
	}
}

func epochDay(t time.Time) int32 { return int32(t.Unix() / 86400) }

func fmtDay(d int32) string { return time.Unix(int64(d)*86400, 0).UTC().Format(dateLayout) }
