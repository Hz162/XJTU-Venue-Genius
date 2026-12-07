package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"xjtu-venue-genius/internal/venue"
)

// imageMeta 是 meta.json 数组的一项：一张验证码的全部测量数据。
type imageMeta struct {
	Index     int    `json:"index"`
	CaptchaID string `json:"captchaId"`
	BgW       int    `json:"bgW,omitempty"`
	BgH       int    `json:"bgH,omitempty"`
	SlW       int    `json:"slW,omitempty"`
	SlH       int    `json:"slH,omitempty"`
	Target260 *int   `json:"target260"` // null = 解题失败
	Margin260 *int   `json:"margin260"`
	Candidates struct {
		Raw    *int `json:"raw"`
		Margin *int `json:"margin"`
	} `json:"candidates"`
	Error string `json:"error,omitempty"`
}

// runImages 拉取 n 张真实验证码：解码 → 解题 → 落盘图片与元数据 → 生成 HTML 对照页。
// 单张失败（坏图/无暗列）记为 null 条目继续，不中断整批。
func runImages(ctx context.Context, client imageClient, opts *options, w io.Writer) error {
	outDir := opts.outDir
	if strings.TrimSpace(outDir) == "" {
		outDir = filepath.Join(".captchatest", time.Now().Format("20060102-150405"))
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return fmt.Errorf("创建输出目录失败: %w", err)
	}

	n := opts.n
	if n <= 0 {
		n = 20
	}

	metas := make([]*imageMeta, 0, n)
	for i := 1; i <= n; i++ {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		cap, err := client.GenerateCaptcha(ctx, opts.venueID)
		if err != nil {
			return fmt.Errorf("第 %d 张验证码获取失败: %w", i, err)
		}

		meta := &imageMeta{Index: i, CaptchaID: cap.ID}
		bgBytes := decodeDataURI(cap.BackgroundImage)
		slBytes := decodeDataURI(cap.SliderImage)
		d := parseDims(bgBytes, slBytes, cap)
		meta.BgW, meta.BgH = d.bgW, d.bgH
		meta.SlW, meta.SlH = d.slW, d.slH

		if bgBytes != nil {
			_ = os.WriteFile(filepath.Join(outDir, fmt.Sprintf("%03d-bg.png", i)), mustPNG(bgBytes), 0o644)
		}
		if slBytes != nil {
			_ = os.WriteFile(filepath.Join(outDir, fmt.Sprintf("%03d-sl.png", i)), mustPNG(slBytes), 0o644)
		}

		target, ok := SolveNotchBySlider260(bgBytes, slBytes, d.bgW)
		if !ok {
			target, ok = SolveNotchTarget260(bgBytes)
		}
		if ok {
			meta.Target260 = &target
			t := target // raw 口径 = 缺口左缘直映射
			meta.Candidates.Raw = &t
			if margin, ok := SliderAlphaMargin260(slBytes, d.bgW); ok {
				meta.Margin260 = &margin
				m := target - margin
				meta.Candidates.Margin = &m
			}
		} else {
			meta.Error = "未检出拼图缺口"
		}

		metas = append(metas, meta)
		fmt.Fprintf(w, "[%d/%d] id=%s target=%v margin=%v\n", i, n, cap.ID, ptrVal(meta.Target260), ptrVal(meta.Margin260))

		if i < n && opts.intervalMS > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(opts.intervalMS) * time.Millisecond):
			}
		}
	}

	metaRaw, _ := json.MarshalIndent(metas, "", "  ")
	if err := os.WriteFile(filepath.Join(outDir, "meta.json"), metaRaw, 0o644); err != nil {
		return err
	}
	html := buildImagesHTML(metas)
	if err := os.WriteFile(filepath.Join(outDir, "index.html"), []byte(html), 0o644); err != nil {
		return err
	}

	hit, total := countHits(metas)
	fmt.Fprintf(w, "\n完成：%d/%d 张检出缺口 → %s/index.html\n", hit, total, outDir)
	return nil
}

func ptrVal(p *int) any {
	if p == nil {
		return "—"
	}
	return *p
}

func countHits(metas []*imageMeta) (hit, total int) {
	for _, m := range metas {
		if m.Target260 != nil {
			hit++
		}
		total++
	}
	return
}

type dims struct {
	bgW, bgH, slW, slH int
}

// parseDims 以解码出的位图为准，服务端字段兜底（与前端 SliderCaptchaDialog 相同口径）。
func parseDims(bgBytes, slBytes []byte, cap *venue.CaptchaData) dims {
	d := dims{}
	if bgSize, ok := imageSize(bgBytes); ok {
		d.bgW, d.bgH = bgSize.X, bgSize.Y
	}
	if slSize, ok := imageSize(slBytes); ok {
		d.slW, d.slH = slSize.X, slSize.Y
	}
	if cap != nil {
		if cap.BgWidth > 0 && d.bgW == 0 {
			d.bgW = cap.BgWidth
		}
		if cap.BgHeight > 0 && d.bgH == 0 {
			d.bgH = cap.BgHeight
		}
		if cap.SliderWidth > 0 && d.slW == 0 {
			d.slW = cap.SliderWidth
		}
		if cap.SliderHeight > 0 && d.slH == 0 {
			d.slH = cap.SliderHeight
		}
	}
	return d
}

