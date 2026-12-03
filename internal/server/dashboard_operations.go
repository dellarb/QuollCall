// SPDX-License-Identifier: AGPL-3.0-only

package server

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/dellarb/quollcall/protocol"
)

func newDestination() Destination { return Destination{Kind: "webhook", Events: []string{"feedback"}} }

func subscribed(events []string, kind string) bool {
	return slices.Contains(events, kind)
}

func (a *Admin) systemPage(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	view := dashboardView{Page: "system", Title: "System", SystemSection: r.PathValue("section")}
	var err error
	switch view.SystemSection {
	case "":
		view.Ops, err = a.store.operations(ctx)
		if a.notifier != nil {
			view.Ops.DroppedAlerts = a.notifier.dropped.Load()
		}
	case "connectors":
		view.Connectors, err = a.store.alertConnectors(ctx)
	case "defaults":
		view.Global, err = a.store.defaults(ctx)
	case "redirect":
		view.RedirectURL, err = a.store.redirectURL(ctx)
	default:
		return deny(http.StatusNotFound, "not_found")
	}
	if err != nil {
		return err
	}
	return a.html(w, r, view)
}

func (a *Admin) backupSettingsUpdate(w http.ResponseWriter, r *http.Request) error {
	interval, err := strconv.Atoi(r.PostForm.Get("interval"))
	if err != nil {
		return errInvalid
	}
	keep, err := strconv.Atoi(r.PostForm.Get("keep"))
	if err != nil {
		return errInvalid
	}
	if err := a.store.saveBackupSettings(r.Context(), BackupSettings{IntervalHours: interval, Keep: keep}); err != nil {
		return err
	}
	http.Redirect(w, r, "/system#backups", 303)
	return nil
}

func (a *Admin) destinationUpdate(w http.ResponseWriter, r *http.Request, p Product) error {
	ctx, form := r.Context(), r.PostForm
	id := r.PathValue("destination")
	if id != "" && !protocol.ID.MatchString(id) {
		return errInvalid
	}
	back := "/products/" + p.Slug + "/settings#notifications"
	if id != "" && form.Get("op") == "delete" {
		if err := a.store.deleteDestination(ctx, p.Slug, id); err != nil {
			return err
		}
		http.Redirect(w, r, back, 303)
		return nil
	}
	d := Destination{Product: p.Slug}
	if id != "" {
		var err error
		d, err = a.store.destination(ctx, p.Slug, id)
		if err != nil {
			return err
		}
	}
	readTransport(form, &d)
	readAlertPolicy(form).apply(&d)
	if err := a.store.saveDestination(ctx, d); err != nil {
		return err
	}
	http.Redirect(w, r, back, 303)
	return nil
}

func readTransport(form url.Values, d *Destination) {
	kind := form.Get("kind")
	if d.Kind != kind {
		d.URL, d.Secret = "", ""
	}
	d.Name, d.Kind = strings.TrimSpace(form.Get("name")), kind
	d.Topic, d.Header, d.ChatID = "", "", ""
	d.InboxID, d.Sender, d.Recipient = "", "", ""
	secretField := "secret"
	if kind == "telegram" {
		d.ChatID = strings.TrimSpace(form.Get("chat_id"))
		secretField = "bot_token"
	} else if raw := strings.TrimSpace(form.Get("url")); raw != "" {
		d.URL = raw
	}
	if raw := form.Get(secretField); raw != "" {
		d.Secret = raw
	} else if form.Get("clear_secret") == "1" && in(kind, "webhook", "ntfy") {
		d.Secret = ""
	}
	switch kind {
	case "webhook":
		d.Header = strings.TrimSpace(form.Get("header"))
	case "ntfy":
		d.Topic = strings.TrimSpace(form.Get("topic"))
	case "mammoth":
		d.InboxID = strings.TrimSpace(form.Get("inbox"))
		d.Sender = strings.TrimSpace(form.Get("sender"))
		d.Recipient = strings.TrimSpace(form.Get("recipient"))
	}
}

func readAlertPolicy(form url.Values) alertPolicy {
	return alertPolicy{
		Events: form["event"], IncludeMessage: form.Get("message") == "1",
		IncludeReply: form.Get("reply") == "1", IncludeContext: form.Get("context") == "1",
	}
}

func (a *Admin) alertConnectorUpdate(w http.ResponseWriter, r *http.Request) error {
	ctx, form := r.Context(), r.PostForm
	var d Destination
	if id := r.PathValue("connector"); id != "" {
		if !protocol.ID.MatchString(id) {
			return errInvalid
		}
		var err error
		d, err = a.store.alertConnector(ctx, id)
		if err != nil {
			return err
		}
	}
	if d.ID != "" && form.Get("op") == "delete" {
		err := a.store.deleteAlertConnector(ctx, d.ID)
		if errors.Is(err, errConnectorInUse) {
			return deny(http.StatusConflict, "Products still use this connector.")
		}
		if err != nil {
			return err
		}
	} else {
		readTransport(form, &d)
		if err := a.store.saveAlertConnector(ctx, d); err != nil {
			return err
		}
	}
	http.Redirect(w, r, "/system/connectors", 303)
	return nil
}

func (a *Admin) defaultAlertConnectorUpdate(w http.ResponseWriter, r *http.Request) error {
	id := r.PostForm.Get("connector")
	if id != "" && !protocol.ID.MatchString(id) {
		return errInvalid
	}
	err := a.store.setDefaultAlertConnector(r.Context(), id)
	if errors.Is(err, errConnectorInUse) {
		return deny(http.StatusConflict, "Products still use the system default connector.")
	}
	if err != nil {
		return err
	}
	http.Redirect(w, r, "/system/connectors", 303)
	return nil
}

func (a *Admin) productConnectorUpdate(w http.ResponseWriter, r *http.Request, p Product) error {
	rules := productAlertRules{Choices: make(map[string]string), alertPolicy: readAlertPolicy(r.PostForm)}
	for _, event := range alertEvents {
		choices := r.PostForm["connector_"+event.Kind]
		if len(choices) != 1 {
			return errInvalid
		}
		rules.Choices[event.Kind] = choices[0]
	}
	if err := a.store.saveProductAlertRules(r.Context(), p.Slug, rules); err != nil {
		return err
	}
	http.Redirect(w, r, "/products/"+p.Slug+"/settings#notifications", 303)
	return nil
}
