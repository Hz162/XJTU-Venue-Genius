package venue

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/jpeg"
	_ "image/png"
	"math"
	mrand "math/rand/v2"
	"sort"
	"strings"
	"time"
)

const ServerCaptchaBgWidth = 260

type rgbaImage struct {
	w   int
	h   int
	pix []uint8 // RGBA, 4 bytes per pixel
}

func decodeDataURIBytes(uri string) ([]byte, bool) {
	s := strings.TrimSpace(uri)
	if s == "" {
		return nil, false
	}
	if idx := strings.Index(s, "base64,"); idx >= 0 {
		s = strings.TrimSpace(s[idx+7:])
	}
	raw, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		raw, err = base64.RawStdEncoding.DecodeString(s)
		if err != nil {
			return nil, false
		}
	}
	return raw, len(raw) > 0
}

func decodeToRGBA(data []byte) (*rgbaImage, bool) {
	if len(data) == 0 {
		return nil, false
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		img, err = jpeg.Decode(bytes.NewReader(data))
		if err != nil || img == nil {
			return nil, false
		}
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 4 || h <= 4 {
		return nil, false
	}
	pix := make([]uint8, w*h*4)
	switch src := img.(type) {
	case *image.NRGBA:
		for y := 0; y < h; y++ {
			sOff := src.PixOffset(b.Min.X, b.Min.Y+y)
			copy(pix[y*w*4:(y+1)*w*4], src.Pix[sOff:sOff+w*4])
		}
	case *image.RGBA:
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				c := src.RGBAAt(b.Min.X+x, b.Min.Y+y)
				i := (y*w + x) * 4
				if c.A == 0 {
					continue
				} else if c.A == 255 {
					pix[i], pix[i+1], pix[i+2], pix[i+3] = c.R, c.G, c.B, 255
				} else {
					pix[i] = uint8(min(255, int(c.R)*255/int(c.A)))
					pix[i+1] = uint8(min(255, int(c.G)*255/int(c.A)))
					pix[i+2] = uint8(min(255, int(c.B)*255/int(c.A)))
					pix[i+3] = c.A
				}
			}
		}
	default:
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				r, g, bl, a := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
				i := (y*w + x) * 4
				a8 := uint8(a >> 8)
				if a8 == 0 {
					continue
				} else if a8 == 255 {
					pix[i], pix[i+1], pix[i+2], pix[i+3] = uint8(r>>8), uint8(g>>8), uint8(bl>>8), 255
				} else {
					pix[i] = uint8(min(255, int(r>>8)*255/int(a8)))
					pix[i+1] = uint8(min(255, int(g>>8)*255/int(a8)))
					pix[i+2] = uint8(min(255, int(bl>>8)*255/int(a8)))
					pix[i+3] = a8
				}
			}
		}
	}
	return &rgbaImage{w: w, h: h, pix: pix}, true
}

func grayLumaMatrix(im *rgbaImage) []float64 {
	n := im.w * im.h
	out := make([]float64, n)
	px := im.pix
	for i, p := 0, 0; i < n; i, p = i+1, p+4 {
		out[i] = 0.299*float64(px[p]) + 0.587*float64(px[p+1]) + 0.114*float64(px[p+2])
	}
	return out
}

func sobelMag(g []float64, w, h int) []float64 {
	out := make([]float64, w*h)
	for y := 1; y < h-1; y++ {
		row := y * w
		for x := 1; x < w-1; x++ {
			i := row + x
			gx := -g[i-w-1] - 2*g[i-1] - g[i+w-1] + g[i-w+1] + 2*g[i+1] + g[i+w+1]
			gy := -g[i-w-1] - 2*g[i-w] - g[i-w+1] + g[i+w-1] + 2*g[i+w] + g[i+w+1]
			out[i] = math.Sqrt(gx*gx + gy*gy)
		}
	}
	return out
}

type seamPair struct {
	inX, inY   int // offset inside template patch [0..pw), [0..ph)
	outX, outY int // offset outside mask in patch coordinates (may be [-3..pw+3))
}

