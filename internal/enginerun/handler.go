package enginerun

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"

	"github.com/parquet-go/parquet-go"

	"github.com/ryanphan07/zugzwang/internal/features"
	"github.com/ryanphan07/zugzwang/internal/labels"
	"github.com/ryanphan07/zugzwang/internal/uci"
)

// Getter reads one object; s3sink.S3 rooted at s3://<bucket>/parquet is one.
type Getter interface {
	Get(ctx context.Context, name string) ([]byte, error)
}

// Handler is the zz-engine function (D63). Lambda runs one invocation per
// container at a time; the mutex keeps that true for direct callers. The
// engine process starts on the first label request and lives as long as the
// container; ucinewgame before each game keeps D59's determinism.
type Handler struct {
	Parts      Getter
	EnginePath string

	mu  sync.Mutex
	eng *uci.Engine
}

// Handle answers one Request. Errors never carry game IDs.
func (h *Handler) Handle(ctx context.Context, req Request) (Response, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch req.Op {
	case OpRanks:
		return h.ranks(ctx, req)
	case OpRows:
		return h.rows(ctx, req)
	case OpLabel:
		return h.label(ctx, req)
	}
	return Response{}, fmt.Errorf("unknown op %q", req.Op)
}

// Close stops the engine, if one is running.
func (h *Handler) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.eng != nil {
		h.eng.Close()
		h.eng = nil
	}
}

// selectRow and labelRow are column projections of features.Row: the reader
// converts the part's schema to these, so only these columns are decoded.
type selectRow struct {
	GameID      string  `parquet:"game_id"`
	Color       string  `parquet:"color"`
	Score       float64 `parquet:"score"`
	Termination string  `parquet:"termination"`
}

type labelRow struct {
	GameID      string  `parquet:"game_id"`
	Color       string  `parquet:"color"`
	Score       float64 `parquet:"score"`
	Termination string  `parquet:"termination"`
	Plies       int32   `parquet:"plies"`
	MovesSAN    string  `parquet:"moves_san"`
}

// readPart reads one part whole into memory (a part is 1,000,000 rows, D45)
// and calls fn for each row, in file order.
func readPart[T any](ctx context.Context, g Getter, part string, fn func(T)) error {
	if !partName.MatchString(part) {
		return fmt.Errorf("part %q is not month=YYYY-MM/part-NNNNN.parquet", part)
	}
	data, err := g.Get(ctx, part)
	if err != nil {
		return err
	}
	r := parquet.NewGenericReader[T](bytes.NewReader(data))
	defer r.Close()
	buf := make([]T, 4096)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := r.Read(buf)
		for _, row := range buf[:n] {
			fn(row)
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read %s: %w", part, err)
		}
	}
}

func (h *Handler) ranks(ctx context.Context, req Request) (Response, error) {
	if req.Limit < 1 || req.Limit > MaxRanks {
		return Response{}, fmt.Errorf("limit %d outside 1..%d", req.Limit, MaxRanks)
	}
	counts := PartCounts{Excluded: map[labels.SkipReason]int{}}
	var keys []uint64
	err := readPart(ctx, h.Parts, req.Part, func(r selectRow) {
		counts.Rows++
		if r.Score != 0 {
			return
		}
		counts.Losses++
		if reason, ok := Excluded(r.Termination); ok {
			counts.Excluded[reason]++
			return
		}
		counts.Eligible++
		keys = append(keys, Key(r.GameID, r.Color, req.Probe))
	})
	if err != nil {
		return Response{}, err
	}
	slices.Sort(keys)
	if len(keys) > req.Limit {
		keys = keys[:req.Limit]
	}
	return Response{Counts: &counts, Keys: keys}, nil
}

func (h *Handler) rows(ctx context.Context, req Request) (Response, error) {
	var losses []Loss
	err := readPart(ctx, h.Parts, req.Part, func(r labelRow) {
		if !Eligible(r.Score, r.Termination) {
			return
		}
		k := Key(r.GameID, r.Color, req.Probe)
		if k > req.Max {
			return
		}
		l := Loss{Key: k, GameID: r.GameID, Color: r.Color, Termination: r.Termination, Plies: r.Plies, MovesSAN: r.MovesSAN}
		if req.After != nil && compareCursor(l.cursor(), *req.After) <= 0 {
			return
		}
		losses = append(losses, l)
	})
	if err != nil {
		return Response{}, err
	}
	slices.SortFunc(losses, func(a, b Loss) int { return compareCursor(a.cursor(), b.cursor()) })
	return pageLosses(losses, rowsBudget)
}

// rowsBudget is RowsBudgetBytes; tests lower it to exercise paging.
var rowsBudget = RowsBudgetBytes

// pageLosses keeps the losses whose JSON fits in budget bytes (at least one)
// and sets More if any are left.
func pageLosses(losses []Loss, budget int) (Response, error) {
	used := 0
	for i, l := range losses {
		b, err := json.Marshal(l)
		if err != nil {
			return Response{}, err
		}
		if i > 0 && used+len(b)+1 > budget {
			return Response{Losses: losses[:i], More: true}, nil
		}
		used += len(b) + 1
	}
	return Response{Losses: losses}, nil
}

func (h *Handler) label(ctx context.Context, req Request) (Response, error) {
	if len(req.Losses) == 0 || len(req.Losses) > MaxShardLosses {
		return Response{}, fmt.Errorf("label needs 1..%d losses, got %d", MaxShardLosses, len(req.Losses))
	}
	if h.eng == nil {
		// Not the invocation's context: the process must outlive it.
		eng, err := labels.StartEngine(context.Background(), h.EnginePath)
		if err != nil {
			return Response{}, err
		}
		h.eng = eng
	}
	res := Response{Outcomes: make([]Outcome, 0, len(req.Losses)), Engine: h.eng.Name()}
	for i, l := range req.Losses {
		out, err := labels.LabelLoss(ctx, h.eng, features.Row{
			GameID: l.GameID, Color: l.Color, Score: 0, Termination: l.Termination, Plies: l.Plies, MovesSAN: l.MovesSAN,
		})
		if err != nil {
			// A failed or cancelled engine may be mid-search: never reuse it.
			h.eng.Close()
			h.eng = nil
			return Response{}, fmt.Errorf("label: engine failed after %d of %d losses: %w", i, len(req.Losses), err)
		}
		o := Outcome{Labelled: out.Row != nil, Skip: out.Skip, Positions: out.Positions, Seconds: out.Seconds}
		if !req.TimingOnly {
			o.Label = out.Row
		}
		res.Outcomes = append(res.Outcomes, o)
	}
	return res, nil
}
