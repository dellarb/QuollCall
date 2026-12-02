// SPDX-License-Identifier: AGPL-3.0-only

package server

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dellarb/quollcall/protocol"
)

type Destination struct {
	ID, Product, Name                            string
	Kind, URL, Topic, Header, Secret             string
	InboxID, Sender, Recipient, ChatID           string
	Events                                       []string
	IncludeMessage, IncludeContext, IncludeReply bool
}

func endpointURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 2048 || u.Hostname() == "" || !in(u.Scheme, "http", "https") || u.User != nil || u.Fragment != "" || u.Opaque != "" {
		return nil, errInvalid
	}
	return u, nil
}

var customHeader = regexp.MustCompile(`^X-[A-Za-z0-9-]{1,62}$`)
var ntfyTopic = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
var botToken = regexp.MustCompile(`^[0-9]+:[A-Za-z0-9_-]+$`)
var telegramUsername = regexp.MustCompile(`^@[A-Za-z0-9_]{1,32}$`)

func validDestination(d Destination) bool {
	return validTransport(d) && validAlertEvents(d.Events)
}

func validAlertEvents(events []string) bool {
	if len(events) == 0 || !validLabels(events, 4) {
		return false
	}
	for _, event := range events {
		if !in(event, "feedback", "installation", "version", "metric") {
			return false
		}
	}
	return true
}

func validTransport(d Destination) bool {
	if strings.TrimSpace(d.Name) == "" || !protocol.CleanText(d.Name, 100, false) ||
		!in(d.Kind, "webhook", "ntfy", "mammoth", "telegram") ||
		!protocol.CleanText(d.Secret, 1024, false) || len(d.Secret) > 1024 || (d.Secret != "" && strings.TrimSpace(d.Secret) != d.Secret) {
		return false
	}
	if d.Header != "" && (d.Kind != "webhook" || !customHeader.MatchString(d.Header)) {
		return false
	}
	if d.Kind == "telegram" {
		id, err := strconv.ParseInt(d.ChatID, 10, 64)
		return d.URL == "" && botToken.MatchString(d.Secret) &&
			((err == nil && id != 0) || telegramUsername.MatchString(d.ChatID))
	}
	u, err := endpointURL(d.URL)
	if err != nil {
		return false
	}
	switch d.Kind {
	case "ntfy":
		return ntfyTopic.MatchString(d.Topic) && u.RawQuery == "" && !u.ForceQuery
	case "mammoth":
		return len(d.Secret) > 0 && d.InboxID != "" && protocol.CleanText(d.InboxID, 100, false) &&
			protocol.Address(d.Recipient) && (d.Sender == "" || protocol.Address(d.Sender)) && u.RawQuery == "" && !u.ForceQuery
	default:
		return true
	}
}

func scanDestination(r scanner) (Destination, error) {
	var d Destination
	var id, product, name, config string
	err := r.Scan(&id, &product, &name, &config)
	if err == nil {
		err = decodeText(config, &d)
	}
	d.ID, d.Product, d.Name = id, product, name
	return d, err
}

func (s *Store) destinations(ctx context.Context, product string) ([]Destination, error) {
	return list(ctx, s.db, scanDestination, "SELECT id,product,name,config FROM destinations WHERE product=? ORDER BY name,id", product)
}

func (s *Store) destination(ctx context.Context, product, id string) (Destination, error) {
	return scanDestination(s.db.QueryRowContext(ctx, "SELECT id,product,name,config FROM destinations WHERE product=? AND id=?", product, id))
}

func (s *Store) saveDestination(ctx context.Context, d Destination) error {
	if !validDestination(d) {
		return errInvalid
	}
	product, name, id := d.Product, d.Name, d.ID
	d.Product, d.Name, d.ID = "", "", ""
	if id == "" {
		result, err := s.db.ExecContext(ctx, `INSERT INTO destinations(id,product,name,config)
			SELECT ?,?,?,? WHERE (SELECT count(*) FROM destinations WHERE product=?)<8`,
			protocol.RandomID(), product, name, jsonText(d), product)
		return changed(result, err, errFull)
	}
	result, err := s.db.ExecContext(ctx, "UPDATE destinations SET name=?,config=? WHERE product=? AND id=?", name, jsonText(d), product, id)
	return changed(result, err, sql.ErrNoRows)
}

func (s *Store) deleteDestination(ctx context.Context, product, id string) error {
	result, err := s.db.ExecContext(ctx, "DELETE FROM destinations WHERE product=? AND id=?", product, id)
	return changed(result, err, sql.ErrNoRows)
}

type Delivery struct {
	ID, Destination, Event, State string
	Created                       int64
	Attempts                      int
	HTTP                          *int
}

