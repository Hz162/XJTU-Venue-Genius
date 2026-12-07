package main

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"xjtu-venue-genius/internal/venue"
)

func trackTypes(track []venue.TrackPoint) []string {
	out := make([]string, len(track))
	for i, p := range track {
		out[i] = p.Type
	}
	return out
}

func TestGenerateTrack(t *testing.T) {
	for _, seed := range []uint64{1, 7, 42, 2026} {
		t.Run("valid down/move/up structure", func(t *testing.T) {
			track := GenerateTrack(137, 0, 0, seed)
			if len(track) <= 2 {
				t.Fatalf("expected >2 points, got %d", len(track))
			}
			if track[0].Type != "down" || track[0].X != 0 {
				t.Fatalf("first point must be down at x=0, got %+v", track[0])
			}
			if track[len(track)-1].Type != "up" || track[len(track)-1].X != 137 {
				t.Fatalf("last point must be up at x=137, got %+v", track[len(track)-1])
			}
			for _, p := range track[1 : len(track)-1] {
				if p.Type != "move" {
					t.Fatalf("middle points must be move, got %s", p.Type)
				}
			}
			for i := 1; i < len(track); i++ {
				if track[i].T < track[i-1].T {
					t.Fatalf("t must be non-decreasing at %d", i)
				}
			}
			duration := track[len(track)-1].T - track[0].T
			if duration < 300 || duration > 600 {
				t.Fatalf("duration %d not in [300,600]", duration)
			}
			if track[0].T < 200 {
				t.Fatalf("view delay %d < 200", track[0].T)
			}
		})
	}

	t.Run("honours explicit viewDelayMs and durationMs", func(t *testing.T) {
		track := GenerateTrack(60, 900, 450, 3)
		if track[0].T != 900 {
			t.Fatalf("first.t = %d, want 900", track[0].T)
		}
		if track[len(track)-1].T != 900+450 {
			t.Fatalf("last.t = %d, want 1350", track[len(track)-1].T)
		}
	})

	t.Run("reproducible for the same seed", func(t *testing.T) {
		a := GenerateTrack(195, 0, 0, 99)
		b := GenerateTrack(195, 0, 0, 99)
		ja, _ := json.Marshal(a)
		jb, _ := json.Marshal(b)
		if !reflect.DeepEqual(ja, jb) {
			t.Fatal("same seed must reproduce identical track")
		}
	})

	t.Run("x never exceeds target and is non-decreasing", func(t *testing.T) {
		track := GenerateTrack(50, 0, 0, 7)
		last := 0
		for _, p := range track {
			if p.X < last {
				t.Fatalf("x went backwards: %d < %d", p.X, last)
			}
			if p.X > 50 {
				t.Fatalf("x exceeded target: %d > 50", p.X)
			}
			last = p.X
		}
	})
}

func TestBuildSliderResult(t *testing.T) {
	track := GenerateTrack(100, 0, 0, 5)
	res := BuildSliderResult(track, 52)
	if res.BgImageWidth != 260 || res.BgImageHeight != 0 || res.SliderImageWidth != 0 || res.SliderImageHeight != 52 {
		t.Fatalf("dimension fields wrong: %+v", res)
	}
	if len(res.TrackList) != len(track) {
		t.Fatalf("trackList length %d != %d", len(res.TrackList), len(track))
	}
	start, err1 := time.Parse(time.RFC3339Nano, res.StartSlidingTime)
	end, err2 := time.Parse(time.RFC3339Nano, res.EntSlidingTime)
	if err1 != nil || err2 != nil {
		t.Fatalf("times unparseable: %v %v", err1, err2)
	}
	if start.Location() != time.UTC {
		t.Fatal("start must be UTC")
	}
	diffMS := end.Sub(start).Milliseconds()
	trackMS := track[len(track)-1].T - track[0].T
	if diffMS != trackMS {
		t.Fatalf("end-start %d != track duration %d", diffMS, trackMS)
	}
}

func TestServerSliderHeight(t *testing.T) {
	cases := []struct{ slH, bgW, want int }{
		{300, 520, 150},
		{160, 260, 160},
		{50, 260, 50},
	}
	for _, c := range cases {
		if got := ServerSliderHeight(c.slH, c.bgW); got != c.want {
			t.Errorf("ServerSliderHeight(%d,%d)=%d, want %d", c.slH, c.bgW, got, c.want)
		}
	}
}
