package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"runtime/debug"
	"time"

	"github.com/telaio/telaio/internal/config"
	"github.com/telaio/telaio/internal/downloader"
	"github.com/telaio/telaio/internal/engine"
	"github.com/telaio/telaio/internal/media"
	"github.com/telaio/telaio/internal/security"
	"github.com/telaio/telaio/internal/sse"
	"github.com/telaio/telaio/internal/store"
	"github.com/telaio/telaio/web"
)

// Version is the semantic release version of telaio (synchronized from main.version via -ldflags).
var Version = "v0.1.0"

// SetVersion updates the reported telaio version string returned by /healthz, /doctor, and SSE system.hello.
func SetVersion(v string) {
	if v != "" {
		Version = v
	}
}

type Server struct {
	cfg     *config.Config
	store   *store.Store
	auth    *security.Authenticator
	hub     *sse.Hub
	sup     *engine.Supervisor
	jobs    *engine.JobManager
	media   *media.Manager
	dl      *downloader.Manager
	logger  *slog.Logger
	handler http.Handler
}

func NewServer(
	cfg *config.Config,
	st *store.Store,
	auth *security.Authenticator,
	hub *sse.Hub,
	sup *engine.Supervisor,
	jobs *engine.JobManager,
	mediaMgr *media.Manager,
	dlMgr *downloader.Manager,
	logger *slog.Logger,
) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	s := &Server{
		cfg:    cfg,
		store:  st,
		auth:   auth,
		hub:    hub,
		sup:    sup,
		jobs:   jobs,
		media:  mediaMgr,
		dl:     dlMgr,
		logger: logger,
	}

	s.hub.OnConnect = func() []sse.Event {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		tel, _ := s.sup.Telemetry(ctx)
		return []sse.Event{
			{
				Type: "system.hello",
				Data: map[string]any{
					"version":   Version,
					"engine":    s.sup.State(),
					"telemetry": tel,
				},
			},
		}
	}

	mux := http.NewServeMux()
	// Open routes
	mux.HandleFunc("GET /api/v1/healthz", s.handleHealthz)
	mux.HandleFunc("GET /api/v1/auth/check", s.handleAuthCheck)
	mux.HandleFunc("POST /api/v1/auth/session", s.handleAuthSessionCreate)
	mux.HandleFunc("DELETE /api/v1/auth/session", s.handleAuthSessionDelete)

	// Protected API routes
	mux.Handle("GET /api/v1/events", s.auth.RequireAuth(s.hub))
	mux.Handle("GET /api/v1/system/doctor", s.auth.RequireAuth(http.HandlerFunc(s.handleDoctor)))
	mux.Handle("POST /api/v1/system/free", s.auth.RequireAuth(http.HandlerFunc(s.handleFreeVRAM)))
	mux.Handle("POST /api/v1/system/mock-profile", s.auth.RequireAuth(http.HandlerFunc(s.handleMockProfile)))

	// Protected Job Compiler & Async Queue routes
	mux.Handle("POST /api/v1/jobs/preview", s.auth.RequireAuth(http.HandlerFunc(s.handleJobPreview)))
	mux.Handle("POST /api/v1/jobs", s.auth.RequireAuth(http.HandlerFunc(s.handleJobCreate)))
	mux.Handle("GET /api/v1/jobs", s.auth.RequireAuth(http.HandlerFunc(s.handleJobList)))
	mux.Handle("GET /api/v1/jobs/{id}", s.auth.RequireAuth(http.HandlerFunc(s.handleJobGet)))
	mux.Handle("POST /api/v1/jobs/{id}/cancel", s.auth.RequireAuth(http.HandlerFunc(s.handleJobCancel)))
	mux.Handle("DELETE /api/v1/jobs/{id}", s.auth.RequireAuth(http.HandlerFunc(s.handleJobDelete)))

	// Protected Media Pipeline routes (single-shot, 8 MiB chunked upload, 206 Range, thumbnails)
	mux.Handle("POST /api/v1/media/upload", s.auth.RequireAuth(http.HandlerFunc(s.handleMediaSingleUpload)))
	mux.Handle("POST /api/v1/media/upload/init", s.auth.RequireAuth(http.HandlerFunc(s.handleMediaUploadInit)))
	mux.Handle("PATCH /api/v1/media/upload/{id}", s.auth.RequireAuth(http.HandlerFunc(s.handleMediaUploadChunk)))
	mux.Handle("POST /api/v1/media/upload/{id}/complete", s.auth.RequireAuth(http.HandlerFunc(s.handleMediaUploadComplete)))
	mux.Handle("DELETE /api/v1/media/upload/{id}", s.auth.RequireAuth(http.HandlerFunc(s.handleMediaUploadAbort)))
	mux.Handle("GET /api/v1/media", s.auth.RequireAuth(http.HandlerFunc(s.handleMediaList)))
	mux.Handle("GET /api/v1/media/{id}", s.auth.RequireAuth(http.HandlerFunc(s.handleMediaServe)))
	mux.Handle("GET /api/v1/media/{id}/thumb", s.auth.RequireAuth(http.HandlerFunc(s.handleMediaThumb)))

	// Protected Model Catalog, HF Token & Multi-Connection Downloader routes
	mux.Handle("GET /api/v1/models", s.auth.RequireAuth(http.HandlerFunc(s.handleModelsGet)))
	mux.Handle("PUT /api/v1/settings/hf-token", s.auth.RequireAuth(http.HandlerFunc(s.handleHFTokenPut)))
	mux.Handle("DELETE /api/v1/settings/hf-token", s.auth.RequireAuth(http.HandlerFunc(s.handleHFTokenDelete)))
	mux.Handle("POST /api/v1/downloads", s.auth.RequireAuth(http.HandlerFunc(s.handleDownloadsCreate)))
	mux.Handle("GET /api/v1/downloads", s.auth.RequireAuth(http.HandlerFunc(s.handleDownloadsList)))
	mux.Handle("POST /api/v1/downloads/{id}/cancel", s.auth.RequireAuth(http.HandlerFunc(s.handleDownloadCancel)))

	// Protected RefMods & Recipes library routes
	mux.Handle("GET /api/v1/refmods", s.auth.RequireAuth(http.HandlerFunc(s.handleRefModsList)))
	mux.Handle("POST /api/v1/refmods", s.auth.RequireAuth(http.HandlerFunc(s.handleRefModBake)))
	mux.Handle("GET /api/v1/recipes", s.auth.RequireAuth(http.HandlerFunc(s.handleRecipesList)))
	mux.Handle("POST /api/v1/recipes", s.auth.RequireAuth(http.HandlerFunc(s.handleRecipeUpsert)))
	mux.Handle("DELETE /api/v1/recipes/{id}", s.auth.RequireAuth(http.HandlerFunc(s.handleRecipeDelete)))

	// Embedded UI shell
	mux.Handle("GET /", web.Handler())

	s.handler = s.withMiddleware(mux)
	return s
}

