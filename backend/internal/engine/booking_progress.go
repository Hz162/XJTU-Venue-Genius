package engine

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"xjtu-venue-genius/internal/config"
	"xjtu-venue-genius/internal/matcher"
	"xjtu-venue-genius/internal/venue"
)

func unsettledProgress(r config.WatchRule) bool {
	if r.Progress == nil {
		return false
	}
	for _, o := range r.Progress.Orders {
		if o.State != "confirmed" && o.State != "cancelled" {
			return true
		}
	}
	return !config.ProgressFinished(r.Progress) && config.ProgressBlocksBooking(r.Progress)
}

func completedProgress(r config.WatchRule) bool {
	return r.Progress != nil && (r.Progress.State == "completed" || r.Progress.State == "completed_fallback" || r.Progress.State == "expired")
}

func (e *Engine) findRule(id string) (config.WatchRule, error) {
	for _, r := range e.store.Get().Rules {
		if r.ID == id {
			return r, nil
		}
	}
	return config.WatchRule{}, fmt.Errorf("预约规则已不存在")
}

func bookingSlotKeys(slots []venue.AreaSlot) []string {
	keys := make([]string, 0, len(slots))
	for _, s := range slots {
		keys = append(keys, matcher.NormalizeTimeSlotKey(s.TimeSlot))
	}
	sort.Strings(keys)
	return keys
}

func unoccupiedSlots(rules []config.WatchRule, venueID int, date string, slots []venue.AreaSlot) []venue.AreaSlot {
	occupied := map[string]bool{}
	for _, rule := range rules {
		if rule.VenueID != venueID || rule.Progress == nil || rule.Progress.TargetDate != date {
			continue
		}
		for _, order := range rule.Progress.Orders {
			if order.State == "cancelled" {
				continue
			}
			for _, key := range order.SlotKeys {
				occupied[matcher.NormalizeTimeSlotKey(key)] = true
			}
		}
	}
	available := make([]venue.AreaSlot, 0, len(slots))
	for _, slot := range slots {
		if !occupied[matcher.NormalizeTimeSlotKey(slot.TimeSlot)] {
			available = append(available, slot)
		}
	}
	return available
}

func (e *Engine) saveProgress(r config.WatchRule, p *config.RuleProgress) (config.WatchRule, error) {
	if p != nil {
		wasExpired := p.State == "expired"
		unexplainedState := p.State != "partial" && !config.ProgressFinished(p) && len(p.Orders) == 0
		confirmed := map[string]bool{}
		p.State = "partial"
		if unexplainedState {
			p.State = "awaiting_confirmation"
		}
		p.LockedCourt = ""
		for _, o := range p.Orders {
			if o.State == "cancelled" {
				continue
			}
			if !config.AllowsCourtChange(r) && p.LockedCourt == "" {
				p.LockedCourt = o.Court
			}
			for _, k := range o.SlotKeys {
				if o.State == "confirmed" {
					confirmed[k] = true
				}
			}
			if o.State == "pending_payment" && p.State != "awaiting_confirmation" {
				p.State = "awaiting_payment"
			}
			if o.State != "confirmed" && o.State != "pending_payment" {
				p.State = "awaiting_confirmation"
			}
		}
		if p.State == "partial" {
			all := r.BookingGoal == "all" || (r.BookingGoal == "" && r.FulfillAllTimeSlots)
			if all {
				complete := len(r.TimeSlots) > 0
				for _, s := range r.TimeSlots {
					if !confirmed[matcher.NormalizeTimeSlotKey(s)] {
						complete = false
					}
				}
				if complete {
					p.State = "completed"
				}
			} else if len(confirmed) > 0 {
				p.State = "completed"
				if len(confirmed) < r.ConsecutiveHours {
					p.State = "completed_fallback"
				}
			}
			if p.State == "partial" && wasExpired {
				p.State = "expired"
			}
		}
	}
	updated, err := e.store.SetRuleProgress(r.ID, p)
	if err != nil {
		e.Stop()
		return updated, fmt.Errorf("保存预约进度失败，已停止后续提交: %w", err)
	}
	if completedProgress(updated) {
		if err = e.store.SetRuleEnabled(r.ID, false); err != nil {
			return updated, err
		}
		updated.Enabled = false
	}
	state := "waiting"
	if p != nil {
		state = p.State
	}
	e.broadcaster.Publish(Event{Type: "rule_progress", Data: map[string]string{"ruleId": r.ID, "state": state}})
	return updated, nil
}

