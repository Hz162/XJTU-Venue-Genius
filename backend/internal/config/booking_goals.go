package config

import (
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"
)

// RuleOrder is an attempt ledger, not permission to place another order.
// An uncertain attempt survives restarts until order reconciliation resolves it.
type RuleOrder struct {
	OrderID     string   `json:"orderId"`
	SlotKeys    []string `json:"slotKeys"`
	Court       string   `json:"court"`
	State       string   `json:"state"`
	SubmittedAt string   `json:"submittedAt"`
}

type RuleProgress struct {
	TargetDate   string            `json:"targetDate"`
	LockedCourt  string            `json:"lockedCourt"`
	State        string            `json:"state"`
	Orders       []RuleOrder       `json:"orders"`
	SprintTiming *RuleSprintTiming `json:"sprintTiming,omitempty"`
}

// Frozen timing belongs to this one-shot goal, including across payment pauses.
type RuleSprintTiming struct {
	ReleaseAt        string `json:"releaseAt"`
	ProbeStart       string `json:"probeStart"`
	EstimatedRelease string `json:"estimatedRelease,omitempty"`
	FastStart        string `json:"fastStart"`
	BurstEnd         string `json:"burstEnd"`
	ProtectStart     string `json:"protectStart"`
}

func CloneRuleProgress(p *RuleProgress) *RuleProgress {
	if p == nil {
		return nil
	}
	cp := *p
	if p.SprintTiming != nil {
		timing := *p.SprintTiming
		cp.SprintTiming = &timing
	}
	cp.Orders = append([]RuleOrder(nil), p.Orders...)
	for i := range cp.Orders {
		cp.Orders[i].SlotKeys = append([]string(nil), p.Orders[i].SlotKeys...)
	}
	return &cp
}

func ProgressFinished(p *RuleProgress) bool {
	return p != nil && (p.State == "completed" || p.State == "completed_fallback" || p.State == "expired")
}

func ProgressBlocksBooking(p *RuleProgress) bool {
	if p == nil {
		return false
	}
	if p.State != "partial" {
		return true
	}
	for _, order := range p.Orders {
		if order.State != "confirmed" && order.State != "cancelled" {
			return true
		}
	}
	return false
}

func EffectiveBookingGoal(r WatchRule) string {
	if r.BookingGoal != "" {
		return r.BookingGoal
	}
	if r.FulfillAllTimeSlots {
		return "all"
	}
	return "any"
}

func AllowsPartialBooking(r WatchRule) bool {
	if r.BookingGoal != "" {
		return r.AllowPartialBooking
	}
	return r.ConsecutiveFallback == "single" || r.ConsecutiveHours <= 1
}

// Explicit goals only permit a court change when the user selected it for a
// multi-order all-slots goal. Legacy preferences retain their original intent.
func AllowsCourtChange(r WatchRule) bool {
	if EffectiveBookingGoal(r) != "all" || !AllowsPartialBooking(r) {
		return false
	}
	if r.BookingGoal == "" {
		return r.CourtPolicy.SameCourtMode != "require_same"
	}
	return r.CourtPolicy.SameCourtMode == "allow_split"
}

func EffectiveMinConsecutiveSlots(r WatchRule) int {
	if r.MinConsecutiveSlots > 0 {
		return r.MinConsecutiveSlots
	}
	if r.BookingGoal == "" && r.ConsecutiveFallback == "single" {
		return 1
	}
	return max(1, r.ConsecutiveHours)
}

func EffectiveFallbackScope(p CourtPolicy) string {
	if p.FallbackScope != "" {
		return p.FallbackScope
	}
	if p.AllowAnyFallback || len(p.PreferredCourts) == 0 {
		return "any"
	}
	return "selected"
}

// ParseSlotRange validates real day boundaries, retaining the one-minute
// venue convention for adjacency checks rather than rounding every duration.
func ParseSlotRange(label string) (int, int, bool) {
	parts := strings.Split(strings.TrimSpace(label), "-")
	if len(parts) != 2 {
		return 0, 0, false
	}
	parse := func(s string, end bool) (int, bool) {
		hm := strings.Split(strings.TrimSpace(s), ":")
		if len(hm) != 2 {
			return 0, false
		}
		h, e1 := strconv.Atoi(hm[0])
		m, e2 := strconv.Atoi(hm[1])
		if e1 != nil || e2 != nil || h < 0 || m < 0 || m > 59 || h > 24 || (h == 24 && (!end || m != 0)) {
			return 0, false
		}
		return h*60 + m, true
	}
	start, sOK := parse(parts[0], false)
	end, eOK := parse(parts[1], true)
	return start, end, sOK && eOK && end > start
}

