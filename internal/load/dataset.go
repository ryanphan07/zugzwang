package load

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/parquet-go/parquet-go"

	"github.com/ryanphan07/zugzwang/internal/features"
)

const readRows = 2048 // rows in memory while reading

// readGames calls fn with each game in dir, its two rows, in file order, until
// fn returns false or an error. mine is the synthetic player's row. It refuses
// anything Generate would not have written: games out of time order, a game
// whose rows are apart, and above all a game without exactly one synthetic
// player, so real games are never sent to the tracker (D10).
func readGames(ctx context.Context, dir string, fn func(game *[2]features.Row, mine int) (bool, error)) error {
	paths, err := filepath.Glob(filepath.Join(dir, "part-*.parquet")) // sorted
	if err != nil {
		return err
	}
	if len(paths) == 0 {
		return fmt.Errorf("no part-*.parquet in %s", dir)
	}
	var (
		game [2]features.Row
		half bool // game[0] waits for its other row
		last time.Time
	)
	row := func(r *features.Row) (bool, error) {
		if !half {
			game[0], half = *r, true
			return true, nil
		}
		game[1], half = *r, false
		if game[0].GameID != game[1].GameID || game[0].Color == game[1].Color {
			return false, errors.New("a game's two rows are not next to each other")
		}
		if game[0].UTCStart.Before(last) {
			return false, errors.New("the games are not in time order")
		}
		last = game[0].UTCStart
		first, second := strings.HasPrefix(game[0].PlayerKey, Prefix), strings.HasPrefix(game[1].PlayerKey, Prefix)
		if first == second {
			return false, fmt.Errorf("a game needs one player whose key starts with %q: only loadgen's output can be replayed", Prefix)
		}
		mine := 0
		if second {
			mine = 1
		}
		return fn(&game, mine)
	}
	for _, path := range paths {
		more, err := readFile(ctx, path, row)
		if err != nil {
			return fmt.Errorf("read %s: %w", filepath.Base(path), err)
		}
		if !more {
			return nil
		}
	}
	if half {
		return errors.New("the last game has only one row")
	}
	return nil
}

func readFile(ctx context.Context, path string, fn func(*features.Row) (bool, error)) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	r := parquet.NewGenericReader[features.Row](f)
	defer r.Close()
	for {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		rows := make([]features.Row, readRows) // new each time: rows keep pointers into it
		n, readErr := r.Read(rows)
		for i := range rows[:n] {
			if more, err := fn(&rows[i]); !more || err != nil {
				return false, err
			}
		}
		if errors.Is(readErr, io.EOF) {
			return true, nil
		}
		if readErr != nil {
			return false, readErr
		}
	}
}

// players reads the whole dataset, checking it, and returns its synthetic
// players' IDs.
func players(ctx context.Context, dir string) ([]string, error) {
	seen := map[string]bool{}
	var ids []string
	err := readGames(ctx, dir, func(game *[2]features.Row, mine int) (bool, error) {
		if id := game[mine].PlayerKey; !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
		return true, nil
	})
	if err == nil && len(ids) == 0 {
		err = errors.New("the dataset has no games")
	}
	return ids, err
}
