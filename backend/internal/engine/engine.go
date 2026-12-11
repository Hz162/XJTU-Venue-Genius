package engine

import (
	"context"
	crand "crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	mrand "math/rand/v2"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/errgroup"

	"xjtu-venue-genius/internal/auth"
	"xjtu-venue-genius/internal/config"
	"xjtu-venue-genius/internal/matcher"
	"xjtu-venue-genius/internal/session"
	"xjtu-venue-genius/internal/vault"
	"xjtu-venue-genius/internal/venue"
)

const (
	StateIdle            = "idle"
	StateRunning         = "running"
	StateAwaitingCaptcha = "awaiting_captcha"
	StateSubmitting      = "submitting"

	pendingTTL             = 90 * time.Second
	slotTakenCooldown      = 30 * time.Second
	sprintWatchProtectLead = 30 * time.Second
	maxRecentLogs          = 120
)

var (
	ErrBookingConflict = errors.New("当前已有待处理的滑块验证弹窗")
	ErrPendingNotFound = errors.New("待确认预订不存在或已过期")
)

type PendingBooking struct {
	PendingID   string            `json:"pendingId"`
	Source      string            `json:"source"`
	RuleID      string            `json:"ruleId,omitempty"`
	RuleName    string            `json:"ruleName,omitempty"`
	VenueID     int               `json:"venueId"`
	VenueName   string            `json:"venueName"`
	Date        string            `json:"date"`
	Slots       []venue.AreaSlot  `json:"slots"`
	TotalPrice  float64           `json:"totalPrice"`
	Captcha     venue.CaptchaData `json:"captcha"`
	BackupCount int               `json:"backupCount"`
	Notice      string            `json:"notice,omitempty"`
	ExpiresAt   time.Time         `json:"expiresAt"`
}

type SprintCountdown struct {
	RuleID             string            `json:"ruleId"`
	RuleName           string            `json:"ruleName"`
	VenueName          string            `json:"venueName"`
	ReleaseAt          time.Time         `json:"releaseAt"`
	TargetDate         string            `json:"targetDate"`
	RemainingMs        int64             `json:"remainingMs"`
	Phase              string            `json:"phase"`
	ProbeStartsAt      time.Time         `json:"probeStartsAt"`
	EstimatedReleaseAt *time.Time        `json:"estimatedReleaseAt,omitempty"`
	Readiness          *SessionReadiness `json:"readiness,omitempty"`
}

type StatusSnapshot struct {
	State             string              `json:"state"`
	Running           bool                `json:"running"`
	StartedAt         *time.Time          `json:"startedAt,omitempty"`
	PollCount         int64               `json:"pollCount"`
	LastPollAt        *time.Time          `json:"lastPollAt,omitempty"`
	ActiveRuleCount   int                 `json:"activeRuleCount"`
	NextSprint        *SprintCountdown    `json:"nextSprint,omitempty"`
	Pending           *PendingBooking     `json:"pending,omitempty"`
	ClockOffsetMs     int64               `json:"clockOffsetMs"`
	ClockEstimate     venue.ClockEstimate `json:"clockEstimate"`
	HasMemoryPassword bool                `json:"hasMemoryPassword"`
	RecentLogs        []LogEntry          `json:"recentLogs"`
}

type SubmitOutcome struct {
	Result       *venue.BookingResult `json:"result"`
	Payment      *venue.PayResult     `json:"payment,omitempty"`
	NextPending  *PendingBooking      `json:"nextPending,omitempty"`
	EnginePaused bool                 `json:"enginePaused"`
}

type pinnedSprint struct {
	configKey  string
	releaseAt  time.Time
	targetDate string
	window     sprintWindow
}

type Engine struct {
	mu          sync.Mutex
	store       *config.Store
	vault       *vault.Store
	mgr         *session.Manager
	authSvc     *auth.Service
	api         venue.API
	broadcaster *Broadcaster
	nowFn       func() time.Time

	state            string
	running          bool
	cancel           context.CancelFunc
	startedAt        *time.Time
	pollCount        int64
	lastPollAt       *time.Time
	clockOffsetNs    atomic.Int64
	clockEstimate    venue.ClockEstimate
	clockSyncing     bool
	clockLastAttempt time.Time
	warmupStatus     map[string]SessionReadiness
	readinessFlight  sessionReadinessFlight
	lateCheckedRules map[string]bool
	netErrors        int
	preWarmedRules   map[string]bool
	pinnedSprints    map[string]pinnedSprint
	cooldowns        map[string]time.Time

	pending         *PendingBooking
	pendingReserved bool
	pendingKey      string
	backups         []matcher.Candidate
	pendingTimer    *time.Timer
	logs            []LogEntry
}

func New(
	store *config.Store,
	mgr *session.Manager,
	authSvc *auth.Service,
	api venue.API,
	broadcaster *Broadcaster,
	nowFn func() time.Time,
) *Engine {
	if nowFn == nil {
		nowFn = time.Now
	}
	return &Engine{
		store:            store,
		mgr:              mgr,
		authSvc:          authSvc,
		api:              api,
		broadcaster:      broadcaster,
		nowFn:            nowFn,
		state:            StateIdle,
		preWarmedRules:   make(map[string]bool),
		warmupStatus:     make(map[string]SessionReadiness),
		lateCheckedRules: make(map[string]bool),
		pinnedSprints:    make(map[string]pinnedSprint),
		cooldowns:        make(map[string]time.Time),
		logs:             make([]LogEntry, 0, maxRecentLogs),
	}
}

func (e *Engine) SetVault(v *vault.Store) {
	e.mu.Lock()
	e.vault = v
	e.mu.Unlock()
}

func (e *Engine) now() time.Time {
	return e.nowFn()
}

func sprintConfigKey(r config.WatchRule) string {
	if r.SprintConfig == nil {
		return ""
	}
	return fmt.Sprintf("%s|%s|%s|%s|%d|%d|%d",
		r.SprintConfig.ReleaseDate,
		r.SprintConfig.ReleaseTime,
		r.DateMode,
		r.FixedDate,
		r.RelativeDays, r.SprintConfig.ProbeLeadMs, r.SprintConfig.BurstSeconds,
	)
}

