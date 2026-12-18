package auth_test

import (
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ninedraft/navidrome-wrapped/internal/auth"
)

const (
	success  = `{"subsonic-response":{"status":"ok","user":{"username":"canonical"}}}`
	bookmark = "/wrapped/c59c7a19-ef9a-4bdf-b966-f023a8665a48/2025"
)

func TestNavidromeLogin(t *testing.T) {
	t.Parallel()

	var salts sync.Map
	var redirected atomic.Bool
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/other" {
			redirected.Store(true)
			return
		}
		const password = "space & special + chars"
		if err := r.ParseForm(); err != nil {
			t.Error(err)
			return
		}
		form := r.PostForm
		salt := form.Get("s")
		if r.Method != http.MethodPost || r.URL.Path != "/music/rest/getUser" || r.URL.RawQuery != "" ||
			form.Get("v") != "1.16.1" || form.Get("c") == "" || form.Get("f") != "json" ||
			form.Get("username") != form.Get("u") || form.Get("p") != "" ||
			salt == "" || form.Get("t") != fmt.Sprintf("%x", md5.Sum([]byte(password+salt))) {
			t.Error("unexpected Navidrome login request")
		}
		if _, loaded := salts.LoadOrStore(salt, true); loaded {
			t.Error("login reused a salt")
		}
		response := success
		switch form.Get("u") {
		case "invalid":
			response = `{"subsonic-response":{"status":"failed","error":{"code":40}}}`
		case "outage":
			http.Error(w, "upstream response body", http.StatusBadGateway)
			return
		case "missing user":
			response = `{"subsonic-response":{"status":"ok"}}`
		case "missing status":
			response = `{"subsonic-response":{"user":{"username":"canonical"}}}`
		case "oversized":
			response += strings.Repeat(" ", 64<<10)
		case "redirect":
			http.Redirect(w, r, "/other", http.StatusTemporaryRedirect)
			return
		}
		if _, err := io.WriteString(w, response); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(upstream.Close)
	t.Cleanup(func() {
		if redirected.Load() {
			t.Error("followed the upstream redirect")
		}
	})
	identity, mux := navMode(t, upstream.URL+"/music")
	identity.SetTransportForTest(upstream.Client().Transport)
	mux.HandleFunc("GET /{$}", auth.SignIn)
	entry := serve(mux, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))
	checkEntryPolicy(t, entry)
	if strings.Contains(entry.Body.String(), `autofocus`) {
		t.Error("initial sign-in page should follow the default focus order")
	}
	for _, tc := range []struct {
		username string
		code     int
		message  string
	}{
		{"valid", http.StatusSeeOther, ""},
		{"invalid", http.StatusUnauthorized, "Invalid Navidrome username or password."},
		{"outage", http.StatusServiceUnavailable, "Navidrome sign-in is unavailable."},
		{"missing user", http.StatusServiceUnavailable, "Navidrome sign-in is unavailable."},
		{"missing status", http.StatusServiceUnavailable, "Navidrome sign-in is unavailable."},
		{"oversized", http.StatusServiceUnavailable, "Navidrome sign-in is unavailable."},
		{"redirect", http.StatusServiceUnavailable, "Navidrome sign-in is unavailable."},
	} {
		t.Run(tc.username, func(t *testing.T) {
			t.Parallel()

			req := loginRequest(t, tc.username, bookmark)
			req.Header.Set("Origin", "https://wrapped.example:8443")
			req.Header.Set("Remote-User", "forged")
			res := serve(mux, req)
			if res.Code != tc.code || !strings.Contains(res.Body.String(), tc.message) ||
				res.Header().Get("Cache-Control") != "private, no-store" || res.Header().Get("X-Content-Type-Options") != "nosniff" {
				t.Fatalf("sign in = %d, %s", res.Code, res.Body)
			}
			cookies := res.Result().Cookies()
			if tc.code != http.StatusSeeOther {
				checkEntryPolicy(t, res)
				if body := res.Body.String(); !strings.Contains(body, `<p id="sign-in-error">`) ||
					!strings.Contains(body, `name="username" autocomplete="username" required autofocus aria-describedby="sign-in-error"`) {
					t.Error("failed sign-in should focus the username field and associate it with the error")
				}
				if len(cookies) != 0 || strings.Contains(res.Body.String(), "upstream response body") {
					t.Fatal("failed sign-in leaked upstream response or issued a cookie")
				}
				return
			}
			if res.Header().Get("Location") != bookmark || len(cookies) != 1 {
				t.Fatal("sign-in failed to return to the bookmarked route with a session")
			}
			cookie := cookies[0]
			if !cookie.Secure || !cookie.HttpOnly || cookie.Domain != "" || cookie.Path != "/" ||
				cookie.SameSite != http.SameSiteLaxMode || cookie.MaxAge != 3600 || len(cookie.Value) != 43 {
				t.Fatal("unexpected session cookie attributes")
			}
			req.AddCookie(cookie)
			if user := identity.Username(req); user != "canonical" {
				t.Errorf("authenticated username = %q", user)
			}
		})
	}
	t.Run("certificate verification", func(t *testing.T) {
		t.Parallel()

		_, untrusted := navMode(t, upstream.URL+"/music")
		if res := serve(untrusted, loginRequest(t, "valid", "/")); res.Code != http.StatusServiceUnavailable {
			t.Errorf("untrusted certificate gave status %d", res.Code)
		}
	})
}

