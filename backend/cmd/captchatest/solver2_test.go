package main

import (
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// TestSolver2OnRealImages 用阶段3拉到的真实图离线验证 v2 解题器。
// meta.json 里 target260 是 v1 的结果（不可信），此测试只断言 v2 在
// 真实图上产出合理坐标（0..259）且对多数图成功检出。
func TestSolver2OnRealImages(t *testing.T) {
	dir := "../../.captchatest/real-images"
	metaRaw, err := os.ReadFile(filepath.Join(dir, "meta.json"))
	if err != nil {
		t.Skipf("真实图数据不存在（未跑过 images 模式）: %v", err)
	}
	var metas []struct {
		Index     int    `json:"index"`
		CaptchaID string `json:"captchaId"`
		BgW       int    `json:"bgW"`
		BgH       int    `json:"bgH"`
		Target260 *int   `json:"target260"`
	}
	if err := json.Unmarshal(metaRaw, &metas); err != nil {
		t.Fatalf("meta.json 解析失败: %v", err)
	}

	okCount := 0
	total := 0
	results := map[int]int{}
	for _, m := range metas {
		bgBytes, err1 := os.ReadFile(filepath.Join(dir, fmt.Sprintf("%03d-bg.png", m.Index)))
		slBytes, err2 := os.ReadFile(filepath.Join(dir, fmt.Sprintf("%03d-sl.png", m.Index)))
		if err1 != nil || err2 != nil {
			continue
		}
		total++
		x, ok := SolveNotchBySlider260(bgBytes, slBytes, m.BgW)
		if ok {
			okCount++
			results[m.Index] = x
			if x < 0 || x > 259 {
				t.Errorf("img %03d: x=%d out of range", m.Index, x)
			}
		}
	}
	t.Logf("v2 检出 %d/%d", okCount, total)
	for i, x := range results {
		t.Logf("  %03d -> x=%d", i, x)
	}
	if okCount*2 < total {
		t.Fatalf("v2 检出率过低: %d/%d", okCount, total)
	}
}

func TestSolveNotchBySlider260Synthetic(t *testing.T) {
	// 合成夹具：深色缺口背景 + 内容一致的滑块块
	bg := darkNotchBG260(t, 150)
	sl := syntheticSliderFor(t, 150)
	x, ok := SolveNotchBySlider260(bg, sl, 260)
	if !ok {
		t.Fatal("expected ok on synthetic pair")
	}
	if x < 145 || x > 155 {
		t.Fatalf("expected x≈150, got %d", x)
	}
}

func TestSolveNotchBySlider260FlatSkyWithJigsawContour(t *testing.T) {
	// Smooth sky background (zero interior texture) where only the jigsaw notch contour
	// and vertical row alignment distinguish the notch at notchX=310, notchY=140.
	const bw, bh = 590, 360
	const sw, sh = 110, 360
	const tx, ty, tw, th = 13, 140, 80, 80
	const notchX = 310

	inPiece := func(lx, ly int) bool {
		if lx < 0 || lx >= tw || ly < 0 || ly >= th {
			return false
		}
		// Left circular indent around (0, th/2) of radius 12
		dx := float64(lx)
		dy := float64(ly - th/2)
		if dx*dx+dy*dy < 144 {
			return false
		}
		return true
	}

	bg := image.NewRGBA(image.Rect(0, 0, bw, bh))
	for y := 0; y < bh; y++ {
		for x := 0; x < bw; x++ {
			var base color.RGBA
			if y < 220 {
				base = color.RGBA{135, 195, uint8(230 + y*15/bh), 255}
			} else {
				// High-contrast ground/building clutter in lower band
				v := uint8(40 + ((x*17+y*31)%180))
				base = color.RGBA{v, uint8((int(v) + 60) % 255), 80, 255}
			}
			lx, ly := x-notchX, y-ty
			if inPiece(lx, ly) {
				// Heavy dark mask inside notch (like 001-bg.png) attenuates interior texture to 10%
				bg.Set(x, y, color.RGBA{
					uint8(int(base.R)/10 + 55),
					uint8(int(base.G)/10 + 55),
					uint8(int(base.B)/10 + 58),
					255,
				})
			} else {
				bg.Set(x, y, base)
			}
		}
	}

	sl := image.NewNRGBA(image.Rect(0, 0, sw, sh))
	for ly := 0; ly < th; ly++ {
		for lx := 0; lx < tw; lx++ {
			if inPiece(lx, ly) {
				// Strong interior pattern on slider piece that was masked out on bg
				stripe := uint8(0)
				if (lx/6+ly/6)%2 == 0 {
					stripe = 90
				}
				sl.SetNRGBA(tx+lx, ty+ly, color.NRGBA{80 + stripe, 110 + stripe, 130 + stripe, 255})
			}
		}
	}

	got, ok := SolveNotchBySlider260(encodePNG(t, bg), encodePNG(t, sl), bw)
	if !ok {
		t.Fatal("expected solver2 to detect flat-sky jigsaw notch via alpha contour + Y-band")
	}
	want := int(math.Round(float64(notchX) * 260.0 / float64(bw)))
	if got < want-2 || got > want+2 {
		t.Fatalf("expected notch260≈%d, got %d", want, got)
	}
}

func TestSolveNotchBySlider260ZeroBgWidthFallback(t *testing.T) {
	bg := darkNotchBG260(t, 150)
	sl := syntheticSliderFor(t, 150)
	// bgW=0 (when server omits backgroundImageWidth) must fall back to decoded bw instead of panicking
	x, ok := SolveNotchBySlider260(bg, sl, 0)
	if !ok || x < 145 || x > 155 {
		t.Fatalf("expected x≈150 with bgW=0, got x=%d ok=%v", x, ok)
	}
}

// syntheticSliderFor 生成与 150 处缺口内容一致的滑块块（32px 内容 + 9px 透明边）。
func syntheticSliderFor(t *testing.T, gapX int) []byte {
	t.Helper()
	bg := darkNotchBG260(t, gapX)
	img, err := decodeImage(bg)
	if err != nil {
		t.Fatalf("decode bg: %v", err)
	}
	const slSize = 50
	const margin = 9
	const hole = 32
	out := image.NewNRGBA(image.Rect(0, 0, slSize, slSize))
	for y := 0; y < hole; y++ {
		for x := 0; x < hole; x++ {
			// 从背景缺口区域取像素（内容一致）
			out.Set(margin+x, margin+y, img.At(gapX+x, 40+y))
		}
	}
	return encodePNG(t, out)
}
