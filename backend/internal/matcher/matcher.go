package matcher

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"xjtu-venue-genius/internal/config"
	"xjtu-venue-genius/internal/venue"
)

var rePureCourtNumber = regexp.MustCompile(`^(?:场地|球场|球台|场|台|#)?\s*0*([1-9][0-9]*)\s*(?:号场地|号球场|号球台|号场|号台|号)?$`)

type Candidate struct {
	RuleID       string           `json:"ruleId"`
	RuleName     string           `json:"ruleName"`
	Priority     int              `json:"priority"`
	VenueID      int              `json:"venueId"`
	VenueName    string           `json:"venueName"`
	Date         string           `json:"date"`
	Slots        []venue.AreaSlot `json:"slots"`
	SameCourt    bool             `json:"sameCourt"`
	TotalPrice   float64          `json:"totalPrice"`
	Key          string           `json:"key"`
	GoalCoverage int              `json:"-"`
}

func CandidateKey(venueID int, date string, slots []venue.AreaSlot) string {
	parts := make([]string, len(slots))
	for i, s := range slots {
		parts[i] = fmt.Sprintf("%d:%d", s.StockID, s.AreaDetailID)
	}
	sort.Strings(parts)
	return fmt.Sprintf("%d|%s|%s", venueID, date, strings.Join(parts, "+"))
}

func parseTimeRangeMinutes(ts string) (startMin, endMin int, ok bool) {
	parts := strings.Split(ts, "-")
	if len(parts) != 2 {
		return 0, 0, false
	}
	s, ok1 := parseHHMM(parts[0])
	e, ok2 := parseHHMM(parts[1])
	if !ok1 || !ok2 {
		return 0, 0, false
	}
	return s, e, true
}

func parseHHMM(s string) (int, bool) {
	p := strings.Split(strings.TrimSpace(s), ":")
	if len(p) < 2 {
		return 0, false
	}
	h, err1 := strconv.Atoi(strings.TrimSpace(p[0]))
	mStr := strings.TrimSpace(p[1])
	if len(mStr) > 2 {
		mStr = mStr[:2]
	}
	m, err2 := strconv.Atoi(mStr)
	if err1 != nil || err2 != nil {
		return 0, false
	}
	return h*60 + m, true
}

// NormalizeTimeSlotKey canonicalizes XJTU's 1-minute boundary convention
// (e.g. "09:01-10:00" -> "09:00-10:00", "15:01-16:00" -> "15:00-16:00")
// so rules written with standard hour boundaries match every campus venue.
func NormalizeTimeSlotKey(ts string) string {
	trimmed := strings.TrimSpace(ts)
	st, en, ok := parseTimeRangeMinutes(trimmed)
	if !ok {
		return trimmed
	}
	if st%60 == 1 {
		st--
	}
	return fmt.Sprintf("%02d:%02d-%02d:%02d", st/60, st%60, en/60, en%60)
}

func normalizeTimeSlotKey(ts string) string {
	return NormalizeTimeSlotKey(ts)
}

func courtCategoryPrefix(name string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return ""
	}
	if canonicalCourtKey(trimmed) != "" && strings.HasPrefix(canonicalCourtKey(trimmed), "#") {
		return "#std"
	}
	// Strip digits and trailing court suffixes (e.g. "室内1号场" -> "室内", "室外2号场" -> "室外")
	var b strings.Builder
	for _, r := range trimmed {
		if r >= '0' && r <= '9' {
			break
		}
		b.WriteRune(r)
	}
	return strings.ToLower(strings.TrimSpace(b.String()))
}

func HasRemainingTimeDemand(rule config.WatchRule) bool {
	if config.ProgressFinished(rule.Progress) {
		return false
	}
	occupied := occupiedTimeSlots(rule)
	if config.EffectiveBookingGoal(rule) == "any" {
		return len(occupied) == 0
	}
	for _, slot := range rule.TimeSlots {
		if key := NormalizeTimeSlotKey(slot); key != "" && !occupied[key] {
			return true
		}
	}
	return false
}

