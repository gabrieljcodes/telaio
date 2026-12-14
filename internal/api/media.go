package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/telaio/telaio/internal/media"
	"github.com/telaio/telaio/internal/store"
)

func (s *Server) handleMediaSingleUpload(w http.ResponseWriter, r *http.Request) {
	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	var (
		reader   io.Reader
		origName string
	)

	if strings.HasPrefix(ct, "multipart/form-data") {
		r.Body = http.MaxBytesReader(w, r.Body, s.media.SingleShotLimit()+(1<<20))
		mr, err := r.MultipartReader()
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_multipart", err.Error())
			return
		}
		var filePart io.Reader
		for {
			part, perr := mr.NextPart()
			if errors.Is(perr, io.EOF) {
				break
			}
			if perr != nil {
				writeError(w, http.StatusBadRequest, "invalid_multipart", perr.Error())
				return
			}
			if part.FormName() == "file" || part.FileName() != "" {
				origName = part.FileName()
				filePart = part
				break
			}
			_ = part.Close()
		}
		if filePart == nil {
			writeError(w, http.StatusBadRequest, "missing_file", "multipart form must include a 'file' field")
			return
		}
		reader = filePart
	} else {
		origName = r.Header.Get("X-Filename")
		if origName == "" {
			origName = r.URL.Query().Get("filename")
		}
		reader = r.Body
	}

	asset, err := s.media.SaveSingleUpload(r.Context(), origName, reader)
	if err != nil {
		writeMediaError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, asset)
}

func (s *Server) handleMediaUploadInit(w http.ResponseWriter, r *http.Request) {
	var body struct {
		OrigName   string `json:"orig_name"`
		TotalBytes int64  `json:"total_bytes"`
		ChunkSize  int64  `json:"chunk_size,omitempty"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid upload init JSON: "+err.Error())
		return
	}
	sess, err := s.media.InitUpload(body.OrigName, body.TotalBytes, body.ChunkSize)
	if err != nil {
		writeMediaError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, sess)
}

func (s *Server) handleMediaUploadChunk(w http.ResponseWriter, r *http.Request) {
	uploadID := r.PathValue("id")
	idxRaw := r.URL.Query().Get("chunk_index")
	if idxRaw == "" {
		idxRaw = r.Header.Get("X-Chunk-Index")
	}
	if idxRaw == "" {
		writeError(w, http.StatusBadRequest, "missing_chunk_index", "chunk_index query parameter or X-Chunk-Index header is required")
		return
	}
	chunkIndex, err := strconv.Atoi(strings.TrimSpace(idxRaw))
	if err != nil || chunkIndex < 0 {
		writeError(w, http.StatusBadRequest, "invalid_chunk_index", "chunk_index must be a non-negative integer")
		return
	}

	var offsetPtr *int64
	offRaw := r.URL.Query().Get("offset")
	if offRaw == "" {
		offRaw = r.Header.Get("X-Chunk-Offset")
	}
	if offRaw != "" {
		v, perr := strconv.ParseInt(strings.TrimSpace(offRaw), 10, 64)
		if perr != nil || v < 0 {
			writeError(w, http.StatusBadRequest, "invalid_offset", "offset must be a non-negative integer")
			return
		}
		offsetPtr = &v
	}

	sess, err := s.media.WriteChunk(uploadID, chunkIndex, offsetPtr, r.Body)
	if err != nil {
		writeMediaError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sess)
}

func (s *Server) handleMediaUploadComplete(w http.ResponseWriter, r *http.Request) {
	uploadID := r.PathValue("id")
	asset, err := s.media.CompleteUpload(r.Context(), uploadID)
	if err != nil {
		writeMediaError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, asset)
}

func (s *Server) handleMediaUploadAbort(w http.ResponseWriter, r *http.Request) {
	uploadID := r.PathValue("id")
	if err := s.media.AbortUpload(uploadID); err != nil {
		writeMediaError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": uploadID, "aborted": true})
}

func (s *Server) handleMediaList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	kind := strings.TrimSpace(q.Get("kind"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	items, err := s.store.ListMedia(r.Context(), kind, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list_media_error", err.Error())
		return
	}
	if items == nil {
		items = []store.MediaAsset{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"media": items})
}

func (s *Server) handleMediaServe(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	asset, err := s.store.GetMediaByID(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "media asset not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "get_media_error", err.Error())
		return
	}

	absPath, err := s.media.ResolveAssetPath(asset)
	if err != nil {
		writeError(w, http.StatusForbidden, "path_forbidden", "media asset path is outside allowed roots")
		return
	}
	f, err := os.Open(absPath)
	if err != nil {
		if os.IsNotExist(err) {
			writeError(w, http.StatusNotFound, "file_missing", "media file missing on disk")
			return
		}
		writeError(w, http.StatusInternalServerError, "open_media_error", err.Error())
		return
	}
	defer f.Close()

	fi, err := f.Stat()
	if err != nil || fi.IsDir() {
		writeError(w, http.StatusNotFound, "file_missing", "media file unavailable")
		return
	}

	mimeType := media.SafeMIMEForAsset(asset.MediaType, asset.RelPath)
	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	if asset.SHA256 != "" {
		w.Header().Set("ETag", fmt.Sprintf("%q", asset.SHA256[:16]))
	} else {
		w.Header().Set("ETag", fmt.Sprintf(`"%x-%x"`, fi.Size(), fi.ModTime().UnixNano()))
	}

	// http.ServeContent handles 206 Partial Content, Accept-Ranges: bytes, ETag / If-None-Match, and HEAD automatically.
	http.ServeContent(w, r, asset.OrigName, fi.ModTime(), f)
}

func (s *Server) handleMediaThumb(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	asset, err := s.store.GetMediaByID(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "media asset not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "get_media_error", err.Error())
		return
	}

	thumbPath, err := s.media.ThumbnailPath(r.Context(), asset)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "thumb_error", err.Error())
		return
	}
	f, err := os.Open(thumbPath)
	if err != nil {
		writeError(w, http.StatusNotFound, "thumb_missing", "thumbnail unavailable")
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "thumb_error", err.Error())
		return
	}

	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("ETag", fmt.Sprintf(`"thumb-%s-%x"`, asset.ID, fi.Size()))
	http.ServeContent(w, r, asset.ID+".jpg", fi.ModTime(), f)
}

func writeMediaError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, media.ErrUploadNotFound):
		writeError(w, http.StatusNotFound, "upload_not_found", err.Error())
	case errors.Is(err, media.ErrUploadTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, "upload_too_large", err.Error())
	case errors.Is(err, media.ErrUnsupportedMediaFormat):
		writeError(w, http.StatusUnsupportedMediaType, "unsupported_media_format", err.Error())
	case errors.Is(err, media.ErrChunkMismatch), errors.Is(err, media.ErrIncompleteUpload), errors.Is(err, media.ErrInvalidUpload):
		writeError(w, http.StatusBadRequest, "invalid_upload", err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "media_error", err.Error())
	}
}