func checkEntryPolicy(t *testing.T, res *httptest.ResponseRecorder) {
	t.Helper()
	_, after, opened := strings.Cut(res.Body.String(), "<style>")
	style, _, closed := strings.Cut(after, "</style>")
	hash := sha256.Sum256([]byte(style))
	want := "default-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'; style-src 'sha256-" +
		base64.StdEncoding.EncodeToString(hash[:]) + "'"
	if got := res.Header().Get("Content-Security-Policy"); !opened || !closed || got != want {
		t.Errorf("entry CSP = %q, want %q", got, want)
	}
	if got := res.Header().Get("Referrer-Policy"); got != "same-origin" {
		t.Errorf("entry referrer policy = %q", got)
	}
}

func TestFormsAndSignOut(t *testing.T) {
	t.Parallel()

	identity, mux := stubMode(t)
	for _, path := range []string{"/", "/logout"} {
		for _, headers := range []map[string]string{
			{"Origin": "https://elsewhere.example"},
			{"Origin": "http://wrapped.example:8443"},
			{"Sec-Fetch-Site": "same-site"},
		} {
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "https://wrapped.example:8443"+path, nil)
			for key, value := range headers {
				req.Header.Set(key, value)
			}
			if res := serve(mux, req); res.Code != http.StatusForbidden || res.Header().Get("Cache-Control") != "private, no-store" || res.Header().Get("X-Content-Type-Options") != "nosniff" {
				t.Errorf("%s with %v: got %d", path, headers, res.Code)
			}
		}
	}
	for _, destination := range []string{"//elsewhere.example", "https://elsewhere.example", "/wrapped/%2e%2e/example", "/wrapped/a/b?c", "/wrapped/a/../b", "/wrapped/a/b\\c"} {
		res := serve(mux, loginRequest(t, "valid", destination))
		if got := res.Header().Get("Location"); got != "/" {
			t.Errorf("destination %q redirected to %q", destination, got)
		}
	}

	req := loginRequest(t, "valid", "/")
	req.Header.Set("Remote-User", "forged")
	if name := identity.Username(req); name != "" {
		t.Errorf("Navidrome mode accepted a header as %q", name)
	}
	cookie := loginCookie(t, mux, req)
	req.AddCookie(cookie)
	if identity.Username(req) != "canonical" {
		t.Fatal("session cookie did not authenticate")
	}
	logout := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/logout", nil)
	logout.AddCookie(cookie)
	logout.Header.Set("Sec-Fetch-Site", "cross-site")
	if res := serve(mux, logout); res.Code != http.StatusForbidden || identity.Username(req) != "canonical" {
		t.Fatal("cross-origin logout changed the session")
	}
	logout.Header.Set("Sec-Fetch-Site", "same-origin")
	res := serve(mux, logout)
	cleared := res.Result().Cookies()
	if res.Code != http.StatusSeeOther || res.Header().Get("Location") != "/" ||
		res.Header().Get("Cache-Control") != "private, no-store" || res.Header().Get("X-Content-Type-Options") != "nosniff" ||
		len(cleared) != 1 || cleared[0].Name != cookie.Name || cleared[0].MaxAge >= 0 ||
		cleared[0].Value != "" || identity.Username(req) != "" {
		t.Fatal("logout did not clear and revoke the session")
	}
}

func TestNavidromeLoginTimeout(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		identity, mux := navMode(t, "https://navidrome.example")
		identity.SetTransportForTest(roundTripFunc(func(r *http.Request) (*http.Response, error) {
			<-r.Context().Done()
			return nil, r.Context().Err()
		}))
		start := time.Now()
		res := serve(mux, loginRequest(t, "valid", "/"))
		if res.Code != http.StatusServiceUnavailable || time.Since(start) != 5*time.Second {
			t.Fatalf("timed-out sign-in returned %d after %s", res.Code, time.Since(start))
		}
	})
}

