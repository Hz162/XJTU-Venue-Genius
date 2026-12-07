package main

import (
	"image"
	"image/color"
	"image/png"
	"bytes"
	"testing"
)

// ── 夹具：程序生成图，无真实截图 ──

const (
	bgW520, bgH300 = 520, 300
)

// 梯度底图（复刻 Dart slider_solver_test 的 _gradient）。
func gradientAt(x, y int) color.RGBA {
	return color.RGBA{
		R: uint8(45 + (x*140)/bgW520),
		G: uint8(95 + (y*110)/bgH300),
		B: uint8(165 + ((x+y)*70)/(bgW520+bgH300)),
		A: 255,
	}
}

// encodePNG 编码任意 RGBA 图。
func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

// darkNotchBG 生成 520x300 梯度底图，在 (notchLeft..notchLeft+84, 95..179) 画暗块；
// notchLeft<0 表示无缺口。
func darkNotchBG(t *testing.T, notchLeft int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, bgW520, bgH300))
	for y := 0; y < bgH300; y++ {
		for x := 0; x < bgW520; x++ {
			if notchLeft >= 0 && x >= notchLeft && x <= notchLeft+84 && y >= 95 && y <= 179 {
				img.Set(x, y, color.RGBA{25, 35, 55, 255})
			} else {
				img.Set(x, y, gradientAt(x, y))
			}
		}
	}
	return encodePNG(t, img)
}

// dzhz VenueCaptchaFixture 几何常量。
const (
	fixBGW   = 260
	fixBGH   = 160
	fixSL    = 50
	fixHole  = 32
	fixMarg  = 9
	fixGapX  = 150
	fixFlat  = 200
	fixHoleC = 120
	fixDark  = 60
)

func fixPattern(lx, ly int) bool {
	return (lx >= 10 && lx < 22 && ly >= 10 && ly < 22) ||
		(lx >= 10 && lx < 22 && ly >= 2 && ly < 8)
}

// dzhzFixBG 生成 dzhz 夹具背景（260x160，GAP_X=150 处 32px 缺口）。
func dzhzFixBG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, fixBGW, fixBGH))
	for y := 0; y < fixBGH; y++ {
		for x := 0; x < fixBGW; x++ {
			if x >= fixGapX && x < fixGapX+fixHole && y >= fixMarg && y < fixMarg+fixHole {
				if fixPattern(x-fixGapX, y-fixMarg) {
					img.Set(x, y, gray(fixDark))
				} else {
					img.Set(x, y, gray(fixHoleC))
				}
			} else {
				img.Set(x, y, gray(fixFlat))
			}
		}
	}
	return encodePNG(t, img)
}

// dzhzFixSlider 生成 dzhz 夹具滑块（50x50 ARGB，透明边 MARGIN=9）。
func dzhzFixSlider(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, fixSL, fixSL))
	for y := 0; y < fixSL; y++ {
		for x := 0; x < fixSL; x++ {
			if x >= fixMarg && x < fixMarg+fixHole && y >= fixMarg && y < fixMarg+fixHole {
				if fixPattern(x-fixMarg, y-fixMarg) {
					img.SetNRGBA(x, y, color.NRGBA{fixDark, fixDark, fixDark, 255})
				} else {
					img.SetNRGBA(x, y, color.NRGBA{fixHoleC, fixHoleC, fixHoleC, 255})
				}
			}
			// 其余像素保持 alpha=0
		}
	}
	return encodePNG(t, img)
}

func gray(v uint8) color.RGBA { return color.RGBA{v, v, v, 255} }

// ── 测试 ──