// canonicalCourtKey normalizes standard court labels across XJTU venues
// (e.g. "场地1", "1号场", "1号台", "01" -> "#1") while keeping non-standard
// zone-prefixed names (e.g. "A区1号") distinct.
func canonicalCourtKey(name string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return ""
	}
	if m := rePureCourtNumber.FindStringSubmatch(trimmed); len(m) == 2 {
		return "#" + m[1]
	}
	return strings.ToLower(trimmed)
}

func lookupCourtRank(areaName string, exactRanks, canonRanks map[string]int) (int, bool) {
	trimmed := strings.TrimSpace(areaName)
	if idx, ok := exactRanks[trimmed]; ok {
		return idx, true
	}
	if ck := canonicalCourtKey(trimmed); ck != "" {
		if idx, ok := canonRanks[ck]; ok {
			return idx, true
		}
	}
	return 0, false
}

func buildCourtRankMaps(preferred []string) (exactRanks, canonRanks map[string]int) {
	exactRanks = make(map[string]int, len(preferred))
	canonRanks = make(map[string]int, len(preferred))
	for i, c := range preferred {
		trimmed := strings.TrimSpace(c)
		if trimmed == "" {
			continue
		}
		if _, exists := exactRanks[trimmed]; !exists {
			exactRanks[trimmed] = i
		}
		if ck := canonicalCourtKey(trimmed); ck != "" {
			if _, exists := canonRanks[ck]; !exists {
				canonRanks[ck] = i
			}
		}
	}
	return exactRanks, canonRanks
}

func buildTimeRankMaps(timeSlots []string) (exactRanks, normRanks map[string]int) {
	exactRanks = make(map[string]int, len(timeSlots))
	normRanks = make(map[string]int, len(timeSlots))
	for i, ts := range timeSlots {
		trimmed := strings.TrimSpace(ts)
		if trimmed == "" {
			continue
		}
		if _, exists := exactRanks[trimmed]; !exists {
			exactRanks[trimmed] = i
		}
		nk := normalizeTimeSlotKey(trimmed)
		if _, exists := normRanks[nk]; !exists {
			normRanks[nk] = i
		}
	}
	return exactRanks, normRanks
}

func lookupTimeRank(ts string, exactRanks, normRanks map[string]int) (int, bool) {
	trimmed := strings.TrimSpace(ts)
	if idx, ok := exactRanks[trimmed]; ok {
		return idx, true
	}
	if idx, ok := normRanks[normalizeTimeSlotKey(trimmed)]; ok {
		return idx, true
	}
	return 0, false
}

func isCourtlessVenue(slots []venue.AreaSlot) bool {
	if len(slots) == 0 {
		return false
	}
	for _, s := range slots {
		name := strings.TrimSpace(s.AreaName)
		if name != "" && name != "预订" {
			return false
		}
	}
	return true
}

