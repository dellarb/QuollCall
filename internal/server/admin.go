// SPDX-License-Identifier: AGPL-3.0-only

package server

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/dellarb/quollcall/protocol"
)

type Admin struct {
	store       *Store
	basic       *basicAuth
	origin      string
	publicURL   string
	csrf        string
	apiMux      *http.ServeMux
	uiMux       *http.ServeMux
	maintenance *Maintenance
	notifier    *Notifier
}

func NewAdmin(store *Store, user, hash, origin string) (*Admin, error) {
	basic, err := newBasicAuth(user, hash)
	if err != nil {
		return nil, err
	}
	if origin != "" && !validOrigin(origin) {
		return nil, errors.New("invalid QUOLLCALL_ADMIN_ORIGIN")
	}
	a := &Admin{store: store, basic: basic, origin: origin, csrf: protocol.RandomID(), apiMux: http.NewServeMux(), uiMux: http.NewServeMux()}
	a.apiRoutes()
	a.uiRoutes()
	return a, nil
}

func (a *Admin) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	privateHeaders(w)
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	if strings.HasPrefix(r.URL.Path, "/api/v1/admin/") {
		writable, err := a.store.checkBearer(ctx, r)
		if err != nil {
			w.Header().Set("WWW-Authenticate", "Bearer")
			adminError(w, err, true)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !writable {
			adminError(w, deny(403, "read_only_token"), true)
			return
		}
		a.apiMux.ServeHTTP(w, r)
		return
	}
	if status := a.basic.check(r); status != 200 {
		basicChallenge(w, status)
		return
	}
	if r.Method == http.MethodPost {
		origin := a.origin
		if origin == "" {
			scheme := "http"
			if r.TLS != nil {
				scheme = "https"
			}
			origin = scheme + "://" + r.Host
		}
		if !sameOrigin(r, origin) {
			adminError(w, deny(403, "invalid_origin"), false)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
		if err := r.ParseForm(); err != nil {
			adminError(w, errInvalid, false)
			return
		}
		tokens := r.PostForm["_csrf"]
		if len(tokens) != 1 || subtle.ConstantTimeCompare([]byte(tokens[0]), []byte(a.csrf)) != 1 {
			adminError(w, deny(403, "invalid_csrf"), false)
			return
		}
	}
	a.uiMux.ServeHTTP(w, r)
}

func adminError(w http.ResponseWriter, err error, json bool) {
	var rejection rejection
	switch {
	case errors.As(err, &rejection):
	case errors.Is(err, errInvalid):
		rejection.status, rejection.code = 400, "invalid_request"
	case errors.Is(err, sql.ErrNoRows):
		rejection.status, rejection.code = 404, "not_found"
	case errors.Is(err, errFull):
		rejection.status, rejection.code = 409, "resource_limit"
	case errors.Is(err, errRange):
		rejection.status, rejection.code = 422, "narrow_date_range"
	default:
		rejection.status, rejection.code = 503, "unavailable"
	}
	if json {
		respond(w, rejection.status, protocol.Failure{Code: rejection.code})
		return
	}
	http.Error(w, strings.ReplaceAll(rejection.code, "_", " "), rejection.status)
}

func parsePage(q url.Values) (Page, error) {
	p := Page{Limit: 50}
	for _, v := range []struct {
		key      string
		target   *int
		min, max int
	}{{"limit", &p.Limit, 1, 200}, {"offset", &p.Offset, 0, 100_000}} {
		if value := q.Get(v.key); value != "" {
			n, err := strconv.Atoi(value)
			if err != nil || n < v.min || n > v.max {
				return p, errInvalid
			}
			*v.target = n
		}
	}
	return p, nil
}

func feedbackFilter(q url.Values) (FeedbackFilter, error) {
	f := FeedbackFilter{Type: q.Get("type"), Status: q.Get("status"), Priority: q.Get("priority"), Fingerprint: q.Get("fingerprint")}
	if (f.Type != "" && !protocol.Label.MatchString(f.Type)) || !in(f.Status, "", "new", "read", "archived") ||
		!in(f.Priority, "", "low", "normal", "high") || (f.Fingerprint != "" && !validFingerprint(f.Fingerprint)) {
		return f, errInvalid
	}
	return f, nil
}

func parseID(s string) (int64, error) {
	id, err := strconv.ParseInt(s, 10, 64)
	if err != nil || id < 1 {
		return 0, errInvalid
	}
	return id, nil
}

func sameOrigin(r *http.Request, origin string) bool {
	origins := r.Header.Values("Origin")
	if len(origins) != 0 {
		return len(origins) == 1 && origins[0] == origin
	}
	referers := r.Header.Values("Referer")
	if len(referers) != 1 {
		return false
	}
	referer, err := url.Parse(referers[0])
	return err == nil && referer.User == nil && referer.Scheme+"://"+referer.Host == origin
}

func validOrigin(origin string) bool {
	parsed, err := url.Parse(origin)
	return err == nil && in(parsed.Scheme, "https", "http") && parsed.Hostname() != "" && parsed.User == nil &&
		parsed.Path == "" && !parsed.ForceQuery && parsed.RawQuery == "" && parsed.Fragment == "" &&
		origin == parsed.Scheme+"://"+parsed.Host
}

func (a *Admin) UseOperations(m *Maintenance, n *Notifier, publicURL string) error {
	if publicURL != "" && !validOrigin(publicURL) {
		return errors.New("invalid QUOLLCALL_PUBLIC_URL")
	}
	a.maintenance, a.notifier, a.publicURL = m, n, publicURL
	return nil
}
