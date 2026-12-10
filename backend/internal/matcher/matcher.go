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
	RuleID     string           `json:"ruleId"`
	RuleName   string           `json:"ruleName"`
	Priority   int              `json:"priority"`
	VenueID    int              `json:"venueId"`
	VenueName  string           `json:"venueName"`
	Date       string           `json:"date"`
	Slots      []venue.AreaSlot `json:"slots"`
	SameCourt  bool             `json:"sameCourt"`
	TotalPrice float64          `json:"totalPrice"`
	Key        string           `json:"key"`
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
	fulfilled := make(map[string]struct{}, len(rule.FulfilledTimeSlots))
	for _, ts := range rule.FulfilledTimeSlots {
		if nk := NormalizeTimeSlotKey(ts); nk != "" {
			fulfilled[nk] = struct{}{}
		}
	}
	if len(rule.TimeSlots) == 0 {
		return len(fulfilled) == 0
	}
	rem := make([]string, 0, len(rule.TimeSlots))
	for _, ts := range rule.TimeSlots {
		nk := NormalizeTimeSlotKey(ts)
		if nk == "" {
			continue
		}
		if _, done := fulfilled[nk]; !done {
			rem = append(rem, nk)
		}
	}
	if rule.FulfillAllTimeSlots || rule.ConsecutiveHours <= 1 || rule.ConsecutiveFallback == "single" {
		return len(rem) > 0
	}
	type rng struct{ s, e int }
	parsed := make([]rng, 0, len(rem))
	for _, ts := range rem {
		st, en, ok := parseTimeRangeMinutes(ts)
		if ok {
			parsed = append(parsed, rng{st, en})
		}
	}
	sort.Slice(parsed, func(i, j int) bool { return parsed[i].s < parsed[j].s })
	lengths := make([]int, len(parsed))
	for i := range parsed {
		lengths[i] = 1
		for j := 0; j < i; j++ {
			gap := parsed[i].s - parsed[j].e
			if gap >= 0 && gap <= 1 && lengths[j]+1 > lengths[i] {
				lengths[i] = lengths[j] + 1
			}
		}
		if lengths[i] >= rule.ConsecutiveHours {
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
	count := max(1, rule.ConsecutiveHours)
	fullAllowed := maxAdvanceNum <= 0 || count <= maxAdvanceNum
	fallback := count > 1 && rule.ConsecutiveFallback == "single"
	if !fullAllowed && !fallback {
		return nil
	}

	courtless := isCourtlessVenue(slots)
	exactTime, normTime := buildTimeRankMaps(rule.TimeSlots)
	exactCourt, canonCourt := buildCourtRankMaps(rule.CourtPolicy.PreferredCourts)

	fulfilled := make(map[string]struct{}, len(rule.FulfilledTimeSlots))
	if rule.FulfillAllTimeSlots {
		for _, ts := range rule.FulfilledTimeSlots {
			if nk := NormalizeTimeSlotKey(ts); nk != "" {
				fulfilled[nk] = struct{}{}
			}
		}
	}

	courtAllowed := func(areaName string) bool {
		if courtless || len(exactCourt) == 0 || rule.CourtPolicy.AllowAnyFallback {
			return true
		}
		_, ok := lookupCourtRank(areaName, exactCourt, canonCourt)
		return ok
	}

	avail := make([]venue.AreaSlot, 0, len(slots))
	for _, s := range slots {
		if !s.IsAvailable() || s.HasEnded(now) {
			continue
		}
		if len(fulfilled) > 0 {
			if _, done := fulfilled[NormalizeTimeSlotKey(s.TimeSlot)]; done {
				continue
			}
		}
		if len(exactTime) > 0 {
			if _, ok := lookupTimeRank(s.TimeSlot, exactTime, normTime); !ok {
				continue
			}
		}
		if !courtAllowed(s.AreaName) {
			continue
		}
		avail = append(avail, s)
	}
	if len(avail) == 0 {
		return nil
	}

	inCooldown := func(key string) bool {
		if len(cooldown) == 0 {
			return false
		}
		exp, ok := cooldown[key]
		return ok && exp.After(now)
	}

	cands := make([]Candidate, 0)
	seenKeys := make(map[string]struct{})
	addCandidate := func(chain []venue.AreaSlot) {
		key := CandidateKey(rule.VenueID, date, chain)
		if _, duplicate := seenKeys[key]; duplicate || inCooldown(key) {
			return
		}
		seenKeys[key] = struct{}{}
		sameCourt, price := true, 0.0
		for _, s := range chain {
			price += s.Price
			if s.AreaName != chain[0].AreaName {
				sameCourt = false
			}
		}
		cands = append(cands, Candidate{
			RuleID: rule.ID, RuleName: rule.Name, Priority: rule.Priority,
			VenueID: rule.VenueID, VenueName: rule.VenueName, Date: date,
			Slots: append([]venue.AreaSlot(nil), chain...), SameCourt: sameCourt,
			TotalPrice: price, Key: key,
		})
	}
	if count > 1 && fullAllowed {
		type parsedSlot struct {
			slot       venue.AreaSlot
			start, end int
		}
		parsed := make([]parsedSlot, 0, len(avail))
		for _, s := range avail {
			st, en, ok := parseTimeRangeMinutes(s.TimeSlot)
			if ok && en > st {
				parsed = append(parsed, parsedSlot{s, st, en})
			}
		}
		sort.SliceStable(parsed, func(i, j int) bool { return parsed[i].start < parsed[j].start })
		// Prune incomplete paths before enumeration. During release a single
		// missing segment otherwise expands courts^segments paths with no result.
		remaining := make([]int, len(parsed))
		sameRemaining := make([]int, len(parsed))
		for i := len(parsed) - 1; i >= 0; i-- {
			remaining[i], sameRemaining[i] = 1, 1
			for j := i + 1; j < len(parsed); j++ {
				gap := parsed[j].start - parsed[i].end
				if gap < 0 || gap > 1 {
					continue
				}
				remaining[i] = max(remaining[i], 1+remaining[j])
				if parsed[j].slot.AreaName == parsed[i].slot.AreaName {
					sameRemaining[i] = max(sameRemaining[i], 1+sameRemaining[j])
				}
			}
		}
		// Cap combinatorial growth across many courts. Same-court chains are
		// enumerated first and fallback singles remain available after the cap.
		const maxChains = 4096
		const maxVisits = 20000
		visits := 0
		var walk func([]venue.AreaSlot, int, bool)
		walk = func(chain []venue.AreaSlot, last int, sameOnly bool) {
			availableLength := remaining[last]
			if sameOnly {
				availableLength = sameRemaining[last]
			}
			if len(chain)-1+availableLength < count {
				return
			}
			if len(cands) >= maxChains || visits >= maxVisits {
				return
			}
			visits++
			if len(chain) == count {
				addCandidate(chain)
				return
			}
			for j := last + 1; j < len(parsed); j++ {
				p := parsed[j]
				gap := p.start - parsed[last].end
				if gap < 0 || gap > 1 {
					continue
				}
				if sameOnly && p.slot.AreaName != chain[0].AreaName {
					continue
				}
				walk(append(chain, p.slot), j, sameOnly)
			}
		}
		for i, p := range parsed {
			walk([]venue.AreaSlot{p.slot}, i, true)
		}
		if rule.CourtPolicy.SameCourtMode != "require_same" {
			for i, p := range parsed {
				walk([]venue.AreaSlot{p.slot}, i, false)
			}
		}
	}
	if count == 1 || fallback {
		for _, s := range avail {
			addCandidate([]venue.AreaSlot{s})
		}
	}

	return RankCandidates(cands, map[string]config.WatchRule{rule.ID: rule})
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
		// A complete chain must outrank every single fallback for this rule.
		aFallback := ruleA.ConsecutiveHours > 1 && len(a.Slots) < ruleA.ConsecutiveHours
		bFallback := ruleB.ConsecutiveHours > 1 && len(b.Slots) < ruleB.ConsecutiveHours
		if aFallback != bFallback {
			return !aFallback
		}

		// Keep same target time slot ahead of secondary time slots so if a chosen
		// court at time T is unavailable, we fall back to sibling courts at time T first!
		aTimeScore := timePreferenceScore(a.Slots, ruleA.TimeSlots)
		bTimeScore := timePreferenceScore(b.Slots, ruleB.TimeSlots)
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
