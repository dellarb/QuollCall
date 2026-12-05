// SPDX-License-Identifier: AGPL-3.0-only

package server

import (
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dellarb/quollcall/protocol"
)

const (
	sessionCookie = "quollcall_session"
	loginCookie   = "quollcall_login"
	sessionTTL    = 8 * time.Hour
	maxSessions   = 256
)

type sessionCSRFKey struct{}

// sessionWriteKey marks a Bearer-authenticated dashboard request with the
// token's access level: true for read and write, false for read only.
type sessionWriteKey struct{}

type operatorSession struct {
	csrf    string
	expires time.Time
}

type operatorSessions struct {
	mu      sync.Mutex
	entries map[string]operatorSession
}

func (s *operatorSessions) start(now time.Time) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.entries == nil {
		s.entries = make(map[string]operatorSession)
	}
	for id, session := range s.entries {
		if !now.Before(session.expires) {
			delete(s.entries, id)
		}
	}
	if len(s.entries) >= maxSessions {
		return ""
	}
	id := protocol.RandomID()
	s.entries[id] = operatorSession{csrf: protocol.RandomID(), expires: now.Add(sessionTTL)}
	return id
}

func (s *operatorSessions) csrf(id string) string {
	if id == "" {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	session, ok := s.entries[id]
	if ok && time.Now().Before(session.expires) {
		return session.csrf
	}
	delete(s.entries, id)
	return ""
}

func (s *operatorSessions) revoke(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.entries, id)
}

func cookieValue(r *http.Request, name string) string {
	c, err := r.Cookie(name)
	if err != nil || len(c.Value) != 32 {
		return ""
	}
	return c.Value
}

func (a *Admin) setBrowserCookie(w http.ResponseWriter, r *http.Request, name, value, path string, age int) {
	http.SetCookie(w, &http.Cookie{
		Name: name, Value: value, Path: path, MaxAge: age,
		HttpOnly: true, Secure: r.TLS != nil || strings.HasPrefix(a.origin, "https://"), SameSite: http.SameSiteLaxMode,
	})
}

// loginTarget accepts only canonical paths on this listener.
func loginTarget(value string) string {
	if !strings.HasPrefix(value, "/") || strings.HasPrefix(value, "//") || len(value) > 4096 {
		return "/"
	}
	u, err := url.Parse(value)
	if err != nil || u.Host != "" || u.Fragment != "" || strings.ContainsAny(u.Path, "\\\r\n\t\x00") || u.Path != path.Clean(u.Path) {
		return "/"
	}
	if u.Path == "/login" || u.Path == "/logout" || strings.HasPrefix(u.Path, "/api/") {
		return "/"
	}
	return u.RequestURI()
}

func (a *Admin) login(w http.ResponseWriter, r *http.Request) {
	id := cookieValue(r, sessionCookie)
	view := dashboardView{Page: "login", Title: "Sign in", Next: loginTarget(r.URL.Query().Get("next")), OriginUnset: a.origin == ""}
	view.CSRF = cookieValue(r, loginCookie)
	status := http.StatusOK
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		if a.sessions.csrf(id) != "" {
			http.Redirect(w, r, view.Next, http.StatusSeeOther)
			return
		}
	case http.MethodPost:
		if err := a.checkForm(w, r); err != nil {
			adminError(w, err, false)
			return
		}
		view.Next = loginTarget(r.PostForm.Get("next"))
		if !validCSRF(r, view.CSRF) {
			status, view.LoginError = http.StatusForbidden, "The sign-in form expired. Please try again."
			break
		}
		user := r.PostForm.Get("username")
		if len(user) <= 128 {
			view.Username = user
		}
		status = a.operator.check(user, r.PostForm.Get("password"))
		switch status {
		case http.StatusOK:
			a.sessions.revoke(id)
			id = a.sessions.start(time.Now())
			if id == "" {
				status, view.LoginError = http.StatusServiceUnavailable, "Too many active sessions. Sign out on another device or try again later."
				break
			}
			a.setBrowserCookie(w, r, sessionCookie, id, "/", int(sessionTTL/time.Second))
			a.setBrowserCookie(w, r, loginCookie, "", "/login", -1)
			http.Redirect(w, r, view.Next, http.StatusSeeOther)
			return
		case http.StatusTooManyRequests:
			w.Header().Set("Retry-After", strconv.Itoa(loginRetrySeconds))
			view.LoginError = "Too many sign-in attempts. Try again in 10 seconds."
		default:
			view.LoginError = "Username or password is incorrect."
		}
	default:
		w.Header().Set("Allow", "GET, HEAD, POST")
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}
	if view.CSRF == "" {
		view.CSRF = protocol.RandomID()
		a.setBrowserCookie(w, r, loginCookie, view.CSRF, "/login", 15*60)
	}
	if err := renderDashboard(w, status, view); err != nil {
		adminError(w, err, false)
	}
}
