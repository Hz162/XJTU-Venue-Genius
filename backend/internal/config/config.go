package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

var BeijingLoc = time.FixedZone("Asia/Shanghai", 8*3600)

func Dir() string {
	if override := strings.TrimSpace(os.Getenv("XJTU_VENUE_CONFIG_DIR")); override != "" {
		return override
	}
	var base string
	switch runtime.GOOS {
	case "windows":
		base = os.Getenv("APPDATA")
		if base == "" {
			base = filepath.Join(os.Getenv("USERPROFILE"), "AppData", "Roaming")
		}
	case "darwin":
		base = filepath.Join(os.Getenv("HOME"), "Library", "Application Support")
	default:
		base = os.Getenv("XDG_CONFIG_HOME")
		if base == "" {
			base = filepath.Join(os.Getenv("HOME"), ".config")
		}
	}
	return filepath.Join(base, "xjtu-venue-genius")
}

type CourtPolicy struct {
	PreferredCourts  []string `json:"preferredCourts"`
	AllowAnyFallback bool     `json:"allowAnyFallback"`
	SameCourtMode    string   `json:"sameCourtMode"`
	FallbackScope    string   `json:"fallbackScope"`
}

type SprintConfig struct {
	ReleaseTime     string `json:"releaseTime"`
	ReleaseDate     string `json:"releaseDate,omitempty"`
	PreWarmSeconds  int    `json:"preWarmSeconds"`
	BurstSeconds    int    `json:"burstSeconds"`
	BurstIntervalMs int    `json:"burstIntervalMs"`
	AfterBurst      string `json:"afterBurst"`
	ProbeLeadMs     int    `json:"probeLeadMs"`
}

type WatchRule struct {
	ID                  string        `json:"id"`
	Name                string        `json:"name"`
	Enabled             bool          `json:"enabled"`
	Priority            int           `json:"priority"`
	VenueID             int           `json:"venueId"`
	VenueName           string        `json:"venueName"`
	DateMode            string        `json:"dateMode"`
	FixedDate           string        `json:"fixedDate,omitempty"`
	RelativeDays        int           `json:"relativeDays"`
	TimeSlots           []string      `json:"timeSlots"`
	ConsecutiveHours    int           `json:"consecutiveHours"` // Legacy name: number of actual time slots.
	ConsecutiveFallback string        `json:"consecutiveFallback"`
	FulfillAllTimeSlots bool          `json:"fulfillAllTimeSlots,omitempty"`
	FulfilledTimeSlots  []string      `json:"fulfilledTimeSlots,omitempty"`
	BookingGoal         string        `json:"bookingGoal"`
	AllowPartialBooking bool          `json:"allowPartialBooking"`
	MinConsecutiveSlots int           `json:"minConsecutiveSlots"`
	FallbackAfter       string        `json:"fallbackAfter,omitempty"`
	Progress            *RuleProgress `json:"progress,omitempty"`
	CourtPolicy         CourtPolicy   `json:"courtPolicy"`
	Mode                string        `json:"mode"`
	SprintConfig        *SprintConfig `json:"sprintConfig,omitempty"`
	StopOnSuccess       bool          `json:"stopOnSuccess"`
}

type Settings struct {
	WatchIntervalMs  int  `json:"watchIntervalMs"`
	SoundEnabled     bool `json:"soundEnabled"`
	BringToFront     bool `json:"bringToFront"`
	ClockSyncEnabled bool `json:"clockSyncEnabled"`
	AutoSolveCaptcha bool `json:"autoSolveCaptcha"`
	AutoPay          bool `json:"autoPay"`
	AutoLogin        bool `json:"autoLogin"`
}

type AppConfig struct {
	RememberedAccount string      `json:"rememberedAccount,omitempty"`
	FavoriteVenues    []int       `json:"favoriteVenues"`
	Rules             []WatchRule `json:"rules"`
	Settings          Settings    `json:"settings"`
}

func DefaultSettings() Settings {
	return Settings{
		WatchIntervalMs:  3000,
		SoundEnabled:     true,
		BringToFront:     true,
		ClockSyncEnabled: true,
		AutoLogin:        true,
	}
}

