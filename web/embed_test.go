package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHandlerServesRootAnd404MissingAsset(t *testing.T) {
	h := Handler()

	reqRoot := httptest.NewRequest(http.MethodGet, "/", nil)
	recRoot := httptest.NewRecorder()
	h.ServeHTTP(recRoot, reqRoot)
	if recRoot.Code != http.StatusOK {
		t.Fatalf("GET / status = %d, want 200", recRoot.Code)
	}
	if ct := recRoot.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Fatalf("GET / Content-Type = %q, want text/html", ct)
	}
	if !strings.Contains(recRoot.Body.String(), "telaio") {
		t.Fatalf("GET / body missing telaio branding")
	}

	reqMiss := httptest.NewRequest(http.MethodGet, "/assets/nonexistent.js", nil)
	recMiss := httptest.NewRecorder()
	h.ServeHTTP(recMiss, reqMiss)
	if recMiss.Code != http.StatusNotFound {
		t.Fatalf("GET /assets/nonexistent.js status = %d, want 404", recMiss.Code)
	}

	reqAPI := httptest.NewRequest(http.MethodGet, "/api/v1/unknown", nil)
	recAPI := httptest.NewRecorder()
	h.ServeHTTP(recAPI, reqAPI)
	if recAPI.Code != http.StatusNotFound {
		t.Fatalf("GET /api/v1/unknown status = %d, want 404", recAPI.Code)
	}
}
