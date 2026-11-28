package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"videosat/internal/db"
	"videosat/internal/media"
	"videosat/internal/model"
)

const maxBodyBytes = 1 << 20

type errorBody struct {
	Code     string            `json:"code"`
	Message  string            `json:"message"`
	Fields   map[string]string `json:"fields,omitempty"`
	Existing *db.Existing      `json:"existing,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Warn("writing the response", "error", err)
	}
}

func writeError(w http.ResponseWriter, status int, e errorBody) {
	writeJSON(w, status, map[string]any{"error": e})
}

func writeErrorf(w http.ResponseWriter, status int, code, msg string) {
	writeError(w, status, errorBody{Code: code, Message: msg})
}

// decode reads the JSON request body (max. 1 MB) into dst; it responds itself on error.
func decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	if err := json.NewDecoder(r.Body).Decode(dst); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeErrorf(w, http.StatusRequestEntityTooLarge, "too_large", "Požadavek je příliš velký.")
			return false
		}
		writeErrorf(w, http.StatusBadRequest, "validation_failed", "Tělo požadavku není platný JSON.")
		return false
	}
	return true
}

func idParam(r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	return id, err == nil && id > 0
}

// fail converts an error to a response according to the table in the design (section 6).
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	var (
		mbe  *http.MaxBytesError
		inv  *media.InvalidError
		fe   model.FieldErrors
		dup  *db.DuplicateError
		bulk *db.BulkError
		use  *db.InUseError
	)
	switch {
	case errors.As(err, &mbe), errors.Is(err, media.ErrTooLarge):
		writeErrorf(w, http.StatusRequestEntityTooLarge, "too_large", "Soubor je příliš velký: "+err.Error())
	case errors.Is(err, media.ErrUnsupported):
		writeErrorf(w, http.StatusUnsupportedMediaType, "unsupported_media", err.Error())
	case errors.As(err, &inv):
		writeErrorf(w, http.StatusBadRequest, "validation_failed", inv.Msg)
	case errors.As(err, &fe):
		writeError(w, http.StatusBadRequest, errorBody{Code: "validation_failed", Message: "Neplatná data.", Fields: fe})
	case errors.As(err, &dup):
		ex := dup.Existing
		writeError(w, http.StatusConflict, errorBody{Code: "duplicate", Message: "Tento odkaz už v katalogu je: " + ex.Name, Existing: &ex})
	case errors.As(err, &bulk):
		status, code, msg := http.StatusConflict, "duplicate", "Některé odkazy už v katalogu jsou."
		if len(bulk.Errors) > 0 {
			status, code, msg = http.StatusBadRequest, "validation_failed", "Některé řádky jsou neplatné."
		}
		writeJSON(w, status, map[string]any{
			"error":     errorBody{Code: code, Message: msg},
			"conflicts": bulk.Conflicts,
			"errors":    bulk.Errors,
		})
	case errors.As(err, &use):
		writeErrorf(w, http.StatusConflict, "in_use", "Soubor se používá u titulů, nelze smazat.")
	case errors.Is(err, db.ErrNotFound):
		writeErrorf(w, http.StatusNotFound, "not_found", "Záznam neexistuje.")
	case errors.Is(err, context.Canceled):
		s.log.Debug("request canceled", "path", r.URL.Path)
	default:
		s.log.Error("internal error", "path", r.URL.Path, "error", err)
		writeErrorf(w, http.StatusInternalServerError, "internal", "Interní chyba serveru.")
	}
}
