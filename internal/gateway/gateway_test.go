package gateway

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestParseFrontendURL(t *testing.T) {
	got, err := parseFrontendURL("https://Fe.Example.com/")
	if err != nil || got != "https://fe.example.com" {
		t.Fatalf("parseFrontendURL = %q, %v", got, err)
	}
	for _, bad := range []string{"", "ftp://x", "https://x/path", "https://a.com,https://b.com"} {
		if _, err := parseFrontendURL(bad); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}
}

func TestRootRedirectsToFrontend(t *testing.T) {
	srv := &Server{cfg: Config{FrontendURL: "https://fe.example.com"}}
	h := srv.Routes(http.NotFoundHandler())

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "https://fe.example.com" {
		t.Fatalf("root redirect: code=%d location=%q", rec.Code, rec.Header().Get("Location"))
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/login", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("/login should be removed, got %d", rec.Code)
	}
}

func TestLoginLimiter(t *testing.T) {
	l := newLoginLimiter(2, time.Minute)
	if !l.Allow("1.2.3.4") {
		t.Fatal("fresh key must be allowed")
	}
	l.Fail("1.2.3.4")
	if !l.Allow("1.2.3.4") {
		t.Fatal("one failure below limit must be allowed")
	}
	l.Fail("1.2.3.4")
	if l.Allow("1.2.3.4") {
		t.Fatal("key at limit must be blocked")
	}
	if !l.Allow("5.6.7.8") {
		t.Fatal("other key must not be affected")
	}
	l.Reset("1.2.3.4")
	if !l.Allow("1.2.3.4") {
		t.Fatal("reset key must be allowed")
	}
}

func TestParseFrontendOrigins(t *testing.T) {
	got, err := parseFrontendOrigins("https://App.Vercel.app/, http://localhost:5173, https://app.vercel.app")
	if err != nil {
		t.Fatalf("parseFrontendOrigins: %v", err)
	}
	want := []string{"https://app.vercel.app", "http://localhost:5173"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
	if empty, err := parseFrontendOrigins("  "); err != nil || len(empty) != 0 {
		t.Fatalf("empty origins: %v %v", empty, err)
	}
	for _, bad := range []string{"https://app.vercel.app/path", "ftp://x", "not-a-url", "https://x?q=1"} {
		if _, err := parseFrontendOrigins(bad); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}
}

func TestCookieSameSiteSetting(t *testing.T) {
	ss, err := cookieSameSiteSetting(nil, "", false)
	if err != nil || ss != http.SameSiteLaxMode {
		t.Fatalf("default: %v %v", ss, err)
	}
	ss, err = cookieSameSiteSetting([]string{"https://app.vercel.app"}, "", true)
	if err != nil || ss != http.SameSiteNoneMode {
		t.Fatalf("cross-origin default: %v %v", ss, err)
	}
	if _, err := cookieSameSiteSetting([]string{"https://app.vercel.app"}, "", false); err == nil {
		t.Fatal("SameSite=None without Secure must fail")
	}
	ss, err = cookieSameSiteSetting(nil, "Strict", false)
	if err != nil || ss != http.SameSiteStrictMode {
		t.Fatalf("explicit strict: %v %v", ss, err)
	}
	if _, err := cookieSameSiteSetting(nil, "weird", true); err == nil {
		t.Fatal("invalid SameSite must fail")
	}
}

func TestCORSHandler(t *testing.T) {
	nextCalled := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nextCalled = true
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	h := corsHandler([]string{"https://app.vercel.app"}, next)

	// Preflight hợp lệ
	req := httptest.NewRequest(http.MethodOptions, "/api/v1/auth/login", nil)
	req.Header.Set("Origin", "https://app.vercel.app")
	req.Header.Set("Access-Control-Request-Method", "POST")
	req.Header.Set("Access-Control-Request-Headers", "content-type")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent || nextCalled {
		t.Fatalf("preflight: code=%d next=%v", rec.Code, nextCalled)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "https://app.vercel.app" {
		t.Fatalf("ACAO = %q", got)
	}
	if rec.Header().Get("Access-Control-Allow-Credentials") != "true" {
		t.Fatal("missing allow-credentials")
	}
	if !strings.Contains(rec.Header().Get("Access-Control-Allow-Methods"), "POST") ||
		!strings.Contains(rec.Header().Get("Access-Control-Allow-Headers"), "Content-Type") {
		t.Fatalf("preflight headers: %v", rec.Header())
	}

	// Preflight origin lạ
	req = httptest.NewRequest(http.MethodOptions, "/api/v1/auth/login", nil)
	req.Header.Set("Origin", "https://evil.example.com")
	req.Header.Set("Access-Control-Request-Method", "POST")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("disallowed preflight: code=%d headers=%v", rec.Code, rec.Header())
	}

	// Request thường với origin hợp lệ
	nextCalled = false
	req = httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	req.Header.Set("Origin", "https://app.vercel.app")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !nextCalled || rec.Header().Get("Access-Control-Allow-Origin") != "https://app.vercel.app" {
		t.Fatalf("simple request: code=%d next=%v headers=%v", rec.Code, nextCalled, rec.Header())
	}

	// Không có Origin (same-origin/curl): không set header CORS
	nextCalled = false
	req = httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if !nextCalled || rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("no origin: next=%v headers=%v", nextCalled, rec.Header())
	}

	// Danh sách rỗng: trả nguyên handler, không can thiệp
	nextCalled = false
	plain := corsHandler(nil, next)
	req = httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	req.Header.Set("Origin", "https://app.vercel.app")
	rec = httptest.NewRecorder()
	plain.ServeHTTP(rec, req)
	if !nextCalled || rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("empty origins should pass through: %v", rec.Header())
	}
}

func TestSessionCookieSameSite(t *testing.T) {
	srv := &Server{cfg: Config{
		CookieName: "kyuc_session", CookieSecure: true, CookieSameSite: http.SameSiteNoneMode, SessionTTL: time.Hour,
	}}
	rec := httptest.NewRecorder()
	srv.setSessionCookie(rec, "tok")
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("expected 1 cookie, got %d", len(cookies))
	}
	c := cookies[0]
	if c.SameSite != http.SameSiteNoneMode || !c.Secure || !c.HttpOnly || c.Path != "/" {
		t.Fatalf("cookie attrs: %+v", c)
	}
	rec = httptest.NewRecorder()
	srv.clearSessionCookie(rec)
	c = rec.Result().Cookies()[0]
	if c.SameSite != http.SameSiteNoneMode || c.MaxAge != -1 {
		t.Fatalf("clear cookie: %+v", c)
	}
}
