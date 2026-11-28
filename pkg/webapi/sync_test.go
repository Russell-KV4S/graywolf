package webapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	gwsync "github.com/chrissnell/graywolf/pkg/sync"
)

func TestSyncConfig_RedactsSecretsAndValidatesURL(t *testing.T) {
	srv, _ := newTestServer(t)
	srv.SetSyncEngine(gwsync.NewEngine(srv.store, nil, nil))

	mux := http.NewServeMux()
	srv.RegisterRoutes(mux)

	badBody := `{"enabled":true,"relay_url":"http://example.com/graywolf-sync","auth_token":"tok","passphrase":"pw"}`
	recBad := httptest.NewRecorder()
	mux.ServeHTTP(recBad, httptest.NewRequest(http.MethodPut, "/api/sync/config", bytes.NewBufferString(badBody)))
	if recBad.Code != http.StatusBadRequest {
		t.Fatalf("non-HTTPS remote relay got %d, want 400", recBad.Code)
	}

	goodBody := `{"enabled":true,"relay_url":"https://k2hzem17.duckdns.org/graywolf-sync/","auth_token":"secret-tok","passphrase":"secret-pw","device_name":"HomePC"}`
	recPut := httptest.NewRecorder()
	mux.ServeHTTP(recPut, httptest.NewRequest(http.MethodPut, "/api/sync/config", bytes.NewBufferString(goodBody)))
	if recPut.Code != http.StatusOK {
		t.Fatalf("PUT sync config got %d: %s", recPut.Code, recPut.Body.String())
	}

	recGet := httptest.NewRecorder()
	mux.ServeHTTP(recGet, httptest.NewRequest(http.MethodGet, "/api/sync/config", nil))
	if recGet.Code != http.StatusOK {
		t.Fatalf("GET sync config got %d", recGet.Code)
	}
	raw := recGet.Body.String()
	if bytes.Contains([]byte(raw), []byte("secret-tok")) || bytes.Contains([]byte(raw), []byte("secret-pw")) {
		t.Fatalf("secrets leaked in GET /api/sync/config response: %s", raw)
	}

	var dto syncConfigDTO
	if err := json.Unmarshal(recGet.Body.Bytes(), &dto); err != nil {
		t.Fatal(err)
	}
	if !dto.Enabled || !dto.HasToken || !dto.HasPassphrase || dto.RelayURL != "https://k2hzem17.duckdns.org/graywolf-sync" || dto.DeviceName != "HomePC" {
		t.Fatalf("unexpected sync DTO: %+v", dto)
	}
}