func buildSeamPairs(mask []bool, sw, sh, px0, py0, pw, ph int) []seamPair {
	isIn := func(sx, sy int) bool {
		if sx < 0 || sy < 0 || sx >= sw || sy >= sh {
			return false
		}
		return mask[sy*sw+sx]
	}
	dirs := [8][2]int{
		{-1, 0}, {1, 0}, {0, -1}, {0, 1},
		{-1, -1}, {1, -1}, {-1, 1}, {1, 1},
	}
	pairs := make([]seamPair, 0, 128)
	// Step by 2 pixels along the contour to stay fast (<0.5ms) while sampling all sides of arbitrary shapes.
	for ly := 0; ly < ph; ly += 2 {
		sy := py0 + ly
		for lx := 0; lx < pw; lx += 2 {
			sx := px0 + lx
			if !isIn(sx, sy) {
				continue
			}
			// Check if (sx, sy) is a boundary pixel of the opaque shape.
			for _, d := range dirs {
				if isIn(sx+d[0], sy+d[1]) {
					continue
				}
				// Step 3px inward (-3*d) to skip 1-2px white/glow stroke on slider rim,
				// and 3px outward (+3*d) into untouched background around the notch.
				inSX, inSY := sx-3*d[0], sy-3*d[1]
				if !isIn(inSX, inSY) {
					inSX, inSY = sx-2*d[0], sy-2*d[1]
					if !isIn(inSX, inSY) {
						continue
					}
				}
				outSX, outSY := sx+3*d[0], sy+3*d[1]
				if isIn(outSX, outSY) {
					continue
				}
				inLX, inLY := inSX-px0, inSY-py0
				if inLX < 0 || inLY < 0 || inLX >= pw || inLY >= ph {
					continue
				}
				pairs = append(pairs, seamPair{
					inX:  inLX,
					inY:  inLY,
					outX: outSX - px0,
					outY: outSY - py0,
				})
				break
			}
		}
	}
	return pairs
}

// SolveCaptchaTarget260 v3 solves arbitrary-shaped slider puzzle captchas:
//  1. Dynamically extracts exact shape morphology from slider PNG alpha (no shape assumption).
//  2. Evaluates Zero-mean Normalized Cross-Correlation (ZNCC) on fused contour + interior Sobel gradients.
//  3. Evaluates 3-channel RGB inner-to-outer boundary seam continuity to defeat identical-shape decoy notches.
//  4. Uses Y-band guided 1px search when sh >= 0.8*bh, or coarse-to-fine 2D pyramid search when cropped.
func SolveCaptchaTarget260(cap *CaptchaData) (int, bool) {
	if cap == nil {
		return 0, false
	}
	bgRaw, ok := decodeDataURIBytes(cap.BackgroundImage)
	if !ok {
		return 0, false
	}
	bg, ok := decodeToRGBA(bgRaw)
	if !ok {
		return 0, false
	}

	if slRaw, slOK := decodeDataURIBytes(cap.SliderImage); slOK {
		if sl, slDecOK := decodeToRGBA(slRaw); slDecOK {
			if target, solved := solveArbitraryShapeV3(bg, sl, cap.BgWidth); solved {
				return target, true
			}
		}
	}
	return solveDarkColumnFallback(bg)
}