func NormalizeSlotKey(label string) string {
	start, end, ok := ParseSlotRange(label)
	if !ok {
		return strings.TrimSpace(label)
	}
	if start%60 == 1 {
		start--
	}
	return fmt.Sprintf("%02d:%02d-%02d:%02d", start/60, start%60, end/60, end%60)
}

func selectedSlotsContiguous(slots []string) bool {
	type boundary struct{ start, end int }
	list := make([]boundary, 0, len(slots))
	for _, slot := range slots {
		start, end, ok := ParseSlotRange(slot)
		if !ok {
			return false
		}
		list = append(list, boundary{start, end})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].start < list[j].start })
	for i := 1; i < len(list); i++ {
		gap := list[i].start - list[i-1].end
		if gap < 0 || gap > 1 {
			return false
		}
	}
	return len(list) > 0
}

func normalizeBookingGoal(r *WatchRule, legacy bool) error {
	if legacy {
		r.BookingGoal = EffectiveBookingGoal(*r)
		r.AllowPartialBooking = r.ConsecutiveFallback == "single" || r.ConsecutiveHours <= 1
		if r.ConsecutiveFallback == "single" {
			r.MinConsecutiveSlots = 1
		} else {
			r.MinConsecutiveSlots = max(1, r.ConsecutiveHours)
		}
	}
	if r.BookingGoal != "all" && r.BookingGoal != "any" {
		return fmt.Errorf("bookingGoal 必须为 all 或 any")
	}
	r.FulfillAllTimeSlots = r.BookingGoal == "all"
	r.StopOnSuccess = true
	r.FallbackAfter = strings.TrimSpace(r.FallbackAfter)
	if r.FallbackAfter != "" {
		if _, err := time.ParseInLocation("2006-01-02 15:04:05", r.FallbackAfter, BeijingLoc); err != nil {
			return fmt.Errorf("回退时间格式需为 YYYY-MM-DD HH:MM:SS（北京时间）")
		}
	}
	if !legacy {
		if len(r.TimeSlots) == 0 {
			return fmt.Errorf("请至少选择一个预约时段")
		}
		for _, slot := range r.TimeSlots {
			if _, _, ok := ParseSlotRange(slot); !ok {
				return fmt.Errorf("无效的预约时段 %q", slot)
			}
		}
		if r.BookingGoal == "all" && !r.AllowPartialBooking && !selectedSlotsContiguous(r.TimeSlots) {
			return fmt.Errorf("不允许分单时，所选时段必须连续；否则请允许分单补齐")
		}
	}
	if r.BookingGoal == "all" {
		r.ConsecutiveHours = max(1, len(r.TimeSlots))
		r.MinConsecutiveSlots = r.ConsecutiveHours
		r.FallbackAfter = ""
		if r.AllowPartialBooking {
			r.ConsecutiveFallback = "single"
		} else {
			r.ConsecutiveFallback = "none"
		}
	} else {
		if r.MinConsecutiveSlots == 0 {
			r.MinConsecutiveSlots = r.ConsecutiveHours
		}
		if r.MinConsecutiveSlots < 1 || r.MinConsecutiveSlots > r.ConsecutiveHours {
			return fmt.Errorf("最低接受段数必须介于 1 和理想连订段数之间")
		}
		r.AllowPartialBooking = false
		if r.MinConsecutiveSlots < r.ConsecutiveHours {
			r.ConsecutiveFallback = "single"
		} else {
			r.ConsecutiveFallback = "none"
		}
	}
	if legacy {
		if r.BookingGoal == "all" && r.AllowPartialBooking && r.CourtPolicy.SameCourtMode != "require_same" {
			// Convert the old soft preference into explicit permission before
			// saving the new goal, so a later edit does not change its meaning.
			r.CourtPolicy.SameCourtMode = "allow_split"
		}
	} else if !AllowsCourtChange(*r) {
		r.CourtPolicy.SameCourtMode = "require_same"
	}
	r.CourtPolicy.FallbackScope = EffectiveFallbackScope(r.CourtPolicy)
	switch r.CourtPolicy.FallbackScope {
	case "selected", "same_category":
		if !legacy && len(r.CourtPolicy.PreferredCourts) == 0 {
			return fmt.Errorf("限制场地范围时请至少选择一个场地")
		}
	case "any":
	default:
		return fmt.Errorf("fallbackScope 必须为 selected、same_category 或 any")
	}
	r.CourtPolicy.AllowAnyFallback = r.CourtPolicy.FallbackScope != "selected"
	return nil
}

