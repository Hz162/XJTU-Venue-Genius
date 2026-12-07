package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"xjtu-venue-genius/internal/venue"
)

// attemptOutcome 是单次探测的结果分类。
// passed  = 响应非 captcha 类（验证码已通过，卡在库存等业务上）
// failed  = captcha 类错误（轨迹没对上）
// success = 意外真实成单（已立即取消）
type attemptRecord struct {
	Index    int    `json:"index"`
	CaptchaID string `json:"captchaId"`
	Offset   string `json:"offset"`   // raw | margin
	Target260 *int  `json:"target260"`
	FinalX   int    `json:"finalX"`
	Outcome  string `json:"outcome"` // passed | failed | unexpected_success
	Message  string `json:"message"`
}

// ProbeReport 是 probe 模式的汇总。
type ProbeReport struct {
	BaselineOK        bool            `json:"baselineOk"`
	BaselineMessage   string          `json:"baselineMessage,omitempty"`
	Attempts          []attemptRecord `json:"attempts"`
	Passed            int             `json:"passed"`
	Failed            int             `json:"failed"`
	UnexpectedSuccess int             `json:"unexpectedSuccess"`
	ByOffset          map[string]map[string]int `json:"byOffset"` // offset -> outcome -> count
	TargetDate        string          `json:"targetDate"`
	VenueID           int             `json:"venueId"`
	VenueName         string          `json:"venueName"`
	FullSlot          *venue.AreaSlot `json:"fullSlot,omitempty"`
}

// pickFullSlot 按 UsingNum>=AllCount 找满时段。
// 注意不能用 Surplus==0：fetchSlotAction 对 status==1 的 surplus 钳到 >=1，
// 满时段的 Surplus 可能是 1（钳位陷阱）。
func pickFullSlot(slots []venue.AreaSlot) *venue.AreaSlot {
	for i := range slots {
		s := &slots[i]
		if s.AllCount > 0 && s.UsingNum >= s.AllCount {
			return s
		}
	}
	return nil
}

// resolveTargetDate 解析探测日期：空 = 今天（北京时间）。
func resolveTargetDate(date string) (string, error) {
	if strings.TrimSpace(date) == "" {
		return time.Now().In(venueBeijingLoc).Format("2006-01-02"), nil
	}
	if _, err := time.ParseInLocation("2006-01-02", date, venueBeijingLoc); err != nil {
		return "", fmt.Errorf("date 格式无效（需 YYYY-MM-DD）: %w", err)
	}
	return date, nil
}

// runProbe 执行满时段闭环探测并落盘 probe.json。
// 第一步先做"错轨基线"：在满时段提交一条必然错的轨迹（x=target+60），
// 若响应不是 captcha 类错误，说明服务器判定顺序与预期不符，probe 无效。
func runProbe(ctx context.Context, client fullClient, opts *options, w io.Writer) (*ProbeReport, error) {
	report, err := runProbeReport(ctx, client, opts, w)
	if err != nil {
		return report, err
	}
	raw, _ := json.MarshalIndent(report, "", "  ")
	outDir := opts.outDir
	if strings.TrimSpace(outDir) == "" {
		outDir = filepath.Join(".captchatest", time.Now().Format("20060102-150405-probe"))
	}
	_ = os.MkdirAll(outDir, 0o755)
	_ = os.WriteFile(filepath.Join(outDir, "probe.json"), raw, 0o644)
	return report, nil
}