func MatchRule(
	rule config.WatchRule,
	date string,
	slots []venue.AreaSlot,
	now time.Time,
	cooldown map[string]time.Time,
	maxAdvanceNum int,
) []Candidate {
	goal := config.EffectiveBookingGoal(rule)
	if goal != "all" && goal != "any" {
		return nil
	}
	if config.ProgressBlocksBooking(rule.Progress) {
		return nil
	}
	if rule.Progress != nil && rule.Progress.TargetDate != date {
		return nil
	}

	fulfilled := occupiedTimeSlots(rule)
	_, normTime := buildTimeRankMaps(rule.TimeSlots)
	remainingCount := 0
	for key := range normTime {
		if !fulfilled[key] {
			remainingCount++
		}
	}
	count := max(1, rule.ConsecutiveHours)
	minimum := config.EffectiveMinConsecutiveSlots(rule)
	if goal == "all" {
		if len(normTime) == 0 || remainingCount == 0 {
			return nil
		}
		count = remainingCount
		minimum = count
		if config.AllowsPartialBooking(rule) {
			minimum = 1
		}
	} else {
		if len(fulfilled) > 0 {
			return nil
		} // A single-group goal is never a repeat order.
		if minimum < 1 || minimum > count {
			return nil
		}
		if strings.TrimSpace(rule.FallbackAfter) != "" {
			at, err := time.ParseInLocation("2006-01-02 15:04:05", rule.FallbackAfter, config.BeijingLoc)
			if err != nil {
				return nil
			}
			if now.Before(at) {
				minimum = count
			}
		}
	}
	if maxAdvanceNum > 0 {
		count = min(count, maxAdvanceNum)
	}
	count = min(count, len(slots))
	if count < minimum {
		return nil
	}

	courtless := isCourtlessVenue(slots)
	exactTime, _ := buildTimeRankMaps(rule.TimeSlots)
	exactCourt, canonCourt := buildCourtRankMaps(rule.CourtPolicy.PreferredCourts)
	scope := config.EffectiveFallbackScope(rule.CourtPolicy)
	categories := make(map[string]bool)
	for _, name := range rule.CourtPolicy.PreferredCourts {
		if category := knownCourtCategory(name); category != "" {
			categories[category] = true
		}
	}
	lockedCourt := ""
	if rule.Progress != nil && !config.AllowsCourtChange(rule) {
		lockedCourt = rule.Progress.LockedCourt
		for _, order := range rule.Progress.Orders {
			if order.State == "cancelled" {
				continue
			}
			if !courtless && order.Court == "" {
				return nil // Old progress cannot authorize a guessed court switch.
			}
			if lockedCourt == "" {
				lockedCourt = order.Court
			} else if canonicalCourtKey(lockedCourt) != canonicalCourtKey(order.Court) {
				return nil
			}
		}
	}
	courtAllowed := func(name string) bool {
		if courtless {
			return true
		}
		if lockedCourt != "" && canonicalCourtKey(name) != canonicalCourtKey(lockedCourt) {
			return false
		}
		if _, selected := lookupCourtRank(name, exactCourt, canonCourt); selected {
			return true
		}
		switch scope {
		case "any":
			return true
		case "same_category":
			return categories[knownCourtCategory(name)] && knownCourtCategory(name) != ""
		default:
			return false
		}
	}

	type parsedSlot struct {
		slot       venue.AreaSlot
		start, end int
	}
	byCourt := make(map[string][]parsedSlot)
	seenSlots := make(map[string]bool)
	for _, s := range slots {
		if !s.IsAvailable() || s.HasEnded(now) || (s.Date != "" && s.Date != date) {
			continue
		}
		key := NormalizeTimeSlotKey(s.TimeSlot)
		if fulfilled[key] {
			continue
		}
		if len(exactTime) > 0 {
			if _, ok := lookupTimeRank(s.TimeSlot, exactTime, normTime); !ok {
				continue
			}
		}
		if !courtAllowed(s.AreaName) {
			continue
		}
		start, end, ok := config.ParseSlotRange(s.TimeSlot)
		if !ok {
			continue
		}
		court := canonicalCourtKey(s.AreaName)
		if courtless {
			court = ""
		}
		dedupe := court + "|" + key
		if seenSlots[dedupe] {
			continue
		}
		seenSlots[dedupe] = true
		byCourt[court] = append(byCourt[court], parsedSlot{s, start, end})
	}

	courtKeys := make([]string, 0, len(byCourt))
	for court := range byCourt {
		courtKeys = append(courtKeys, court)
	}
	sort.Strings(courtKeys)
	candidates := make([]Candidate, 0)
	seenCandidates := make(map[string]bool)
	const maxCandidates = 4096
	const maxVisits = 20000
	visits := 0
	// Enumerate longer orders first so the bounded search never fills up with
	// fallback singles before considering a complete same-court solution.
	for wanted := count; wanted >= minimum; wanted-- {
		for _, court := range courtKeys {
			list := byCourt[court]
			sort.SliceStable(list, func(i, j int) bool { return list[i].start < list[j].start })
			remaining := make([]int, len(list))
			for i := len(list) - 1; i >= 0; i-- {
				remaining[i] = 1
				for j := i + 1; j < len(list); j++ {
					gap := list[j].start - list[i].end
					if gap >= 0 && gap <= 1 {
						remaining[i] = max(remaining[i], 1+remaining[j])
					}
				}
			}
			var walk func([]venue.AreaSlot, int)
			walk = func(chain []venue.AreaSlot, last int) {
				if len(chain)-1+remaining[last] < wanted || len(candidates) >= maxCandidates || visits >= maxVisits {
					return
				}
				visits++
				if len(chain) == wanted {
					key := CandidateKey(rule.VenueID, date, chain)
					if seenCandidates[key] || cooldown[key].After(now) {
						return
					}
					seenCandidates[key] = true
					price := 0.0
					for _, s := range chain {
						price += s.Price
					}
					coverage := len(chain)
					if goal == "all" && !config.AllowsCourtChange(rule) {
						coverage = len(list)
					}
					candidates = append(candidates, Candidate{RuleID: rule.ID, RuleName: rule.Name, Priority: rule.Priority, VenueID: rule.VenueID, VenueName: rule.VenueName, Date: date, Slots: append([]venue.AreaSlot(nil), chain...), SameCourt: true, TotalPrice: price, Key: key, GoalCoverage: coverage})
					return
				}
				for next := last + 1; next < len(list); next++ {
					gap := list[next].start - list[last].end
					if gap >= 0 && gap <= 1 {
						walk(append(chain, list[next].slot), next)
					}
				}
			}
			for i, s := range list {
				walk([]venue.AreaSlot{s.slot}, i)
			}
		}
	}
	return RankCandidates(candidates, map[string]config.WatchRule{rule.ID: rule})
}