func NormalizeSettings(s Settings) Settings {
	if s.WatchIntervalMs == 0 {
		s.WatchIntervalMs = 3000
	}
	if s.WatchIntervalMs < 1000 {
		s.WatchIntervalMs = 1000
	}
	if s.WatchIntervalMs > 60000 {
		s.WatchIntervalMs = 60000
	}
	return s
}

func NormalizeRule(r WatchRule) (WatchRule, error) {
	legacyGoal := strings.TrimSpace(r.BookingGoal) == ""
	if r.VenueID <= 0 {
		return r, fmt.Errorf("venueId 必须大于 0")
	}
	if strings.TrimSpace(r.ID) == "" {
		r.ID = newRuleID()
	}
	r.Name = strings.TrimSpace(r.Name)
	if r.Name == "" {
		if r.VenueName != "" {
			r.Name = r.VenueName
		} else {
			r.Name = fmt.Sprintf("场馆 #%d", r.VenueID)
		}
	}
	if r.Priority < 1 {
		r.Priority = 1
	} else if r.Priority > 5 {
		r.Priority = 5
	}
	if r.DateMode != "fixed" && r.DateMode != "relative" {
		if r.FixedDate != "" {
			r.DateMode = "fixed"
		} else {
			r.DateMode = "relative"
		}
	}
	if r.DateMode == "fixed" {
		if _, err := time.ParseInLocation("2006-01-02", r.FixedDate, BeijingLoc); err != nil {
			return r, fmt.Errorf("fixedDate 格式无效（需 YYYY-MM-DD）: %w", err)
		}
	} else if r.RelativeDays < 0 {
		r.RelativeDays = 0
	}

	cleanedSlots := make([]string, 0, len(r.TimeSlots))
	seen := make(map[string]struct{}, len(r.TimeSlots))
	for _, slot := range r.TimeSlots {
		s := strings.TrimSpace(slot)
		if s == "" {
			continue
		}
		key := NormalizeSlotKey(s)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		cleanedSlots = append(cleanedSlots, s)
	}
	r.TimeSlots = cleanedSlots

	if r.ConsecutiveHours <= 1 {
		r.ConsecutiveHours = 1
	}
	switch r.ConsecutiveFallback {
	case "", "none":
		r.ConsecutiveFallback = "none"
	case "single":
	default:
		return r, fmt.Errorf("consecutiveFallback 必须为 none 或 single")
	}

	if r.CourtPolicy.PreferredCourts == nil {
		r.CourtPolicy.PreferredCourts = []string{}
	} else {
		cleanedCourts := make([]string, 0, len(r.CourtPolicy.PreferredCourts))
		for _, c := range r.CourtPolicy.PreferredCourts {
			c = strings.TrimSpace(c)
			if c != "" {
				cleanedCourts = append(cleanedCourts, c)
			}
		}
		r.CourtPolicy.PreferredCourts = cleanedCourts
	}
	switch r.CourtPolicy.SameCourtMode {
	case "prefer_same", "require_same", "allow_split":
	default:
		r.CourtPolicy.SameCourtMode = "prefer_same"
	}
	if err := normalizeBookingGoal(&r, legacyGoal); err != nil {
		return r, err
	}

	if r.Mode != "sprint" {
		r.Mode = "watch"
	}
	if r.Mode == "sprint" {
		if r.SprintConfig == nil {
			r.SprintConfig = &SprintConfig{ReleaseTime: "08:00:00"}
		}
		sc := *r.SprintConfig
		sc.ReleaseTime = normalizeClockTime(sc.ReleaseTime)
		if _, err := parseClockHMS(sc.ReleaseTime); err != nil {
			return r, fmt.Errorf("releaseTime 格式无效（需 HH:MM:SS）: %w", err)
		}
		sc.ReleaseDate = strings.TrimSpace(sc.ReleaseDate)
		if sc.ReleaseDate != "" {
			if _, err := time.ParseInLocation("2006-01-02", sc.ReleaseDate, BeijingLoc); err != nil {
				return r, fmt.Errorf("releaseDate 格式无效（需 YYYY-MM-DD）: %w", err)
			}
		}
		if sc.PreWarmSeconds <= 0 {
			sc.PreWarmSeconds = 60
		} else if sc.PreWarmSeconds < 10 {
			sc.PreWarmSeconds = 10
		} else if sc.PreWarmSeconds > 600 {
			sc.PreWarmSeconds = 600
		}
		if sc.BurstSeconds <= 0 {
			sc.BurstSeconds = 60
		} else if sc.BurstSeconds < 5 {
			sc.BurstSeconds = 5
		} else if sc.BurstSeconds > 300 {
			sc.BurstSeconds = 300
		}
		if sc.BurstIntervalMs == 0 {
			sc.BurstIntervalMs = 350
		} else if sc.BurstIntervalMs < 250 {
			sc.BurstIntervalMs = 250
		} else if sc.BurstIntervalMs > 1000 {
			sc.BurstIntervalMs = 1000
		}
		if sc.ProbeLeadMs == 0 {
			sc.ProbeLeadMs = 1000
		}
		sc.ProbeLeadMs = max(500, min(sc.ProbeLeadMs, 5000))
		if sc.AfterBurst != "watch" && sc.AfterBurst != "stop" {
			sc.AfterBurst = "watch"
		}
		r.SprintConfig = &sc
	} else {
		r.SprintConfig = nil
	}

	return r, nil
}

