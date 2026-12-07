package main

import (
	"math"
	"math/rand"
	"time"

	"xjtu-venue-genius/internal/venue"
)

// pcgSource 是一个可复现的确定性随机源（splitmix64 变体），
// seed==0 时退化为系统随机。
type pcgSource struct {
	state uint64
	seed  uint64
	sys   *rand.Rand
}

func newPCG(seed uint64) *pcgSource {
	if seed == 0 {
		return &pcgSource{sys: rand.New(rand.NewSource(time.Now().UnixNano()))}
	}
	return &pcgSource{seed: seed}
}

// next 返回 [0,1) 内的随机浮点；基于 splitmix64。
func (p *pcgSource) next() float64 {
	if p.sys != nil {
		return p.sys.Float64()
	}
	p.state += 0x9E3779B97F4A7C15
	z := p.state
	z = (z ^ (z >> 30)) * 0xBF58476D1CE4E5B9
	z = (z ^ (z >> 27)) * 0x94D049BB133111EB
	z = z ^ (z >> 31)
	return float64(z>>11) / float64(1<<53)
}

// nextInt 返回 [0,n) 内的随机整数。
func (p *pcgSource) nextInt(n int) int {
	return int(p.next() * float64(n))
}

// GenerateTrack 是 frontend/lib/services/slider_solver.dart 的 generateTrack
// 的 Go 逐行移植：生成一条 down/move/up 滑动轨迹（260 坐标系）。
// viewDelayMs/durationMs 传 0 表示随机取值；seed 非 0 时可复现。
func GenerateTrack(target260 int, viewDelayMs, durationMs int, seed uint64) []venue.TrackPoint {
	rnd := newPCG(seed)

	delay := 600 + rnd.nextInt(700)
	if viewDelayMs != 0 {
		delay = viewDelayMs
	}
	if delay < 200 {
		delay = 200
	} else if delay > 3000 {
		delay = 3000
	}

	dur := 320 + rnd.nextInt(260)
	if durationMs != 0 {
		dur = durationMs
	}
	if dur < 300 {
		dur = 300
	} else if dur > 600 {
		dur = 600
	}

	target := target260
	if target < 0 {
		target = 0
	}

	points := []venue.TrackPoint{{X: 0, Y: 0, Type: "down", T: int64(delay)}}

	steps := dur / 16
	if steps < 8 {
		steps = 8
	}
	lastT := int64(delay)
	lastX := 0
	y := 0
	for i := 1; i < steps; i++ {
		p := float64(i) / float64(steps)
		eased := 1 - math.Pow(1-p, 3)
		jitter := rnd.nextInt(3) - 1
		x := int(float64(target)*eased+0.5) + jitter
		if x < lastX {
			x = lastX
		}
		if x > target {
			x = target
		}
		if rnd.nextInt(5) == 0 {
			y += rnd.nextInt(3) - 1
			if y < -3 {
				y = -3
			} else if y > 3 {
				y = 3
			}
		}
		tNoise := rnd.nextInt(7) - 3
		tt := int64(delay + int(float64(dur)*p+0.5) + tNoise)
		if tt < lastT {
			tt = lastT
		}
		if tt > int64(delay+dur) {
			tt = int64(delay + dur)
		}
		points = append(points, venue.TrackPoint{X: x, Y: y, Type: "move", T: tt})
		lastT = tt
		lastX = x
	}

	points = append(points, venue.TrackPoint{X: target, Y: y, Type: "up", T: int64(delay + dur)})
	return points
}

// BuildSliderResult 同 Dart buildSliderResult：260/0/0/serverSliderHeight，
// start/end 为 UTC ISO 时刻（end=now，start=end-轨迹时长）。
func BuildSliderResult(track []venue.TrackPoint, serverSliderHeight int) venue.SliderResult {
	end := time.Now().UTC()
	var durationMS int64
	if len(track) > 0 {
		durationMS = track[len(track)-1].T - track[0].T
	}
	if durationMS < 0 {
		durationMS = 0
	}
	start := end.Add(-time.Duration(durationMS) * time.Millisecond)
	points := make([]venue.TrackPoint, len(track))
	copy(points, track)
	return venue.SliderResult{
		BgImageWidth:      260,
		BgImageHeight:     0,
		SliderImageWidth:  0,
		SliderImageHeight: serverSliderHeight,
		StartSlidingTime:  start.Format(time.RFC3339Nano),
		EntSlidingTime:    end.Format(time.RFC3339Nano),
		TrackList:         points,
	}
}

// ServerSliderHeight = round(slH * 260 / bgW)（与前端换算一致）。
func ServerSliderHeight(slH, bgW int) int {
	return int(math.Round(float64(slH) * 260 / float64(bgW)))
}