func (e *Engine) resolvePinnedSprintLocked(r config.WatchRule, now time.Time) (time.Time, string, error) {
	if r.SprintConfig == nil {
		return time.Time{}, "", fmt.Errorf("missing sprintConfig")
	}
	key := sprintConfigKey(r)
	if r.Progress != nil && r.Progress.SprintTiming != nil {
		pinned, err := restoreSprintTiming(r)
		if err != nil {
			return time.Time{}, "", err
		}
		pinned.configKey = key
		e.pinnedSprints[r.ID] = pinned
		return pinned.releaseAt, pinned.targetDate, nil
	}
	if existing, ok := e.pinnedSprints[r.ID]; ok && existing.configKey == key {
		if !existing.window.frozen {
			existing.window = makeSprintWindow(existing.releaseAt, *r.SprintConfig, e.clockEstimate, now, e.store.Get().Settings.ClockSyncEnabled)
			existing.window.frozen = !now.Before(existing.window.protectStart)
			e.pinnedSprints[r.ID] = existing
		}
		return existing.releaseAt, existing.targetDate, nil
	}
	rel, err := resolveProgressRelease(r, now)
	if err != nil {
		return time.Time{}, "", err
	}
	var targetDate string
	if r.Progress != nil {
		targetDate, err = config.ResolveTargetDate(r, now)
		if err != nil {
			return time.Time{}, "", err
		}
	} else if r.DateMode == "fixed" {
		targetDate = r.FixedDate
	} else {
		anchor := time.Date(rel.Year(), rel.Month(), rel.Day(), 0, 0, 0, 0, config.BeijingLoc)
		targetDate = anchor.AddDate(0, 0, r.RelativeDays).Format("2006-01-02")
	}
	w := makeSprintWindow(rel, *r.SprintConfig, e.clockEstimate, now, e.store.Get().Settings.ClockSyncEnabled)
	w.frozen = !now.Before(w.protectStart)
	e.pinnedSprints[r.ID] = pinnedSprint{
		configKey:  key,
		releaseAt:  rel,
		targetDate: targetDate,
		window:     w,
	}
	return rel, targetDate, nil
}

func (e *Engine) consecutiveNetErrors() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.netErrors
}

func (e *Engine) Start() error {
	e.mu.Lock()
	if e.state == StateSubmitting || e.pendingReserved {
		e.mu.Unlock()
		return ErrBookingConflict
	}
	if e.running {
		e.mu.Unlock()
		return nil
	}
	cfg := e.store.Get()
	enabledCount := 0
	for _, r := range cfg.Rules {
		if unsettledProgress(r) {
			e.mu.Unlock()
			return fmt.Errorf("请先核对待确认订单或完成付款，再启动监控")
		}
		if r.Enabled {
			enabledCount++
		}
	}
	if enabledCount == 0 {
		e.mu.Unlock()
		return fmt.Errorf("请至少启用一条监控或冲刺规则")
	}

	ctx, cancel := context.WithCancel(context.Background())
	now := e.nowFn()
	e.running = true
	e.cancel = cancel
	e.startedAt = &now
	e.netErrors = 0
	e.preWarmedRules = make(map[string]bool)
	e.warmupStatus = make(map[string]SessionReadiness)
	e.lateCheckedRules = make(map[string]bool)
	e.pinnedSprints = make(map[string]pinnedSprint)
	if e.pending == nil && !e.pendingReserved {
		e.state = StateRunning
	}
	syncClock := cfg.Settings.ClockSyncEnabled
	e.mu.Unlock()

	if syncClock {
		go e.syncClockOffset(ctx)
	}

	e.appendLog("info", fmt.Sprintf("引擎已启动，当前启用 %d 条规则", enabledCount))
	e.publishStatus()

	go e.loop(ctx)
	return nil
}

func (e *Engine) Stop() {
	e.mu.Lock()
	if !e.running && e.pending == nil && !e.pendingReserved {
		e.mu.Unlock()
		return
	}
	if e.cancel != nil {
		e.cancel()
		e.cancel = nil
	}
	e.running = false
	e.pinnedSprints = make(map[string]pinnedSprint)
	if e.state == StateSubmitting {
		e.mu.Unlock()
		e.appendLog("info", "已停止后续预约，正在等待当前提交结果")
		e.publishStatus()
		return
	}
	if e.pending != nil && e.pending.Source == "engine" {
		e.clearPendingLocked()
	}
	if e.pending == nil && !e.pendingReserved {
		e.state = StateIdle
	}
	e.mu.Unlock()

	e.appendLog("info", "引擎已停止")
	e.publishStatus()
}