func normalizeClockTime(s string) string {
	s = strings.TrimSpace(s)
	if len(s) == 5 && strings.Count(s, ":") == 1 {
		return s + ":00"
	}
	return s
}

func parseClockHMS(s string) (time.Time, error) {
	return time.Parse("15:04:05", normalizeClockTime(s))
}

func ResolveReleaseTime(cfg SprintConfig, now time.Time) (time.Time, error) {
	nowBJ := now.In(BeijingLoc)
	clk, err := parseClockHMS(cfg.ReleaseTime)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid releaseTime %q: %w", cfg.ReleaseTime, err)
	}
	dateStr := strings.TrimSpace(cfg.ReleaseDate)
	if dateStr != "" {
		d, err := time.ParseInLocation("2006-01-02", dateStr, BeijingLoc)
		if err != nil {
			return time.Time{}, fmt.Errorf("invalid releaseDate %q: %w", dateStr, err)
		}
		return time.Date(d.Year(), d.Month(), d.Day(), clk.Hour(), clk.Minute(), clk.Second(), 0, BeijingLoc), nil
	}
	candidate := time.Date(nowBJ.Year(), nowBJ.Month(), nowBJ.Day(), clk.Hour(), clk.Minute(), clk.Second(), 0, BeijingLoc)
	if candidate.Before(nowBJ) {
		candidate = candidate.AddDate(0, 0, 1)
	}
	return candidate, nil
}

func ResolveTargetDate(rule WatchRule, now time.Time) (string, error) {
	if rule.Progress != nil {
		if _, err := time.ParseInLocation("2006-01-02", rule.Progress.TargetDate, BeijingLoc); err != nil {
			return "", fmt.Errorf("已有预约进度的日期不明确，请先核对订单后新建规则")
		}
		return rule.Progress.TargetDate, nil
	}
	if rule.DateMode == "fixed" {
		if _, err := time.ParseInLocation("2006-01-02", rule.FixedDate, BeijingLoc); err != nil {
			return "", fmt.Errorf("invalid fixedDate %q: %w", rule.FixedDate, err)
		}
		return rule.FixedDate, nil
	}
	anchor := now.In(BeijingLoc)
	if rule.Mode == "sprint" && rule.SprintConfig != nil {
		rel, err := ResolveReleaseTime(*rule.SprintConfig, now)
		if err != nil {
			return "", err
		}
		anchor = rel
	}
	target := time.Date(anchor.Year(), anchor.Month(), anchor.Day(), 0, 0, 0, 0, BeijingLoc).AddDate(0, 0, rule.RelativeDays)
	return target.Format("2006-01-02"), nil
}

func newRuleID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "rule-" + hex.EncodeToString(b[:])
}

type Store struct {
	mu      sync.RWMutex
	writeMu sync.Mutex
	dir     string
	path    string
	cfg     AppConfig
}