// Bare court numbers and generic labels contain no trustworthy category.
// Only a non-generic explicit name prefix can authorize same-category fallback.
func knownCourtCategory(name string) string {
	name = strings.TrimSpace(name)
	if rePureCourtNumber.MatchString(name) {
		return ""
	}
	index := -1
	for i, r := range name {
		if r >= '0' && r <= '9' {
			index = i
			break
		}
	}
	if index <= 0 {
		return ""
	}
	prefix := strings.ToLower(strings.TrimSpace(name[:index]))
	switch prefix {
	case "场地", "球场", "球台", "场", "台", "#":
		return ""
	}
	return prefix
}

func occupiedTimeSlots(rule config.WatchRule) map[string]bool {
	occupied := make(map[string]bool)
	if rule.Progress != nil {
		for _, order := range rule.Progress.Orders {
			if order.State == "confirmed" || order.State == "pending_payment" {
				for _, key := range order.SlotKeys {
					occupied[NormalizeTimeSlotKey(key)] = true
				}
			}
		}
	} else {
		for _, key := range rule.FulfilledTimeSlots {
			occupied[NormalizeTimeSlotKey(key)] = true
		}
	}
	delete(occupied, "")
	return occupied
}

func RankCandidates(candidates []Candidate, rulesByID map[string]config.WatchRule) []Candidate {
	out := append([]Candidate(nil), candidates...)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Priority != b.Priority {
			return a.Priority < b.Priority
		}
		ruleA := rulesByID[a.RuleID]
		ruleB := rulesByID[b.RuleID]
		// More of the goal must win before time/court preferences. For a strict
		// same-court all-goal, prefer a court that can cover more total demand,
		// even when the venue forces that demand into several legal orders.
		aCoverage, bCoverage := a.GoalCoverage, b.GoalCoverage
		if aCoverage == 0 {
			aCoverage = len(a.Slots)
		}
		if bCoverage == 0 {
			bCoverage = len(b.Slots)
		}
		if aCoverage != bCoverage {
			return aCoverage > bCoverage
		}
		if len(a.Slots) != len(b.Slots) {
			return len(a.Slots) > len(b.Slots)
		}

		// With equal coverage, keep using the last confirmed court when it is
		// available. Candidate generation already enforces the hard court scope.
		aContinues := continuesConfirmedCourt(a, ruleA)
		bContinues := continuesConfirmedCourt(b, ruleB)
		if aContinues != bContinues {
			return aContinues
		}

		// Keep same target time slot ahead of secondary time slots so if a chosen
		// court at time T is unavailable, we fall back to sibling courts at time T first!
		aTimeScore := ruleTimePreferenceScore(a.Slots, ruleA)
		bTimeScore := ruleTimePreferenceScore(b.Slots, ruleB)
		if aTimeScore != bTimeScore {
			return aTimeScore < bTimeScore
		}

		aPreferSame := ruleA.CourtPolicy.SameCourtMode == "" || ruleA.CourtPolicy.SameCourtMode == "prefer_same"
		bPreferSame := ruleB.CourtPolicy.SameCourtMode == "" || ruleB.CourtPolicy.SameCourtMode == "prefer_same"
		aSameScore := 0
		if aPreferSame && a.SameCourt {
			aSameScore = 1
		}
		bSameScore := 0
		if bPreferSame && b.SameCourt {
			bSameScore = 1
		}
		if aSameScore != bSameScore {
			return aSameScore > bSameScore
		}

		aCourtScore := courtPreferenceScore(a.Slots, ruleA.CourtPolicy.PreferredCourts)
		bCourtScore := courtPreferenceScore(b.Slots, ruleB.CourtPolicy.PreferredCourts)
		if aCourtScore != bCourtScore {
			return aCourtScore < bCourtScore
		}

		aCourt := firstAreaName(a.Slots)
		bCourt := firstAreaName(b.Slots)
		if aCourt != bCourt {
			return aCourt < bCourt
		}
		aTS := firstTimeSlot(a.Slots)
		bTS := firstTimeSlot(b.Slots)
		if aTS != bTS {
			return aTS < bTS
		}
		return a.Key < b.Key
	})
	return out
}