func (e *Engine) loop(ctx context.Context) {
	for {
		if ctx.Err() != nil {
			return
		}
		delay := e.runSingleTick(ctx)
		if delay <= 0 {
			delay = 100 * time.Millisecond
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

type targetKey struct {
	venueID int
	date    string
}

type activeRuleEntry struct {
	rule       config.WatchRule
	targetDate string
	isSprint   bool
}

func (e *Engine) runSingleTick(ctx context.Context) time.Duration {
	e.mu.Lock()
	if e.pending != nil || e.pendingReserved || e.state == StateSubmitting {
		e.mu.Unlock()
		return 300 * time.Millisecond
	}
	e.mu.Unlock()

	cfg := e.store.Get()
	now := e.now()
	for _, r := range cfg.Rules {
		if unsettledProgress(r) {
			e.Stop()
			return time.Second
		}
	}

	var (
		sprintProtectActive bool
		sprintBurstActive   bool
		minBurstIntervalMs  = 1000
		earlyProbeOnly      = true
		dueEntries          []activeRuleEntry
		enabledCount        int
		nearestWait         = time.Duration(cfg.Settings.WatchIntervalMs) * time.Millisecond
	)

	for _, r := range cfg.Rules {
		if !r.Enabled || completedProgress(r) {
			continue
		}
		if date, err := config.ResolveTargetDate(r, now); err == nil && goalWindowEnded(r, date, now) {
			e.expireRule(r, date)
			continue
		}
		enabledCount++
		if r.Mode != "sprint" || r.SprintConfig == nil {
			continue
		}
		sc := *r.SprintConfig
		e.mu.Lock()
		relTime, targetDate, err := e.resolvePinnedSprintLocked(r, now)
		window := e.pinnedSprints[r.ID].window
		e.mu.Unlock()
		if err != nil {
			continue
		}
		_ = relTime
		preWarmDur := time.Duration(sc.PreWarmSeconds) * time.Second
		burstEnd := window.burstEnd
		burstStart := window.probeStart
		protectStart := window.protectStart

		if now.After(burstEnd) {
			e.mu.Lock()
			delete(e.pinnedSprints, r.ID)
			e.mu.Unlock()
			if sc.AfterBurst == "watch" {
				_ = e.store.ConvertRuleToWatch(r.ID, targetDate)
				e.appendLog("info", fmt.Sprintf("规则「%s」冲刺窗结束，已自动转为捡漏监控", r.Name))
			} else {
				e.expireRule(r, targetDate)
				e.appendLog("info", fmt.Sprintf("规则「%s」冲刺窗结束，已自动停用", r.Name))
			}
			continue
		}

		if !now.Before(protectStart.Add(sprintWatchProtectLead-preWarmDur)) && now.Before(burstStart) {
			e.mu.Lock()
			alreadyPreWarmed := e.preWarmedRules[r.ID]
			if !alreadyPreWarmed {
				e.preWarmedRules[r.ID] = true
			}
			e.mu.Unlock()
			if !alreadyPreWarmed {
				ruleCopy := r
				go e.runPreWarm(ctx, ruleCopy)
			}
		}

		if !now.Before(protectStart.Add(sprintWatchProtectLead-10*time.Second)) && now.Before(burstStart) {
			e.mu.Lock()
			checked := e.lateCheckedRules[r.ID]
			e.lateCheckedRules[r.ID] = true
			e.mu.Unlock()
			if !checked {
				go e.checkSessionReady(ctx, r, "late")
			}
		}

		if !now.Before(protectStart) && !now.After(burstEnd) {
			sprintProtectActive = true
		}

		if !now.Before(burstStart) && !now.After(burstEnd) {
			sprintBurstActive = true
			interval := sc.BurstIntervalMs
			if now.Before(window.fastStart) {
				interval = max(interval, int(earlyProbeInterval/time.Millisecond))
			} else {
				earlyProbeOnly = false
				if now.After(window.fastStart.Add(sprintFastBurstDuration)) {
					interval = max(interval, int(sprintTailBurstInterval/time.Millisecond))
				}
			}
			if interval < minBurstIntervalMs {
				minBurstIntervalMs = interval
			}
			dueEntries = append(dueEntries, activeRuleEntry{rule: r, targetDate: targetDate, isSprint: true})
		} else if until := burstStart.Sub(now); until > 0 && until < nearestWait {
			nearestWait = until
		}
	}

	if !sprintProtectActive {
		for _, r := range cfg.Rules {
			if !r.Enabled || completedProgress(r) || r.Mode == "sprint" {
				continue
			}
			tDate, err := config.ResolveTargetDate(r, now)
			if err != nil {
				continue
			}
			if goalWindowEnded(r, tDate, now) {
				continue
			}
			dueEntries = append(dueEntries, activeRuleEntry{rule: r, targetDate: tDate, isSprint: false})
		}
	}

	if enabledCount == 0 {
		e.Stop()
		return time.Second
	}

	if len(dueEntries) == 0 {
		e.publishStatus()
		if nearestWait > 500*time.Millisecond {
			return 500 * time.Millisecond
		}
		return max(50*time.Millisecond, nearestWait)
	}

	targetMap := make(map[targetKey][]activeRuleEntry)
	rulesByID := make(map[string]config.WatchRule, len(dueEntries))
	for _, ent := range dueEntries {
		k := targetKey{venueID: ent.rule.VenueID, date: ent.targetDate}
		targetMap[k] = append(targetMap[k], ent)
		rulesByID[ent.rule.ID] = ent.rule
	}

	type fetchResult struct {
		key   targetKey
		slots []venue.AreaSlot
		err   error
		limit int
	}

	results := make([]fetchResult, 0, len(targetMap))
	var resMu sync.Mutex

	if sprintBurstActive && earlyProbeOnly {
		ctx = venue.WithQueryInterval(ctx, earlyProbeInterval)
	}
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(2)
	for k := range targetMap {
		tk := k
		g.Go(func() error {
			reqCtx, cancel := context.WithTimeout(gctx, 8*time.Second)
			defer cancel()
			limit, limitErr := e.ensureBookingLimit(reqCtx, tk.venueID, targetMap[tk][0].rule.VenueName)
			for _, entry := range targetMap[tk][1:] {
				if limitErr != nil {
					break
				}
				otherLimit, err := e.ensureBookingLimit(reqCtx, tk.venueID, entry.rule.VenueName)
				limitErr = err
				limit = min(limit, otherLimit)
			}
			if limitErr != nil {
				resMu.Lock()
				results = append(results, fetchResult{key: tk, err: limitErr})
				resMu.Unlock()
				return nil
			}
			slots, err := e.api.FetchSlots(reqCtx, tk.venueID, tk.date, false)
			resMu.Lock()
			results = append(results, fetchResult{key: tk, slots: slots, err: err, limit: limit})
			resMu.Unlock()
			return nil
		})
	}
	_ = g.Wait()

	pollAt := e.nowFn()
	e.mu.Lock()
	e.pollCount++
	e.lastPollAt = &pollAt
	cooldownSnapshot := make(map[string]time.Time, len(e.cooldowns))
	for k, exp := range e.cooldowns {
		if exp.After(now) {
			cooldownSnapshot[k] = exp
		} else {
			delete(e.cooldowns, k)
		}
	}
	e.mu.Unlock()

	var (
		allCandidates  []matcher.Candidate
		hadNetErr      bool
		hadAuthErr     bool
		hadRateLimited bool
		rateLimitDelay = 3 * time.Second
	)

	for _, r := range results {
		if r.err != nil {
			var rateErr *venue.RateLimitError
			if errors.As(r.err, &rateErr) {
				hadRateLimited = true
				rateLimitDelay = max(rateLimitDelay, rateErr.RetryAfter)
				e.appendLog("warn", fmt.Sprintf("场馆 #%d (%s) 触发网关频控（%s），自动冷却退避 %.0f 秒",
					r.key.venueID, r.key.date, rateErr.Error(), rateErr.RetryAfter.Seconds()))
				continue
			}
			var notice *venue.NoticeError
			if errors.As(r.err, &notice) {
				if strings.Contains(notice.Message, "请求频繁") || strings.Contains(notice.Message, "频繁") {
					hadRateLimited = true
					e.appendLog("warn", fmt.Sprintf("场馆 #%d (%s) 触发网关频控（%s），自动冷却退避 3 秒", r.key.venueID, r.key.date, notice.Message))
				} else {
					e.appendLog("info", fmt.Sprintf("场馆 #%d (%s): %s", r.key.venueID, r.key.date, notice.Message))
				}
				continue
			}
			if errors.Is(r.err, venue.ErrAuthExpired) {
				hadAuthErr = true
				continue
			}
			hadNetErr = true
			e.appendLog("warn", fmt.Sprintf("查询场馆 #%d (%s) 失败: %v", r.key.venueID, r.key.date, r.err))
			continue
		}
		for _, ent := range targetMap[r.key] {
			available := unoccupiedSlots(cfg.Rules, r.key.venueID, r.key.date, r.slots)
			cands := matcher.MatchRule(ent.rule, ent.targetDate, available, now, cooldownSnapshot, r.limit)
			allCandidates = append(allCandidates, cands...)
		}
	}

	if hadAuthErr {
		e.handleAuthExpired(ctx)
		return 2 * time.Second
	}

	if hadRateLimited {
		e.publishStatus()
		return rateLimitDelay
	}

	if len(allCandidates) > 0 {
		ranked := matcher.RankCandidates(allCandidates, rulesByID)
		e.mu.Lock()
		e.netErrors = 0
		e.mu.Unlock()
		if cfg.Settings.AutoSolveCaptcha {
			return e.autoGrabRankedCandidates(ctx, ranked)
		}
		if err := e.lockCandidateForCaptcha(ctx, ranked[0], ranked[1:], ""); err != nil {
			e.appendLog("warn", fmt.Sprintf("命中后拉取滑块失败: %v", err))
		}
		return 300 * time.Millisecond
	}

	if hadNetErr {
		e.mu.Lock()
		e.netErrors++
		n := e.netErrors
		e.mu.Unlock()
		backoff := time.Second << min(n-1, 4)
		if backoff > 30*time.Second {
			backoff = 30 * time.Second
		}
		e.publishStatus()
		return backoff
	}

	e.mu.Lock()
	e.netErrors = 0
	e.mu.Unlock()
	e.publishStatus()

	if sprintBurstActive {
		return time.Duration(minBurstIntervalMs) * time.Millisecond
	}
	baseMs := cfg.Settings.WatchIntervalMs
	jitter := int(float64(baseMs) * (0.9 + mrand.Float64()*0.2))
	return time.Duration(jitter) * time.Millisecond
}

func (e *Engine) runPreWarm(ctx context.Context, rule config.WatchRule) {
	e.checkSessionReady(ctx, rule, "early")
	e.syncClockOffset(ctx)
	if e.mgr != nil && e.mgr.IsLoggedIn() && e.MetadataRefreshAllowed() {
		if refresher, ok := e.api.(interface{ RefreshMetadataIfDue(context.Context) error }); ok {
			refreshCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			if err := refresher.RefreshMetadataIfDue(refreshCtx); err != nil {
				e.appendLog("warn", fmt.Sprintf("场馆参数暂未更新：%v", err))
			}
		}
	}
}

func (e *Engine) handleAuthExpired(ctx context.Context) {
	if e.authSvc == nil {
		e.Stop()
		e.broadcaster.Publish(Event{Type: "auth_expired", Data: map[string]string{"message": "登录态已失效，请重新登录"}})
		return
	}
	if !e.mgr.HasMemoryPassword() {
		e.mu.Lock()
		vs := e.vault
		e.mu.Unlock()
		if vs != nil {
			if creds, err := vs.Load(); err == nil && creds.Account != "" && creds.LoginPassword != "" {
				e.mgr.SetCredentials(creds.Account, creds.LoginPassword)
			}
		}
	}
	err := e.authSvc.SilentRelogin(ctx)
	if err == nil {
		e.appendLog("success", "检测到会话失效，已静默重新登录成功")
		return
	}
	if errors.Is(err, auth.ErrRateLimited) || errors.Is(err, auth.ErrCASThrottled) {
		e.appendLog("warn", fmt.Sprintf("暂无法验证或恢复登录（%v），保持当前状态并冷却后重试", err))
		return
	}
	var mfaErr *auth.MFANeededError
	if errors.As(err, &mfaErr) {
		e.appendLog("warn", "登录需要短信/邮箱二次认证，已暂停引擎等待手动验证")
		e.Stop()
		e.broadcaster.Publish(Event{Type: "auth_mfa_required", Data: mfaErr})
		return
	}
	e.appendLog("warn", fmt.Sprintf("登录态失效且无法静默重登（%v），已暂停引擎等待重新登录", err))
	e.Stop()
	e.broadcaster.Publish(Event{Type: "auth_expired", Data: map[string]string{"message": err.Error()}})
}

func (e *Engine) lockCandidateForCaptcha(ctx context.Context, primary matcher.Candidate, backups []matcher.Candidate, notice string) error {
	e.mu.Lock()
	if e.pending != nil || e.pendingReserved {
		e.mu.Unlock()
		return ErrBookingConflict
	}
	e.pendingReserved = true
	e.mu.Unlock()

	return e.lockCandidateWithReservation(ctx, primary, backups, notice)
}

func (e *Engine) lockCandidateWithReservation(ctx context.Context, primary matcher.Candidate, backups []matcher.Candidate, notice string) error {
	capData, err := e.api.GenerateCaptcha(ctx, primary.VenueID)
	if err != nil {
		e.mu.Lock()
		e.pendingReserved = false
		if e.pending == nil {
			if e.running {
				e.state = StateRunning
			} else {
				e.state = StateIdle
			}
		}
		e.mu.Unlock()
		if errors.Is(err, venue.ErrAuthExpired) {
			e.handleAuthExpired(ctx)
		}
		return err
	}
	return e.lockCandidateWithLoadedCaptcha(primary, backups, capData, notice)
}

func (e *Engine) lockCandidateWithLoadedCaptcha(primary matcher.Candidate, backups []matcher.Candidate, capData *venue.CaptchaData, notice string) error {
	pb := &PendingBooking{
		PendingID:   newPendingID(),
		Source:      "engine",
		RuleID:      primary.RuleID,
		RuleName:    primary.RuleName,
		VenueID:     primary.VenueID,
		VenueName:   primary.VenueName,
		Date:        primary.Date,
		Slots:       append([]venue.AreaSlot(nil), primary.Slots...),
		TotalPrice:  primary.TotalPrice,
		Captcha:     *capData,
		BackupCount: len(backups),
		Notice:      notice,
		ExpiresAt:   e.nowFn().Add(pendingTTL),
	}

	e.mu.Lock()
	e.pendingReserved = false
	e.pending = pb
	e.pendingKey = primary.Key
	e.backups = append([]matcher.Candidate(nil), backups...)
	e.state = StateAwaitingCaptcha
	e.armPendingTimerLocked(pb.PendingID)
	e.mu.Unlock()

	e.appendLog("success", fmt.Sprintf("命中目标：%s %s（%d 个时段，¥%.0f），请手动滑动验证码",
		pb.VenueName, pb.Date, len(pb.Slots), pb.TotalPrice))
	e.broadcaster.Publish(Event{Type: "match_ready", Data: clonePending(pb)})
	e.publishStatus()
	return nil
}

func isGlobalAccountBlockMessage(msg string) bool {
	for _, kw := range []string{"未支付", "待支付", "黑名单"} {
		if strings.Contains(msg, kw) {
			return true
		}
	}
	return false
}

func (e *Engine) autoGrabRankedCandidates(ctx context.Context, ranked []matcher.Candidate) time.Duration {
	e.mu.Lock()
	if e.pending != nil || e.pendingReserved || e.state == StateSubmitting {
		e.mu.Unlock()
		return 100 * time.Millisecond
	}
	e.pendingReserved = true
	e.state = StateSubmitting
	e.mu.Unlock()

	releaseReservation := func() {
		e.mu.Lock()
		e.pendingReserved = false
		if e.pending == nil {
			if e.running {
				e.state = StateRunning
			} else {
				e.state = StateIdle
			}
		}
		e.mu.Unlock()
	}

	skippedRules := make(map[string]bool)

	for idx, cand := range ranked {
		if cand.RuleID != "" && skippedRules[cand.RuleID] {
			continue
		}
		rest := ranked[idx+1:]
		for attempt := 0; attempt < 3; attempt++ {
			capData, err := e.api.GenerateCaptcha(ctx, cand.VenueID)
			if err != nil {
				releaseReservation()
				var rateErr *venue.RateLimitError
				if errors.As(err, &rateErr) {
					e.appendLog("warn", fmt.Sprintf("自动抢场拉取滑块触发频控（%s），退避 %.0f 秒", rateErr.Error(), rateErr.RetryAfter.Seconds()))
					return rateErr.RetryAfter
				}
				if errors.Is(err, auth.ErrRateLimited) || errors.Is(err, auth.ErrCASThrottled) {
					e.appendLog("warn", fmt.Sprintf("自动抢场拉取滑块暂缓（%v），冷却 3 秒", err))
					return 3 * time.Second
				}
				if errors.Is(err, venue.ErrAuthExpired) {
					e.handleAuthExpired(ctx)
					return 2 * time.Second
				}
				e.appendLog("warn", fmt.Sprintf("自动抢场拉取验证码失败: %v", err))
				return 300 * time.Millisecond
			}

			slider, target260, ok := venue.SolveCaptchaSlider(capData)
			if !ok {
				_ = e.lockCandidateWithLoadedCaptcha(cand, rest, capData, "自动识别置信度不足，请手动滑动验证")
				return 300 * time.Millisecond
			}

			pb := &PendingBooking{Source: "engine", RuleID: cand.RuleID, RuleName: cand.RuleName, VenueID: cand.VenueID, VenueName: cand.VenueName, Date: cand.Date, Slots: append([]venue.AreaSlot(nil), cand.Slots...), TotalPrice: cand.TotalPrice}
			if err := e.beginBookingAttempt(ctx, pb); err != nil {
				releaseReservation()
				e.appendLog("warn", err.Error())
				return time.Second
			}
			res, err := e.api.SubmitBooking(ctx, cand.VenueID, cand.Slots, capData.ID, slider)
			if err != nil {
				releaseReservation()
				var rateErr *venue.RateLimitError
				if errors.As(err, &rateErr) {
					if clearErr := e.clearRejectedAttempt(pb); clearErr != nil {
						e.pauseUncertain(pb, clearErr.Error())
						return time.Second
					}
					e.appendLog("warn", fmt.Sprintf("提交预约触发网关频控（%s），冷却退避 %.0f 秒后继续", rateErr.Error(), rateErr.RetryAfter.Seconds()))
					return rateErr.RetryAfter
				}
				if errors.Is(err, venue.ErrAuthExpired) {
					if clearErr := e.clearRejectedAttempt(pb); clearErr != nil {
						e.pauseUncertain(pb, clearErr.Error())
						return time.Second
					}
					e.handleAuthExpired(ctx)
					return 2 * time.Second
				}
				e.pauseUncertain(pb, err.Error())
				return time.Second
			}
			if res == nil {
				e.pauseUncertain(pb, "服务器未返回预约结果")
				return time.Second
			}

			if res.Success {
				pb := &PendingBooking{
					Source:     "engine",
					RuleID:     cand.RuleID,
					RuleName:   cand.RuleName,
					VenueID:    cand.VenueID,
					VenueName:  cand.VenueName,
					Date:       cand.Date,
					Slots:      append([]venue.AreaSlot(nil), cand.Slots...),
					TotalPrice: cand.TotalPrice,
				}
				slotDesc := ""
				if len(cand.Slots) > 0 {
					slotDesc = cand.Slots[0].TimeSlot + " " + cand.Slots[0].AreaName
				}
				e.appendLog("info", fmt.Sprintf("极速自动解题通过 (x=%d)：%s %s %s", target260, cand.VenueName, cand.Date, slotDesc))
				e.finalizeSuccessfulBooking(ctx, pb, res)
				return 50 * time.Millisecond
			}
			if res.ErrorKind == venue.ErrKindCaptcha || res.ErrorKind == venue.ErrKindAccountBlock || res.ErrorKind == venue.ErrKindSlotTaken {
				if err := e.clearRejectedAttempt(pb); err != nil {
					e.pauseUncertain(pb, err.Error())
					return time.Second
				}
			}

			switch res.ErrorKind {
			case venue.ErrKindCaptcha:
				e.appendLog("warn", fmt.Sprintf("自动滑块校验重试 (%d/3)：%s", attempt+1, res.Message))
				if attempt == 2 {
					_ = e.lockCandidateWithReservation(ctx, cand, rest, "自动滑块连续未过，请手动辅助滑动")
					return 300 * time.Millisecond
				}
				continue

			case venue.ErrKindSlotTaken:
				e.mu.Lock()
				if cand.Key != "" {
					e.cooldowns[cand.Key] = e.now().Add(slotTakenCooldown)
				}
				e.mu.Unlock()
				areaDesc := ""
				if len(cand.Slots) > 0 {
					areaDesc = cand.Slots[0].TimeSlot + " " + cand.Slots[0].AreaName
				}
				e.appendLog("warn", fmt.Sprintf("场地 %s %s 已被抢占（%s），立即递补同时间/备选同类场地...", cand.VenueName, areaDesc, res.Message))
				goto nextCandidate

			case venue.ErrKindAccountBlock:
				otherEnabled := 0
				for _, r := range e.store.Get().Rules {
					if r.Enabled && r.ID != cand.RuleID {
						otherEnabled++
					}
				}
				if !isGlobalAccountBlockMessage(res.Message) && otherEnabled > 0 && cand.RuleID != "" {
					_ = e.store.SetRuleEnabled(cand.RuleID, false)
					skippedRules[cand.RuleID] = true
					e.appendLog("warn", fmt.Sprintf("规则「%s」已达场馆预约限制（%s），停用该规则并继续满足其余场馆需求", cand.RuleName, res.Message))
					goto nextCandidate
				}
				e.mu.Lock()
				e.pendingReserved = false
				e.clearPendingLocked()
				if e.cancel != nil {
					e.cancel()
					e.cancel = nil
				}
				e.running = false
				e.state = StateIdle
				e.mu.Unlock()
				e.appendLog("error", fmt.Sprintf("账号级限制，引擎已暂停：%s", res.Message))
				e.broadcaster.Publish(Event{Type: "booking_result", Data: res})
				e.publishStatus()
				return 300 * time.Millisecond

			default:
				e.pauseUncertain(pb, res.Message)
				return 300 * time.Millisecond
			}
		}
	nextCandidate:
	}

	releaseReservation()
	e.publishStatus()
	return 100 * time.Millisecond
}

func (e *Engine) armPendingTimerLocked(pendingID string) {
	if e.pendingTimer != nil {
		e.pendingTimer.Stop()
	}
	e.pendingTimer = time.AfterFunc(pendingTTL, func() {
		e.expirePending(pendingID)
	})
}

func (e *Engine) expirePending(pendingID string) {
	e.mu.Lock()
	if e.state == StateSubmitting {
		e.mu.Unlock()
		return
	}
	if e.pending == nil || e.pending.PendingID != pendingID {
		e.mu.Unlock()
		return
	}
	if e.pendingKey != "" {
		e.cooldowns[e.pendingKey] = e.now().Add(slotTakenCooldown)
	}
	e.clearPendingLocked()
	if e.running {
		e.state = StateRunning
	} else {
		e.state = StateIdle
	}
	e.mu.Unlock()

	e.appendLog("warn", "滑块验证已超时（90秒），候选已冷却并恢复监控")
	e.publishStatus()
}

func (e *Engine) clearPendingLocked() {
	if e.pendingTimer != nil {
		e.pendingTimer.Stop()
		e.pendingTimer = nil
	}
	e.pending = nil
	e.pendingKey = ""
	e.backups = nil
}

func (e *Engine) PrepareManualBooking(ctx context.Context, venueID int, venueName, date string, slots []venue.AreaSlot) (*PendingBooking, error) {
	if len(slots) == 0 {
		return nil, fmt.Errorf("请先选择至少一个时段")
	}
	e.mu.Lock()
	if e.pending != nil || e.pendingReserved || e.state == StateSubmitting {
		e.mu.Unlock()
		return nil, ErrBookingConflict
	}
	e.pendingReserved = true
	e.mu.Unlock()

	limit, err := e.ensureBookingLimit(ctx, venueID, venueName)
	if err == nil && len(slots) > limit {
		err = fmt.Errorf("所选 %d 段超过场馆单笔连订上限 %d 段，请减少单笔时段", len(slots), limit)
	}
	var capData *venue.CaptchaData
	if err == nil {
		capData, err = e.api.GenerateCaptcha(ctx, venueID)
	}
	if err != nil {
		e.mu.Lock()
		e.pendingReserved = false
		if e.pending == nil {
			if e.running {
				e.state = StateRunning
			} else {
				e.state = StateIdle
			}
		}
		e.mu.Unlock()
		return nil, err
	}

	var total float64
	for _, s := range slots {
		total += s.Price
	}
	pb := &PendingBooking{
		PendingID:  newPendingID(),
		Source:     "manual",
		VenueID:    venueID,
		VenueName:  venueName,
		Date:       date,
		Slots:      append([]venue.AreaSlot(nil), slots...),
		TotalPrice: total,
		Captcha:    *capData,
		ExpiresAt:  e.nowFn().Add(pendingTTL),
	}

	e.mu.Lock()
	e.pendingReserved = false
	e.pending = pb
	e.pendingKey = matcher.CandidateKey(venueID, date, slots)
	e.backups = nil
	e.state = StateAwaitingCaptcha
	e.armPendingTimerLocked(pb.PendingID)
	e.mu.Unlock()

	e.publishStatus()
	return clonePending(pb), nil
}

func (e *Engine) RefreshPendingCaptcha(ctx context.Context, pendingID string) (*PendingBooking, error) {
	e.mu.Lock()
	if e.state == StateSubmitting || e.pendingReserved {
		e.mu.Unlock()
		return nil, ErrBookingConflict
	}
	if e.pending == nil || e.pending.PendingID != pendingID {
		e.mu.Unlock()
		return nil, ErrPendingNotFound
	}
	venueID := e.pending.VenueID
	e.pendingReserved = true
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		e.pendingReserved = false
		if e.pending == nil {
			if e.running {
				e.state = StateRunning
			} else {
				e.state = StateIdle
			}
		}
		e.mu.Unlock()
	}()

	capData, err := e.api.GenerateCaptcha(ctx, venueID)
	if err != nil {
		return nil, err
	}

	e.mu.Lock()
	if e.state == StateSubmitting {
		e.mu.Unlock()
		return nil, ErrBookingConflict
	}
	if e.pending == nil || e.pending.PendingID != pendingID {
		e.mu.Unlock()
		return nil, ErrPendingNotFound
	}
	e.pending.Captcha = *capData
	e.pending.ExpiresAt = e.nowFn().Add(pendingTTL)
	e.armPendingTimerLocked(pendingID)
	out := clonePending(e.pending)
	e.mu.Unlock()

	return out, nil
}

func (e *Engine) SubmitPendingBooking(ctx context.Context, pendingID string, slider venue.SliderResult) (*SubmitOutcome, error) {
	e.mu.Lock()
	if e.state == StateSubmitting || e.pendingReserved {
		e.mu.Unlock()
		return nil, ErrBookingConflict
	}
	if e.pending == nil || e.pending.PendingID != pendingID {
		e.mu.Unlock()
		return nil, ErrPendingNotFound
	}
	pb := clonePending(e.pending)
	key := e.pendingKey
	backups := append([]matcher.Candidate(nil), e.backups...)
	e.state = StateSubmitting
	if e.pendingTimer != nil {
		e.pendingTimer.Stop()
	}
	e.mu.Unlock()

	if err := e.beginBookingAttempt(ctx, pb); err != nil {
		e.mu.Lock()
		e.state = StateAwaitingCaptcha
		e.armPendingTimerLocked(pendingID)
		e.mu.Unlock()
		return nil, err
	}
	res, err := e.api.SubmitBooking(ctx, pb.VenueID, pb.Slots, pb.Captcha.ID, slider)
	if err != nil {
		var rateErr *venue.RateLimitError
		if errors.As(err, &rateErr) {
			if clearErr := e.clearRejectedAttempt(pb); clearErr != nil {
				e.pauseUncertain(pb, clearErr.Error())
				return nil, clearErr
			}
			e.appendLog("warn", fmt.Sprintf("手动提交触发网关频控（%s），请稍候 %.0f 秒后重试", rateErr.Error(), rateErr.RetryAfter.Seconds()))
			e.mu.Lock()
			if e.pending != nil {
				e.state = StateAwaitingCaptcha
				e.armPendingTimerLocked(pendingID)
			}
			e.mu.Unlock()
			return nil, err
		}
		if errors.Is(err, venue.ErrAuthExpired) {
			if clearErr := e.clearRejectedAttempt(pb); clearErr != nil {
				e.pauseUncertain(pb, clearErr.Error())
				return nil, clearErr
			}
			e.handleAuthExpired(ctx)
			e.mu.Lock()
			if e.pending != nil {
				e.state = StateAwaitingCaptcha
				e.armPendingTimerLocked(pendingID)
			}
			e.mu.Unlock()
		} else {
			e.pauseUncertain(pb, err.Error())
		}
		return nil, err
	}
	if res == nil {
		e.pauseUncertain(pb, "服务器未返回预约结果")
		return nil, fmt.Errorf("预约结果待确认")
	}

	if res.Success {
		return e.finalizeSuccessfulBooking(ctx, pb, res), nil
	}
	if res.ErrorKind == venue.ErrKindCaptcha || res.ErrorKind == venue.ErrKindAccountBlock || res.ErrorKind == venue.ErrKindSlotTaken {
		if err := e.clearRejectedAttempt(pb); err != nil {
			e.pauseUncertain(pb, err.Error())
			return nil, err
		}
	}

	switch res.ErrorKind {
	case venue.ErrKindCaptcha:
		e.mu.Lock()
		if e.pending != nil && e.pending.PendingID == pendingID {
			e.state = StateAwaitingCaptcha
			e.armPendingTimerLocked(pendingID)
		}
		e.mu.Unlock()
		e.appendLog("warn", fmt.Sprintf("滑块验证未通过：%s", res.Message))
		return &SubmitOutcome{Result: res}, nil

	case venue.ErrKindAccountBlock:
		e.mu.Lock()
		e.clearPendingLocked()
		if e.cancel != nil {
			e.cancel()
			e.cancel = nil
		}
		e.running = false
		e.state = StateIdle
		e.mu.Unlock()
		e.appendLog("error", fmt.Sprintf("账号级限制，引擎已暂停：%s", res.Message))
		e.broadcaster.Publish(Event{Type: "booking_result", Data: res})
		e.publishStatus()
		return &SubmitOutcome{Result: res, EnginePaused: true}, nil

	case venue.ErrKindSlotTaken:
		hasBackup := pb.Source == "engine" && len(backups) > 0
		e.mu.Lock()
		if key != "" {
			e.cooldowns[key] = e.now().Add(slotTakenCooldown)
		}
		e.clearPendingLocked()
		if hasBackup {
			e.pendingReserved = true
		} else if e.running {
			e.state = StateRunning
		} else {
			e.state = StateIdle
		}
		e.mu.Unlock()

		e.appendLog("warn", fmt.Sprintf("原场地已被抢占（%s），尝试切换备选...", res.Message))
		if hasBackup {
			next := backups[0]
			rest := backups[1:]
			if err := e.lockCandidateWithReservation(ctx, next, rest, "原场地已被抢，已切至备选"); err == nil {
				e.mu.Lock()
				nextPB := clonePending(e.pending)
				e.mu.Unlock()
				return &SubmitOutcome{Result: res, NextPending: nextPB}, nil
			}
		}

		e.broadcaster.Publish(Event{Type: "booking_result", Data: res})
		e.publishStatus()
		return &SubmitOutcome{Result: res}, nil

	default:
		e.pauseUncertain(pb, res.Message)
		return &SubmitOutcome{Result: res, EnginePaused: true}, nil
	}
}

func (e *Engine) finalizeSuccessfulBooking(ctx context.Context, pb *PendingBooking, res *venue.BookingResult) *SubmitOutcome {
	e.appendLog("success", fmt.Sprintf("预订成功！订单号 %s（¥%.0f）", res.OrderID, res.Price))
	e.broadcaster.Publish(Event{Type: "booking_result", Data: res})
	outcome := &SubmitOutcome{Result: res}
	if err := e.recordAcceptedAttempt(pb, res, false); err != nil {
		e.pauseUncertain(pb, err.Error())
		outcome.EnginePaused = true
		return outcome
	}

	// Execute AutoPay BEFORE releasing StateSubmitting so Order 1 settles to status==1
	// before the next tick submits Order 2 (preventing XJTU's unpaid-order block!).
	if res.OrderID != "" && e.store.Get().Settings.AutoPay {
		e.mu.Lock()
		vs := e.vault
		e.mu.Unlock()
		payPwd := ""
		if vs != nil {
			if creds, verr := vs.Load(); verr == nil {
				payPwd = creds.PayPassword
			}
		}
		e.appendLog("info", fmt.Sprintf("正在为订单 %s 执行一卡通自动付款...", res.OrderID))
		payRes, payErr := e.api.PayOrder(ctx, res.OrderID, payPwd)
		if payErr != nil || payRes == nil {
			message := "付款接口未返回明确结果，请在订单页核对"
			if payErr != nil {
				message = payErr.Error()
			}
			payRes = &venue.PayResult{
				Success:    false,
				OrderID:    res.OrderID,
				ErrorKind:  "pay_error",
				Message:    message,
				PaymentURL: res.PaymentURL,
			}
		}
		outcome.Payment = payRes
		if payRes.ErrorKind == "wrong_password" && payPwd != "" && vs != nil {
			_ = vs.SetPayPassword("")
			e.appendLog("warn", "检测到本地保存的一卡通支付密码有误，已自动清除已存密码以防锁卡")
		}
		if payRes.Success {
			e.appendLog("success", fmt.Sprintf("订单 %s 自动付款成功（¥%.2f）", res.OrderID, payRes.PaidAmount))
		} else {
			e.appendLog("warn", fmt.Sprintf("订单 %s 自动付款未完成：%s", res.OrderID, payRes.Message))
		}
		e.broadcaster.Publish(Event{Type: "payment_result", Data: payRes})
	}

	if pb.Source == "engine" && pb.RuleID != "" {
		paid := outcome.Payment != nil && outcome.Payment.Success
		if err := e.recordAcceptedAttempt(pb, res, paid); err != nil {
			e.pauseUncertain(pb, err.Error())
			outcome.EnginePaused = true
			return outcome
		}
		if !paid {
			// A successful submission only reserves inventory. Confirm order
			// status before marking completion or submitting another order.
			rule, err := e.reconcileRuleOrders(ctx, pb.RuleID)
			if err != nil || unsettledProgress(rule) {
				e.mu.Lock()
				e.pendingReserved = false
				e.clearPendingLocked()
				e.state = StateIdle
				e.mu.Unlock()
				e.Stop()
				outcome.EnginePaused = true
				e.appendLog("warn", "订单已提交，等待付款或订单状态确认；处理后核对进度再继续")
				e.publishStatus()
				return outcome
			}
		}
	}

	remEnabled := 0
	if pb.Source == "engine" {
		for _, r := range e.store.Get().Rules {
			if r.Enabled {
				remEnabled++
			}
		}
	}

	e.mu.Lock()
	e.pendingReserved = false
	e.clearPendingLocked()
	if pb.Source == "engine" && remEnabled == 0 {
		if e.cancel != nil {
			e.cancel()
			e.cancel = nil
		}
		e.running = false
		e.state = StateIdle
	} else if e.running {
		e.state = StateRunning
	} else {
		e.state = StateIdle
	}
	e.mu.Unlock()

	e.publishStatus()
	return outcome
}

func (e *Engine) SkipOrCancelPending(ctx context.Context, pendingID string, tryBackup bool) (*PendingBooking, error) {
	e.mu.Lock()
	if e.state == StateSubmitting || e.pendingReserved {
		e.mu.Unlock()
		return nil, ErrBookingConflict
	}
	if e.pending == nil || e.pending.PendingID != pendingID {
		e.mu.Unlock()
		return nil, ErrPendingNotFound
	}
	pb := clonePending(e.pending)
	key := e.pendingKey
	backups := append([]matcher.Candidate(nil), e.backups...)
	if key != "" {
		e.cooldowns[key] = e.now().Add(slotTakenCooldown)
	}
	e.clearPendingLocked()
	promote := tryBackup && pb.Source == "engine" && len(backups) > 0
	if promote {
		e.pendingReserved = true
	} else if e.running {
		e.state = StateRunning
	} else {
		e.state = StateIdle
	}
	e.mu.Unlock()

	if promote {
		if err := e.lockCandidateWithReservation(ctx, backups[0], backups[1:], "已跳过上一场地，切至备选"); err == nil {
			e.mu.Lock()
			next := clonePending(e.pending)
			e.mu.Unlock()
			return next, nil
		}
	}

	e.publishStatus()
	return nil, nil
}

func (e *Engine) Status() StatusSnapshot {
	cfg := e.store.Get()
	now := e.now()

	e.mu.Lock()
	defer e.mu.Unlock()

	active := 0
	var nextSprint *SprintCountdown
	for _, r := range cfg.Rules {
		if !r.Enabled {
			continue
		}
		active++
		if r.Mode == "sprint" && r.SprintConfig != nil {
			rel, tDate, err := e.resolvePinnedSprintLocked(r, now)
			if err != nil {
				continue
			}
			window := e.pinnedSprints[r.ID].window
			burstEnd := window.burstEnd
			if now.After(burstEnd) {
				continue
			}
			rem := rel.Sub(now)
			phase := "waiting"
			if !now.Before(window.fastStart) {
				phase = "burst"
			} else if !now.Before(window.probeStart) {
				phase = "probing"
			} else if !now.Before(window.protectStart) {
				phase = "protected"
			} else if !now.Before(rel.Add(-time.Duration(r.SprintConfig.PreWarmSeconds) * time.Second)) {
				phase = "prewarm"
			}
			cand := &SprintCountdown{
				RuleID:        r.ID,
				RuleName:      r.Name,
				VenueName:     r.VenueName,
				ReleaseAt:     rel,
				TargetDate:    tDate,
				RemainingMs:   rem.Milliseconds(),
				Phase:         phase,
				ProbeStartsAt: window.probeStart,
			}
			if !window.estimatedRelease.IsZero() {
				estimated := window.estimatedRelease
				cand.EstimatedReleaseAt = &estimated
			}
			if readiness, ok := e.warmupStatus[r.ID]; ok {
				cand.Readiness = &readiness
			}
			if nextSprint == nil || cand.ReleaseAt.Before(nextSprint.ReleaseAt) {
				nextSprint = cand
			}
		}
	}

	var pCopy *PendingBooking
	if e.pending != nil {
		pCopy = clonePending(e.pending)
	}
	logsCopy := append([]LogEntry(nil), e.logs...)

	return StatusSnapshot{
		State:             e.state,
		Running:           e.running,
		StartedAt:         e.startedAt,
		PollCount:         e.pollCount,
		LastPollAt:        e.lastPollAt,
		ActiveRuleCount:   active,
		NextSprint:        nextSprint,
		Pending:           pCopy,
		ClockOffsetMs:     0, // Retained for old clients: no scheduling clock adjustment.
		ClockEstimate:     e.clockStatusLocked(now, cfg.Settings.ClockSyncEnabled),
		HasMemoryPassword: e.mgr != nil && e.mgr.HasMemoryPassword(),
		RecentLogs:        logsCopy,
	}
}

func (e *Engine) appendLog(level, msg string) {
	entry := LogEntry{
		Timestamp: e.nowFn().In(config.BeijingLoc).Format("15:04:05"),
		Level:     level,
		Message:   msg,
	}
	log.Printf("[engine][%s] %s", level, msg)
	e.mu.Lock()
	e.logs = append(e.logs, entry)
	if len(e.logs) > maxRecentLogs {
		e.logs = e.logs[len(e.logs)-maxRecentLogs:]
	}
	e.mu.Unlock()
	e.broadcaster.Publish(Event{Type: "log", Data: entry})
}

func (e *Engine) publishStatus() {
	e.broadcaster.Publish(Event{Type: "engine_status", Data: e.Status()})
}

func clonePending(p *PendingBooking) *PendingBooking {
	if p == nil {
		return nil
	}
	cp := *p
	cp.Slots = append([]venue.AreaSlot(nil), p.Slots...)
	return &cp
}

func newPendingID() string {
	var b [8]byte
	_, _ = crand.Read(b[:])
	return "pend-" + hex.EncodeToString(b[:])
}