func solveArbitraryShapeV3(bg, sl *rgbaImage, bgWidthHint int) (int, bool) {
	bw, bh := bg.w, bg.h
	sw, sh := sl.w, sl.h
	if bw <= 8 || bh <= 8 || sw <= 4 || sh <= 4 {
		return 0, false
	}

	alphaFloat := make([]float64, sw*sh)
	solidMask := make([]bool, sw*sh)
	minX, minY, maxX, maxY := -1, -1, -1, -1
	for y := 0; y < sh; y++ {
		row := y * sw
		for x := 0; x < sw; x++ {
			a := sl.pix[(row+x)*4+3]
			if a >= 180 {
				alphaFloat[row+x] = 255.0
				solidMask[row+x] = true
			}
			if a >= 200 {
				if minX < 0 || x < minX {
					minX = x
				}
				if x > maxX {
					maxX = x
				}
				if minY < 0 || y < minY {
					minY = y
				}
				if y > maxY {
					maxY = y
				}
			}
		}
	}
	if minX < 0 {
		return 0, false
	}
	tx, ty, tw, th := minX, minY, maxX-minX+1, maxY-minY+1
	if tw <= 4 || th <= 4 || tx+tw > sw || ty+th > sh {
		return 0, false
	}

	bgE := sobelMag(grayLumaMatrix(bg), bw, bh)
	slE := sobelMag(grayLumaMatrix(sl), sw, sh)
	aE := sobelMag(alphaFloat, sw, sh)

	px0 := max(0, tx-2)
	py0 := max(0, ty-2)
	px1 := min(sw, tx+tw+2)
	py1 := min(sh, ty+th+2)
	pw, ph := px1-px0, py1-py0
	if pw > bw || ph > bh {
		if tw > bw || th > bh {
			return 0, false
		}
		px0, py0, pw, ph = tx, ty, tw, th
	}

	var maxAE, maxSE float64
	for y := 0; y < ph; y++ {
		row := (py0 + y) * sw
		for x := 0; x < pw; x++ {
			if v := aE[row+px0+x]; v > maxAE {
				maxAE = v
			}
			if v := slE[row+px0+x]; v > maxSE {
				maxSE = v
			}
		}
	}

	tplLen := pw * ph
	tplE := make([]float64, tplLen)
	var tSum float64
	for y := 0; y < ph; y++ {
		row := (py0 + y) * sw
		tRow := y * pw
		for x := 0; x < pw; x++ {
			idx := row + px0 + x
			var v float64
			if maxAE > 1e-6 && maxSE > 1e-6 {
				v = (aE[idx] / maxAE) + 0.5*(slE[idx]/maxSE)
			} else if maxAE > 1e-6 {
				v = aE[idx] / maxAE
			} else {
				v = slE[idx]
			}
			tplE[tRow+x] = v
			tSum += v
		}
	}
	tMean := tSum / float64(tplLen)
	var tNorm float64
	for i := range tplE {
		d := tplE[i] - tMean
		tplE[i] = d
		tNorm += d * d
	}
	if tNorm < 1e-9 {
		return 0, false
	}

	invArea := 1.0 / float64(tplLen)
	evalZNCC := func(cx, cy int) float64 {
		var sSum float64
		for y := 0; y < ph; y++ {
			row := (cy+y)*bw + cx
			for x := 0; x < pw; x++ {
				sSum += bgE[row+x]
			}
		}
		sMean := sSum * invArea
		var num, sNorm float64
		for y := 0; y < ph; y++ {
			row := (cy+y)*bw + cx
			tRow := y * pw
			for x := 0; x < pw; x++ {
				d := bgE[row+x] - sMean
				num += d * tplE[tRow+x]
				sNorm += d * d
			}
		}
		if sNorm < 1e-9 {
			return -2.0
		}
		return num / math.Sqrt(sNorm*tNorm)
	}

	seams := buildSeamPairs(solidMask, sw, sh, px0, py0, pw, ph)
	evalSeamScore := func(cx, cy int) float64 {
		if len(seams) < 6 {
			return 0
		}
		var diffSum float64
		valid := 0
		for _, sp := range seams {
			bx, by := cx+sp.outX, cy+sp.outY
			if bx < 0 || by < 0 || bx >= bw || by >= bh {
				continue
			}
			sIdx := ((py0+sp.inY)*sw + (px0 + sp.inX)) * 4
			bIdx := (by*bw + bx) * 4
			dr := math.Abs(float64(sl.pix[sIdx]) - float64(bg.pix[bIdx]))
			dg := math.Abs(float64(sl.pix[sIdx+1]) - float64(bg.pix[bIdx+1]))
			db := math.Abs(float64(sl.pix[sIdx+2]) - float64(bg.pix[bIdx+2]))
			diffSum += (dr + dg + db) / (3.0 * 255.0)
			valid++
		}
		if valid < 6 {
			return 0
		}
		// Similarity in [0, 1]: higher when slider inner pixels match untouched outer background.
		return 1.0 - (diffSum / float64(valid))
	}

	yGuided := sh >= (bh*4)/5
	effBgW := bgWidthHint
	if effBgW <= 0 {
		effBgW = bw
	}
	x0 := 0
	if yGuided && bw >= 320 {
		x0 = max(0, px0+16)
	} else {
		minXGuess := (tx * ServerCaptchaBgWidth) / effBgW
		if minXGuess > 12 {
			x0 = minXGuess - 12
		}
	}
	if x0+pw > bw {
		x0 = 0
	}

	type peak struct {
		cx, cy int
		zncc   float64
	}

	var peaks []peak
	minThreshold := 0.16
	if yGuided {
		expY := int(math.Round(float64(py0) * float64(bh) / float64(sh)))
		cyMin := max(0, expY-6)
		cyMax := min(bh-ph, expY+6)
		if cyMin > cyMax {
			cyMin = max(0, min(bh-ph, expY))
			cyMax = cyMin
		}
		// Keep best ZNCC per cx across the Y band, then pick top distinct X peaks for RGB seam disambiguation.
		bestByX := make([]peak, 0, bw-x0)
		for cx := x0; cx+pw <= bw; cx++ {
			bestY := cyMin
			bestZ := -2.0
			for cy := cyMin; cy <= cyMax; cy++ {
				if z := evalZNCC(cx, cy); z > bestZ {
					bestZ = z
					bestY = cy
				}
			}
			bestByX = append(bestByX, peak{cx: cx, cy: bestY, zncc: bestZ})
		}
		sort.Slice(bestByX, func(i, j int) bool { return bestByX[i].zncc > bestByX[j].zncc })
		for _, cand := range bestByX {
			if cand.zncc < minThreshold {
				break
			}
			tooClose := false
			for _, kept := range peaks {
				if absInt(cand.cx-kept.cx) < max(10, pw/3) {
					tooClose = true
					break
				}
			}
			if !tooClose {
				peaks = append(peaks, cand)
				if len(peaks) >= 8 {
					break
				}
			}
		}
	} else {
		minThreshold = 0.22
		step := 2
		if bw <= 320 {
			step = 1
		}
		coarse := make([]peak, 0, 64)
		for cy := 0; cy+ph <= bh; cy += step {
			for cx := x0; cx+pw <= bw; cx += step {
				z := evalZNCC(cx, cy)
				if z >= minThreshold*0.85 {
					coarse = append(coarse, peak{cx: cx, cy: cy, zncc: z})
				}
			}
		}
		sort.Slice(coarse, func(i, j int) bool { return coarse[i].zncc > coarse[j].zncc })
		distinct := make([]peak, 0, 10)
		for _, cand := range coarse {
			tooClose := false
			for _, kept := range distinct {
				if absInt(cand.cx-kept.cx) < max(10, pw/3) && absInt(cand.cy-kept.cy) < max(10, ph/3) {
					tooClose = true
					break
				}
			}
			if !tooClose {
				distinct = append(distinct, cand)
				if len(distinct) >= 10 {
					break
				}
			}
		}
		// Fine 1px refinement around each distinct coarse peak.
		for _, cp := range distinct {
			bestP := cp
			for cy := max(0, cp.cy-2); cy <= min(bh-ph, cp.cy+2); cy++ {
				for cx := max(x0, cp.cx-2); cx <= min(bw-pw, cp.cx+2); cx++ {
					if z := evalZNCC(cx, cy); z > bestP.zncc {
						bestP = peak{cx: cx, cy: cy, zncc: z}
					}
				}
			}
			if bestP.zncc >= minThreshold {
				peaks = append(peaks, bestP)
			}
		}
	}

	if len(peaks) == 0 {
		return 0, false
	}

	// Score top peaks combining shape/texture edge ZNCC + RGB boundary seam continuity.
	bestScore := -1e9
	bestCX := peaks[0].cx
	topZNCC := peaks[0].zncc
	for _, p := range peaks {
		// Only consider competing peaks whose edge ZNCC is reasonably strong (e.g. decoy notches).
		if p.zncc < topZNCC-0.22 {
			continue
		}
		seamSim := evalSeamScore(p.cx, p.cy)
		combined := p.zncc + 0.45*seamSim
		if combined > bestScore {
			bestScore = combined
			bestCX = p.cx
		}
	}

	notchLeftX := bestCX + (tx - px0)
	shiftBgPx := max(0, notchLeftX-tx)
	target260 := int(math.Round(float64(shiftBgPx) * float64(ServerCaptchaBgWidth) / float64(bw)))
	return target260, true
}

