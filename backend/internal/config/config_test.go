package config

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestResolveTargetDate_MidnightSprintAnchor(t *testing.T) {
	now := time.Date(2026, 12, 3, 23, 59, 59, 800_000_000, BeijingLoc)
	rule := WatchRule{
		DateMode:     "relative",
		RelativeDays: 2,
		Mode:         "sprint",
		SprintConfig: &SprintConfig{ReleaseTime: "00:00:00", ReleaseDate: "2026-12-04"},
	}
	got, err := ResolveTargetDate(rule, now)
	if err != nil || got != "2026-12-06" {
		t.Fatalf("got (%q, %v), want (2026-12-06, nil)", got, err)
	}
}

func TestResolveTargetDate_MidnightSprintEmptyReleaseDateAnchor(t *testing.T) {
	now := time.Date(2026, 12, 3, 23, 59, 59, 800_000_000, BeijingLoc)
	rule := WatchRule{
		DateMode:     "relative",
		RelativeDays: 2,
		Mode:         "sprint",
		SprintConfig: &SprintConfig{ReleaseTime: "00:00:00"},
	}
	got, err := ResolveTargetDate(rule, now)
	if err != nil || got != "2026-12-06" {
		t.Fatalf("got (%q, %v), want (2026-12-06, nil)", got, err)
	}
}

func TestResolveReleaseTime_EmptyDatePicksNextUpcoming(t *testing.T) {
	now := time.Date(2026, 12, 3, 9, 0, 0, 0, BeijingLoc)
	got, err := ResolveReleaseTime(SprintConfig{ReleaseTime: "08:00:00"}, now)
	want := time.Date(2026, 12, 4, 8, 0, 0, 0, BeijingLoc)
	if err != nil || !got.Equal(want) {
		t.Fatalf("got (%v, %v), want %v", got, err, want)
	}

	early := time.Date(2026, 12, 3, 7, 30, 0, 0, BeijingLoc)
	got2, err := ResolveReleaseTime(SprintConfig{ReleaseTime: "08:00:00"}, early)
	want2 := time.Date(2026, 12, 3, 8, 0, 0, 0, BeijingLoc)
	if err != nil || !got2.Equal(want2) {
		t.Fatalf("got (%v, %v), want %v", got2, err, want2)
	}
}

func TestStore_RuleValidationAndPersistence(t *testing.T) {
	dir := t.TempDir()
	store, err := Load(dir)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}

	cfg := store.Get()
	if cfg.Settings.WatchIntervalMs != 3000 {
		t.Fatalf("default WatchIntervalMs = %d, want 3000", cfg.Settings.WatchIntervalMs)
	}

	saved, err := store.UpsertRule(WatchRule{
		Name:             "思源羽毛球",
		Enabled:          true,
		Priority:         99,
		VenueID:          42,
		VenueName:        "思源活动中心",
		DateMode:         "relative",
		RelativeDays:     2,
		TimeSlots:        []string{"18:00-19:00", "19:00-20:00"},
		ConsecutiveHours: 5,
		CourtPolicy: CourtPolicy{
			PreferredCourts:  []string{"3号场", "4号场"},
			AllowAnyFallback: true,
			SameCourtMode:    "invalid",
		},
		Mode: "sprint",
		SprintConfig: &SprintConfig{
			ReleaseTime:     "08:00:00",
			PreWarmSeconds:  9999,
			BurstSeconds:    9999,
			BurstIntervalMs: 50,
			AfterBurst:      "watch",
		},
		StopOnSuccess: true,
	})
	if err != nil {
		t.Fatalf("UpsertRule failed: %v", err)
	}
	if saved.ID == "" {
		t.Fatalf("expected generated rule ID")
	}
	if saved.Priority != 5 {
		t.Fatalf("priority = %d, want 5", saved.Priority)
	}
	if saved.ConsecutiveHours != 5 {
		t.Fatalf("consecutiveHours = %d, want 5 actual slots", saved.ConsecutiveHours)
	}
	if saved.CourtPolicy.SameCourtMode != "prefer_same" {
		t.Fatalf("sameCourtMode = %q, want prefer_same", saved.CourtPolicy.SameCourtMode)
	}
	if saved.SprintConfig.BurstIntervalMs != 250 {
		t.Fatalf("burstIntervalMs = %d, want 250", saved.SprintConfig.BurstIntervalMs)
	}
	if saved.SprintConfig.PreWarmSeconds != 600 || saved.SprintConfig.BurstSeconds != 300 {
		t.Fatalf("expected preWarm=600, burst=300, got preWarm=%d burst=%d",
			saved.SprintConfig.PreWarmSeconds, saved.SprintConfig.BurstSeconds)
	}

	if err := store.SetAccount("2213000001"); err != nil {
		t.Fatalf("SetAccount failed: %v", err)
	}
	if !store.ToggleFavorite(42) {
		t.Fatalf("expected ToggleFavorite(42) = true")
	}
	if err := store.UpdateSettings(Settings{WatchIntervalMs: 100, SoundEnabled: true, BringToFront: true, ClockSyncEnabled: true}); err != nil {
		t.Fatalf("UpdateSettings failed: %v", err)
	}

	raw, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatalf("read config.json failed: %v", err)
	}
	if strings.Contains(strings.ToLower(string(raw)), "password") {
		t.Fatalf("config.json must never persist password fields: %s", string(raw))
	}

	reloaded, err := Load(dir)
	if err != nil {
		t.Fatalf("reload failed: %v", err)
	}
	rcfg := reloaded.Get()
	if rcfg.Settings.WatchIntervalMs != 1000 {
		t.Fatalf("clamped WatchIntervalMs = %d, want 1000", rcfg.Settings.WatchIntervalMs)
	}
	if rcfg.RememberedAccount != "2213000001" {
		t.Fatalf("rememberedAccount = %q, want 2213000001", rcfg.RememberedAccount)
	}
	if len(rcfg.Rules) != 1 || rcfg.Rules[0].ID != saved.ID {
		t.Fatalf("reloaded rules mismatch: %+v", rcfg.Rules)
	}
	if len(rcfg.FavoriteVenues) != 1 || rcfg.FavoriteVenues[0] != 42 {
		t.Fatalf("reloaded favorites mismatch: %+v", rcfg.FavoriteVenues)
	}
}

