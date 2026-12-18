package auth

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"path"
	"strings"
)

//go:embed entry.html
var entryHTML string

var entry = template.Must(template.New("entry").Parse(entryHTML))

type Auth struct {
	nav      *navidrome
	sessions sessions
}

func New(mode, navidromeURL string) (*Auth, error) {
	switch mode {
	case "", "navidrome":
		nav, err := newNavidrome(navidromeURL)
		if err != nil {
			return nil, err
		}
		return &Auth{nav: nav, sessions: sessions{entries: make(map[[sha256.Size]byte]session)}}, nil
	case "proxy":
		return &Auth{}, nil
	default:
		return nil, errors.New("WRAPPED_AUTH_MODE must be navidrome or proxy")
	}
}

func (a *Auth) UsesSessions() bool {
	return a.nav != nil
}

// Start runs session cleanup until ctx is canceled or the returned stop function is called.
func (a *Auth) Start(ctx context.Context) func() {
	if a.UsesSessions() {
		return a.sessions.start(ctx)
	}
	return func() {}
}

func (a *Auth) Username(r *http.Request) string {
	if a.UsesSessions() {
		return a.sessions.username(r)
	}
	users := r.Header.Values("Remote-User")
	if len(users) != 1 || strings.TrimSpace(users[0]) == "" || strings.Contains(users[0], ",") {
		return ""
	}
	return users[0]
}

func (a *Auth) Register(mux *http.ServeMux) {
	if a.UsesSessions() {
		mux.Handle("POST /{$}", protectForm(http.HandlerFunc(a.login)))
		mux.Handle("POST /logout", protectForm(http.HandlerFunc(a.logout)))
	}
}

func protectForm(next http.Handler) http.Handler {
	protection := http.NewCrossOriginProtection().Handler(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if origin := r.Header.Get("Origin"); origin != "" && !strings.EqualFold(origin, "https://"+r.Host) {
			http.Error(w, "cross-origin request", http.StatusForbidden)
			return
		}
		protection.ServeHTTP(w, r)
	})
}

func (a *Auth) login(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	if err := r.ParseForm(); err != nil {
		status := http.StatusBadRequest
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			status = http.StatusRequestEntityTooLarge
		}
		http.Error(w, "invalid sign-in form", status)
		return
	}
	destination := localReport(r.PostForm.Get("next"))
	username, err := a.nav.authenticate(r.Context(), r.PostForm.Get("username"), r.PostForm.Get("password"))
	switch {
	case errors.Is(err, errInvalidCredentials):
		renderEntry(w, http.StatusUnauthorized, "Invalid Navidrome username or password.", destination, true, false)
	case err != nil:
		renderEntry(w, http.StatusServiceUnavailable, "Navidrome sign-in is unavailable. Try again later.", destination, true, false)
	default:
		a.sessions.revoke(r)
		setSessionCookie(w, a.sessions.create(username), int(sessionLifetime.Seconds()))
		http.Redirect(w, r, destination, http.StatusSeeOther)
	}
}

func (a *Auth) logout(w http.ResponseWriter, r *http.Request) {
	a.sessions.revoke(r)
	setSessionCookie(w, "", -1)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func localReport(destination string) string {
	u, err := url.ParseRequestURI(destination)
	if err == nil && u.Path == destination && strings.HasPrefix(destination, "/wrapped/") &&
		strings.Count(destination, "/") == 3 && !strings.Contains(destination, "\\") && path.Clean(destination) == destination {
		return destination
	}
	return "/"
}

func SignIn(w http.ResponseWriter, r *http.Request) {
	renderEntry(w, http.StatusOK, "", localReport(r.URL.Query().Get("next")), true, false)
}

func (a *Auth) NoReport(w http.ResponseWriter) {
	renderEntry(w, http.StatusOK, "No report available yet", "", false, a.UsesSessions())
}

func renderEntry(w http.ResponseWriter, status int, message, destination string, signIn, signOut bool) {
	var body bytes.Buffer
	if err := entry.Execute(&body, struct {
		Message, Next   string
		SignIn, SignOut bool
	}{message, destination, signIn, signOut}); err != nil {
		http.Error(w, "could not render page", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Referrer-Policy", "same-origin")
	// The style hash covers the embedded stylesheet in entry.html.
	w.Header().Set("Content-Security-Policy", "default-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'; style-src 'sha256-yTGIxEYxPUzxlgqFwIHCkdhSgnaRAPFNtnPTgA/lpXI='")
	w.WriteHeader(status)
	_, _ = body.WriteTo(w)
}
