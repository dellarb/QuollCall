// SPDX-License-Identifier: AGPL-3.0-only

package server

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dellarb/quollcall/protocol"
	"golang.org/x/crypto/argon2"
)

type passwordHash struct {
	memory, iterations uint32
	parallel           uint8
	salt, digest       []byte
}

func parsePasswordHash(encoded string) (passwordHash, error) {
	var p passwordHash
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" || parts[2] != "v=19" {
		return p, errInvalid
	}
	var parallel uint32
	n, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &p.memory, &p.iterations, &parallel)
	if n != 3 || err != nil || parts[3] != fmt.Sprintf("m=%d,t=%d,p=%d", p.memory, p.iterations, parallel) ||
		p.memory < 32768 || p.memory > 131072 || p.iterations < 1 || p.iterations > 6 || parallel < 1 || parallel > 4 {
		return p, errInvalid
	}
	p.parallel = uint8(parallel)
	p.salt, err = base64.RawStdEncoding.Strict().DecodeString(parts[4])
	if err != nil || len(p.salt) < 16 || len(p.salt) > 32 || base64.RawStdEncoding.EncodeToString(p.salt) != parts[4] {
		return p, errInvalid
	}
	p.digest, err = base64.RawStdEncoding.Strict().DecodeString(parts[5])
	if err != nil || len(p.digest) != 32 || base64.RawStdEncoding.EncodeToString(p.digest) != parts[5] {
		return p, errInvalid
	}
	return p, nil
}

func HashPassword(password []byte) (string, error) {
	if len(password) < 12 || len(password) > 1024 {
		return "", errors.New("password must be 12 to 1024 bytes")
	}
	salt := make([]byte, 16)
	rand.Read(salt)
	digest := argon2.IDKey(password, salt, 3, 65536, 2, 32)
	return fmt.Sprintf("$argon2id$v=19$m=65536,t=3,p=2$%s$%s",
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(digest)), nil
}

type basicAuth struct {
	password   passwordHash
	username   [32]byte
	key        [32]byte
	slots      chan struct{}
	mu         sync.Mutex
	recent     []time.Time
	cached     []byte
	validUntil time.Time
}

func newBasicAuth(user, encoded string) (*basicAuth, error) {
	if user == "" || len(user) > 128 || strings.Contains(user, ":") || !protocol.CleanText(user, 128, false) {
		return nil, errors.New("invalid QUOLLCALL_ADMIN_USER")
	}
	if len(encoded) > 256 {
		return nil, errors.New("invalid QUOLLCALL_ADMIN_HASH")
	}
	hash, err := parsePasswordHash(encoded)
	if err != nil {
		return nil, errors.New("invalid QUOLLCALL_ADMIN_HASH")
	}
	a := &basicAuth{username: sha256.Sum256([]byte(user)), password: hash, slots: make(chan struct{}, 2)}
	rand.Read(a.key[:])
	return a, nil
}

func privateHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; font-src 'self'; img-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	h.Set("X-Frame-Options", "DENY")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "same-origin")
}

func (a *basicAuth) check(r *http.Request) int {
	headers := r.Header.Values("Authorization")
	if len(headers) != 1 || len(headers[0]) > 2048 {
		return 401
	}
	user, password, ok := r.BasicAuth()
	if !ok || len(password) > 1024 || len(user) > 128 {
		return 401
	}
	mac := hmac.New(sha256.New, a.key[:])
	mac.Write([]byte(headers[0]))
	auth := mac.Sum(nil)
	now := time.Now()
	a.mu.Lock()
	if now.Before(a.validUntil) && hmac.Equal(auth, a.cached) {
		a.mu.Unlock()
		return 200
	}
	at := 0
	for at < len(a.recent) && now.Sub(a.recent[at]) >= 10*time.Second {
		at++
	}
	a.recent = a.recent[at:]
	if len(a.recent) >= 30 {
		a.mu.Unlock()
		return 429
	}
	select {
	case a.slots <- struct{}{}:
		a.recent = append(a.recent, now)
		a.mu.Unlock()
	default:
		a.mu.Unlock()
		return 429
	}
	defer func() { <-a.slots }()
	p := a.password
	digest := argon2.IDKey([]byte(password), p.salt, p.iterations, p.memory, p.parallel, 32)
	who := sha256.Sum256([]byte(user))
	if subtle.ConstantTimeCompare(who[:], a.username[:])&subtle.ConstantTimeCompare(digest, p.digest) != 1 {
		return 401
	}
	a.mu.Lock()
	a.cached, a.validUntil = auth, time.Now().Add(2*time.Minute)
	a.mu.Unlock()
	return 200
}

