package main

import (
	"image"
	"math"
)

// grayLuma 返回图像的灰度幅值矩阵（Rec601 luma），边界已裁剪。
func grayLuma(img image.Image) (g []float64, w, h int) {
	b := img.Bounds()
	w, h = b.Dx(), b.Dy()
	g = make([]float64, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r, gg, bl, _ := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			g[y*w+x] = 0.299*float64(r>>8) + 0.587*float64(gg>>8) + 0.114*float64(bl>>8)
		}
	}
	return
}

// alphaBodyMask 提取拼图块本体二值掩码（alpha>=180 -> 255，否则 0），
// 其 Sobel 梯度即为精确的拼图轮廓模板，不受背景纹理或半透明遮罩深浅影响。
func alphaBodyMask(img image.Image, w, h int) []float64 {
	b := img.Bounds()
	out := make([]float64, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			_, _, _, a := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			if a>>8 >= 180 {
				out[y*w+x] = 255.0
			}
		}
	}
	return out
}

// gradMag 计算 Sobel 梯度幅值（对光照/色调差异鲁棒）。
func gradMag(g []float64, w, h int) []float64 {
	out := make([]float64, w*h)
	for y := 1; y < h-1; y++ {
		for x := 1; x < w-1; x++ {
			i := y*w + x
			gx := -g[i-w-1] - 2*g[i-1] - g[i+w-1] + g[i-w+1] + 2*g[i+1] + g[i+w+1]
			gy := -g[i-w-1] - 2*g[i-w] - g[i-w+1] + g[i+w-1] + 2*g[i+w] + g[i+w+1]
			out[i] = math.Sqrt(gx*gx + gy*gy)
		}
	}
	return out
}

// SolveNotchBySlider260 v2：拼图轮廓 + 纹理梯度 + Y 行带引导的 NCC 缺口定位。
//
// 原理：
//  1. 滑块 PNG 的 alpha>=180 二值轮廓经 Sobel 提取后得到精确的拼图几何边缘模板，
//     叠加 0.5 权重的滑块灰度梯度（兼顾纯色天空背景与复杂纹理背景）。
//  2. 外扩 2px 包围盒，确保拼图外圈 3x3 Sobel 边缘完整落入滑窗内不被裁切。
//  3. 真实验证码滑块图（如 110x360）与底图（590x360 / 575x351）等高，拼图块在滑块中的
//     y 坐标即为缺口在底图中的 y 坐标，因此仅在 expY±5 行带内以 step=1 逐像素搜索，
//     速度提升 5 倍以上且消除跨行误匹配。
//
// 返回缺口本体左缘（对应 alpha>=200 的 tx）在 260 坐标系下的 x。
func SolveNotchBySlider260(bgBytes, slBytes []byte, bgW int) (int, bool) {
	bg, err := decodeImage(bgBytes)
	if err != nil || bg == nil {
		return 0, false
	}
	sl, err := decodeImage(slBytes)
	if err != nil || sl == nil {
		return 0, false
	}

	bgG, bw, bh := grayLuma(bg)
	if bw <= 8 || bh <= 8 {
		return 0, false
	}
	if bgW <= 0 {
		bgW = bw
	}
	bgE := gradMag(bgG, bw, bh)

	slG, sw, sh := grayLuma(sl)
	if sw <= 4 || sh <= 4 {
		return 0, false
	}
	slE := gradMag(slG, sw, sh)
	aE := gradMag(alphaBodyMask(sl, sw, sh), sw, sh)

	tpl := opaqueBBox(sl, sw, sh)
	if tpl == nil {
		return 0, false
	}
	tx, ty, tw, th := tpl[0], tpl[1], tpl[2], tpl[3]
	if tw <= 4 || th <= 4 || tx+tw > sw || ty+th > sh {
		return 0, false
	}

	// 外扩 2px 以完整保留拼图块外边缘的 Sobel 响应
	px0 := max(0, tx-2)
	py0 := max(0, ty-2)
	px1 := min(sw, tx+tw+2)
	py1 := min(sh, ty+th+2)
	pw := px1 - px0
	ph := py1 - py0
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

	tplE := make([]float64, pw*ph)
	var tMean float64
	for y := 0; y < ph; y++ {
		row := (py0 + y) * sw
		for x := 0; x < pw; x++ {
			var v float64
			if maxAE > 1e-6 && maxSE > 1e-6 {
				v = (aE[row+px0+x] / maxAE) + 0.5*(slE[row+px0+x]/maxSE)
			} else if maxAE > 1e-6 {
				v = aE[row+px0+x] / maxAE
			} else {
				v = slE[row+px0+x]
			}
			tplE[y*pw+x] = v
			tMean += v
		}
	}
	tMean /= float64(pw * ph)
	var tNorm float64
	for i, v := range tplE {
		d := v - tMean
		tplE[i] = d
		tNorm += d * d
	}
	if tNorm < 1e-9 {
		return 0, false
	}

	// 若滑块条与底图同高（tianai-captcha 标准 110x360 strip），启用 Y 行带引导 + 1px 精搜
	yGuided := sh >= bh*4/5
	var cyMin, cyMax, step int
	minThreshold := 0.25
	if yGuided {
		expY := int(math.Round(float64(py0) * float64(bh) / float64(sh)))
		cyMin = max(0, expY-5)
		cyMax = min(bh-ph, expY+5)
		if cyMin > cyMax {
			cyMin = max(0, min(bh-ph, expY))
			cyMax = cyMin
		}
		step = 1
		minThreshold = 0.16
	} else {
		cyMin = 0
		cyMax = bh - ph
		step = 2
		if bw <= 320 {
			step = 1
		}
	}

	x0 := 0
	if yGuided && bw >= 320 {
		// 真实验证码缺口不会与初始滑块原地重叠（至少向右偏移约 20px）
		x0 = max(0, px0+16)
	} else {
		minXGuess := tx * 260 / bgW
		if minXGuess > 12 {
			x0 = minXGuess - 12
		}
	}
	if x0+pw > bw {
		x0 = 0
	}

	best := -2.0
	bestCX := -1
	invArea := 1.0 / float64(pw*ph)

	for cy := cyMin; cy <= cyMax; cy += step {
		for cx := x0; cx+pw <= bw; cx += step {
			var sSum float64
			for y := 0; y < ph; y++ {
				row := (cy + y) * bw
				for x := 0; x < pw; x++ {
					sSum += bgE[row+cx+x]
				}
			}
			sMean := sSum * invArea
			var num, sNorm float64
			for y := 0; y < ph; y++ {
				row := (cy + y) * bw
				tRow := y * pw
				for x := 0; x < pw; x++ {
					d := bgE[row+cx+x] - sMean
					num += d * tplE[tRow+x]
					sNorm += d * d
				}
			}
			if sNorm < 1e-9 {
				continue
			}
			ncc := num / math.Sqrt(sNorm*tNorm)
			if ncc > best {
				best = ncc
				bestCX = cx
			}
		}
	}

	if bestCX < 0 || best < minThreshold {
		return 0, false
	}
	notchLeftX := bestCX + (tx - px0)
	return int(math.Round(float64(notchLeftX) * 260.0 / float64(bw))), true
}

// opaqueBBox 找 alpha>=200 像素的包围盒 [x,y,w,h]。
func opaqueBBox(img image.Image, w, h int) []int {
	b := img.Bounds()
	minX, minY, maxX, maxY := -1, -1, -1, -1
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			_, _, _, a := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			if a>>8 >= 200 {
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
		return nil
	}
	return []int{minX, minY, maxX - minX + 1, maxY - minY + 1}
}
