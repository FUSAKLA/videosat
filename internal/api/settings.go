package api

import (
	"encoding/json"
	"net/http"
	"strings"
)

type settingsDTO struct {
	BackgroundFile *string `json:"background_file"`
	BackgroundURL  *string `json:"background_url"`
	Theme          string  `json:"theme"`
	Paging         string  `json:"paging"`
}

func (s *Server) settingsResponse(w http.ResponseWriter, r *http.Request, status int) {
	bg, err := s.store.Background(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	theme, err := s.store.Theme(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	paging, err := s.store.Paging(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, status, settingsDTO{BackgroundFile: bg, BackgroundURL: mediaURL(bg), Theme: theme, Paging: paging})
}

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request) {
	s.settingsResponse(w, r, http.StatusOK)
}

// patchSettings: an omitted field is unchanged, null removes the background, theme is dark or light.
func (s *Server) patchSettings(w http.ResponseWriter, r *http.Request) {
	var body map[string]json.RawMessage
	if !decode(w, r, &body) {
		return
	}
	if raw, ok := body["background_file"]; ok {
		var file *string
		if err := json.Unmarshal(raw, &file); err != nil {
			writeErrorf(w, http.StatusBadRequest, "validation_failed", "background_file musí být text nebo null.")
			return
		}
		if file != nil && strings.TrimSpace(*file) == "" {
			file = nil
		}
		if err := s.store.SetBackground(r.Context(), file); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	if raw, ok := body["theme"]; ok {
		var theme string
		if err := json.Unmarshal(raw, &theme); err != nil {
			writeErrorf(w, http.StatusBadRequest, "validation_failed", "theme musí být text.")
			return
		}
		if err := s.store.SetTheme(r.Context(), theme); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	if raw, ok := body["paging"]; ok {
		var paging string
		if err := json.Unmarshal(raw, &paging); err != nil {
			writeErrorf(w, http.StatusBadRequest, "validation_failed", "paging musí být text.")
			return
		}
		if err := s.store.SetPaging(r.Context(), paging); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	if err := s.Reload(r.Context()); err != nil {
		s.fail(w, r, err)
		return
	}
	s.settingsResponse(w, r, http.StatusOK)
}