type Token struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Write    bool   `json:"write"`
	Created  int64  `json:"created_ms"`
	LastUsed *int64 `json:"last_used_ms"`
	Expires  *int64 `json:"expires_ms"`
	Revoked  *int64 `json:"revoked_ms"`
}

func (s *Store) tokens(ctx context.Context) ([]Token, error) {
	return list(ctx, s.db, func(r scanner) (Token, error) {
		var t Token
		err := r.Scan(&t.ID, &t.Name, &t.Write, &t.Created, &t.LastUsed, &t.Expires, &t.Revoked)
		return t, err
	}, `SELECT id,name,writable,created,last_used,expires,revoked FROM admin_tokens ORDER BY created DESC,id`)
}

func (s *Store) createToken(ctx context.Context, name string, write bool, expires *int64) (string, error) {
	now := s.now().UnixMilli()
	if strings.TrimSpace(name) == "" || !protocol.CleanText(name, 100, false) || (expires != nil && (*expires <= now || *expires > now+730*dayMS)) {
		return "", errInvalid
	}
	random := make([]byte, 32)
	rand.Read(random)
	secret := "qc_" + base64.RawURLEncoding.EncodeToString(random)
	digest := sha256.Sum256([]byte(secret))
	result, err := s.db.ExecContext(ctx, `INSERT INTO admin_tokens(id,name,hash,writable,created,expires)
		SELECT ?,?,?,?,?,? WHERE (SELECT count(*) FROM admin_tokens)<512`,
		protocol.RandomID(), name, digest[:], write, now, expires)
	if err := changed(result, err, errFull); err != nil {
		return "", err
	}
	return secret, nil
}

func (s *Store) revokeToken(ctx context.Context, id string) error {
	result, err := s.db.ExecContext(ctx, `UPDATE admin_tokens SET revoked=coalesce(revoked,?) WHERE id=?`, s.now().UnixMilli(), id)
	return changed(result, err, sql.ErrNoRows)
}

func (s *Store) checkBearer(ctx context.Context, r *http.Request) (bool, error) {
	values := r.Header.Values("Authorization")
	if len(values) != 1 {
		return false, deny(401, "invalid_token")
	}
	scheme, secret, cut := strings.Cut(values[0], " ")
	if !cut || !strings.EqualFold(scheme, "bearer") || len(secret) != 46 || !strings.HasPrefix(secret, "qc_") {
		return false, deny(401, "invalid_token")
	}
	hash := sha256.Sum256([]byte(secret))
	now := s.now().UnixMilli()
	var writable bool
	err := s.db.QueryRowContext(ctx, `UPDATE admin_tokens SET last_used=? WHERE hash=?
		AND revoked IS NULL AND (expires IS NULL OR expires>?) RETURNING writable`, now, hash[:], now).Scan(&writable)
	if errors.Is(err, sql.ErrNoRows) {
		return false, deny(401, "invalid_token")
	}
	return writable, err
}

func basicChallenge(w http.ResponseWriter, code int) {
	if code == 429 {
		w.Header().Set("Retry-After", strconv.Itoa(10))
	} else {
		w.Header().Set("WWW-Authenticate", `Basic realm="QuollCall", charset="UTF-8"`)
	}
	http.Error(w, http.StatusText(code), code)
}
