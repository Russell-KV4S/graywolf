package webapi

import (
	"errors"
	"net/http"
	"strings"

	"github.com/chrissnell/graywolf/pkg/aprsfi"
	"github.com/chrissnell/graywolf/pkg/configstore"
	"github.com/chrissnell/graywolf/pkg/webapi/dto"
)

// registerAprsFi installs the aprs.fi message-backfill routes.
func (s *Server) registerAprsFi(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/aprsfi/config", s.getAprsFiConfig)
	mux.HandleFunc("PUT /api/aprsfi/config", s.updateAprsFiConfig)
	mux.HandleFunc("POST /api/aprsfi/test", s.testAprsFi)
	mux.HandleFunc("POST /api/aprsfi/fetch", s.fetchAprsFi)
}

// SetAprsFiService installs the aprs.fi message-backfill service.
func (s *Server) SetAprsFiService(svc *aprsfi.Service) { s.aprsFi = svc }

// getAprsFiConfig returns the backfill settings without the API key.
//
// @Summary  Get aprs.fi backfill settings
// @Tags     messages
// @ID       getAprsFiConfig
// @Produce  json
// @Success  200 {object} dto.AprsFiConfigResponse
// @Failure  500 {object} webtypes.ErrorResponse
// @Security CookieAuth
// @Router   /aprsfi/config [get]
func (s *Server) getAprsFiConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.store.GetAprsFiConfig(r.Context())
	if err != nil {
		s.internalError(w, r, "get aprs.fi config", err)
		return
	}
	writeJSON(w, http.StatusOK, aprsFiConfigResponse(cfg))
}

func aprsFiConfigResponse(c *configstore.AprsFiConfig) dto.AprsFiConfigResponse {
	return dto.AprsFiConfigResponse{
		Enabled:     c.Enabled,
		HasAPIKey:   c.APIKey != "",
		ExtraCalls:  c.ExtraCalls,
		LastFetchAt: c.LastFetchAt,
		LastError:   c.LastError,
	}
}

// updateAprsFiConfig saves the backfill settings.
//
// @Summary  Update aprs.fi backfill settings
// @Tags     messages
// @ID       updateAprsFiConfig
// @Accept   json
// @Produce  json
// @Param    body body     dto.AprsFiConfigRequest true "Settings"
// @Success  200  {object} dto.AprsFiConfigResponse
// @Failure  400  {object} webtypes.ErrorResponse
// @Failure  500  {object} webtypes.ErrorResponse
// @Security CookieAuth
// @Router   /aprsfi/config [put]
func (s *Server) updateAprsFiConfig(w http.ResponseWriter, r *http.Request) {
	req, err := decodeJSON[dto.AprsFiConfigRequest](r)
	if err != nil {
		badRequest(w, err.Error())
		return
	}
	cur, err := s.store.GetAprsFiConfig(r.Context())
	if err != nil {
		s.internalError(w, r, "read aprs.fi config", err)
		return
	}
	calls, err := aprsfi.ParseCalls(req.ExtraCalls)
	if err != nil {
		badRequest(w, err.Error())
		return
	}
	// The station call and its base call take two of the API's slots.
	if len(calls) > aprsfi.MaxRecipients-2 {
		badRequest(w, "at most 8 additional call signs are allowed")
		return
	}
	next := *cur
	next.Enabled = req.Enabled
	next.ExtraCalls = strings.Join(calls, ",")
	if req.ClearAPIKey {
		next.APIKey = ""
	} else if key := strings.TrimSpace(req.APIKey); key != "" {
		if len(key) > 128 {
			badRequest(w, "api_key is too long")
			return
		}
		next.APIKey = key
	}
	if next.Enabled && next.APIKey == "" {
		badRequest(w, "an API key is required to enable backfill")
		return
	}
	if err := s.store.UpsertAprsFiConfig(r.Context(), &next); err != nil {
		s.internalError(w, r, "save aprs.fi config", err)
		return
	}
	if s.aprsFi != nil {
		s.aprsFi.Reset()
	}
	saved, err := s.store.GetAprsFiConfig(r.Context())
	if err != nil {
		s.internalError(w, r, "reload aprs.fi config", err)
		return
	}
	writeJSON(w, http.StatusOK, aprsFiConfigResponse(saved))
}

// testAprsFi checks an API key without importing anything.
//
// @Summary  Test an aprs.fi API key
// @Tags     messages
// @ID       testAprsFi
// @Accept   json
// @Produce  json
// @Param    body body     dto.AprsFiTestRequest true "Key to test; empty uses the saved key"
// @Success  200  {object} dto.AprsFiTestResponse
// @Failure  400  {object} webtypes.ErrorResponse
// @Failure  502  {object} webtypes.ErrorResponse
// @Failure  503  {object} webtypes.ErrorResponse
// @Security CookieAuth
// @Router   /aprsfi/test [post]
func (s *Server) testAprsFi(w http.ResponseWriter, r *http.Request) {
	if s.aprsFi == nil {
		serviceUnavailableAprsFi(w)
		return
	}
	req, err := decodeJSON[dto.AprsFiTestRequest](r)
	if err != nil {
		badRequest(w, err.Error())
		return
	}
	found, err := s.aprsFi.Test(r.Context(), strings.TrimSpace(req.APIKey))
	if err != nil {
		writeAprsFiError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dto.AprsFiTestResponse{Found: found})
}

// fetchAprsFi backfills the inbox or one conversation.
//
// @Summary  Backfill messages from aprs.fi
// @Tags     messages
// @ID       fetchAprsFi
// @Accept   json
// @Produce  json
// @Param    body body     dto.AprsFiFetchRequest true "What to fetch"
// @Success  200  {object} dto.AprsFiFetchResponse
// @Failure  400  {object} webtypes.ErrorResponse
// @Failure  502  {object} webtypes.ErrorResponse
// @Failure  503  {object} webtypes.ErrorResponse
// @Security CookieAuth
// @Router   /aprsfi/fetch [post]
func (s *Server) fetchAprsFi(w http.ResponseWriter, r *http.Request) {
	if s.aprsFi == nil {
		serviceUnavailableAprsFi(w)
		return
	}
	req, err := decodeJSON[dto.AprsFiFetchRequest](r)
	if err != nil {
		badRequest(w, err.Error())
		return
	}
	res, err := s.aprsFi.Fetch(r.Context(), req.Peer, req.Force)
	if err != nil {
		writeAprsFiError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dto.AprsFiFetchResponse{Imported: res.Imported, Skipped: res.Skipped})
}

func serviceUnavailableAprsFi(w http.ResponseWriter) {
	writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "aprs.fi backfill is not available"})
}

func writeAprsFiError(w http.ResponseWriter, err error) {
	if errors.Is(err, aprsfi.ErrNotConfigured) {
		badRequest(w, err.Error())
		return
	}
	writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
}
