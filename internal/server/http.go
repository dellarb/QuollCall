// SPDX-License-Identifier: AGPL-3.0-only

package server

import (
	"encoding/json"
	"log"
	"net/http"
	"time"

	"github.com/dellarb/quollcall/protocol"
)

func respond(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(value)
}

func Public(ingest http.HandlerFunc, store *Store) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		destination, err := store.redirectURL(r.Context())
		if err != nil {
			http.Error(w, "internal server error", http.StatusInternalServerError)
			return
		}
		if destination == "" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, destination, http.StatusTemporaryRedirect)
	})
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		respond(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("POST "+protocol.TelemetryPath, ingest)
	mux.HandleFunc("POST "+protocol.FeedbackPath, ingest)
	return mux
}

func Private(dashboard http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/", dashboard)
	return mux
}

func HTTP(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr: addr, Handler: handler, ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 30 * time.Second,
		MaxHeaderBytes: 16 << 10,
	}
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// LogIngest records fixed endpoint names, numeric status and elapsed time.
func LogIngest(handler http.HandlerFunc, logger *log.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		ww := &statusWriter{ResponseWriter: w, status: 200}
		handler(ww, r)
		route := "unmatched"
		switch r.URL.EscapedPath() {
		case protocol.TelemetryPath:
			route = "telemetry"
		case protocol.FeedbackPath:
			route = "feedback"
		}
		logger.Printf("ingest route=%s status=%d duration=%s", route, ww.status, time.Since(start).Round(time.Microsecond))
	}
}