func TestSolveNotchTarget260(t *testing.T) {
	t.Run("finds notch on the left side", func(t *testing.T) {
		target, ok := SolveNotchTarget260(darkNotchBG(t, 120))
		if !ok {
			t.Fatal("expected ok=true")
		}
		if target != 120*260/520 {
			t.Fatalf("expected %d, got %d", 120*260/520, target)
		}
		if target != 60 {
			t.Fatalf("expected 60, got %d", target)
		}
	})

	t.Run("finds notch on the right side", func(t *testing.T) {
		target, ok := SolveNotchTarget260(darkNotchBG(t, 390))
		if !ok {
			t.Fatal("expected ok=true")
		}
		if target != 195 {
			t.Fatalf("expected 195, got %d", target)
		}
	})

	t.Run("returns false when there is no notch", func(t *testing.T) {
		if _, ok := SolveNotchTarget260(darkNotchBG(t, -1)); ok {
			t.Fatal("expected ok=false for gradient without notch")
		}
	})

	t.Run("returns false for undecodable bytes", func(t *testing.T) {
		if _, ok := SolveNotchTarget260([]byte{1, 2, 3, 4}); ok {
			t.Fatal("expected ok=false for garbage bytes")
		}
	})

	t.Run("dzhz fixture geometry: dark notch at GAP_X=150, margin offset = 141", func(t *testing.T) {
		// dzhz 夹具验证的是位移口径：缺口左缘 GAP_X=150，滑块 alpha 边距 MARGIN=9，
		// 手动拖动协议的提交位移 = GAP_X - MARGIN = 141。
		// 洞体本身是灰 120（非暗色），不可被暗列规则检出——这正是真实图要用
		// images 模式实测的。此处用合成暗缺口背景验证口径数字。
		bg := darkNotchBG260(t, fixGapX)
		target, ok := SolveNotchTarget260(bg)
		if !ok {
			t.Fatal("expected ok=true")
		}
		if target != fixGapX {
			t.Fatalf("expected target %d, got %d", fixGapX, target)
		}
		margin, ok := SliderAlphaMargin260(dzhzFixSlider(t), fixBGW)
		if !ok {
			t.Fatal("expected ok=true for slider")
		}
		if margin != fixMarg {
			t.Fatalf("expected margin %d, got %d", fixMarg, margin)
		}
		if got := target - margin; got != 141 {
			t.Fatalf("expected target-margin == 141 (GAP_X-MARGIN), got %d", got)
		}
	})
}

// darkNotchBG260 生成 260 宽背景，暗缺口左缘在 notchLeft，高 48px（> h/4=40 阈值，
// 与 Dart 测试的 84px 缺口同理：缺口列必须能过阈值，测的是检出与口径而非阈值本身）。
func darkNotchBG260(t *testing.T, notchLeft int) []byte {
	t.Helper()
	const w, h = 260, 160
	const notchH = 48
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if x >= notchLeft && x < notchLeft+fixHole && y >= 40 && y < 40+notchH {
				img.Set(x, y, color.RGBA{25, 35, 55, 255})
			} else {
				img.Set(x, y, color.RGBA{200, 200, 200, 255})
			}
		}
	}
	return encodePNG(t, img)
}

func TestSliderAlphaMargin260(t *testing.T) {
	t.Run("dzhz fixture: margin=9", func(t *testing.T) {
		m, ok := SliderAlphaMargin260(dzhzFixSlider(t), fixBGW)
		if !ok {
			t.Fatal("expected ok=true")
		}
		if m != fixMarg {
			t.Fatalf("expected margin 9, got %d", m)
		}
	})

	t.Run("target minus margin equals EXPECTED_SOLVE_TARGET_X=141", func(t *testing.T) {
		bg := darkNotchBG260(t, fixGapX)
		sl := dzhzFixSlider(t)
		target, ok := SolveNotchTarget260(bg)
		if !ok {
			t.Fatal("expected ok=true for bg")
		}
		margin, ok := SliderAlphaMargin260(sl, fixBGW)
		if !ok {
			t.Fatal("expected ok=true for slider")
		}
		if got := target - margin; got != 141 {
			t.Fatalf("expected target-margin == 141 (GAP_X-MARGIN), got %d", got)
		}
	})

	t.Run("ignores faint drop shadow alpha below 200", func(t *testing.T) {
		sl := image.NewNRGBA(image.Rect(0, 0, 110, 100))
		for y := 20; y < 80; y++ {
			for x := 1; x < 10; x++ {
				sl.SetNRGBA(x, y, color.NRGBA{0, 0, 0, 45})
			}
			for x := 10; x <= 97; x++ {
				sl.SetNRGBA(x, y, color.NRGBA{180, 190, 200, 255})
			}
		}
		m, ok := SliderAlphaMargin260(encodePNG(t, sl), 590)
		if !ok || m != 4 {
			t.Fatalf("expected opaque body margin round(10*260/590)=4, got m=%d ok=%v", m, ok)
		}
	})
}
