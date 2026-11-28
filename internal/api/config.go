package api

import (
	"errors"
	"net/http"

	"videosat/internal/settings"
)

// SetSettings attaches the configuration that the API reads and edits (nil: the endpoints answer 404).
func (s *Server) SetSettings(m *settings.Manager) { s.settings = m }

func (s *Server) settingsOr404(w http.ResponseWriter) bool {
	if s.settings == nil {
		writeErrorf(w, http.StatusNotFound, "not_found", "Nastavení není k dispozici.")
		return false
	}
	return true
}

type configItem struct {
	Key     string `json:"key"`
	Group   string `json:"group"`
	Label   string `json:"label"`
	Hint    string `json:"hint,omitempty"`
	Kind    string `json:"kind"`
	Hot     bool   `json:"hot"`
	Value   string `json:"value"`
	Default string `json:"default"`
	Running string `json:"running"`
	Saved   bool   `json:"saved"`
	Pending bool   `json:"pending"`
}

func (s *Server) writeConfig(w http.ResponseWriter, r *http.Request, status int) {
	items, err := s.settings.List(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := make([]configItem, len(items))
	pending := false
	for i, it := range items {
		out[i] = configItem{Key: it.Key, Group: it.Group, Label: it.Label, Hint: it.Hint, Kind: it.Kind, Hot: it.Hot,
			Value: it.Value, Default: it.Default, Running: it.Running, Saved: it.Saved, Pending: it.Pending}
		pending = pending || it.Pending
	}
	writeJSON(w, status, map[string]any{"items": out, "restart_needed": pending, "can_restart": s.settings.CanRestart()})
}

func (s *Server) getConfig(w http.ResponseWriter, r *http.Request) {
	if s.settingsOr404(w) {
		s.writeConfig(w, r, http.StatusOK)
	}
}

// patchConfig saves the given values (key → value as text; a value equal to the default forgets the saved one).
// Nothing is saved when any value is invalid. The hot settings are applied with ?apply=true or /config/reload.
func (s *Server) patchConfig(w http.ResponseWriter, r *http.Request) {
	if !s.settingsOr404(w) {
		return
	}
	var in map[string]string
	if !decode(w, r, &in) {
		return
	}
	if err := s.settings.Save(r.Context(), in); err != nil {
		var e settings.Errors
		if errors.As(err, &e) {
			writeErrorf(w, http.StatusBadRequest, "validation_failed", e.Error())
			return
		}
		s.fail(w, r, err)
		return
	}
	if r.URL.Query().Get("apply") == "true" {
		if err := s.settings.Reload(r.Context()); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	s.writeConfig(w, r, http.StatusOK)
}

// reloadConfig reads the saved values again and puts the hot ones into use; the rest waits for a restart.
func (s *Server) reloadConfig(w http.ResponseWriter, r *http.Request) {
	if !s.settingsOr404(w) {
		return
	}
	if err := s.settings.Reload(r.Context()); err != nil {
		s.fail(w, r, err)
		return
	}
	s.writeConfig(w, r, http.StatusOK)
}

// restartServer restarts the server (it answers first, the restart follows in a moment).
func (s *Server) restartServer(w http.ResponseWriter, r *http.Request) {
	if !s.settingsOr404(w) {
		return
	}
	if !s.settings.CanRestart() {
		writeErrorf(w, http.StatusConflict, "conflict", "Server se nemůže sám restartovat.")
		return
	}
	s.settings.Restart()
	w.WriteHeader(http.StatusAccepted)
}