func TestNavidromeLoginCapacity(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		identity, mux := navMode(t, "https://navidrome.example")
		var started atomic.Int32
		identity.SetTransportForTest(roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if started.Add(1) <= 8 {
				<-r.Context().Done()
				return nil, r.Context().Err()
			}
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(success))}, nil
		}))
		var workers sync.WaitGroup
		for range 8 {
			req := loginRequest(t, "valid", "/")
			workers.Go(func() {
				if res := serve(mux, req); res.Code != http.StatusServiceUnavailable {
					t.Errorf("timed-out sign-in returned %d", res.Code)
				}
			})
		}
		synctest.Wait()
		if got := started.Load(); got != 8 {
			t.Fatalf("started %d upstream requests, want 8", got)
		}
		start := time.Now()
		res := serve(mux, loginRequest(t, "valid", "/"))
		if res.Code != http.StatusServiceUnavailable || time.Since(start) != 0 ||
			res.Header().Get("Set-Cookie") != "" || started.Load() != 8 {
			t.Fatal("saturated sign-in must return 503 immediately without contacting Navidrome or issuing a cookie")
		}
		workers.Wait()
		loginCookie(t, mux, loginRequest(t, "valid", "/"))
	})
}

func TestSessionCleanup(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		identity, mux := stubMode(t)
		ctx, cancel := context.WithCancel(t.Context())
		stop := identity.Start(ctx)
		defer stop()
		defer cancel()
		time.Sleep(30 * time.Second)
		req := loginRequest(t, "valid", "/")
		req.AddCookie(loginCookie(t, mux, req))
		time.Sleep(time.Hour - time.Nanosecond)
		if identity.Username(req) != "canonical" {
			t.Fatal("session expired early")
		}
		time.Sleep(time.Nanosecond)
		if identity.Username(req) != "" || identity.SessionCountForTest() != 1 {
			t.Fatal("expired session authenticated or was removed before the next tick")
		}
		time.Sleep(30*time.Second + time.Nanosecond)
		synctest.Wait()
		if identity.SessionCountForTest() != 0 {
			t.Fatal("expired session survived cleanup")
		}
		cancel()
		synctest.Wait()
		req = loginRequest(t, "valid", "/")
		req.AddCookie(loginCookie(t, mux, req))
		time.Sleep(time.Hour + time.Minute)
		synctest.Wait()
		if identity.SessionCountForTest() != 1 {
			t.Fatal("cleanup ran after cancellation")
		}
	})
}

func TestConcurrentSessions(t *testing.T) {
	t.Parallel()

	identity, mux := stubMode(t)
	stop := identity.Start(t.Context())
	defer stop()
	var worker sync.WaitGroup
	for range 8 {
		worker.Go(func() {
			req := loginRequest(t, "valid", "/")
			res := serve(mux, req)
			cookies := res.Result().Cookies()
			if res.Code != http.StatusSeeOther || len(cookies) != 1 {
				t.Error("concurrent sign-in failed")
				return
			}
			req.AddCookie(cookies[0])
			if identity.Username(req) != "canonical" {
				t.Error("concurrent lookup failed")
			}
			logout := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/logout", nil)
			logout.AddCookie(cookies[0])
			serve(mux, logout)
			if identity.Username(req) != "" {
				t.Error("concurrent revoke failed")
			}
		})
	}
	worker.Wait()
	if identity.SessionCountForTest() != 0 {
		t.Error("revoked sessions remain")
	}
}

func navMode(t *testing.T, upstream string) (*auth.Auth, *http.ServeMux) {
	t.Helper()
	identity, err := auth.New("", upstream)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	identity.Register(mux)
	return identity, mux
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func stubMode(t *testing.T) (*auth.Auth, *http.ServeMux) {
	t.Helper()
	identity, mux := navMode(t, "https://navidrome.example")
	identity.SetTransportForTest(roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(success))}, nil
	}))
	return identity, mux
}

func loginRequest(t *testing.T, username, destination string) *http.Request {
	form := url.Values{"username": {username}, "password": {"space & special + chars"}, "next": {destination}}
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "https://wrapped.example:8443/", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return req
}

func loginCookie(t *testing.T, mux *http.ServeMux, req *http.Request) *http.Cookie {
	t.Helper()
	res := serve(mux, req)
	cookies := res.Result().Cookies()
	if res.Code != http.StatusSeeOther || len(cookies) != 1 {
		t.Fatalf("login = %d, %s", res.Code, res.Body)
	}
	return cookies[0]
}

func serve(mux *http.ServeMux, req *http.Request) *httptest.ResponseRecorder {
	res := httptest.NewRecorder()
	mux.ServeHTTP(res, req)
	return res
}
