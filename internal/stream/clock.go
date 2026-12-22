package stream

import (
	"encoding/binary"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"golang.org/x/sys/unix"
)

// A record's own timestamp is wall-clock time, and a wall clock can be set
// back: WSL2's was, by most of a second every half minute, when lag was first
// measured here. So Publish also writes the system's monotonic clock in a
// header. Every process on one machine reads the same one, and nothing sets it
// back; on another machine it means nothing, so a producer and a tracker that
// measure with it must share a machine, as loadgen's replay does.
const producedHeader = "zz-produced-monotonic-ns"

func monotonic() time.Duration {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_MONOTONIC, &ts); err != nil {
		panic(err) // every kernel Go runs on has this clock
	}
	return time.Duration(ts.Nano())
}

func stamp(r *kgo.Record) {
	r.Headers = append(r.Headers, kgo.RecordHeader{Key: producedHeader, Value: binary.BigEndian.AppendUint64(nil, uint64(monotonic()))})
}

// age is how long ago the record was produced: by the monotonic clock if the
// producer wrote it, else by the record's timestamp at wall-clock time at.
func age(r *kgo.Record, at time.Time) time.Duration {
	for _, h := range r.Headers {
		if h.Key == producedHeader && len(h.Value) == 8 {
			return max(monotonic()-time.Duration(binary.BigEndian.Uint64(h.Value)), 0)
		}
	}
	return max(at.Sub(r.Timestamp), 0)
}
