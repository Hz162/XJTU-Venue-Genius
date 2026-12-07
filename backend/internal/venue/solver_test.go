package venue

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"testing"
)

func encodeCaptchaPair(t *testing.T, bg image.Image, sl image.Image) *CaptchaData {
	t.Helper()
	var bgBuf, slBuf bytes.Buffer
	if err := jpeg.Encode(&bgBuf, bg, &jpeg.Options{Quality: 92}); err != nil {
		t.Fatalf("jpeg encode: %v", err)
	}
	if err := png.Encode(&slBuf, sl); err != nil {
		t.Fatalf("png encode: %v", err)
	}
	return &CaptchaData{
		ID:              "test-cap",
		BackgroundImage: "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(bgBuf.Bytes()),
		SliderImage:     "data:image/png;base64," + base64.StdEncoding.EncodeToString(slBuf.Bytes()),
		BgWidth:         bg.Bounds().Dx(),
		BgHeight:        bg.Bounds().Dy(),
		SliderWidth:     sl.Bounds().Dx(),
		SliderHeight:    sl.Bounds().Dy(),
	}
}

func richPhotoPixel(x, y int) color.NRGBA {
	// Distinct multi-zone color field so left & right regions have different color palettes + rich texture
	zoneR := uint8(40 + (x*170)/590 + ((x*7+y*13)%35))
	zoneG := uint8(190 - (x*120)/590 + ((x*11+y*5)%30))
	zoneB := uint8(70 + (y*140)/360 + ((x*3+y*17)%35))
	return color.NRGBA{R: zoneR, G: zoneG, B: zoneB, A: 255}
}

func renderSyntheticShapeCaptcha(
	t *testing.T,
	bw, bh, sw, sh int,
	tx, ty, tw, th int,
	trueNotchX, trueNotchY int,
	decoyNotchX int,
	inShape func(lx, ly, w, h int) bool,
) *CaptchaData {
	t.Helper()
	bg := image.NewNRGBA(image.Rect(0, 0, bw, bh))
	for y := 0; y < bh; y++ {
		for x := 0; x < bw; x++ {
			px := richPhotoPixel(x, y)
			if inShape(x-trueNotchX, y-trueNotchY, tw, th) {
				// Frosted semi-transparent overlay on true notch
				px = color.NRGBA{
					R: uint8((int(px.R) + 235) / 2),
					G: uint8((int(px.G) + 235) / 2),
					B: uint8((int(px.B) + 240) / 2),
					A: 255,
				}
			} else if decoyNotchX > 0 && inShape(x-decoyNotchX, y-trueNotchY, tw, th) {
				// Identical-shape decoy notch on the exact same Y row with even stronger contrast!
				px = color.NRGBA{
					R: uint8((int(px.R)*2 + 250*3) / 5),
					G: uint8((int(px.G)*2 + 250*3) / 5),
					B: uint8((int(px.B)*2 + 255*3) / 5),
					A: 255,
				}
			}
			bg.SetNRGBA(x, y, px)
		}
	}

	sl := image.NewNRGBA(image.Rect(0, 0, sw, sh))
	for y := 0; y < sh; y++ {
		for x := 0; x < sw; x++ {
			lx := x - tx
			ly := y - ty
			if inShape(lx, ly, tw, th) {
				orig := richPhotoPixel(trueNotchX+lx, trueNotchY+ly)
				// Add 1px white rim stroke like TianAi to ensure inner-ring seam sampler skips rim!
				onRim := !inShape(lx-1, ly, tw, th) || !inShape(lx+1, ly, tw, th) ||
					!inShape(lx, ly-1, tw, th) || !inShape(lx, ly+1, tw, th)
				if onRim {
					sl.SetNRGBA(x, y, color.NRGBA{R: 250, G: 250, B: 255, A: 255})
				} else {
					sl.SetNRGBA(x, y, orig)
				}
			}
		}
	}
	return encodeCaptchaPair(t, bg, sl)
}