func TestStore_ConcurrentWritesDoNotRace(t *testing.T) {
	store, err := Load(t.TempDir())
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	errCh := make(chan error, 40)
	for i := 0; i < 20; i++ {
		i := i
		go func() {
			errCh <- store.SetAccount("user-" + string(rune('a'+i%26)))
		}()
		go func() {
			store.ToggleFavorite(100 + i%3)
			errCh <- nil
		}()
	}
	for i := 0; i < 40; i++ {
		if err := <-errCh; err != nil {
			t.Fatalf("concurrent write failed: %v", err)
		}
	}
}

func TestStore_ConcurrentWritesDoNotFailOrLoseState(t *testing.T) {
	dir := t.TempDir()
	store, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	var wg sync.WaitGroup
	errCh := make(chan error, 40)
	for i := 0; i < 20; i++ {
		idx := i
		wg.Add(2)
		go func() {
			defer wg.Done()
			if err := store.UpdateSettings(Settings{WatchIntervalMs: 1000 + idx*100}); err != nil {
				errCh <- err
			}
		}()
		go func() {
			defer wg.Done()
			if err := store.SetAccount("user"); err != nil {
				errCh <- err
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent write failed: %v", err)
	}
}

func TestSettingsAutoSolveCaptchaDefaultOff(t *testing.T) {
	s := DefaultSettings()
	if s.AutoSolveCaptcha {
		t.Fatal("autoSolveCaptcha 必须默认 false")
	}
	norm := NormalizeSettings(Settings{AutoSolveCaptcha: true})
	if !norm.AutoSolveCaptcha {
		t.Fatal("显式开启后 NormalizeSettings 不得丢弃")
	}
}

func TestSettingsAutoPayAndAutoLoginDefaultsAndLegacyUpgrade(t *testing.T) {
	s := DefaultSettings()
	if s.AutoPay {
		t.Fatal("autoPay 必须默认 false")
	}
	if !s.AutoLogin {
		t.Fatal("autoLogin 必须默认 true")
	}

	// Legacy config.json without autoLogin or autoPay fields must default autoLogin=true, autoPay=false.
	dir := t.TempDir()
	legacyJSON := `{"rememberedAccount":"2213000001","favoriteVenues":[121],"rules":[],"settings":{"watchIntervalMs":3000,"soundEnabled":true,"bringToFront":true,"clockSyncEnabled":true}}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(legacyJSON), 0644); err != nil {
		t.Fatalf("write legacy config.json: %v", err)
	}
	store, err := Load(dir)
	if err != nil {
		t.Fatalf("Load legacy config: %v", err)
	}
	got := store.Get().Settings
	if !got.AutoLogin {
		t.Fatal("升级旧版 config.json 时 autoLogin 应保持默认 true")
	}
	if got.AutoPay {
		t.Fatal("升级旧版 config.json 时 autoPay 应保持默认 false")
	}

	// Explicitly turning autoLogin=false and autoPay=true must persist across reload.
	got.AutoLogin = false
	got.AutoPay = true
	if err := store.UpdateSettings(got); err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}
	reloaded, err := Load(dir)
	if err != nil {
		t.Fatalf("Reload: %v", err)
	}
	rgot := reloaded.Get().Settings
	if rgot.AutoLogin {
		t.Fatal("显式关闭 autoLogin 后重载仍应为 false")
	}
	if !rgot.AutoPay {
		t.Fatal("显式开启 autoPay 后重载仍应为 true")
	}
}