// The durable uncertain record is written BEFORE the request is sent. A crash
// after the server accepted an order therefore cannot silently repeat it.
func (e *Engine) beginBookingAttempt(ctx context.Context, pb *PendingBooking) error {
	if len(pb.Slots) == 0 {
		return fmt.Errorf("预约时段为空")
	}
	if _, err := venue.BuildBookingParam(pb.VenueID, pb.Slots); err != nil {
		return err
	}
	limit, err := e.ensureBookingLimit(ctx, pb.VenueID, pb.VenueName)
	if err != nil {
		return err
	}
	if len(pb.Slots) > limit {
		return fmt.Errorf("所选 %d 段超过场馆单笔连订上限 %d 段，请减少单笔时段", len(pb.Slots), limit)
	}
	cfg := e.store.Get()
	for _, r := range cfg.Rules {
		if unsettledProgress(r) {
			return fmt.Errorf("请先处理待支付或结果待确认的订单，再继续预约")
		}
		if r.Progress == nil || r.VenueID != pb.VenueID || r.Progress.TargetDate != pb.Date {
			continue
		}
		for _, o := range r.Progress.Orders {
			if o.State == "cancelled" {
				continue
			}
			for _, key := range o.SlotKeys {
				for _, s := range pb.Slots {
					if key == matcher.NormalizeTimeSlotKey(s.TimeSlot) {
						return fmt.Errorf("该时段已经预约，不能重复提交")
					}
				}
			}
		}
	}
	if pb.Source != "engine" || pb.RuleID == "" {
		return nil
	}
	r, err := e.findRule(pb.RuleID)
	if err != nil {
		return err
	}
	if !r.Enabled || completedProgress(r) {
		return fmt.Errorf("规则已停用或已完成，请重新选择")
	}
	legal := false
	for _, candidate := range matcher.MatchRule(r, pb.Date, pb.Slots, e.now(), nil, limit) {
		if candidate.Key == matcher.CandidateKey(pb.VenueID, pb.Date, pb.Slots) {
			legal = true
			break
		}
	}
	if !legal {
		return fmt.Errorf("规则或预约进度已变化，请重新匹配时段")
	}
	p := r.Progress
	if p == nil {
		p = &config.RuleProgress{TargetDate: pb.Date}
	}
	if p.TargetDate != pb.Date {
		return fmt.Errorf("预约日期与已有进度不一致")
	}
	if r.Mode == "sprint" && p.SprintTiming == nil {
		e.mu.Lock()
		_, targetDate, timingErr := e.resolvePinnedSprintLocked(r, e.now())
		pinned := e.pinnedSprints[r.ID]
		e.mu.Unlock()
		if timingErr != nil {
			return timingErr
		}
		if targetDate != pb.Date {
			return fmt.Errorf("冲刺日期已变化，请重新匹配")
		}
		p.SprintTiming = captureSprintTiming(pinned)
	}
	p.Orders = append(p.Orders, config.RuleOrder{SlotKeys: bookingSlotKeys(pb.Slots), Court: pb.Slots[0].AreaName, State: "uncertain", SubmittedAt: e.nowFn().UTC().Format(time.RFC3339Nano)})
	_, err = e.saveProgress(r, p)
	return err
}

func (e *Engine) clearRejectedAttempt(pb *PendingBooking) error {
	if pb.Source != "engine" || pb.RuleID == "" {
		return nil
	}
	r, err := e.findRule(pb.RuleID)
	if err != nil {
		return err
	}
	if r.Progress == nil {
		return nil
	}
	p := r.Progress
	for i := len(p.Orders) - 1; i >= 0; i-- {
		if p.Orders[i].State == "uncertain" && p.Orders[i].OrderID == "" {
			p.Orders = append(p.Orders[:i], p.Orders[i+1:]...)
			break
		}
	}
	if len(p.Orders) == 0 {
		p = nil
	}
	_, err = e.saveProgress(r, p)
	return err
}