func Load(dir string) (*Store, error) {
	if strings.TrimSpace(dir) == "" {
		dir = Dir()
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	s := &Store{
		dir:  dir,
		path: filepath.Join(dir, "config.json"),
		cfg: AppConfig{
			FavoriteVenues: []int{},
			Rules:          []WatchRule{},
			Settings:       DefaultSettings(),
		},
	}
	raw, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return s, nil
		}
		return nil, err
	}
	loaded := AppConfig{
		Settings: DefaultSettings(),
	}
	if err := json.Unmarshal(raw, &loaded); err != nil {
		return nil, err
	}
	if loaded.FavoriteVenues == nil {
		loaded.FavoriteVenues = []int{}
	}
	if loaded.Rules == nil {
		loaded.Rules = []WatchRule{}
	}
	loaded.Settings = NormalizeSettings(loaded.Settings)
	for i := range loaded.Rules {
		migrateLoadedGoal(&loaded.Rules[i])
	}
	s.cfg = loaded
	return s, nil
}

func (s *Store) Dir() string {
	return s.dir
}

func (s *Store) Get() AppConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneConfig(s.cfg)
}

func cloneConfig(c AppConfig) AppConfig {
	out := c
	out.FavoriteVenues = append([]int(nil), c.FavoriteVenues...)
	out.Rules = make([]WatchRule, len(c.Rules))
	for i, r := range c.Rules {
		rc := r
		rc.TimeSlots = append([]string(nil), r.TimeSlots...)
		rc.FulfilledTimeSlots = append([]string(nil), r.FulfilledTimeSlots...)
		rc.Progress = CloneRuleProgress(r.Progress)
		rc.CourtPolicy.PreferredCourts = append([]string(nil), r.CourtPolicy.PreferredCourts...)
		if r.SprintConfig != nil {
			sc := *r.SprintConfig
			rc.SprintConfig = &sc
		}
		out.Rules[i] = rc
	}
	return out
}

func (s *Store) Save() error {
	return s.persistLatest()
}

