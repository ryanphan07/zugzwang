package stream

import (
	"testing"

	"github.com/twmb/franz-go/pkg/kgo"
)

// Decoding was most of the tracker's CPU time in its first profile.
func BenchmarkDecode(b *testing.B) {
	value := []byte(`{"v":1,"user_id":"u","site":"lichess","row":{"game_id":"lg000000001","utc_start":"2026-10-01T12:00:00Z","speed":"blitz","base_seconds":180,"increment_seconds":0,"player_key":"0000000000000000000000000000000000000000000000000000000000000000","opponent_key":"1111111111111111111111111111111111111111111111111111111111111111","color":"white","rating":1500,"opponent_rating":1510,"rating_diff":null,"score":1,"termination":"Normal","eco":"A04","opening":"Zukertort Opening","plies":60,"clock_start_s":180,"clock_end_s":40,"min_clock_fraction":0.22,"moves_under_10pct":0,"lost_on_time":false,"mated":false,"moves_san":"Nf3 Nf6 Ng1 Ng8 Nf3 Nf6 Ng1 Ng8 Nf3 Nf6 Ng1 Ng8 Nf3 Nf6 Ng1 Ng8 Nf3 Nf6 Ng1 Ng8 Nf3 Nf6 Ng1 Ng8 Nf3 Nf6 Ng1 Ng8 Nf3 Nf6 Ng1 Ng8 Nf3 Nf6 Ng1 Ng8 Nf3 Nf6 Ng1 Ng8 Nf3 Nf6 Ng1 Ng8 Nf3 Nf6 Ng1 Ng8 Nf3 Nf6 Ng1 Ng8 Nf3 Nf6 Ng1 Ng8 Nf3 Nf6 Ng1 Ng8"}}`)
	r := &kgo.Record{Key: recordKey("u", "lichess"), Value: value}
	b.ReportAllocs()
	for b.Loop() {
		if _, reason := decode(r); reason != "" {
			b.Fatal(reason)
		}
	}
}
