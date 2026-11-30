// SPDX-License-Identifier: MIT

// Package quollcall is a consent-aware client for QuollCall.
package quollcall

import (
	"context"
	"errors"
	"math"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/dellarb/quollcall/protocol"
)

const DefaultURL = "https://telemetry.hgolabs.com"

var (
	ErrConfig      = errors.New("invalid QuollCall configuration")
	ErrBusy        = errors.New("too many QuollCall feedback requests")
	processStarted = time.Now()
	processSession = sync.OnceValue(protocol.RandomID)
)

type Feedback = protocol.Feedback

type Config struct {
	ServerURL       string
	Product         string
	Version         string
	DataDir         string
	Environment     string
	Deployment      string
	Interval        time.Duration
	ExcludePlatform bool
	ExcludeUptime   bool
	AllowLocalHTTP  bool
	// Nil uses the default difficulty. A pointer to zero explicitly selects zero.
	Difficulty     *int
	MaxDifficulty  int
	ProofTimeout   time.Duration
	MaxProofHashes uint64
}

type Client struct {
	config        Config
	endpoint      string
	directory     string
	difficulty    int
	http          *http.Client
	identitySlot  chan struct{}
	feedbackSlots chan struct{}

	mu              sync.Mutex
	level, version  int
	revision        uint64
	attemptRevision uint64
	force           bool
	enabledBefore   bool
	cancelTelemetry context.CancelFunc
	run             *worker
	metrics         func() map[string]any
	counts          func() map[string]uint64
}

type worker struct {
	cancel context.CancelFunc
	done   chan struct{}
	wake   chan struct{}
}

