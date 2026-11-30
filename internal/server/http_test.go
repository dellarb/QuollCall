// SPDX-License-Identifier: AGPL-3.0-only

package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSeparateListeners(t *testing.T) {
	beginParallel(t)
	public := Public(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(201) })
	private := Private(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	for _, path := range []string{"/", "/api/v1/admin/products", "/assets/style.css", "/%61pi/v1/admin/products", "//api/v1/admin/products"} {
		r := httptest.NewRequest("POST", "http://private.example"+path, nil)
		w := httptest.NewRecorder()
		public.ServeHTTP(w, r)
		if w.Code < 300 {
			t.Fatalf("public listener exposed %s: %d", path, w.Code)
		}
	}
	w := httptest.NewRecorder()
	private.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/admin/products", nil))
	if w.Code != 204 {
		t.Fatalf("private handler status %d", w.Code)
	}
}