func migrateLoadedGoal(r *WatchRule) {
	legacy := r.BookingGoal == ""
	if legacy {
		// Do not reinterpret historical fulfilled slots as a new relative date.
		_ = normalizeBookingGoal(r, true)
	}
	if r.Progress == nil && len(r.FulfilledTimeSlots) > 0 {
		date := ""
		if r.DateMode == "fixed" {
			if _, err := time.ParseInLocation("2006-01-02", r.FixedDate, BeijingLoc); err == nil {
				date = r.FixedDate
			}
		}
		r.Progress = &RuleProgress{TargetDate: date, State: "awaiting_confirmation", Orders: []RuleOrder{{SlotKeys: append([]string(nil), r.FulfilledTimeSlots...), State: "uncertain"}}}
		r.Enabled = false
	}
	if ProgressFinished(r.Progress) {
		r.Enabled = false
	}
}

func bookingTargetChanged(a, b WatchRule) bool {
	return a.VenueID != b.VenueID || a.DateMode != b.DateMode || a.FixedDate != b.FixedDate || a.RelativeDays != b.RelativeDays ||
		a.Mode != b.Mode || !reflect.DeepEqual(a.SprintConfig, b.SprintConfig) ||
		EffectiveBookingGoal(a) != EffectiveBookingGoal(b) || a.ConsecutiveHours != b.ConsecutiveHours || AllowsPartialBooking(a) != AllowsPartialBooking(b) ||
		EffectiveMinConsecutiveSlots(a) != EffectiveMinConsecutiveSlots(b) || a.FallbackAfter != b.FallbackAfter ||
		a.CourtPolicy.SameCourtMode != b.CourtPolicy.SameCourtMode || EffectiveFallbackScope(a.CourtPolicy) != EffectiveFallbackScope(b.CourtPolicy) ||
		!sameSlotDemand(a.TimeSlots, b.TimeSlots) || !reflect.DeepEqual(a.CourtPolicy.PreferredCourts, b.CourtPolicy.PreferredCourts)
}

func sameSlotDemand(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	keys := make(map[string]bool, len(a))
	for _, slot := range a {
		keys[NormalizeSlotKey(slot)] = true
	}
	for _, slot := range b {
		if !keys[NormalizeSlotKey(slot)] {
			return false
		}
	}
	return true
}

func (s *Store) SetRuleProgress(id string, progress *RuleProgress) (WatchRule, error) {
	s.mu.Lock()
	index := -1
	for i := range s.cfg.Rules {
		if s.cfg.Rules[i].ID == id {
			index = i
			break
		}
	}
	if index < 0 {
		s.mu.Unlock()
		return WatchRule{}, fmt.Errorf("规则不存在")
	}
	p := CloneRuleProgress(progress)
	r := &s.cfg.Rules[index]
	r.Progress = p
	r.FulfilledTimeSlots = nil
	seen := map[string]bool{}
	if p != nil {
		for _, o := range p.Orders {
			if o.State != "confirmed" && o.State != "pending_payment" {
				continue
			}
			for _, slot := range o.SlotKeys {
				k := NormalizeSlotKey(slot)
				if k != "" && !seen[k] {
					r.FulfilledTimeSlots = append(r.FulfilledTimeSlots, k)
					seen[k] = true
				}
			}
		}
		if ProgressFinished(p) {
			r.Enabled = false
		}
	}
	result := cloneConfig(AppConfig{Rules: []WatchRule{*r}}).Rules[0]
	s.mu.Unlock()
	if err := s.persistLatest(); err != nil {
		return result, err
	}
	return result, nil
}