func continuesConfirmedCourt(candidate Candidate, rule config.WatchRule) bool {
	if !config.AllowsCourtChange(rule) || rule.Progress == nil || len(candidate.Slots) == 0 {
		return false
	}
	for i := len(rule.Progress.Orders) - 1; i >= 0; i-- {
		order := rule.Progress.Orders[i]
		if order.State == "confirmed" && strings.TrimSpace(order.Court) != "" {
			return canonicalCourtKey(order.Court) == canonicalCourtKey(candidate.Slots[0].AreaName)
		}
	}
	return false
}

func ruleTimePreferenceScore(slots []venue.AreaSlot, rule config.WatchRule) int {
	if rule.BookingGoal == "" {
		return timePreferenceScore(slots, rule.TimeSlots)
	}
	// Clicking the checkboxes in a different order must not change an explicit
	// goal. Legal candidates are contiguous; compare their earliest start.
	start := 24 * 60
	for _, slot := range slots {
		if minute, _, ok := config.ParseSlotRange(slot.TimeSlot); ok {
			start = min(start, minute)
		}
	}
	return start
}

func courtPreferenceScore(slots []venue.AreaSlot, preferred []string) int {
	if len(preferred) == 0 {
		return 0
	}
	exactRanks, canonRanks := buildCourtRankMaps(preferred)
	prefCategories := make(map[string]struct{}, len(preferred))
	for _, p := range preferred {
		if cat := courtCategoryPrefix(p); cat != "" {
			prefCategories[cat] = struct{}{}
		}
	}
	const sameCategoryFallbackPenalty = 500
	const otherFallbackPenalty = 1000
	sum := 0
	for _, s := range slots {
		if idx, ok := lookupCourtRank(s.AreaName, exactRanks, canonRanks); ok {
			sum += idx
		} else if cat := courtCategoryPrefix(s.AreaName); cat != "" {
			if _, sameCat := prefCategories[cat]; sameCat {
				sum += sameCategoryFallbackPenalty
			} else {
				sum += otherFallbackPenalty
			}
		} else {
			sum += otherFallbackPenalty
		}
	}
	return sum
}

func timePreferenceScore(slots []venue.AreaSlot, preferredTimes []string) int {
	if len(preferredTimes) == 0 {
		return 0
	}
	exactRanks, normRanks := buildTimeRankMaps(preferredTimes)
	const fallbackPenalty = 1000
	sum := 0
	for _, s := range slots {
		if idx, ok := lookupTimeRank(s.TimeSlot, exactRanks, normRanks); ok {
			sum += idx
		} else {
			sum += fallbackPenalty
		}
	}
	return sum
}

func firstAreaName(slots []venue.AreaSlot) string {
	if len(slots) == 0 {
		return ""
	}
	return slots[0].AreaName
}

func firstTimeSlot(slots []venue.AreaSlot) string {
	if len(slots) == 0 {
		return ""
	}
	return slots[0].TimeSlot
}