func (e *Engine) recordAcceptedAttempt(pb *PendingBooking, res *venue.BookingResult, paid bool) error {
	if pb.Source != "engine" || pb.RuleID == "" {
		return nil
	}
	r, err := e.findRule(pb.RuleID)
	if err != nil {
		return err
	}
	p := r.Progress
	if p == nil {
		p = &config.RuleProgress{TargetDate: pb.Date}
	}
	idx := -1
	for i := len(p.Orders) - 1; i >= 0; i-- {
		if (p.Orders[i].State == "uncertain" && p.Orders[i].OrderID == "") || (res.OrderID != "" && p.Orders[i].OrderID == res.OrderID) {
			idx = i
			break
		}
	}
	if idx < 0 {
		p.Orders = append(p.Orders, config.RuleOrder{SlotKeys: bookingSlotKeys(pb.Slots), Court: pb.Slots[0].AreaName, SubmittedAt: e.nowFn().UTC().Format(time.RFC3339Nano)})
		idx = len(p.Orders) - 1
	}
	p.Orders[idx].OrderID = res.OrderID
	p.Orders[idx].State = "pending_payment"
	if res.OrderID == "" {
		p.Orders[idx].State = "uncertain"
	} else if paid {
		p.Orders[idx].State = "confirmed"
	}
	_, err = e.saveProgress(r, p)
	return err
}

func (e *Engine) pauseUncertain(pb *PendingBooking, message string) {
	e.mu.Lock()
	e.clearPendingLocked()
	e.pendingReserved = false
	e.state = StateIdle
	e.mu.Unlock()
	e.Stop()
	e.appendLog("warn", "提交结果待确认，已停止后续预约。请在订单页核对，再点击规则的「核对订单并更新进度」："+message)
	e.publishStatus()
}

// Reconciliation never treats absence from a page as proof of no order.
func (e *Engine) ReconcileRule(ctx context.Context, id string) (config.WatchRule, error) {
	return e.reconcileReserved(ctx, id, false)
}

// ConfirmRuleNoOrder is only called after the user checks the school's order
// page and explicitly asserts that the unknown attempt created no order.
// Even then, a fresh positive match takes precedence over that assertion.
func (e *Engine) ConfirmRuleNoOrder(ctx context.Context, id string) (config.WatchRule, error) {
	return e.reconcileReserved(ctx, id, true)
}

func (e *Engine) reconcileReserved(ctx context.Context, id string, confirmNoOrder bool) (config.WatchRule, error) {
	e.mu.Lock()
	if e.state == StateSubmitting || e.pendingReserved || e.pending != nil {
		e.mu.Unlock()
		return config.WatchRule{}, ErrBookingConflict
	}
	e.pendingReserved = true
	e.mu.Unlock()
	defer func() { e.mu.Lock(); e.pendingReserved = false; e.mu.Unlock() }()
	return e.reconcileRuleOrdersWithConfirmation(ctx, id, confirmNoOrder)
}

func (e *Engine) reconcileRuleOrders(ctx context.Context, id string) (config.WatchRule, error) {
	return e.reconcileRuleOrdersWithConfirmation(ctx, id, false)
}

