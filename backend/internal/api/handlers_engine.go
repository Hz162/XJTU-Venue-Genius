package api

import (
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"

	"xjtu-venue-genius/internal/config"
)

func (s *Server) handleListRules(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.deps.Store.Get().Rules)
}

func (s *Server) handleReconcileRule(w http.ResponseWriter, r *http.Request) {
	rule, err := s.deps.Engine.ReconcileRule(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, rule)
}

func (s *Server) handleConfirmRuleNoOrder(w http.ResponseWriter, r *http.Request) {
	var assertion struct {
		ConfirmNoOrder bool `json:"confirmNoOrder"`
	}
	if err := json.NewDecoder(r.Body).Decode(&assertion); err != nil || !assertion.ConfirmNoOrder {
		writeError(w, http.StatusBadRequest, "请先核对学校订单页，并明确确认本次尝试没有生成订单")
		return
	}
	rule, err := s.deps.Engine.ConfirmRuleNoOrder(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, rule)
}

func (s *Server) handleCreateRule(w http.ResponseWriter, r *http.Request) {
	var rule config.WatchRule
	if err := json.NewDecoder(r.Body).Decode(&rule); err != nil {
		writeError(w, http.StatusBadRequest, "无效的规则参数")
		return
	}
	rule.ID = ""
	saved, err := s.deps.Engine.UpsertRule(rule)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleUpdateRule(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var rule config.WatchRule
	if err := json.NewDecoder(r.Body).Decode(&rule); err != nil {
		writeError(w, http.StatusBadRequest, "无效的规则参数")
		return
	}
	rule.ID = id
	saved, err := s.deps.Engine.UpsertRule(rule)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleDeleteRule(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := s.deps.Engine.DeleteRule(id); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.deps.Store.Get().Settings)
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var settings config.Settings
	if err := json.NewDecoder(r.Body).Decode(&settings); err != nil {
		writeError(w, http.StatusBadRequest, "无效的设置参数")
		return
	}
	if err := s.deps.Store.UpdateSettings(settings); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.deps.Store.Get().Settings)
}

func (s *Server) handleEngineStart(w http.ResponseWriter, r *http.Request) {
	if err := s.deps.Engine.Start(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.deps.Engine.Status())
}

func (s *Server) handleEngineStop(w http.ResponseWriter, r *http.Request) {
	s.deps.Engine.Stop()
	writeJSON(w, http.StatusOK, s.deps.Engine.Status())
}

func (s *Server) handleEngineStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.deps.Engine.Status())
}
