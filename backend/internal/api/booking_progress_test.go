package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"xjtu-venue-genius/internal/config"
	"xjtu-venue-genius/internal/engine"
	"xjtu-venue-genius/internal/session"
)

func TestRuleRecoveryRequiresExplicitAssertionAndProtectsKnownOrders(t *testing.T) {
	dir := t.TempDir()
	store, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.UpsertRule(config.WatchRule{ID: "goal", VenueID: 42, DateMode: "fixed", FixedDate: "2026-12-11", BookingGoal: "all", AllowPartialBooking: true, TimeSlots: []string{"18:01-19:00"}})
	if err != nil {
		t.Fatal(err)
	}
	mgr := session.NewManager(dir)
	bc := engine.NewBroadcaster()
	vapi := &stubVenueAPI{}
	eng := engine.New(store, mgr, nil, vapi, bc, nil)
	router := NewRouter(RouterDeps{Store: store, Session: mgr, Venue: vapi, Engine: eng, Broadcaster: bc, MockMode: true})
	request := func(method, path, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		return w
	}
	_, _ = store.SetRuleProgress("goal", &config.RuleProgress{TargetDate: "2026-12-11", State: "awaiting_confirmation", Orders: []config.RuleOrder{{State: "uncertain", SlotKeys: []string{"18:00-19:00"}}}})
	if w := request(http.MethodDelete, "/api/rules/goal", ""); w.Code != http.StatusConflict {
		t.Fatalf("unresolved deletion accepted: %d %s", w.Code, w.Body)
	}
	if w := request(http.MethodPost, "/api/rules/goal/reconcile", ""); w.Code != http.StatusOK {
		t.Fatal(w.Body)
	}
	if store.Get().Rules[0].Progress.State != "awaiting_confirmation" {
		t.Fatal("absence automatically cleared attempt")
	}
	if w := request(http.MethodPost, "/api/rules/goal/confirm-no-order", `{}`); w.Code != http.StatusBadRequest {
		t.Fatal("missing assertion accepted")
	}
	w := request(http.MethodPost, "/api/rules/goal/confirm-no-order", `{"confirmNoOrder":true}`)
	if w.Code != http.StatusOK {
		t.Fatal(w.Body)
	}
	var r config.WatchRule
	if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil || r.Progress != nil {
		t.Fatalf("explicit recovery failed: %+v %v", r.Progress, err)
	}
	_, _ = store.SetRuleProgress("goal", &config.RuleProgress{TargetDate: "2026-12-11", State: "awaiting_payment", Orders: []config.RuleOrder{{OrderID: "known", State: "pending_payment", SlotKeys: []string{"18:00-19:00"}}}})
	w = request(http.MethodPost, "/api/rules/goal/confirm-no-order", `{"confirmNoOrder":true}`)
	if w.Code != http.StatusOK || store.Get().Rules[0].Progress.Orders[0].OrderID != "known" {
		t.Fatal("known order cleared by assertion")
	}
}
