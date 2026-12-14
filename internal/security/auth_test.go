package security

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestAuthenticatorDisabledMode(t *testing.T) {
	auth, err := NewAuthenticator("")
	if err != nil {
		t.Fatalf("NewAuthenticator failed: %v", err)
	}
	if auth.Enabled() {
		t.Fatalf("expected auth to be disabled")
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/system/doctor", nil)
	if !auth.IsAuthenticated(req) {
		t.Fatalf("expected request to be authenticated when auth disabled")
	}
}

func TestAuthenticatorHeadersAndCookie(t *testing.T) {
	auth, err := NewAuthenticator("my-secret-token")
	if err != nil {
		t.Fatalf("NewAuthenticator failed: %v", err)
	}
	now := time.Unix(1_700_000_000, 0)
	auth.now = func() time.Time { return now }

	// Unauthenticated request rejected
	protected := auth.RequireAuth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	rr := httptest.NewRecorder()
	protected.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/system/doctor", nil))
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rr.Code)
	}

	// Bearer (case-insensitive)
	reqBearer := httptest.NewRequest(http.MethodGet, "/api/v1/system/doctor", nil)
	reqBearer.Header.Set("Authorization", "bearer my-secret-token")
	rr = httptest.NewRecorder()
	protected.ServeHTTP(rr, reqBearer)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200 with bearer token, got %d", rr.Code)
	}

	// X-API-Key
	reqKey := httptest.NewRequest(http.MethodGet, "/api/v1/system/doctor", nil)
	reqKey.Header.Set("X-API-Key", "my-secret-token")
	if !auth.IsAuthenticated(reqKey) {
		t.Fatalf("expected X-API-Key to authenticate")
	}

	// Issue HttpOnly + Secure cookie under X-Forwarded-Proto: https
	loginReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/session", nil)
	loginReq.Header.Set("X-Forwarded-Proto", "https")
	loginRec := httptest.NewRecorder()
	auth.IssueSessionCookie(loginRec, loginReq)
	cookies := loginRec.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("expected 1 cookie, got %d", len(cookies))
	}
	c := cookies[0]
	if c.Name != SessionCookieName || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode {
		t.Fatalf("unexpected cookie attributes: %+v", c)
	}

	reqCookie := httptest.NewRequest(http.MethodGet, "/api/v1/events", nil)
	reqCookie.AddCookie(c)
	if !auth.IsAuthenticated(reqCookie) {
		t.Fatalf("expected valid session cookie to authenticate")
	}

	// Tampered cookie rejected
	tampered := *c
	tampered.Value += "00"
	reqBad := httptest.NewRequest(http.MethodGet, "/api/v1/events", nil)
	reqBad.AddCookie(&tampered)
	if auth.IsAuthenticated(reqBad) {
		t.Fatalf("expected tampered cookie to be rejected")
	}

	// Expired cookie rejected
	auth.now = func() time.Time { return now.Add(SessionTTL + time.Minute) }
	if auth.IsAuthenticated(reqCookie) {
		t.Fatalf("expected expired cookie to be rejected")
	}
}