func (e *Engine) reconcileRuleOrdersWithConfirmation(ctx context.Context, id string, confirmNoOrder bool) (config.WatchRule, error) {
	r, err := e.findRule(id)
	if err != nil {
		return r, err
	}
	if r.Progress == nil {
		return r, nil
	}
	orders := []venue.OrderInfo{}
	for page := 1; page <= 5; page++ {
		result, fetchErr := e.api.FetchOrders(ctx, page, 50)
		if fetchErr != nil {
			return r, fetchErr
		}
		if result == nil {
			return r, fmt.Errorf("订单查询返回为空，保留原进度")
		}
		orders = append(orders, result.Orders...)
		if !result.HasMore {
			break
		}
	}
	for i := range r.Progress.Orders {
		tracked := &r.Progress.Orders[i]
		if tracked.State == "cancelled" {
			continue
		}
		matches := []venue.OrderInfo{}
		for _, o := range orders {
			if tracked.OrderID != "" {
				if tracked.OrderID == o.OrderID {
					matches = append(matches, o)
				}
			} else if exactAttemptOrder(r, *tracked, o) {
				matches = append(matches, o)
			}
		}
		if len(matches) != 1 {
			if confirmNoOrder && len(matches) > 1 {
				return r, fmt.Errorf("发现多个可能对应的订单，请先在订单页处理，不能确认未下单")
			}
			continue
		}
		matched := matches[0]
		tracked.OrderID = matched.OrderID
		switch matched.Status {
		case 0:
			tracked.State = "pending_payment"
		case 1:
			tracked.State = "confirmed"
		case 2:
			tracked.State = "cancelled"
		default:
			tracked.State = "uncertain"
		}
	}
	if confirmNoOrder {
		kept := make([]config.RuleOrder, 0, len(r.Progress.Orders))
		for _, o := range r.Progress.Orders {
			if o.State == "uncertain" && o.OrderID == "" {
				e.appendLog("warn", fmt.Sprintf("规则「%s」：用户核对后明确确认该次尝试未生成订单，已解除待确认状态", r.Name))
				continue
			}
			kept = append(kept, o)
		}
		r.Progress.Orders = kept
		if len(kept) == 0 {
			r.Progress = nil
		}
	}
	return e.saveProgress(r, r.Progress)
}

func (e *Engine) expireRule(r config.WatchRule, targetDate string) {
	p := r.Progress
	if p == nil {
		p = &config.RuleProgress{TargetDate: targetDate}
	}
	p.State = "expired"
	if _, err := e.store.SetRuleProgress(r.ID, p); err != nil {
		e.Stop()
		e.appendLog("error", "保存任务截止状态失败："+err.Error())
		return
	}
	e.broadcaster.Publish(Event{Type: "rule_progress", Data: map[string]string{"ruleId": r.ID, "state": "expired"}})
	e.appendLog("info", fmt.Sprintf("规则「%s」已截止；保留已确认订单及未完成时段", r.Name))
}

func goalWindowEnded(r config.WatchRule, date string, now time.Time) bool {
	day, err := time.ParseInLocation("2006-01-02", date, config.BeijingLoc)
	if err != nil {
		return false
	}
	latest := 0
	for _, s := range r.TimeSlots {
		_, end, ok := config.ParseSlotRange(s)
		if !ok {
			return false
		}
		latest = max(latest, end)
	}
	return latest > 0 && !now.Before(day.Add(time.Duration(latest)*time.Minute))
}

// Rule mutations share the submission reservation, so a stale editor cannot
// remove a ledger or change the target while a request is being prepared.
func (e *Engine) UpsertRule(r config.WatchRule) (config.WatchRule, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.pendingReserved || e.pending != nil || e.state == StateSubmitting {
		return config.WatchRule{}, ErrBookingConflict
	}
	return e.store.UpsertRule(r)
}

func (e *Engine) DeleteRule(id string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.pendingReserved || e.pending != nil || e.state == StateSubmitting {
		return ErrBookingConflict
	}
	return e.store.DeleteRule(id)
}

func exactAttemptOrder(r config.WatchRule, attempt config.RuleOrder, o venue.OrderInfo) bool {
	if o.OrderID == "" || r.Progress == nil || len(o.Details) != len(attempt.SlotKeys) {
		return false
	}
	submitted, err := time.Parse(time.RFC3339Nano, attempt.SubmittedAt)
	if err != nil {
		return false
	}
	created, err := time.ParseInLocation("2006-01-02 15:04:05", o.CreatedAt, config.BeijingLoc)
	if err != nil {
		created, err = time.Parse(time.RFC3339, o.CreatedAt)
	}
	if err != nil || created.Before(submitted.Add(-2*time.Second)) || created.After(submitted.Add(2*time.Minute)) {
		return false
	}
	keys := map[string]bool{}
	for _, d := range o.Details {
		if d.ServiceID != strconv.Itoa(r.VenueID) || d.Date != r.Progress.TargetDate || strings.TrimSpace(d.AreaName) != strings.TrimSpace(attempt.Court) {
			return false
		}
		keys[matcher.NormalizeTimeSlotKey(d.TimeSlot)] = true
	}
	for _, k := range attempt.SlotKeys {
		if !keys[k] {
			return false
		}
	}
	return true
}
