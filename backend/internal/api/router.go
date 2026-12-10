package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"

	"xjtu-venue-genius/internal/auth"
	"xjtu-venue-genius/internal/config"
	"xjtu-venue-genius/internal/engine"
	"xjtu-venue-genius/internal/session"
	"xjtu-venue-genius/internal/vault"
	"xjtu-venue-genius/internal/venue"
)

type Authenticator interface {
	IsSessionAlive(ctx context.Context) bool
	Login(ctx context.Context, account, password, captcha string) error
	FetchCaptcha(ctx context.Context) ([]byte, string, error)
	InitMFA(ctx context.Context, mfaType string) (*auth.MFAInitResult, error)
	SendMFACode(ctx context.Context) error
	VerifyMFACode(ctx context.Context, code string, trustDevice bool) error
	ChooseAccount(ctx context.Context, label string) error
	OAuthLoginURL() string
}

type RouterDeps struct {
	Store       *config.Store
	Vault       *vault.Store
	Session     *session.Manager
	Auth        Authenticator
	Venue       venue.API
	Engine      *engine.Engine
	Broadcaster *engine.Broadcaster
	Version     string
	MockMode    bool
	ExtraRoutes func(r chi.Router)
}

type Server struct {
	deps RouterDeps
}

func NewRouter(deps RouterDeps) http.Handler {
	if deps.Version == "" {
		deps.Version = "1.0.0"
	}
	s := &Server{deps: deps}

	r := chi.NewRouter()
	r.Use(middleware.Recoverer)
	r.Use(cors.Handler(cors.Options{
		AllowedOrigins:   []string{"http://localhost:*", "http://127.0.0.1:*"},
		AllowedMethods:   []string{"GET", "POST", "PUT", "DELETE", "OPTIONS"},
		AllowedHeaders:   []string{"Accept", "Authorization", "Content-Type", "X-Requested-With"},
		AllowCredentials: true,
		MaxAge:           300,
	}))

	r.Get("/api/health", s.handleHealth)
	r.Get("/api/events", s.handleSSE)

	r.Route("/api/auth", func(r chi.Router) {
		r.Get("/status", s.handleAuthStatus)
		r.Post("/login", s.handleLogin)
		r.Get("/captcha", s.handleAuthCaptcha)
		r.Post("/mfa/init", s.handleMFAInit)
		r.Post("/mfa/send", s.handleMFASend)
		r.Post("/mfa/verify", s.handleMFAVerify)
		r.Post("/account-choice", s.handleAccountChoice)
		r.Post("/logout", s.handleLogout)
	})

	r.Route("/api/venues", func(r chi.Router) {
		r.Get("/", s.handleListVenues)
		r.Get("/{id}/booking-limit", s.handleVenueBookingLimit)
		r.Post("/{id}/favorite", s.handleToggleFavorite)
		r.Get("/{id}/slots", s.handleVenueSlots)
	})

	r.Route("/api/booking", func(r chi.Router) {
		r.Post("/prepare", s.handleBookingPrepare)
		r.Post("/{pendingId}/refresh-captcha", s.handleBookingRefreshCaptcha)
		r.Post("/{pendingId}/submit", s.handleBookingSubmit)
		r.Post("/{pendingId}/cancel", s.handleBookingCancel)
	})

	r.Route("/api/rules", func(r chi.Router) {
		r.Get("/", s.handleListRules)
		r.Post("/", s.handleCreateRule)
		r.Put("/{id}", s.handleUpdateRule)
		r.Delete("/{id}", s.handleDeleteRule)
		r.Post("/{id}/reconcile", s.handleReconcileRule)
		r.Post("/{id}/confirm-no-order", s.handleConfirmRuleNoOrder)
	})

	r.Get("/api/settings", s.handleGetSettings)
	r.Put("/api/settings", s.handleUpdateSettings)

	r.Route("/api/vault", func(r chi.Router) {
		r.Get("/status", s.handleVaultStatus)
		r.Put("/pay-password", s.handleSetPayPassword)
	})

	r.Route("/api/engine", func(r chi.Router) {
		r.Post("/start", s.handleEngineStart)
		r.Post("/stop", s.handleEngineStop)
		r.Get("/status", s.handleEngineStatus)
	})

	r.Route("/api/orders", func(r chi.Router) {
		r.Get("/", s.handleListOrders)
		r.Post("/{orderId}/cancel", s.handleCancelOrder)
		r.Post("/{orderId}/pay", s.handlePayOrder)
	})

	if deps.ExtraRoutes != nil {
		deps.ExtraRoutes(r)
	}

	return r
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	st := s.deps.Engine.Status()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"version":       s.deps.Version,
		"mock":          s.deps.MockMode,
		"clockOffsetMs": st.ClockOffsetMs,
	})
}

func (s *Server) handleSSE(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	ch, unsub := s.deps.Broadcaster.Subscribe()
	defer unsub()

	writeSSEEvent(w, engine.Event{
		Type:      "engine_status",
		Timestamp: time.Now().UTC().Format(time.RFC3339Nano),
		Data:      s.deps.Engine.Status(),
	})
	flusher.Flush()

	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
			_, _ = fmt.Fprint(w, ": heartbeat\n\n")
			flusher.Flush()
		case ev, open := <-ch:
			if !open {
				return
			}
			writeSSEEvent(w, ev)
			flusher.Flush()
		}
	}
}

func writeSSEEvent(w http.ResponseWriter, ev engine.Event) {
	b, err := json.Marshal(ev)
	if err != nil {
		return
	}
	_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, string(b))
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{
		"ok":      false,
		"message": msg,
	})
}