func imageSize(data []byte) (image.Point, bool) {
	if len(data) == 0 {
		return image.Point{}, false
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return image.Point{}, false
	}
	b := img.Bounds()
	return image.Point{X: b.Dx(), Y: b.Dy()}, true
}

// decodeDataURI 解 base64 data URI；非 data URI 原样当字节用。
func decodeDataURI(s string) []byte {
	if s == "" {
		return nil
	}
	if idx := strings.Index(s, "base64,"); idx >= 0 {
		raw, err := base64.StdEncoding.DecodeString(s[idx+7:])
		if err != nil {
			return nil
		}
		return raw
	}
	return nil
}

// mustPNG 把已解码字节重新编码为 PNG（统一文件格式，JPEG 也转）。
func mustPNG(data []byte) []byte {
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return data // 解不开就原样落盘
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return data
	}
	return buf.Bytes()
}

// buildImagesHTML 生成对照页：每行一张验证码，背景图上叠加蓝框（raw 口径）
// 与橙框（margin 口径，按滑块显示宽偏移），右侧滑块缩略图与数据。
func buildImagesHTML(metas []*imageMeta) string {
	var b strings.Builder
	b.WriteString(`<!doctype html><html lang="zh"><head><meta charset="utf-8">
<title>滑动验证码解题对照</title><style>
body{font-family:system-ui,sans-serif;margin:20px;background:#f5f5f5}
.row{background:#fff;border:1px solid #ddd;border-radius:8px;margin-bottom:16px;padding:12px;display:flex;gap:12px;align-items:flex-start}
.stack{position:relative;width:260px;flex:none}
.stack img{display:block;width:260px}
.box{position:absolute;border:2px solid;top:0;height:100%}
.box.raw{border-color:#2563eb}
.box.margin{border-color:#f59e0b}
.sl{width:60px;flex:none;max-height:160px;object-fit:contain}
.data{font-size:12px;line-height:1.7}
.tag{display:inline-block;padding:1px 6px;border-radius:4px;font-size:11px;margin-right:4px}
.t-raw{background:#dbeafe;color:#1d4ed8}
.t-margin{background:#fef3c7;color:#b45309}
.miss{color:#dc2626;font-weight:600}
h1{font-size:18px}.sum{font-size:13px;color:#555;margin-bottom:12px}
</style></head><body>
<h1>滑动验证码解题对照</h1>`)
	hit, total := countHits(metas)
	fmt.Fprintf(&b, `<p class="sum">检出缺口 %d/%d 张 · 蓝框=raw 口径（缺口左缘）· 橙框=margin 口径（左缘−滑块 alpha 边距）</p>`, hit, total)

	for _, m := range metas {
		bgFile := fmt.Sprintf("%03d-bg.png", m.Index)
		slFile := fmt.Sprintf("%03d-sl.png", m.Index)
		b.WriteString(`<div class="row"><div class="stack">`)
		if m.Target260 != nil {
			// 显示宽 260 = 图片真实宽，框位置按比例映射
			if m.BgW > 0 {
				rawLeft := float64(*m.Candidates.Raw) / 260 * float64(m.BgW)
				fmt.Fprintf(&b, `<img src="%s"><div class="box raw" style="left:%.1fpx"></div>`, bgFile, rawLeft)
				if m.Margin260 != nil && m.SlW > 0 {
					mLeft := float64(*m.Candidates.Margin) / 260 * float64(m.BgW)
					_ = mLeft // margin 框叠加在下一元素
					fmt.Fprintf(&b, `<div class="box margin" style="left:%.1fpx;width:%.1fpx"></div>`, mLeft, float64(m.SlW))
				}
			} else {
				fmt.Fprintf(&b, `<img src="%s"><div class="box raw" style="left:%dpx"></div>`, bgFile, *m.Candidates.Raw)
			}
		} else {
			if fileExists(bgFile) {
				fmt.Fprintf(&b, `<img src="%s">`, bgFile)
			}
			b.WriteString(`<div class="miss">未检出缺口</div>`)
		}
		b.WriteString(`</div>`)
		if fileExists(slFile) {
			fmt.Fprintf(&b, `<img class="sl" src="%s">`, slFile)
		}
		fmt.Fprintf(&b, `<div class="data"><b>#%d</b> <code>%s</code><br>`, m.Index, m.CaptchaID)
		fmt.Fprintf(&b, `bg %dx%d · sl %dx%d<br>`, m.BgW, m.BgH, m.SlW, m.SlH)
		if m.Target260 != nil {
			fmt.Fprintf(&b, `<span class="tag t-raw">raw %d</span>`, *m.Candidates.Raw)
			if m.Margin260 != nil {
				fmt.Fprintf(&b, `<span class="tag t-margin">margin %d</span>`, *m.Candidates.Margin)
			}
		} else if m.Error != "" {
			fmt.Fprintf(&b, `<span class="miss">%s</span>`, m.Error)
		}
		b.WriteString(`</div></div>`)
	}
	b.WriteString(`</body></html>`)
	return b.String()
}

func fileExists(name string) bool {
	_, err := os.Stat(name)
	return err == nil
}
