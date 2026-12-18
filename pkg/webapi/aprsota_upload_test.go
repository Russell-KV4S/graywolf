package webapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chrissnell/graywolf/pkg/aprsota"
)

func TestAprsOtaUploadEndpoints(t *testing.T) {
	srv, _ := newTestServer(t)
	mux := http.NewServeMux()
	srv.RegisterRoutes(mux)
	svc, err := aprsota.NewService(aprsota.ServiceConfig{
		DB:      srv.store.DB(),
		OurCall: func() string { return "KV4S-7" },
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	srv.SetAprsOtaService(svc)

	do := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		mux.ServeHTTP(rec, req)
		return rec
	}

	if rec := do(http.MethodPost, "/api/aprsota/uploads/qrz", `{"band":"2m"}`); rec.Code != http.StatusPreconditionFailed {
		t.Errorf("upload without key = %d, want 412: %s", rec.Code, rec.Body)
	}
	if rec := do(http.MethodPost, "/api/aprsota/uploads/nope", `{}`); rec.Code != http.StatusNotFound {
		t.Errorf("unknown service = %d, want 404: %s", rec.Code, rec.Body)
	}
	rec := do(http.MethodPut, "/api/aprsota/uploads/config",
		`{"qrz_key":"SECRET-KEY","eqsl_user":"KV4S","eqsl_password":"SECRET-PASS"}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"has_qrz_key": true`) {
		t.Fatalf("save credentials = %d: %s", rec.Code, rec.Body)
	}
	for _, path := range []string{"/api/aprsota/config", "/api/aprsota/state"} {
		if got := do(http.MethodGet, path, "").Body.String() + rec.Body.String(); strings.Contains(got, "SECRET") {
			t.Errorf("%s leaked a credential: %s", path, got)
		}
	}
	if rec := do(http.MethodGet, "/api/aprsota/qsos", ""); !strings.Contains(rec.Body.String(), `"pending_uploads"`) {
		t.Errorf("qsos response lacks pending_uploads: %s", rec.Body)
	}
}