func New(config Config) (*Client, error) {
	if config.ServerURL == "" {
		config.ServerURL = DefaultURL
	}
	if config.Environment == "" {
		config.Environment = "self-hosted"
	}
	if config.Interval == 0 {
		config.Interval = 24 * time.Hour
	}
	if config.MaxDifficulty == 0 {
		config.MaxDifficulty = protocol.MaxProof
	}
	if config.ProofTimeout == 0 {
		config.ProofTimeout = 45 * time.Second
	}
	if config.MaxProofHashes == 0 {
		config.MaxProofHashes = 1 << 29
	}
	difficulty := min(protocol.DefaultProof, config.MaxDifficulty)
	if config.Difficulty != nil {
		difficulty = *config.Difficulty
	}
	u, err := url.Parse(config.ServerURL)
	if err != nil || u.Hostname() == "" || u.Opaque != "" || u.User != nil || u.ForceQuery || u.RawQuery != "" ||
		u.Fragment != "" || (u.EscapedPath() != "" && u.EscapedPath() != "/") || !configURL(u, config.AllowLocalHTTP) ||
		!protocol.Slug.MatchString(config.Product) || !protocol.Version.MatchString(config.Version) ||
		!protocol.Label.MatchString(config.Environment) || (config.Deployment != "" && !protocol.Label.MatchString(config.Deployment)) ||
		config.DataDir == "" || config.Interval < time.Second || config.Interval > 30*24*time.Hour ||
		config.MaxDifficulty < 0 || config.MaxDifficulty > protocol.MaxProof || difficulty < 0 || difficulty > config.MaxDifficulty ||
		config.ProofTimeout < time.Millisecond || config.ProofTimeout > 2*time.Minute || config.MaxProofHashes > 1<<29 {
		return nil, ErrConfig
	}
	dir, err := filepath.Abs(config.DataDir)
	if err != nil {
		return nil, ErrConfig
	}
	transport := &http.Transport{
		Proxy:             http.ProxyFromEnvironment,
		DialContext:       (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2: true, MaxConnsPerHost: 5, MaxIdleConns: 5, IdleConnTimeout: 30 * time.Second,
		TLSHandshakeTimeout: 5 * time.Second, MaxResponseHeaderBytes: 16 << 10,
	}
	return &Client{
		config: config, endpoint: u.Scheme + "://" + u.Host, directory: filepath.Join(dir, "quollcall", config.Product),
		difficulty: difficulty,
		http: &http.Client{Transport: transport, Timeout: 8 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		identitySlot: make(chan struct{}, 1), feedbackSlots: make(chan struct{}, 4),
	}, nil
}

func configURL(u *url.URL, local bool) bool {
	if u.Scheme == "https" {
		return true
	}
	host := u.Hostname()
	return local && u.Scheme == "http" && (host == "localhost" || net.ParseIP(host).IsLoopback())
}

// SetConsent sets app-owned policy. Invalid values disable automatic telemetry.
func (c *Client) SetConsent(level, version int) {
	if level < 1 || level > math.MaxInt32 || version < 0 || version > math.MaxInt32 {
		level, version = 0, 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.level == level && c.version == version {
		return
	}
	if level > 0 {
		c.force = c.enabledBefore
		c.enabledBefore = true
	}
	c.level, c.version = level, version
	c.revision++
	if c.cancelTelemetry != nil {
		c.cancelTelemetry()
	}
	if c.run != nil {
		select {
		case c.run.wake <- struct{}{}:
		default:
		}
	}
}

func (c *Client) SetMetricsProvider(fn func() map[string]any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.metrics = fn
}

func (c *Client) SetErrorsProvider(fn func() map[string]uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.counts = fn
}

func doNotTrack() bool {
	value := strings.TrimSpace(os.Getenv("DO_NOT_TRACK"))
	return value == "1" || strings.EqualFold(value, "true")
}

// Start launches one worker. It can be called while automatic telemetry is off.
func (c *Client) Start() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.run != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	w := &worker{cancel: cancel, done: make(chan struct{}), wake: make(chan struct{}, 1)}
	c.run = w
	go c.schedule(ctx, w)
}

// Stop cancels and joins automatic work. Explicit feedback keeps its own context.
func (c *Client) Stop() {
	c.mu.Lock()
	w := c.run
	if w != nil {
		w.cancel()
	}
	c.mu.Unlock()
	if w != nil {
		<-w.done
	}
	c.http.CloseIdleConnections()
}

type scheduleState struct {
	Attempted time.Time `json:"attempted"`
	Version   string    `json:"version"`
	NotBefore time.Time `json:"not_before,omitempty"`
}

func (c *Client) schedule(ctx context.Context, w *worker) {
	defer func() {
		c.mu.Lock()
		c.run = nil
		close(w.done)
		c.mu.Unlock()
	}()
	var state scheduleState
	var loaded bool
	var next time.Time
	for ctx.Err() == nil {
		c.mu.Lock()
		if c.level == 0 || doNotTrack() {
			c.mu.Unlock()
			waitFor(ctx, w.wake, 0)
			continue
		}
		level, version, revision := c.level, c.version, c.revision
		force := c.force && c.attemptRevision != revision
		metrics, counts := c.metrics, c.counts
		c.mu.Unlock()
		if !loaded {
			// Read the restart guard only after telemetry is permitted.
			readState(filepath.Join(c.directory, "schedule.json"), &state)
			loaded = true
			if state.Version == c.config.Version {
				next = state.Attempted.Add(min(c.config.Interval, time.Hour))
			}
		}
		due := next
		if force {
			due = time.Time{}
		}
		if state.NotBefore.After(due) {
			due = state.NotBefore
		}
		if delay := time.Until(due); delay > 0 {
			waitFor(ctx, w.wake, delay)
			continue
		}

		c.mu.Lock()
		if c.revision != revision || ctx.Err() != nil || doNotTrack() {
			c.mu.Unlock()
			continue
		}
		attempt, cancel := context.WithCancel(ctx)
		c.cancelTelemetry = cancel
		c.attemptRevision = revision
		c.mu.Unlock()
		now := time.Now()
		result := c.report(attempt, level, version, metrics, counts, &state)
		cancel()
		c.mu.Lock()
		c.cancelTelemetry = nil
		c.mu.Unlock()
		next = now.Add(c.config.Interval + jitter(min(c.config.Interval/10, time.Hour)))
		if retry := new(ResponseError); errors.As(result, &retry) && retry.RetryAfter > 0 {
			state.NotBefore = time.Now().Add(retry.RetryAfter)
			next = state.NotBefore
			writeState(c.directory, "schedule.json", state)
		}
	}
}

func waitFor(ctx context.Context, wake <-chan struct{}, delay time.Duration) {
	var timer <-chan time.Time
	if delay > 0 {
		t := time.NewTimer(delay)
		defer t.Stop()
		timer = t.C
	}
	select {
	case <-ctx.Done():
	case <-wake:
	case <-timer:
	}
}

func jitter(maximum time.Duration) time.Duration {
	if maximum <= 0 {
		return 0
	}
	return rand.N(maximum)
}

// PreviewTelemetry returns prospective data without calling providers or creating an identity.
// A zero session ID stands in for the actual process ID.
func (c *Client) PreviewTelemetry(level, version int, metrics map[string]any, counts map[string]uint64) protocol.Telemetry {
	t := protocol.Telemetry{
		ConsentLevel: level, ConsentVersion: version, SessionID: "00000000000000000000000000000000",
		Environment: c.config.Environment, Deployment: c.config.Deployment, Metrics: metrics, Errors: counts,
	}
	if !c.config.ExcludePlatform {
		t.Platform = runtime.GOOS + "/" + runtime.GOARCH
	}
	if !c.config.ExcludeUptime {
		uptime := uint64(time.Since(processStarted) / time.Second)
		t.UptimeSeconds = &uptime
	}
	return t
}

func (c *Client) report(ctx context.Context, level, version int, metrics func() map[string]any, counts func() map[string]uint64, state *scheduleState) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var m map[string]any
	var e map[string]uint64
	if metrics != nil {
		m = metrics()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if counts != nil {
		e = counts()
	}
	t := c.PreviewTelemetry(level, version, m, e)
	t.SessionID = processSession()
	return c.submit(ctx, protocol.TelemetryPath, t, func() error {
		state.Attempted, state.Version, state.NotBefore = time.Now(), c.config.Version, time.Time{}
		return writeState(c.directory, "schedule.json", *state)
	})
}

// SendFeedback is an explicit user action independent of automatic consent.
func (c *Client) SendFeedback(ctx context.Context, f Feedback) error {
	select {
	case c.feedbackSlots <- struct{}{}:
		defer func() { <-c.feedbackSlots }()
	case <-ctx.Done():
		return ctx.Err()
	default:
		return ErrBusy
	}
	return c.submit(ctx, protocol.FeedbackPath, f, nil)
}
