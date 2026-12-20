package server

import (
	"encoding/json"
	"log/slog"
	"net/http"
)

const (
	problemContentType = "application/problem+json"
	problemTypeBlank   = "about:blank"
)

// requestErrorHandler answers malformed request bind/decode failures with a
// safe ProblemDetails 400. The real error is logged server-side only.
func requestErrorHandler(w http.ResponseWriter, r *http.Request, err error) {
	slog.Warn("request error",
		"err", err,
		"method", r.Method,
		"path", r.URL.Path,
	)
	writeProblemDetails(w, http.StatusBadRequest, "Bad Request", "malformed request parameters or body")
}

// responseErrorHandler answers unmapped handler errors with a safe
// ProblemDetails 500. The real error (including SQL/driver text) is logged
// server-side and never written to the client.
func responseErrorHandler(w http.ResponseWriter, r *http.Request, err error) {
	slog.Error("internal error",
		"err", err,
		"method", r.Method,
		"path", r.URL.Path,
	)
	writeProblemDetails(w, http.StatusInternalServerError, "Internal Server Error", "an unexpected error occurred")
}

func writeProblemDetails(w http.ResponseWriter, status int, title, detail string) {
	w.Header().Set("Content-Type", problemContentType)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"type":   problemTypeBlank,
		"title":  title,
		"status": status,
		"detail": detail,
	})
}