func (s *Store) deliveries(ctx context.Context, product string, feedback int64) ([]Delivery, error) {
	return list(ctx, s.db, func(row scanner) (Delivery, error) {
		var d Delivery
		err := row.Scan(&d.ID, &d.Destination, &d.Event, &d.Created, &d.Attempts, &d.State, &d.HTTP)
		return d, err
	}, `SELECT id,destination_name,event,created,attempts,state,http_status FROM notification_deliveries
		WHERE product=? AND (?=0 OR feedback_id=?) ORDER BY created DESC,id LIMIT 50`, product, feedback, feedback)
}

type Notifier struct {
	store   *Store
	origin  string
	queue   chan event
	dropped atomic.Uint64
	ctx     context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup
	http    *http.Client
}

func NewNotifier(store *Store, origin string) (*Notifier, error) {
	if origin == "" {
		origin = "http://localhost:8081"
	}
	// Recovery records deliveries that were in progress when the process stopped.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := store.db.ExecContext(ctx, `UPDATE notification_deliveries SET state='interrupted' WHERE state IN ('pending','sending')`); err != nil {
		return nil, err
	}
	life, stop := context.WithCancel(context.Background())
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxConnsPerHost = 2
	transport.MaxIdleConns = 4
	transport.MaxResponseHeaderBytes = 16 << 10
	n := &Notifier{
		store: store, origin: origin, queue: make(chan event, 128), ctx: life, cancel: stop,
		http: &http.Client{Transport: transport, Timeout: 5 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
	for range 2 {
		n.wg.Add(1)
		go n.run()
	}
	return n, nil
}

func (n *Notifier) Close() {
	n.cancel()
	n.wg.Wait()
	n.http.CloseIdleConnections()
}

func (n *Notifier) enqueue(e event) {
	// Queue saturation can drop an alert. The corresponding feedback is durable.
	select {
	case n.queue <- e:
	default:
		n.dropped.Add(1)
	}
}

func (n *Notifier) run() {
	defer n.wg.Done()
	for n.ctx.Err() == nil {
		select {
		case e := <-n.queue:
			query, cancel := context.WithTimeout(n.ctx, 3*time.Second)
			dests, err := n.store.notificationDestinations(query, e.Product, e.Kind)
			cancel()
			if err != nil {
				n.dropped.Add(1)
				continue
			}
			for _, d := range dests {
				if n.ctx.Err() != nil {
					return
				}
				if slices.Contains(d.Events, e.Kind) {
					n.deliver(d, e)
				}
			}
		case <-n.ctx.Done():
			return
		}
	}
}

type message struct {
	ID        string            `json:"id"`
	Event     string            `json:"event"`
	Product   string            `json:"product"`
	Dashboard string            `json:"dashboard_url"`
	Subject   string            `json:"subject,omitempty"`
	Category  string            `json:"category,omitempty"`
	Value     string            `json:"value,omitempty"`
	Message   string            `json:"message,omitempty"`
	Reply     string            `json:"reply_email,omitempty"`
	Context   map[string]string `json:"metadata,omitempty"`
}

func (n *Notifier) deliver(d Destination, e event) {
	id := protocol.RandomID()
	var feedback any
	if e.FeedbackID != 0 {
		feedback = e.FeedbackID
	}
	ctx, cancel := context.WithTimeout(n.ctx, 3*time.Second)
	_, err := n.store.db.ExecContext(ctx, `INSERT INTO notification_deliveries(id,product,destination_name,event,feedback_id,created)
		VALUES(?,?,?,?,?,?)`, id, e.Product, d.Name, e.Kind, feedback, n.store.now().UnixMilli())
	cancel()
	if err != nil {
		n.dropped.Add(1)
		return
	}
	base := n.origin + "/products/" + e.Product
	data := message{ID: id, Event: e.Kind, Product: e.Product, Dashboard: base, Subject: e.Subject, Category: e.Category, Value: e.Value}
	switch e.Kind {
	case "feedback":
		data.Dashboard = base + "/feedback/" + strconv.FormatInt(e.FeedbackID, 10)
	case "installation":
		data.Dashboard = base + "/installations/" + e.Fingerprint
	case "metric":
		data.Dashboard = base + "/metrics/" + e.Value
	}
	if d.IncludeMessage {
		data.Message = e.Message
	}
	if d.IncludeReply {
		data.Reply = e.ReplyEmail
	}
	if d.IncludeContext {
		data.Context = e.Metadata
	}

	state, attempts, code := "failed", 0, 0
	for n.ctx.Err() == nil && attempts < 3 {
		attempts++
		if err := n.record(id, attempts, "sending", nil); err != nil {
			return
		}
		var retry bool
		code, state, retry = n.send(d, data)
		if !retry || attempts == 3 {
			break
		}
		timer := time.NewTimer(350*time.Millisecond*time.Duration(1<<(attempts-1)) +
			time.Duration(time.Now().UnixNano()%int64(125*time.Millisecond)))
		select {
		case <-timer.C:
		case <-n.ctx.Done():
		}
		timer.Stop()
	}
	if n.ctx.Err() != nil && state != "accepted" {
		state = "interrupted"
	}
	var status any
	if code != 0 {
		status = code
	}
	n.record(id, attempts, state, status)
}

func (n *Notifier) record(id string, attempts int, state string, status any) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	result, err := n.store.db.ExecContext(ctx, "UPDATE notification_deliveries SET attempts=?,state=?,http_status=? WHERE id=?", attempts, state, status, id)
	return changed(result, err, sql.ErrNoRows)
}