func (s *Store) persistLatest() error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	s.mu.RLock()
	snapshot := cloneConfig(s.cfg)
	s.mu.RUnlock()

	if err := os.MkdirAll(s.dir, 0700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func (s *Store) UpsertRule(rule WatchRule) (WatchRule, error) {
	// Runtime progress is server owned, never accepted from an editor payload.
	rule.Progress = nil
	rule.FulfilledTimeSlots = nil
	norm, err := NormalizeRule(rule)
	if err != nil {
		return WatchRule{}, err
	}
	s.mu.Lock()
	replaced := false
	for i := range s.cfg.Rules {
		if s.cfg.Rules[i].ID == norm.ID {
			previous := s.cfg.Rules[i]
			if previous.Progress != nil {
				if bookingTargetChanged(previous, norm) {
					s.mu.Unlock()
					return WatchRule{}, fmt.Errorf("已有预约进度，修改预约目标请新建规则；原有订单不会被取消")
				}
				if norm.Enabled && ProgressFinished(previous.Progress) {
					s.mu.Unlock()
					return WatchRule{}, fmt.Errorf("此预约任务已经结束，如需再次预约请新建规则")
				}
				norm.Progress = CloneRuleProgress(previous.Progress)
				norm.FulfilledTimeSlots = append([]string(nil), previous.FulfilledTimeSlots...)
			}
			s.cfg.Rules[i] = norm
			replaced = true
			break
		}
	}
	if !replaced {
		s.cfg.Rules = append(s.cfg.Rules, norm)
	}
	s.mu.Unlock()
	if err := s.persistLatest(); err != nil {
		return WatchRule{}, err
	}
	return norm, nil
}

func (s *Store) DeleteRule(id string) error {
	s.mu.Lock()
	next := make([]WatchRule, 0, len(s.cfg.Rules))
	for _, r := range s.cfg.Rules {
		if r.ID == id && r.Progress != nil {
			for _, o := range r.Progress.Orders {
				if o.State != "confirmed" && o.State != "cancelled" {
					s.mu.Unlock()
					return fmt.Errorf("请先处理待支付或待确认订单并核对进度，再删除规则")
				}
			}
		}
		if r.ID != id {
			next = append(next, r)
		}
	}
	s.cfg.Rules = next
	s.mu.Unlock()
	return s.persistLatest()
}

func (s *Store) SetRuleEnabled(id string, enabled bool) error {
	s.mu.Lock()
	for i := range s.cfg.Rules {
		if s.cfg.Rules[i].ID == id {
			if enabled && ProgressFinished(s.cfg.Rules[i].Progress) {
				s.mu.Unlock()
				return fmt.Errorf("此预约任务已经结束，如需再次预约请新建规则")
			}
			s.cfg.Rules[i].Enabled = enabled
			break
		}
	}
	s.mu.Unlock()
	return s.persistLatest()
}

func (s *Store) RecordRuleFulfilledSlots(id string, slotKeys []string) (WatchRule, error) {
	var updated WatchRule
	s.mu.Lock()
	for i := range s.cfg.Rules {
		if s.cfg.Rules[i].ID == id {
			seen := make(map[string]struct{}, len(s.cfg.Rules[i].FulfilledTimeSlots)+len(slotKeys))
			merged := make([]string, 0, len(s.cfg.Rules[i].FulfilledTimeSlots)+len(slotKeys))
			for _, existing := range s.cfg.Rules[i].FulfilledTimeSlots {
				k := strings.TrimSpace(existing)
				if k == "" {
					continue
				}
				if _, dup := seen[k]; !dup {
					seen[k] = struct{}{}
					merged = append(merged, k)
				}
			}
			for _, sk := range slotKeys {
				k := strings.TrimSpace(sk)
				if k == "" {
					continue
				}
				if _, dup := seen[k]; !dup {
					seen[k] = struct{}{}
					merged = append(merged, k)
				}
			}
			s.cfg.Rules[i].FulfilledTimeSlots = merged
			updated = s.cfg.Rules[i]
			updated.TimeSlots = append([]string(nil), updated.TimeSlots...)
			updated.FulfilledTimeSlots = append([]string(nil), updated.FulfilledTimeSlots...)
			break
		}
	}
	s.mu.Unlock()
	if err := s.persistLatest(); err != nil {
		return updated, err
	}
	return updated, nil
}

func (s *Store) ConvertRuleToWatch(id string, pinnedTargetDate ...string) error {
	target := ""
	if len(pinnedTargetDate) > 0 {
		target = strings.TrimSpace(pinnedTargetDate[0])
	}
	s.mu.Lock()
	for i := range s.cfg.Rules {
		if s.cfg.Rules[i].ID == id {
			s.cfg.Rules[i].Mode = "watch"
			s.cfg.Rules[i].SprintConfig = nil
			if target != "" {
				if _, err := time.ParseInLocation("2006-01-02", target, BeijingLoc); err == nil {
					s.cfg.Rules[i].DateMode = "fixed"
					s.cfg.Rules[i].FixedDate = target
				}
			}
			break
		}
	}
	s.mu.Unlock()
	return s.persistLatest()
}

func (s *Store) ToggleFavorite(venueID int) bool {
	s.mu.Lock()
	nowFav := true
	next := make([]int, 0, len(s.cfg.FavoriteVenues)+1)
	for _, id := range s.cfg.FavoriteVenues {
		if id == venueID {
			nowFav = false
			continue
		}
		next = append(next, id)
	}
	if nowFav {
		next = append(next, venueID)
	}
	s.cfg.FavoriteVenues = next
	s.mu.Unlock()
	_ = s.persistLatest()
	return nowFav
}

func (s *Store) IsFavorite(venueID int) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, id := range s.cfg.FavoriteVenues {
		if id == venueID {
			return true
		}
	}
	return false
}

func (s *Store) SetAccount(account string) error {
	s.mu.Lock()
	s.cfg.RememberedAccount = strings.TrimSpace(account)
	s.mu.Unlock()
	return s.persistLatest()
}

func (s *Store) UpdateSettings(settings Settings) error {
	norm := NormalizeSettings(settings)
	s.mu.Lock()
	s.cfg.Settings = norm
	s.mu.Unlock()
	return s.persistLatest()
}
