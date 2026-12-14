package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/telaio/telaio/internal/compiler"
	"github.com/telaio/telaio/internal/engine"
	"github.com/telaio/telaio/internal/store"
)

const maxCompileBodyBytes = 1 << 20 // 1 MiB JSON spec limit

func (s *Server) handleJobPreview(w http.ResponseWriter, r *http.Request) {
	var req compiler.CompileRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxCompileBodyBytes)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid compile request JSON: "+err.Error())
		return
	}
	res, err := s.jobs.Preview(r.Context(), req)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "preview_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleJobCreate(w http.ResponseWriter, r *http.Request) {
	var req compiler.CompileRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxCompileBodyBytes)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid compile request JSON: "+err.Error())
		return
	}
	job, compiled, err := s.jobs.Submit(r.Context(), req)
	if err != nil {
		if errors.Is(err, engine.ErrCompileInvalid) {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
				"error": map[string]string{
					"code":    "compile_invalid",
					"message": "render request failed upfront validation",
				},
				"compile": compiled,
			})
			return
		}
		writeError(w, http.StatusInternalServerError, "submit_error", err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"job":     job,
		"compile": compiled,
	})
}

func (s *Server) handleJobList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	jobs, err := s.store.ListJobs(r.Context(), store.JobFilter{
		Mode:   q.Get("mode"),
		Status: q.Get("status"),
		Limit:  limit,
		Offset: offset,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list_jobs_error", err.Error())
		return
	}
	if jobs == nil {
		jobs = []store.Job{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobs": jobs})
}

func (s *Server) handleJobGet(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	job, err := s.store.GetJob(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "job not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "get_job_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (s *Server) handleJobCancel(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	job, err := s.jobs.Cancel(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "job not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "cancel_job_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (s *Server) handleJobDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	err := s.jobs.Delete(r.Context(), id)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrNotFound):
			writeError(w, http.StatusNotFound, "not_found", "job not found")
		case errors.Is(err, engine.ErrJobRunning):
			writeError(w, http.StatusConflict, "job_running", err.Error())
		default:
			writeError(w, http.StatusInternalServerError, "delete_job_error", err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "deleted": true})
}
