package engine

import "time"

// MetadataRefreshAllowed keeps optional directory maintenance away from a
// booking operation and active sprint windows. Ten seconds of headroom matches
// the background worker's request timeout, including a paginated catalogue.
func (e *Engine) MetadataRefreshAllowed() bool {
	cfg := e.store.Get()
	now := e.now()
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.pending != nil || e.pendingReserved || e.state == StateSubmitting {
		return false
	}
	if !e.running {
		return true
	}
	for _, rule := range cfg.Rules {
		if !rule.Enabled || rule.Mode != "sprint" || rule.SprintConfig == nil {
			continue
		}
		if _, _, err := e.resolvePinnedSprintLocked(rule, now); err != nil {
			continue
		}
		window := e.pinnedSprints[rule.ID].window
		if !now.Before(window.protectStart.Add(-10*time.Second)) && !now.After(window.burstEnd) {
			return false
		}
	}
	return true
}