func TestSolveCaptchaV3_ArbitraryShapesCircleTriangleDiamond(t *testing.T) {
	shapes := []struct {
		name   string
		notchX int
		fn     func(lx, ly, w, h int) bool
	}{
		{
			name:   "circle",
			notchX: 310,
			fn: func(lx, ly, w, h int) bool {
				dx := float64(lx) - float64(w)/2
				dy := float64(ly) - float64(h)/2
				r := float64(min(w, h))/2 - 2
				return dx*dx+dy*dy <= r*r
			},
		},
		{
			name:   "triangle",
			notchX: 245,
			fn: func(lx, ly, w, h int) bool {
				if lx < 0 || ly < 0 || lx >= w || ly >= h {
					return false
				}
				halfSpan := (ly * w) / (2 * h)
				mid := w / 2
				return ly >= 4 && lx >= mid-halfSpan && lx <= mid+halfSpan
			},
		},
		{
			name:   "diamond_star",
			notchX: 412,
			fn: func(lx, ly, w, h int) bool {
				dx := math.Abs(float64(lx) - float64(w)/2)
				dy := math.Abs(float64(ly) - float64(h)/2)
				return dx+dy <= float64(min(w, h))/2-2
			},
		},
	}

	for _, sc := range shapes {
		t.Run(sc.name, func(t *testing.T) {
			const bw, bh, sw, sh = 590, 360, 110, 360
			const tx, ty, tw, th = 14, 130, 80, 80
			capData := renderSyntheticShapeCaptcha(t, bw, bh, sw, sh, tx, ty, tw, th, sc.notchX, ty, -1, sc.fn)
			target, ok := SolveCaptchaTarget260(capData)
			if !ok {
				t.Fatalf("SolveCaptchaTarget260 failed on shape %s", sc.name)
			}
			want := int(math.Round(float64(sc.notchX-tx) * 260.0 / float64(bw)))
			if diff := target - want; diff < -2 || diff > 2 {
				t.Fatalf("shape %s: target=%d, want %d (±2)", sc.name, target, want)
			}
		})
	}
}

func TestSolveCaptchaV3_DefeatsIdenticalShapeDecoyNotchViaRGBSeam(t *testing.T) {
	const bw, bh, sw, sh = 590, 360, 110, 360
	const tx, ty, tw, th = 12, 120, 82, 82
	const decoyX = 175
	const trueX = 415

	hexShape := func(lx, ly, w, h int) bool {
		dx := math.Abs(float64(lx) - float64(w)/2)
		dy := math.Abs(float64(ly) - float64(h)/2)
		r := float64(min(w, h))/2 - 3
		return dy <= r && (dx+0.5*dy) <= r
	}

	capData := renderSyntheticShapeCaptcha(t, bw, bh, sw, sh, tx, ty, tw, th, trueX, ty, decoyX, hexShape)
	sliderRes, target, ok := SolveCaptchaSlider(capData)
	if !ok {
		t.Fatalf("SolveCaptchaSlider failed")
	}
	want := int(math.Round(float64(trueX-tx) * 260.0 / float64(bw)))
	if diff := target - want; diff < -2 || diff > 2 {
		t.Fatalf("decoy fooled solver! got target=%d, want true target=%d (decoy would be %d)",
			target, want, int(math.Round(float64(decoyX-tx)*260.0/float64(bw))))
	}
	if len(sliderRes.TrackList) < 8 || sliderRes.TrackList[len(sliderRes.TrackList)-1].X != target {
		t.Fatalf("invalid generated slider track: %+v", sliderRes)
	}
	dur := sliderRes.TrackList[len(sliderRes.TrackList)-1].T - sliderRes.TrackList[0].T
	if dur < 150 || dur > 300 {
		t.Fatalf("expected fast human-like drag duration in [150, 300]ms, got %dms", dur)
	}
}

func TestSolveCaptchaV3_TightlyCroppedSpriteWithoutYRowHint(t *testing.T) {
	// Slider PNG is 88x88 (sh << bh), while true notch is at Y=210 on 590x360 background!
	const bw, bh, sw, sh = 590, 360, 88, 88
	const tx, ty, tw, th = 4, 4, 80, 80
	const trueX, trueY = 355, 210

	circle := func(lx, ly, w, h int) bool {
		dx := float64(lx) - float64(w)/2
		dy := float64(ly) - float64(h)/2
		r := float64(min(w, h))/2 - 2
		return dx*dx+dy*dy <= r*r
	}
	capData := renderSyntheticShapeCaptcha(t, bw, bh, sw, sh, tx, ty, tw, th, trueX, trueY, -1, circle)
	target, ok := SolveCaptchaTarget260(capData)
	if !ok {
		t.Fatalf("expected unguided 2D search to solve cropped sprite")
	}
	want := int(math.Round(float64(trueX-tx) * 260.0 / float64(bw)))
	if diff := target - want; diff < -2 || diff > 2 {
		t.Fatalf("cropped sprite target=%d, want %d (±2)", target, want)
	}
}
