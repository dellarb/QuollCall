// SPDX-License-Identifier: AGPL-3.0-only

package server

import (
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/dellarb/quollcall/protocol"
)

func newDestination() Destination { return Destination{Kind: "webhook", Events: []string{"feedback"}} }

func subscribed(d Destination, kind string) bool {
	return slices.Contains(d.Events, kind)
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
	d.Name, d.Kind = strings.TrimSpace(form.Get("name")), form.Get("kind")
	if raw := strings.TrimSpace(form.Get("url")); raw != "" {
		d.URL = raw
	}
	if raw := form.Get("secret"); raw != "" {
		d.Secret = raw
	} else if form.Get("clear_secret") == "1" {
		d.Secret = ""
	}
	d.Topic, d.Header = strings.TrimSpace(form.Get("topic")), strings.TrimSpace(form.Get("header"))
	d.InboxID, d.Sender, d.Recipient = strings.TrimSpace(form.Get("inbox")), strings.TrimSpace(form.Get("sender")), strings.TrimSpace(form.Get("recipient"))
	d.Events = form["event"]
	d.IncludeMessage, d.IncludeReply, d.IncludeContext = form.Get("message") == "1", form.Get("reply") == "1", form.Get("context") == "1"
	if err := a.store.saveDestination(ctx, d); err != nil {
		return err
	}
	http.Redirect(w, r, back, 303)
	return nil
}
