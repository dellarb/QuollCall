// SPDX-License-Identifier: AGPL-3.0-only

package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"

	"github.com/dellarb/quollcall/protocol"
)

func parseJSON(w http.ResponseWriter, r *http.Request, out any) error {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 32<<10))
	if err != nil {
		return errInvalid
	}
	if _, err := protocol.Object(raw); err != nil {
		return errInvalid
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(out); err != nil {
		return errInvalid
	}
	return nil
}

func (a *Admin) apiRoutes() {
	const base = "/api/v1/admin"
	const product = "/products/{product}"
	api := func(pattern string, f func(http.ResponseWriter, *http.Request) error) {
		a.apiMux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if err := f(w, r); err != nil {
				adminError(w, err, true)
			}
		})
	}
	api("GET "+base+"/products", func(w http.ResponseWriter, r *http.Request) error {
		rows, err := a.store.products(r.Context())
		return jsonResult(w, rows, err)
	})
	api("POST "+base+"/products", func(w http.ResponseWriter, r *http.Request) error {
		var p Product
		if err := parseJSON(w, r, &p); err != nil {
			return err
		}
		if err := a.store.saveProduct(r.Context(), p, true); err != nil {
			return err
		}
		respond(w, 201, p)
		return nil
	})
	api("GET "+base+"/settings", func(w http.ResponseWriter, r *http.Request) error {
		settings, err := a.store.defaults(r.Context())
		return jsonResult(w, settings, err)
	})
	api("PUT "+base+"/settings", func(w http.ResponseWriter, r *http.Request) error {
		var settings Settings
		if err := parseJSON(w, r, &settings); err != nil {
			return err
		}
		return mutation(w, a.store.saveDefaults(r.Context(), settings))
	})
	item := func(method, route string, f func(http.ResponseWriter, *http.Request, Product) error) {
		api(method+" "+base+product+route, func(w http.ResponseWriter, r *http.Request) error {
			p, err := a.store.product(r.Context(), r.PathValue("product"))
			if err != nil {
				return err
			}
			return f(w, r, p)
		})
	}
	item("GET", "", func(w http.ResponseWriter, r *http.Request, p Product) error {
		settings, err := effective(r.Context(), a.store.db, p.Settings)
		return jsonResult(w, struct {
			Product
			Effective Settings `json:"effective_settings"`
		}{p, settings}, err)
	})
	item("PUT", "", func(w http.ResponseWriter, r *http.Request, p Product) error {
		var edited Product
		if err := parseJSON(w, r, &edited); err != nil {
			return err
		}
		if edited.Slug != "" && edited.Slug != p.Slug {
			return errInvalid
		}
		edited.Slug = p.Slug
		return mutation(w, a.store.saveProduct(r.Context(), edited, false))
	})
	item("GET", "/overview", func(w http.ResponseWriter, r *http.Request, p Product) error {
		window, err := parseWindow(r.URL.Query(), a.store.now())
		if err != nil {
			return err
		}
		settings, err := effective(r.Context(), a.store.db, p.Settings)
		if err != nil {
			return err
		}
		row, err := a.store.overview(r.Context(), p.Slug, window, settings)
		return jsonResult(w, row, err)
	})
	item("GET", "/environments", func(w http.ResponseWriter, r *http.Request, p Product) error {
		rows, err := a.store.labels(r.Context(), p.Slug)
		return jsonResult(w, rows, err)
	})
	item("GET", "/installations", func(w http.ResponseWriter, r *http.Request, p Product) error {
		page, err := parsePage(r.URL.Query())
		env := r.URL.Query().Get("environment")
		if err != nil || (env != "" && !protocol.Label.MatchString(env)) {
			return errInvalid
		}
		rows, err := a.store.installations(r.Context(), p.Slug, env, page)
		return jsonResult(w, rows, err)
	})
	item("GET", "/installations/{fingerprint}", func(w http.ResponseWriter, r *http.Request, p Product) error {
		row, err := a.store.installation(r.Context(), p.Slug, r.PathValue("fingerprint"))
		return jsonResult(w, row, err)
	})
	item("GET", "/installations/{fingerprint}/history", func(w http.ResponseWriter, r *http.Request, p Product) error {
		page, err := parsePage(r.URL.Query())
		if err != nil || !validFingerprint(r.PathValue("fingerprint")) {
			return errInvalid
		}
		rows, err := a.store.history(r.Context(), p.Slug, r.PathValue("fingerprint"), page)
		return jsonResult(w, rows, err)
	})
	item("PATCH", "/installations/{fingerprint}", func(w http.ResponseWriter, r *http.Request, p Product) error {
		var edit InstallationEdit
		if err := parseJSON(w, r, &edit); err != nil {
			return err
		}
		return mutation(w, a.store.editInstallation(r.Context(), p.Slug, r.PathValue("fingerprint"), edit))
	})
	item("DELETE", "/installations/{fingerprint}", func(w http.ResponseWriter, r *http.Request, p Product) error {
		return mutation(w, a.store.deleteInstallation(r.Context(), p.Slug, r.PathValue("fingerprint")))
	})
	item("GET", "/metrics", func(w http.ResponseWriter, r *http.Request, p Product) error {
		rows, err := a.store.metrics(r.Context(), p.Slug)
		return jsonResult(w, rows, err)
	})
	item("GET", "/metrics/{metric}", func(w http.ResponseWriter, r *http.Request, p Product) error {
		page, err := parsePage(r.URL.Query())
		if err != nil {
			return err
		}
		window, err := parseWindow(r.URL.Query(), a.store.now())
		if err != nil {
			return err
		}
		m, err := a.store.metric(r.Context(), p.Slug, r.PathValue("metric"))
		if err != nil {
			return err
		}
		report, err := a.store.metricReport(r.Context(), p.Slug, window, nil, m, page)
		return jsonResult(w, report, err)
	})
	item("PUT", "/metrics/{metric}", func(w http.ResponseWriter, r *http.Request, p Product) error {
		var m Metric
		if err := parseJSON(w, r, &m); err != nil {
			return err
		}
		if m.Name != "" && m.Name != r.PathValue("metric") {
			return errInvalid
		}
		m.Name = r.PathValue("metric")
		return mutation(w, a.store.saveMetric(r.Context(), p.Slug, m))
	})
	item("GET", "/errors", func(w http.ResponseWriter, r *http.Request, p Product) error {
		window, err := parseWindow(r.URL.Query(), a.store.now())
		if err != nil {
			return err
		}
		code := r.URL.Query().Get("code")
		if code != "" && !protocol.Name.MatchString(code) {
			return errInvalid
		}
		rows, err := a.store.errorsReport(r.Context(), p.Slug, window, code)
		return jsonResult(w, rows, err)
	})
	item("GET", "/feedback", func(w http.ResponseWriter, r *http.Request, p Product) error {
		page, err := parsePage(r.URL.Query())
		if err != nil {
			return err
		}
		f, err := feedbackFilter(r.URL.Query())
		if err != nil {
			return err
		}
		rows, err := a.store.feedback(r.Context(), p.Slug, f, page)
		return jsonResult(w, rows, err)
	})
	item("GET", "/feedback/{id}", func(w http.ResponseWriter, r *http.Request, p Product) error {
		id, err := parseID(r.PathValue("id"))
		if err != nil {
			return err
		}
		row, err := a.store.feedbackItem(r.Context(), p.Slug, id)
		return jsonResult(w, row, err)
	})
	item("PATCH", "/feedback/{id}", func(w http.ResponseWriter, r *http.Request, p Product) error {
		id, err := parseID(r.PathValue("id"))
		if err != nil {
			return err
		}
		var edit FeedbackEdit
		if err := parseJSON(w, r, &edit); err != nil {
			return err
		}
		return mutation(w, a.store.editFeedback(r.Context(), p.Slug, id, edit))
	})
	item("DELETE", "/feedback/{id}", func(w http.ResponseWriter, r *http.Request, p Product) error {
		id, err := parseID(r.PathValue("id"))
		if err != nil {
			return err
		}
		return mutation(w, a.store.deleteFeedback(r.Context(), p.Slug, id))
	})
}

func jsonResult(w http.ResponseWriter, value any, err error) error {
	if err == nil {
		respond(w, 200, value)
	}
	return err
}

func mutation(w http.ResponseWriter, err error) error {
	if err == nil {
		w.WriteHeader(204)
	}
	return err
}
