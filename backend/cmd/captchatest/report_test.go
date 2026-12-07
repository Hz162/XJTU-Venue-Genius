package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"xjtu-venue-genius/internal/venue"
)

func b64(b []byte) string { return base64.StdEncoding.EncodeToString(b) }

// fakeImageClient 返回预置验证码，记录调用次数。
type fakeImageClient struct {
	captchas []*venue.CaptchaData
	calls    int
}

func (f *fakeImageClient) GenerateCaptcha(ctx context.Context, serviceID int) (*venue.CaptchaData, error) {
	if f.calls >= len(f.captchas) {
		return nil, fmt.Errorf("no more captchas")
	}
	c := f.captchas[f.calls]
	f.calls++
	return c, nil
}

// fixtureCaptcha 构造一张夹具验证码（t 仅用于 helper 中的 fatal，可传 nilT）。
func fixtureCaptcha(id string) *venue.CaptchaData {
	bgB := darkNotchBG260(testT(), fixGapX)
	slB := dzhzFixSlider(testT())
	return &venue.CaptchaData{
		ID:              id,
		BackgroundImage: "data:image/png;base64," + b64(bgB),
		SliderImage:     "data:image/png;base64," + b64(slB),
		BgWidth:         fixBGW,
		BgHeight:        fixBGH,
		SliderWidth:     fixSL,
		SliderHeight:    fixSL,
	}
}

func testT() *testing.T { return &testing.T{} }

func TestRunImages(t *testing.T) {
	fake := &fakeImageClient{captchas: []*venue.CaptchaData{
		fixtureCaptcha("cap-1"),
		fixtureCaptcha("cap-2"),
	}}
	opts := &options{outDir: t.TempDir(), n: 2, intervalMS: 0}

	var out strings.Builder
	if err := runImages(context.Background(), fake, opts, &out); err != nil {
		t.Fatalf("runImages: %v", err)
	}

	// meta.json 存在且数据正确
	metaRaw, err := os.ReadFile(filepath.Join(opts.outDir, "meta.json"))
	if err != nil {
		t.Fatalf("meta.json missing: %v", err)
	}
	var metas []map[string]any
	if err := json.Unmarshal(metaRaw, &metas); err != nil {
		t.Fatalf("meta.json unparseable: %v", err)
	}
	if len(metas) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(metas))
	}
	m := metas[0]
	if m["captchaId"] != "cap-1" {
		t.Fatalf("captchaId = %v", m["captchaId"])
	}
	if m["target260"] != float64(fixGapX) {
		t.Fatalf("target260 = %v, want %d", m["target260"], fixGapX)
	}
	if m["margin260"] != float64(fixMarg) {
		t.Fatalf("margin260 = %v, want %d", m["margin260"], fixMarg)
	}
	cand, ok := m["candidates"].(map[string]any)
	if !ok {
		t.Fatalf("candidates missing: %v", m)
	}
	if cand["raw"] != float64(fixGapX) || cand["margin"] != float64(fixGapX-fixMarg) {
		t.Fatalf("candidates wrong: %v", cand)
	}

	// 图片文件存在
	for _, name := range []string{"001-bg.png", "001-sl.png", "002-bg.png", "002-sl.png"} {
		if _, err := os.Stat(filepath.Join(opts.outDir, name)); err != nil {
			t.Fatalf("missing %s: %v", name, err)
		}
	}

	// index.html 存在且包含关键内容
	html, err := os.ReadFile(filepath.Join(opts.outDir, "index.html"))
	if err != nil {
		t.Fatalf("index.html missing: %v", err)
	}
	h := string(html)
	if !strings.Contains(h, "cap-1") || !strings.Contains(h, "001-bg.png") {
		t.Fatal("index.html lacks captcha entries")
	}
	if !strings.Contains(h, "141") {
		t.Fatal("index.html lacks margin offset value")
	}
}

func TestRunImagesDecodeFailure(t *testing.T) {
	// 坏图不应中断：记录为失败条目并继续
	fake := &fakeImageClient{captchas: []*venue.CaptchaData{
		{ID: "bad", BackgroundImage: "not-a-data-uri", SliderImage: "also-bad"},
		fixtureCaptcha("cap-ok"),
	}}
	opts := &options{outDir: t.TempDir(), n: 2, intervalMS: 0}
	var out strings.Builder
	if err := runImages(context.Background(), fake, opts, &out); err != nil {
		t.Fatalf("runImages should not fail on bad image: %v", err)
	}
	metaRaw, _ := os.ReadFile(filepath.Join(opts.outDir, "meta.json"))
	var metas []map[string]any
	_ = json.Unmarshal(metaRaw, &metas)
	if len(metas) != 2 {
		t.Fatalf("expected 2 entries (bad one recorded), got %d", len(metas))
	}
	if metas[0]["target260"] != nil {
		t.Fatalf("bad entry should have null target, got %v", metas[0]["target260"])
	}
	if metas[1]["captchaId"] != "cap-ok" {
		t.Fatalf("second entry missing: %v", metas[1])
	}
}