func runProbeReport(ctx context.Context, client fullClient, opts *options, w io.Writer) (*ProbeReport, error) {
	date, err := resolveTargetDate(opts.date)
	if err != nil {
		return nil, err
	}

	// 选场馆
	venueID := opts.venueID
	venueName := ""
	if venueID <= 0 {
		venues, err := client.FetchVenues(ctx)
		if err != nil {
			return nil, fmt.Errorf("获取场馆列表失败: %w", err)
		}
		if len(venues) == 0 {
			return nil, fmt.Errorf("场馆列表为空")
		}
		venueID = venues[0].ID
		venueName = venues[0].Name
	}

	// 找满时段
	slots, err := client.FetchSlots(ctx, venueID, date, true)
	if err != nil {
		return nil, fmt.Errorf("获取时段失败: %w", err)
	}
	full := pickFullSlot(slots)
	if full == nil {
		return nil, fmt.Errorf("在 %s 找不到满时段（AllCount>0 且 UsingNum>=AllCount）——probe 需要一个已被订满的时段做安全探测；请换日期或场馆重试", date)
	}
	fmt.Fprintf(w, "探测目标：%s #%d %s %s（满时段，绝不产生真实订单）\n", venueName, venueID, date, full.TimeSlot)

	// 模拟浏览器动线：tobook 前先访问一次 show.html（真实用户必经页面）。
	// 推测服务端 tobook 校验「来源页已访问」；失败不影响继续（仅提示）。
	if warmer, ok := client.(showWarmer); ok {
		if err := warmer.WarmShowPage(ctx, venueID); err != nil {
			fmt.Fprintf(w, "warn: show.html 预热失败（继续尝试）: %v\n", err)
		}
	}

	n := opts.n
	if n <= 0 {
		n = 20
	}
	report := &ProbeReport{
		Attempts:  []attemptRecord{},
		ByOffset:  map[string]map[string]int{},
		TargetDate: date,
		VenueID:   venueID,
		VenueName: venueName,
		FullSlot:  full,
	}
	slotsForSubmit := []venue.AreaSlot{*full}

	// ── 错轨基线 ──
	baselineCap, err := client.GenerateCaptcha(ctx, venueID)
	if err != nil {
		return nil, fmt.Errorf("基线验证码获取失败: %w", err)
	}
	baseTarget, targetOK := SolveNotchTarget260(decodeDataURI(baselineCap.BackgroundImage))
	baseFinalX := 60
	if targetOK {
		baseFinalX = baseTarget + 60 // 必然偏离（缺口最大 ~200，+60 出界或至少偏 60）
		if baseFinalX > 259 {
			baseFinalX = baseTarget - 60
			if baseFinalX < 0 {
				baseFinalX = 0
			}
		}
	}
	baseTrack := GenerateTrack(baseFinalX, 800, 450, 0)
	baseResult := BuildSliderResult(baseTrack, ServerSliderHeight(baselineCap.SliderHeight, baselineCap.BgWidth))
	if baselineCap.BgWidth <= 0 {
		baseResult.SliderImageHeight = 50 // 服务端字段缺失时兜底
	}
	baseRes, err := client.SubmitBooking(ctx, venueID, slotsForSubmit, baselineCap.ID, baseResult)
	if err != nil {
		return nil, fmt.Errorf("基线提交失败: %w", err)
	}
	// 会话中途失效（探活通过但提交时失效）：按 dzhz VenueSession 的口径
	// USERNOTLOGINYET 属认证失效——静默重登后重取基线一次（重认证+重放一次）。
	if !baseRes.Success && strings.Contains(baseRes.Message, "USERNOTLOGINYET") {
		fmt.Fprintln(w, "基线提交时会话失效（USERNOTLOGINYET），静默重登后重放基线…")
		if err := reloginSilent(ctx, opts, w); err != nil {
			return nil, err
		}
		baselineCap, err = client.GenerateCaptcha(ctx, venueID)
		if err != nil {
			return nil, fmt.Errorf("基线验证码重取失败: %w", err)
		}
		baseTrack2 := GenerateTrack(baseFinalX, 800, 450, 0)
		baseResult = BuildSliderResult(baseTrack2, ServerSliderHeight(baselineCap.SliderHeight, baselineCap.BgWidth))
		if baselineCap.BgWidth <= 0 {
			baseResult.SliderImageHeight = 50
		}
		baseRes, err = client.SubmitBooking(ctx, venueID, slotsForSubmit, baselineCap.ID, baseResult)
		if err != nil {
			return nil, fmt.Errorf("基线重放提交失败: %w", err)
		}
		if !baseRes.Success && strings.Contains(baseRes.Message, "USERNOTLOGINYET") {
			return nil, fmt.Errorf("重放后仍 USERNOTLOGINYET——请重新运行 -mode mfa 建立新会话")
		}
	}
	if baseRes.Success {
		// 极端意外：错轨都成单了——立即取消并中止
		_, _ = client.CancelOrder(ctx, baseRes.OrderID)
		return nil, fmt.Errorf("基线错轨竟然成单（%s）——服务器不校验轨迹，probe 无意义，已取消订单", baseRes.OrderID)
	}
	if baseRes.ErrorKind == venue.ErrKindCaptcha {
		report.BaselineOK = true
		fmt.Fprintf(w, "基线通过：错轨被拒（%s）→ 服务器先验验证码 ✓\n", baseRes.Message)
	} else {
		report.BaselineMessage = baseRes.Message
		return nil, fmt.Errorf("基线不符：满时段上错轨返回 %q（kind=%s）——服务器可能先验库存后验验证码，probe 判定口径失效，已中止", baseRes.Message, baseRes.ErrorKind)
	}

	// ── 正式探测 ──
	useMargin := false
	if opts.offset == "margin" {
		useMargin = true
	}
	auto := opts.offset == "auto"

	for i := 1; i <= n; i++ {
		select {
		case <-ctx.Done():
			return report, ctx.Err()
		default:
		}

		cap, err := client.GenerateCaptcha(ctx, venueID)
		if err != nil {
			return report, fmt.Errorf("第 %d 次验证码获取失败: %w", i, err)
		}

		rec := attemptRecord{Index: i, CaptchaID: cap.ID}
		offsetName := "raw"
		if auto {
			if i%2 == 0 {
				offsetName = "margin"
			}
		} else if useMargin {
			offsetName = "margin"
		}
		rec.Offset = offsetName

		bgBytes := decodeDataURI(cap.BackgroundImage)
		slBytes := decodeDataURI(cap.SliderImage)
		effBgW := cap.BgWidth
		if effBgW <= 0 {
			if d := parseDims(bgBytes, slBytes, cap); d.bgW > 0 {
				effBgW = d.bgW
			}
		}

		// v2 解题器：拼图轮廓 + 滑块梯度 Y 行带 NCC。
		// raw 口径 = NCC 命中的缺口本体左缘；margin 口径 = 左缘 − 滑块本体边距(tx)。
		target, ok := SolveNotchBySlider260(bgBytes, slBytes, effBgW)
		if ok {
			rec.Target260 = &target
			finalX := target
			if offsetName == "margin" {
				marginBgW := effBgW
				if marginBgW <= 0 {
					marginBgW = 260
				}
				if margin, ok := SliderAlphaMargin260(slBytes, marginBgW); ok {
					finalX = target - margin
				}
			}
			rec.FinalX = finalX
			track := GenerateTrack(finalX, 0, 0, 0)
			slH := ServerSliderHeight(cap.SliderHeight, effBgW)
			if effBgW <= 0 {
				slH = 50
			}
			result := BuildSliderResult(track, slH)
			res, err := client.SubmitBooking(ctx, venueID, slotsForSubmit, cap.ID, result)
			if err != nil {
				return report, fmt.Errorf("第 %d 次提交失败: %w", i, err)
			}
			if res.Success {
				rec.Outcome = "unexpected_success"
				rec.Message = res.Message
				report.UnexpectedSuccess++
				fmt.Fprintf(w, "[%d/%d] ⚠ 意外成单 %s → 立即取消…\n", i, n, res.OrderID)
				if _, cerr := client.CancelOrder(ctx, res.OrderID); cerr != nil {
					rec.Message += "；取消失败:" + cerr.Error()
				}
			} else if res.ErrorKind == venue.ErrKindCaptcha {
				rec.Outcome = "failed"
				rec.Message = res.Message
				report.Failed++
			} else {
				rec.Outcome = "passed"
				rec.Message = res.Message
				report.Passed++
			}
		} else {
			rec.Outcome = "failed"
			rec.Message = "解题失败：未检出暗列缺口"
			report.Failed++
		}

		if report.ByOffset[offsetName] == nil {
			report.ByOffset[offsetName] = map[string]int{}
		}
		report.ByOffset[offsetName][rec.Outcome]++
		report.Attempts = append(report.Attempts, rec)

		fmt.Fprintf(w, "[%d/%d] %s 口径 x=%d → %s（%s）\n", i, n, offsetName, rec.FinalX, outcomeCN(rec.Outcome), rec.Message)

		if i < n && opts.intervalMS > 0 {
			select {
			case <-ctx.Done():
				return report, ctx.Err()
			case <-time.After(time.Duration(opts.intervalMS) * time.Millisecond):
			}
		}
	}

	fmt.Fprintf(w, "\n汇总：%d 通过（验证码已过）/ %d 失败 / %d 意外成单\n", report.Passed, report.Failed, report.UnexpectedSuccess)
	for off, m := range report.ByOffset {
		total := m["passed"] + m["failed"] + m["unexpected_success"]
		fmt.Fprintf(w, "  %s 口径：%d/%d 通过率\n", off, m["passed"]+m["unexpected_success"], total)
	}
	return report, nil
}

func outcomeCN(o string) string {
	switch o {
	case "passed":
		return "✓ 验证码通过"
	case "failed":
		return "✗ 验证码未过"
	case "unexpected_success":
		return "⚠ 意外成单"
	}
	return o
}
