package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"xjtu-venue-genius/internal/config"
	"xjtu-venue-genius/internal/engine"
	"xjtu-venue-genius/internal/venue"
)

func (s *Server) handleListVenues(w http.ResponseWriter, r *http.Request) {
	venues, err := s.deps.Venue.FetchVenues(r.Context())
	if err != nil {
		writeVenueError(w, err)
		return
	}
	for i := range venues {
		venues[i].Favorite = s.deps.Store.IsFavorite(venues[i].ID)
	}
	writeJSON(w, http.StatusOK, venues)
}

func (s *Server) handleVenueBookingLimit(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "无效的场馆 ID")
		return
	}
	info, err := venue.ResolveBookingLimit(r.Context(), s.deps.Venue, id, r.URL.Query().Get("venueName"))
	if err != nil {
		writeVenueError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleToggleFavorite(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "无效的场馆 ID")
		return
	}
	fav := s.deps.Store.ToggleFavorite(id)
	writeJSON(w, http.StatusOK, map[string]any{
		"venueId":  id,
		"favorite": fav,
	})
}

func (s *Server) handleVenueSlots(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "无效的场馆 ID")
		return
	}
	date := r.URL.Query().Get("date")
	if date == "" {
		date = time.Now().In(config.BeijingLoc).Format("2006-01-02")
	}
	slots, err := s.deps.Venue.FetchSlots(r.Context(), id, date, true)
	if err != nil {
		writeVenueError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, slots)
}

func (s *Server) handleBookingPrepare(w http.ResponseWriter, r *http.Request) {
	var req struct {
		VenueID   int              `json:"venueId"`
		VenueName string           `json:"venueName"`
		Date      string           `json:"date"`
		Slots     []venue.AreaSlot `json:"slots"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "无效的请求体")
		return
	}
	pb, err := s.deps.Engine.PrepareManualBooking(r.Context(), req.VenueID, req.VenueName, req.Date, req.Slots)
	if err != nil {
		if errors.Is(err, engine.ErrBookingConflict) {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		writeVenueError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, pb)
}

func (s *Server) handleBookingRefreshCaptcha(w http.ResponseWriter, r *http.Request) {
	pendingID := chi.URLParam(r, "pendingId")
	pb, err := s.deps.Engine.RefreshPendingCaptcha(r.Context(), pendingID)
	if err != nil {
		if errors.Is(err, engine.ErrPendingNotFound) {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		writeVenueError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, pb)
}

func (s *Server) handleBookingSubmit(w http.ResponseWriter, r *http.Request) {
	pendingID := chi.URLParam(r, "pendingId")
	var slider venue.SliderResult
	if err := json.NewDecoder(r.Body).Decode(&slider); err != nil {
		writeError(w, http.StatusBadRequest, "无效的滑块轨迹数据")
		return
	}
	outcome, err := s.deps.Engine.SubmitPendingBooking(r.Context(), pendingID, slider)
	if err != nil {
		if errors.Is(err, engine.ErrPendingNotFound) {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		writeVenueError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, outcome)
}

func (s *Server) handleBookingCancel(w http.ResponseWriter, r *http.Request) {
	pendingID := chi.URLParam(r, "pendingId")
	var req struct {
		TryBackup bool `json:"tryBackup"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	nextPB, err := s.deps.Engine.SkipOrCancelPending(r.Context(), pendingID, req.TryBackup)
	if err != nil {
		if errors.Is(err, engine.ErrPendingNotFound) {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		writeVenueError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"nextPending": nextPB,
	})
}

func (s *Server) handleListOrders(w http.ResponseWriter, r *http.Request) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	pageSize, _ := strconv.Atoi(r.URL.Query().Get("pageSize"))
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}
	orders, err := s.deps.Venue.FetchOrders(r.Context(), page, pageSize)
	if err != nil {
		writeVenueError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, orders)
}

func (s *Server) handleCancelOrder(w http.ResponseWriter, r *http.Request) {
	orderID := chi.URLParam(r, "orderId")
	res, err := s.deps.Venue.CancelOrder(r.Context(), orderID)
	if err != nil {
		writeVenueError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handlePayOrder(w http.ResponseWriter, r *http.Request) {
	orderID := strings.TrimSpace(chi.URLParam(r, "orderId"))
	if orderID == "" {
		writeError(w, http.StatusBadRequest, "订单号不能为空")
		return
	}
	var req struct {
		PayPassword  string `json:"payPassword"`
		SavePassword bool   `json:"savePassword"`
	}
	if r.Body != nil {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "无效的请求体")
			return
		}
	}

	pin := strings.TrimSpace(req.PayPassword)
	usedVaultPIN := false
	if pin == "" && s.deps.Vault != nil {
		if creds, err := s.deps.Vault.Load(); err == nil && creds.PayPassword != "" {
			pin = creds.PayPassword
			usedVaultPIN = true
		}
	}

	res, err := s.deps.Venue.PayOrder(r.Context(), orderID, pin)
	if err != nil {
		writeVenueError(w, err)
		return
	}
	if res.ErrorKind == "wrong_password" && usedVaultPIN && s.deps.Vault != nil {
		_ = s.deps.Vault.SetPayPassword("")
	}
	if res.Success && req.SavePassword && pin != "" && s.deps.Vault != nil {
		_ = s.deps.Vault.SetPayPassword(pin)
	}
	if s.deps.Broadcaster != nil {
		s.deps.Broadcaster.Publish(engine.Event{Type: "payment_result", Data: res})
	}
	writeJSON(w, http.StatusOK, res)
}

func writeVenueError(w http.ResponseWriter, err error) {
	var limited *venue.RateLimitError
	if errors.As(err, &limited) {
		w.Header().Set("Retry-After", strconv.FormatInt(max(1, int64((limited.RetryAfter+time.Second-1)/time.Second)), 10))
		writeError(w, http.StatusTooManyRequests, err.Error())
		return
	}
	if errors.Is(err, venue.ErrAuthExpired) {
		writeError(w, http.StatusUnauthorized, err.Error())
		return
	}
	var notice *venue.NoticeError
	if errors.As(err, &notice) {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":      false,
			"notice":  notice.Message,
			"message": notice.Message,
		})
		return
	}
	writeError(w, http.StatusBadGateway, err.Error())
}
