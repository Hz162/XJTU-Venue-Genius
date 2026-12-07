package main

import (
	"bytes"
	"image"
	"image/jpeg"
	_ "image/png" // 注册 PNG 解码器
	"math"
)

// SolveNotchTarget260 是 frontend/lib/services/slider_solver.dart 的
// solveNotchTarget260 的 Go 逐行移植：在背景图中找暗色缺口列。
// 判定：R<60 && G<60 && B<90 的像素为暗；某列暗像素数 >= height/4（至少 1）
// 时命中；从左往右扫，第一个命中列 x 映射为 x*serverBgWidth/width。
func SolveNotchTarget260(bgBytes []byte) (int, bool) {
	img, err := decodeImage(bgBytes)
	if err != nil || img == nil {
		return 0, false
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return 0, false
	}

	rgba := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			rgba.Set(x, y, img.At(b.Min.X+x, b.Min.Y+y))
		}
	}

	counts := make([]int, w)
	for y := 0; y < h; y++ {
		row := y * w * 4
		for x := 0; x < w; x++ {
			i := row + x*4
			if rgba.Pix[i] < 60 && rgba.Pix[i+1] < 60 && rgba.Pix[i+2] < 90 {
				counts[x]++
			}
		}
	}

	threshold := h / 4
	if threshold < 1 {
		threshold = 1
	}
	for x := 0; x < w; x++ {
		if counts[x] >= threshold {
			return x * 260 / w, true
		}
	}
	return 0, false
}

// SliderAlphaMargin260 解码滑块图（PNG，含 alpha），返回不透明像素包围盒
// 左缘在 260 坐标系下的边距：round(minX * 260 / bgW)。
// 这是 D:\dzhz VenueCaptchaFixture 的口径（提交位移 = 缺口左缘 - alpha 边距）。
func SliderAlphaMargin260(slBytes []byte, bgW int) (int, bool) {
	img, err := decodeImage(slBytes)
	if err != nil || img == nil {
		return 0, false
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 || bgW <= 0 {
		return 0, false
	}

	nrgba, ok := img.(*image.NRGBA)
	if !ok {
		// 非天然 NRGBA 的图（如调色板 PNG）转一份带 alpha 的 NRGBA。
		nrgba = image.NewNRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				nrgba.Set(x, y, img.At(b.Min.X+x, b.Min.Y+y))
			}
		}
	}

	findMinX := func(minAlpha uint8) int {
		for x := 0; x < w; x++ {
			for y := 0; y < h; y++ {
				if nrgba.Pix[nrgba.PixOffset(b.Min.X+x, b.Min.Y+y)+3] >= minAlpha {
					return x
				}
			}
		}
		return -1
	}
	// 先取不透明拼图块本体左缘（alpha>=200），排除外圈半透明投影（alpha=1..80）；
	// 若整张滑块均为半透明则回退 alpha>0。
	minX := findMinX(200)
	if minX < 0 {
		minX = findMinX(1)
	}
	if minX < 0 {
		return 0, false
	}
	return int(math.Round(float64(minX) * 260 / float64(bgW))), true
}

func decodeImage(data []byte) (image.Image, error) {
	// image.Decode 依赖已注册的格式；png 上面已注册，jpeg 需显式注册
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		// 显式再试 JPEG（防注册顺序问题）
		if j, jerr := jpeg.Decode(bytes.NewReader(data)); jerr == nil {
			return j, nil
		}
		return nil, err
	}
	// 若是带 alpha 通道的 JPEG（不可能）或其它，直接返回
	return img, nil
}
