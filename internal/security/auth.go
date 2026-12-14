package security

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	SessionCookieName = "telaio_session"
	SessionTTL        = 7 * 24 * time.Hour
)

// Authenticator enforces Bearer/X-API-Key/HttpOnly session-cookie auth when a token is configured.
type Authenticator struct {
	enabled      bool
	tokenDigest  [32]byte
	cookieSecret []byte
	now          func() time.Time
}

// NewAuthenticator creates an Authenticator. An empty token disables authentication (local loopback mode).
func NewAuthenticator(token string) (*Authenticator, error) {
	if strings.ContainsAny(token, "\r\n") {
		return nil, errors.New("token must not contain CR or LF")
	}
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return nil, fmt.Errorf("generate session secret: %w", err)
	}
	a := &Authenticator{
		enabled:      token != "",
		cookieSecret: secret,
		now:          time.Now,
	}
	if a.enabled {
		a.tokenDigest = sha256.Sum256([]byte(token))
	}
	return a, nil
}

// Enabled reports whether token authentication is active.
func (a *Authenticator) Enabled() bool { return a.enabled }

// VerifyToken checks a candidate token in constant time (over SHA-256 digests so length is not leaked).
func (a *Authenticator) VerifyToken(candidate string) bool {
	if !a.enabled {
		return true
	}
	if candidate == "" {
		return false
	}
	got := sha256.Sum256([]byte(candidate))
	return subtle.ConstantTimeCompare(got[:], a.tokenDigest[:]) == 1
}

// IssueSessionCookie signs a session expiry token and sets an HttpOnly cookie on w.
func (a *Authenticator) IssueSessionCookie(w http.ResponseWriter, r *http.Request) {
	exp := a.now().Add(SessionTTL).Unix()
	payload := strconv.FormatInt(exp, 10)
	sig := a.sign(payload)
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    payload + "." + sig,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isHTTPSRequest(r),
		MaxAge:   int(SessionTTL.Seconds()),
	})
}

// ClearSessionCookie removes the session cookie.
func (a *Authenticator) ClearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isHTTPSRequest(r),
		MaxAge:   -1,
	})
}

// VerifySessionCookie checks the signed HttpOnly session cookie on r.
func (a *Authenticator) VerifySessionCookie(r *http.Request) bool {
	if !a.enabled {
		return true
	}
	c, err := r.Cookie(SessionCookieName)
	if err != nil || c.Value == "" {
		return false
	}
	parts := strings.SplitN(c.Value, ".", 2)
	if len(parts) != 2 {
		return false
	}
	payload, presentedHex := parts[0], parts[1]
	presentedMAC, err := hex.DecodeString(presentedHex)
	if err != nil {
		return false
	}
	expectedMAC := a.signBytes(payload)
	if !hmac.Equal(presentedMAC, expectedMAC) {
		return false
	}
	exp, err := strconv.ParseInt(payload, 10, 64)
	if err != nil {
		return false
	}
	return exp > a.now().Unix()
}

// IsAuthenticated checks auth headers (Bearer / X-API-Key) or the signed session cookie.
func (a *Authenticator) IsAuthenticated(r *http.Request) bool {
	if !a.enabled {
		return true
	}
	if bearer := extractBearer(r.Header.Get("Authorization")); bearer != "" && a.VerifyToken(bearer) {
		return true
	}
	if apiKey := strings.TrimSpace(r.Header.Get("X-API-Key")); apiKey != "" && a.VerifyToken(apiKey) {
		return true
	}
	return a.VerifySessionCookie(r)
}

// RequireAuth protects an HTTP handler when token authentication is enabled.
func (a *Authenticator) RequireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !a.IsAuthenticated(r) {
			w.Header().Set("WWW-Authenticate", "Bearer")
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error": map[string]string{
					"code":    "unauthorized",
					"message": "authentication required",
				},
			})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (a *Authenticator) sign(payload string) string {
	return hex.EncodeToString(a.signBytes(payload))
}

func (a *Authenticator) signBytes(payload string) []byte {
	mac := hmac.New(sha256.New, a.cookieSecret)
	mac.Write([]byte(payload))
	return mac.Sum(nil)
}

func extractBearer(header string) string {
	fields := strings.Fields(header)
	if len(fields) == 2 && strings.EqualFold(fields[0], "Bearer") {
		return fields[1]
	}
	return ""
}

func isHTTPSRequest(r *http.Request) bool {
	if r == nil {
		return false
	}
	if r.TLS != nil {
		return true
	}
	proto := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto"))
	if idx := strings.IndexByte(proto, ','); idx >= 0 {
		proto = strings.TrimSpace(proto[:idx])
	}
	return strings.EqualFold(proto, "https")
}