func solveDarkColumnFallback(bg *rgbaImage) (int, bool) {
	w, h := bg.w, bg.h
	counts := make([]int, w)
	for y := 0; y < h; y++ {
		row := y * w * 4
		for x := 0; x < w; x++ {
			i := row + x*4
			if bg.pix[i] < 60 && bg.pix[i+1] < 60 && bg.pix[i+2] < 90 {
				counts[x]++
			}
		}
	}
	threshold := max(1, h/4)
	for x := 0; x < w; x++ {
		if counts[x] >= threshold {
			return x * ServerCaptchaBgWidth / w, true
		}
	}
	return 0, false
}

func absInt(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// GenerateFastSliderResult synthesizes a fast, human-eased drag trajectory (175-245ms)
// verified against live TianAi Captcha server thresholds, requiring 0ms wall-clock wait.
func GenerateFastSliderResult(target260 int, cap *CaptchaData) SliderResult {
	delayMs := 210 + mrand.IntN(110)
	durMs := 180 + mrand.IntN(65)
	target := max(0, target260)

	steps := max(10, durMs/14)
	points := make([]TrackPoint, 0, steps+2)
	points = append(points, TrackPoint{X: 0, Y: 0, Type: "down", T: int64(delayMs)})

	lastT := delayMs
	lastX := 0
	y := 0
	for i := 1; i < steps; i++ {
		p := float64(i) / float64(steps)
		eased := 1.0 - math.Pow(1.0-p, 3)
		jitter := mrand.IntN(3) - 1
		x := int(math.Round(float64(target)*eased)) + jitter
		if x < lastX {
			x = lastX
		}
		if x > target {
			x = target
		}
		if mrand.IntN(4) == 0 {
			y += mrand.IntN(3) - 1
			if y < -2 {
				y = -2
			} else if y > 2 {
				y = 2
			}
		}
		t := delayMs + int(math.Round(float64(durMs)*p)) + (mrand.IntN(5) - 2)
		if t < lastT {
			t = lastT
		}
		if t > delayMs+durMs {
			t = delayMs + durMs
		}
		points = append(points, TrackPoint{X: x, Y: y, Type: "move", T: int64(t)})
		lastT = t
		lastX = x
	}
	points = append(points, TrackPoint{X: target, Y: y, Type: "up", T: int64(delayMs + durMs)})

	serverSliderH := 158
	if cap != nil && cap.BgWidth > 0 && cap.SliderHeight > 0 {
		serverSliderH = int(math.Round(float64(cap.SliderHeight) * float64(ServerCaptchaBgWidth) / float64(cap.BgWidth)))
	} else if cap != nil {
		if slRaw, ok := decodeDataURIBytes(cap.SliderImage); ok {
			if slIm, ok2 := decodeToRGBA(slRaw); ok2 {
				bgW := cap.BgWidth
				if bgW <= 0 {
					if bgRaw, ok3 := decodeDataURIBytes(cap.BackgroundImage); ok3 {
						if bgIm, ok4 := decodeToRGBA(bgRaw); ok4 {
							bgW = bgIm.w
						}
					}
				}
				if bgW > 0 {
					serverSliderH = int(math.Round(float64(slIm.h) * float64(ServerCaptchaBgWidth) / float64(bgW)))
				}
			}
		}
	}

	end := time.Now().UTC()
	start := end.Add(-time.Duration(durMs) * time.Millisecond)
	return SliderResult{
		BgImageWidth:      ServerCaptchaBgWidth,
		BgImageHeight:     0,
		SliderImageWidth:  0,
		SliderImageHeight: serverSliderH,
		StartSlidingTime:  start.Format("2006-01-02T15:04:05.000Z"),
		EntSlidingTime:    end.Format("2006-01-02T15:04:05.000Z"),
		TrackList:         points,
	}
}

func SolveCaptchaSlider(cap *CaptchaData) (SliderResult, int, bool) {
	target, ok := SolveCaptchaTarget260(cap)
	if !ok {
		return SliderResult{}, 0, false
	}
	return GenerateFastSliderResult(target, cap), target, true
}
