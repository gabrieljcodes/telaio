package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/telaio/telaio/internal/catalog"
	"github.com/telaio/telaio/internal/downloader"
	"github.com/telaio/telaio/internal/store"
)

func (s *Server) handleModelsGet(w http.ResponseWriter, r *http.Request) {
	refresh := r.URL.Query().Get("refresh") == "1" || r.URL.Query().Get("refresh") == "true"
	diag, err := s.sup.Diagnose(r.Context(), refresh)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "models_error", err.Error())
		return
	}
	downloads, err := s.store.ListDownloads(r.Context(), 100)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list_downloads_error", err.Error())
		return
	}
	if downloads == nil {
		downloads = []store.Download{}
	}

	extraDirs := s.cfg.ExtraModelsDirs
	if extraDirs == nil {
		extraDirs = []string{}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"has_hf_token":      s.dl.HasHFToken(r.Context()),
		"models_dir":        s.cfg.ModelsDir,
		"extra_models_dirs": extraDirs,
		"inventory":         diag.Inventory,
		"catalog":           catalog.BuildCatalogView(diag),
		"downloads":         downloads,
	})
}

func (s *Server) handleHFTokenPut(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid JSON body")
		return
	}
	if err := s.dl.SetHFToken(r.Context(), body.Token); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_token", err.Error())
		return
	}
	// Never echo the HF token back in plaintext.
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"has_hf_token": s.dl.HasHFToken(r.Context()),
	})
}

func (s *Server) handleHFTokenDelete(w http.ResponseWriter, r *http.Request) {
	if err := s.dl.ClearHFToken(r.Context()); err != nil {
		writeError(w, http.StatusInternalServerError, "clear_token_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"has_hf_token": s.dl.HasHFToken(r.Context()),
	})
}

func (s *Server) handleDownloadsCreate(w http.ResponseWriter, r *http.Request) {
	var req downloader.CustomRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid download request JSON: "+err.Error())
		return
	}
	dls, err := s.dl.Enqueue(r.Context(), req)
	if err != nil {
		if errors.Is(err, downloader.ErrInvalidDownload) {
			writeError(w, http.StatusBadRequest, "invalid_download", err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "enqueue_download_error", err.Error())
		return
	}
	if dls == nil {
		dls = []store.Download{}
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"downloads": dls})
}

func (s *Server) handleDownloadsList(w http.ResponseWriter, r *http.Request) {
	downloads, err := s.store.ListDownloads(r.Context(), 100)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list_downloads_error", err.Error())
		return
	}
	if downloads == nil {
		downloads = []store.Download{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"downloads": downloads})
}

func (s *Server) handleDownloadCancel(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	removePart := r.URL.Query().Get("remove_part") == "1" || r.URL.Query().Get("remove_part") == "true"
	if r.Body != nil {
		var body struct {
			RemovePart *bool `json:"remove_part,omitempty"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err == nil && body.RemovePart != nil {
			removePart = *body.RemovePart
		} else if err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "invalid_request", "invalid cancel body JSON")
			return
		}
	}

	dl, err := s.dl.Cancel(r.Context(), id, removePart)
	if err != nil {
		if errors.Is(err, downloader.ErrDownloadNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "download not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "cancel_download_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, dl)
}