func (n *Notifier) send(d Destination, m message) (int, string, bool) {
	endpoint := d.URL
	if d.Kind == "telegram" {
		endpoint = "https://api.telegram.org/bot" + d.Secret + "/sendMessage"
	}
	u, err := endpointURL(endpoint)
	if err != nil {
		return 0, "failed", false
	}
	title := "QuollCall " + m.Event + " · " + m.Product
	text := title
	if m.Subject != "" {
		text += "\n" + m.Subject
	}
	if m.Category != "" {
		text += "\n" + m.Category
	}
	if m.Value != "" {
		text += "\n" + m.Value
	}
	if m.Message != "" {
		text += "\n\n" + m.Message
	}
	if m.Reply != "" {
		text += "\nReply: " + m.Reply
	}
	if len(m.Context) > 0 {
		text += "\nContext: " + jsonText(m.Context)
	}
	link := "\n" + m.Dashboard

	headers := make(http.Header)
	headers.Set("Content-Type", "application/json")
	if d.Kind != "telegram" {
		headers.Set("Idempotency-Key", m.ID)
	}
	if d.Secret != "" && d.Kind != "telegram" {
		if d.Header != "" {
			headers.Set(d.Header, d.Secret)
		} else {
			headers.Set("Authorization", "Bearer "+d.Secret)
		}
	}
	var payload string
	switch d.Kind {
	case "webhook":
		payload = jsonText(m)
	case "ntfy":
		u = u.JoinPath(d.Topic)
		headers.Set("Content-Type", "text/plain; charset=utf-8")
		headers.Set("Title", "QuollCall "+m.Event)
		headers.Set("Click", m.Dashboard)
		payload = text + link
	case "mammoth":
		u = u.JoinPath("v1", "send")
		type mail struct {
			Inbox   string   `json:"inbox_id"`
			Sender  string   `json:"sender,omitempty"`
			To      []string `json:"to"`
			Subject string   `json:"subject"`
			Text    string   `json:"text"`
		}
		payload = jsonText(mail{d.InboxID, d.Sender, []string{d.Recipient}, title, text + link})
	case "telegram":
		const maxMessage = 4096
		var chat any = d.ChatID
		if id, err := strconv.ParseInt(d.ChatID, 10, 64); err == nil {
			chat = id
		}
		truncatedLink := []rune(link)
		truncatedLink = truncatedLink[:min(len(truncatedLink), maxMessage)]
		body := []rune(text)
		body = body[:min(len(body), maxMessage-len(truncatedLink))]
		payload = jsonText(map[string]any{"chat_id": chat, "text": string(body) + string(truncatedLink)})
	}
	req, err := http.NewRequestWithContext(n.ctx, "POST", u.String(), strings.NewReader(payload))
	if err != nil {
		return 0, "failed", false
	}
	req.Header = headers
	res, err := n.http.Do(req)
	if err != nil {
		// These transports cannot deduplicate an ambiguous POST.
		return 0, "unknown", !in(d.Kind, "ntfy", "telegram") && !errors.Is(err, context.Canceled)
	}
	defer res.Body.Close()
	code := res.StatusCode
	if d.Kind == "telegram" && code >= 200 && code < 300 {
		var result struct{ OK *bool }
		raw, err := io.ReadAll(io.LimitReader(res.Body, 65537))
		if err != nil || len(raw) > 65536 || decodeText(string(raw), &result) != nil || result.OK == nil {
			return code, "unknown", false
		}
		if *result.OK {
			return code, "accepted", false
		}
		return code, "failed", false
	}
	if d.Kind == "mammoth" && code == 200 {
		raw, err := io.ReadAll(io.LimitReader(res.Body, 65537))
		var result struct {
			Queued  bool `json:"queued"`
			Message struct {
				Status string `json:"status"`
			} `json:"message"`
		}
		if err != nil || len(raw) > 65536 || decodeText(string(raw), &result) != nil || result.Message.Status == "" {
			return code, "unknown", true
		}
		if result.Message.Status == "failed" {
			return code, "failed", false
		}
		if result.Queued || in(result.Message.Status, "pending", "sending", "sent") {
			return code, "accepted", false
		}
		return code, "unknown", false
	}
	io.Copy(io.Discard, io.LimitReader(res.Body, 8192))
	if d.Kind != "mammoth" && code >= 200 && code < 300 {
		return code, "accepted", false
	}
	return code, "failed", code == 429 || (code >= 500 && code <= 599) || (d.Kind == "mammoth" && code == 409)
}

func (h *Ingest) UseNotifier(n *Notifier) { h.notify = n.enqueue }