func (s *Server) Handler() http.Handler { return s.handler }

// NewHTTPServer builds an *http.Server configured for long-lived SSE streams (WriteTimeout: 0).
func (s *Server) NewHTTPServer() *http.Server {
	return &http.Server{
		Addr:              s.cfg.Listen,
		Handler:           s.handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		WriteTimeout:      0, // Must remain 0 so SSE streams and large media downloads are never killed mid-flight.
	}
}

// StartTelemetryLoop publishes GPU telemetry every 2s only while at least one SSE client is connected.
func (s *Server) StartTelemetryLoop(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if s.hub.ClientCount() == 0 {
				continue
			}
			tctx, cancel := context.WithTimeout(ctx, 2*time.Second)
			tel, err := s.sup.Telemetry(tctx)
			cancel()
			if err == nil && tel != nil {
				s.hub.Publish("telemetry.gpu", tel)
			}
		}
	}
}

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"version": Version,
		"mock":    s.cfg.Mock,
	})
}

func (s *Server) handleAuthCheck(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"auth_required": s.auth.Enabled(),
		"authenticated": s.auth.IsAuthenticated(r),
	})
}

func (s *Server) handleAuthSessionCreate(w http.ResponseWriter, r *http.Request) {
	if !s.auth.Enabled() {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "auth_required": false})
		return
	}
	var body struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid JSON body")
		return
	}
	if !s.auth.VerifyToken(body.Token) {
		writeError(w, http.StatusUnauthorized, "invalid_token", "invalid authentication token")
		return
	}
	s.auth.IssueSessionCookie(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "authenticated": true})
}

func (s *Server) handleAuthSessionDelete(w http.ResponseWriter, r *http.Request) {
	s.auth.ClearSessionCookie(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDoctor(w http.ResponseWriter, r *http.Request) {
	refresh := r.URL.Query().Get("refresh") == "1" || r.URL.Query().Get("refresh") == "true"
	diag, err := s.sup.Diagnose(r.Context(), refresh)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "doctor_error", err.Error())
		return
	}
	cp := *diag
	cp.TelaioVersion = Version
	writeJSON(w, http.StatusOK, &cp)
}

func (s *Server) handleFreeVRAM(w http.ResponseWriter, r *http.Request) {
	tel, err := s.sup.FreeVRAM(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "free_vram_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"telemetry": tel,
		"engine":    s.sup.State(),
	})
}

func (s *Server) handleMockProfile(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.Mock {
		writeError(w, http.StatusNotFound, "not_found", "mock profile switching is only available in --mock mode")
		return
	}
	var body struct {
		Profile string `json:"profile"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid JSON body")
		return
	}
	diag, err := s.sup.SetMockProfile(body.Profile)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_profile", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, diag)
}

func (s *Server) withMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				s.logger.Error("http panic recovered", "panic", rec, "stack", string(debug.Stack()))
				writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
			}
		}()

		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")

		if s.cfg.CORSOrigin != "" {
			w.Header().Set("Access-Control-Allow-Origin", s.cfg.CORSOrigin)
			w.Header().Set("Access-Control-Allow-Credentials", "true")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-API-Key, X-Filename, X-Chunk-Index, X-Chunk-Offset")
			w.Header().Set("Access-Control-Max-Age", "86400")
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}

		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]string{
			"code":    code,
			"message": msg,
		},
	})
}
