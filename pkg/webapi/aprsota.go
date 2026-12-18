package webapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/chrissnell/graywolf/pkg/aprsota"
	"github.com/chrissnell/graywolf/pkg/messages"
	"github.com/chrissnell/graywolf/pkg/webapi/dto"
	"github.com/chrissnell/graywolf/pkg/webtypes"
)

// AprsOtaService is the narrow surface webapi consumes from *aprsota.Service.
type AprsOtaService interface {
	Snapshot(ctx context.Context) (*aprsota.Snapshot, error)
	SendCommand(ctx context.Context, req aprsota.SendCommandRequest) (*aprsota.FeedEntry, error)
	SendConfirmingBeacon(ctx context.Context, beaconID uint32) error
	MarkRead(ctx context.Context) error
	ListQSOs(ctx context.Context) ([]aprsota.QSOEntry, aprsota.Stats, error)
	ExportADIF(ctx context.Context, band, version string) (string, error)
	GetConfig(ctx context.Context) (aprsota.ConfigView, error)
	UpdateConfig(ctx context.Context, req aprsota.UpdateConfigRequest) (aprsota.ConfigView, error)
	PendingUploads(ctx context.Context) (map[string]int, error)
	TestUploadLogin(ctx context.Context, service string, req aprsota.UploadCredentialsRequest, version string) (*aprsota.LoginCheck, error)
	UpdateMessages(ctx context.Context, req aprsota.UpdateMessagesRequest) (aprsota.ConfigView, error)
	UpdateUploadCredentials(ctx context.Context, req aprsota.UploadCredentialsRequest) (aprsota.ConfigView, error)
	UploadLog(ctx context.Context, service, band, version string) (*aprsota.UploadResult, error)
	ValidateToken(ctx context.Context, tokenOverride string) (*aprsota.ClientInfo, error)
	RefreshNow(ctx context.Context) (*aprsota.Snapshot, error)
	ListPlans(ctx context.Context, page, perPage int) (*aprsota.PlanPage, error)
	ListRecentOps(ctx context.Context, page, perPage int) (*aprsota.OpPage, error)
	GetOperator(ctx context.Context, callsign string) (*aprsota.OperatorProfile, error)
	GetOperatorScoreboard(ctx context.Context, callsign string) (*aprsota.Scoreboard, error)
	GetOperatorOp(ctx context.Context, callsign string, number int) (*aprsota.OpDetail, error)
}

// SetAprsOtaService installs the APRS OTA service. Handlers return 503 until set.
func (s *Server) SetAprsOtaService(svc AprsOtaService) { s.aprsOta = svc }

// ownedByAprsOta reports whether a message thread belongs to the APRS OTA
// screen. While that service is wired, the OTA bot conversation is left out of
// the Messages inbox (list, rollup and event stream) so bot replies do not
// raise unread badges or notifications; the Bot Console shows them instead.
// The rows stay in the messages table for ack and retry handling, and an
// explicit thread or peer query still returns them.
func (s *Server) ownedByAprsOta(threadKind, threadKey string) bool {
	return s.aprsOta != nil && threadKind == messages.ThreadKindDM && aprsota.IsBot(threadKey)
}

func (s *Server) requireAprsOta(w http.ResponseWriter) (AprsOtaService, bool) {
	if s.aprsOta == nil {
		serviceUnavailable(w, "aprs-ota service not configured")
		return nil, false
	}
	return s.aprsOta, true
}

func (s *Server) registerAprsOta(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/aprsota/state", s.getAprsOtaState)
	mux.HandleFunc("POST /api/aprsota/command", s.sendAprsOtaCommand)
	mux.HandleFunc("POST /api/aprsota/beacon", s.sendAprsOtaBeacon)
	mux.HandleFunc("POST /api/aprsota/read", s.markAprsOtaRead)
	mux.HandleFunc("GET /api/aprsota/qsos", s.listAprsOtaQSOs)
	mux.HandleFunc("GET /api/aprsota/qsos/adif", s.exportAprsOtaADIF)
	mux.HandleFunc("GET /api/aprsota/config", s.getAprsOtaConfig)
	mux.HandleFunc("PUT /api/aprsota/config", s.updateAprsOtaConfig)
	mux.HandleFunc("PUT /api/aprsota/messages", s.updateAprsOtaMessages)
	mux.HandleFunc("PUT /api/aprsota/uploads/config", s.updateAprsOtaUploadCredentials)
	mux.HandleFunc("POST /api/aprsota/uploads/{service}", s.uploadAprsOtaLog)
	mux.HandleFunc("POST /api/aprsota/uploads/{service}/test", s.testAprsOtaUploadLogin)
	mux.HandleFunc("POST /api/aprsota/api/validate", s.validateAprsOtaToken)
	mux.HandleFunc("POST /api/aprsota/api/refresh", s.refreshAprsOtaNow)
	mux.HandleFunc("GET /api/aprsota/api/plans", s.listAprsOtaPlans)
	mux.HandleFunc("GET /api/aprsota/api/recent", s.listAprsOtaRecentOps)
	mux.HandleFunc("GET /api/aprsota/api/operators/{callsign}", s.getAprsOtaOperator)
	mux.HandleFunc("GET /api/aprsota/api/operators/{callsign}/scoreboard", s.getAprsOtaOperatorScoreboard)
	mux.HandleFunc("GET /api/aprsota/api/operators/{callsign}/ops/{number}", s.getAprsOtaOpDetail)
}

func writeAprsOtaAPIError(w http.ResponseWriter, r *http.Request, s *Server, action string, err error) {
	if errors.Is(err, aprsota.ErrNoToken) {
		writeJSON(w, http.StatusPreconditionFailed, webtypes.ErrorResponse{Error: err.Error()})
		return
	}
	var apiErr *aprsota.APIError
	if errors.As(err, &apiErr) {
		status := apiErr.StatusCode
		if status < 400 || status >= 600 {
			status = http.StatusBadGateway
		}
		writeJSON(w, status, webtypes.ErrorResponse{Error: apiErr.Error()})
		return
	}
	s.internalError(w, r, action, err)
}

// getAprsOtaState returns the current APRS OTA session snapshot.
//
// @Summary  Get APRS OTA state
// @Tags     aprs-ota
// @ID       getAprsOtaState
// @Produce  json
// @Success  200 {object} aprsota.Snapshot
// @Failure  500 {object} webtypes.ErrorResponse
// @Failure  503 {object} webtypes.ErrorResponse
// @Security CookieAuth
// @Router   /aprsota/state [get]
func (s *Server) getAprsOtaState(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.requireAprsOta(w)
	if !ok {
		return
	}
	snap, err := svc.Snapshot(r.Context())
	if err != nil {
		s.internalError(w, r, "get aprsota state", err)
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

// sendAprsOtaCommand sends a bot command to OTA over APRS.
//
// @Summary  Send APRS OTA bot command
// @Tags     aprs-ota
// @ID       sendAprsOtaCommand
// @Accept   json
// @Produce  json
// @Param    body body dto.AprsOtaCommandRequest true "Bot command"
// @Success  202 {object} aprsota.FeedEntry
// @Failure  400 {object} webtypes.ErrorResponse
// @Failure  429 {object} webtypes.ErrorResponse
// @Failure  500 {object} webtypes.ErrorResponse
// @Failure  503 {object} webtypes.ErrorResponse
// @Security CookieAuth
// @Router   /aprsota/command [post]
func (s *Server) sendAprsOtaCommand(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.requireAprsOta(w)
	if !ok {
		return
	}
	req, err := decodeJSON[dto.AprsOtaCommandRequest](r)
	if err != nil {
		badRequest(w, err.Error())
		return
	}
	entry, err := svc.SendCommand(r.Context(), aprsota.SendCommandRequest{
		Text: req.Text,
		Via:  req.Via,
	})
	if err != nil {
		var rlErr *aprsota.RateLimitError
		if errors.As(err, &rlErr) {
			writeJSON(w, http.StatusTooManyRequests, webtypes.ErrorResponse{Error: rlErr.Error()})
			return
		}
		badRequest(w, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, entry)
}

// sendAprsOtaBeacon triggers a confirming position beacon for HOST or CHASE.
//
// @Summary  Send confirming position beacon
// @Tags     aprs-ota
// @ID       sendAprsOtaBeacon
// @Accept   json
// @Produce  json
// @Param    body body dto.AprsOtaBeaconRequest false "Optional beacon ID override"
// @Success  200 {object} dto.BeaconSendResponse
// @Failure  400 {object} webtypes.ErrorResponse
// @Failure  500 {object} webtypes.ErrorResponse
// @Failure  503 {object} webtypes.ErrorResponse
// @Security CookieAuth
// @Router   /aprsota/beacon [post]
func (s *Server) sendAprsOtaBeacon(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.requireAprsOta(w)
	if !ok {
		return
	}
	var req dto.AprsOtaBeaconRequest
	if r.ContentLength > 0 {
		decoded, err := decodeJSON[dto.AprsOtaBeaconRequest](r)
		if err != nil {
			badRequest(w, err.Error())
			return
		}
		req = decoded
	}
	if err := svc.SendConfirmingBeacon(r.Context(), req.BeaconID); err != nil {
		badRequest(w, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, dto.BeaconSendResponse{Status: "sent"})
}

// markAprsOtaRead marks all inbound OTA bot messages as read.
//
// @Summary  Mark APRS OTA feed read
// @Tags     aprs-ota
// @ID       markAprsOtaRead
// @Success  204 "No Content"
// @Failure  500 {object} webtypes.ErrorResponse
// @Failure  503 {object} webtypes.ErrorResponse
// @Security CookieAuth
// @Router   /aprsota/read [post]
func (s *Server) markAprsOtaRead(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.requireAprsOta(w)
	if !ok {
		return
	}
	if err := svc.MarkRead(r.Context()); err != nil {
		s.internalError(w, r, "mark aprsota read", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// listAprsOtaQSOs returns locally logged APRS OTA QSOs and stats.
//
// @Summary  List APRS OTA QSOs
// @Tags     aprs-ota
// @ID       listAprsOtaQSOs
// @Produce  json
// @Success  200 {object} dto.AprsOtaQSOsResponse
// @Failure  500 {object} webtypes.ErrorResponse
// @Failure  503 {object} webtypes.ErrorResponse
// @Security CookieAuth
// @Router   /aprsota/qsos [get]
func (s *Server) listAprsOtaQSOs(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.requireAprsOta(w)
	if !ok {
		return
	}
	qsos, stats, err := svc.ListQSOs(r.Context())
	if err != nil {
		s.internalError(w, r, "list aprsota qsos", err)
		return
	}
	pending, err := svc.PendingUploads(r.Context())
	if err != nil {
		s.internalError(w, r, "count pending aprsota uploads", err)
		return
	}
	writeJSON(w, http.StatusOK, dto.AprsOtaQSOsResponse{
		QSOs:           qsos,
		Stats:          stats,
		PendingUploads: pending,
	})
}

// exportAprsOtaADIF exports the local APRS OTA QSO logbook as ADIF 3.1.4.
//
// @Summary  Export APRS OTA QSOs as ADIF
// @Tags     aprs-ota
// @ID       exportAprsOtaADIF
// @Produce  text/plain
// @Param    band query string false "Optional band (e.g. 2m)"
// @Success  200 {string} string
// @Failure  500 {object} webtypes.ErrorResponse
// @Failure  503 {object} webtypes.ErrorResponse
// @Security CookieAuth
// @Router   /aprsota/qsos/adif [get]
func (s *Server) exportAprsOtaADIF(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.requireAprsOta(w)
	if !ok {
		return
	}
	band := strings.TrimSpace(r.URL.Query().Get("band"))
	adif, err := svc.ExportADIF(r.Context(), band, s.version)
	if err != nil {
		s.internalError(w, r, "export aprsota adif", err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=us-ascii")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="aprsota_log.adi"`))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(adif))
}

// getAprsOtaConfig returns the redacted APRS OTA configuration.
//
// @Summary  Get APRS OTA configuration
// @Tags     aprs-ota
// @ID       getAprsOtaConfig
// @Produce  json
// @Success  200 {object} aprsota.ConfigView
// @Failure  500 {object} webtypes.ErrorResponse
// @Failure  503 {object} webtypes.ErrorResponse
// @Security CookieAuth
// @Router   /aprsota/config [get]
func (s *Server) getAprsOtaConfig(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.requireAprsOta(w)
	if !ok {
		return
	}
	cfg, err := svc.GetConfig(r.Context())
	if err != nil {
		s.internalError(w, r, "get aprsota config", err)
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

// updateAprsOtaConfig updates APRS OTA preferences and optional API token.
//
// @Summary  Update APRS OTA configuration
// @Tags     aprs-ota
// @ID       updateAprsOtaConfig
// @Accept   json
// @Produce  json
// @Param    body body dto.AprsOtaConfigRequest true "Configuration update"
// @Success  200 {object} aprsota.ConfigView
// @Failure  400 {object} webtypes.ErrorResponse
// @Failure  500 {object} webtypes.ErrorResponse
// @Failure  503 {object} webtypes.ErrorResponse
// @Security CookieAuth
// @Router   /aprsota/config [put]
func (s *Server) updateAprsOtaConfig(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.requireAprsOta(w)
	if !ok {
		return
	}
	req, err := decodeJSON[dto.AprsOtaConfigRequest](r)
	if err != nil {
		badRequest(w, err.Error())
		return
	}
	cfg, err := svc.UpdateConfig(r.Context(), aprsota.UpdateConfigRequest{
		APIToken:   req.APIToken,
		ClearToken: req.ClearToken,
		APIBaseURL: req.APIBaseURL,
		DefaultVia: req.DefaultVia,
		AutoBeacon: req.AutoBeacon,
		BeaconID:   req.BeaconID,
	})
	if err != nil {
		badRequest(w, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

// updateAprsOtaMessages stores the one-click Chase and QSL messages.
//
// @Summary  Update APRS OTA one-click messages
// @Tags     aprs-ota
// @ID       updateAprsOtaMessages
// @Accept   json
// @Produce  json
// @Param    body body dto.AprsOtaMessagesRequest true "Messages"
// @Success  200 {object} aprsota.ConfigView
// @Failure  400 {object} webtypes.ErrorResponse
// @Failure  503 {object} webtypes.ErrorResponse
// @Security CookieAuth
// @Router   /aprsota/messages [put]
func (s *Server) updateAprsOtaMessages(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.requireAprsOta(w)
	if !ok {
		return
	}
	req, err := decodeJSON[dto.AprsOtaMessagesRequest](r)
	if err != nil {
		badRequest(w, err.Error())
		return
	}
	cfg, err := svc.UpdateMessages(r.Context(), aprsota.UpdateMessagesRequest{
		ChaseMessage: req.ChaseMessage,
		QSLMessage:   req.QSLMessage,
	})
	if err != nil {
		badRequest(w, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

func writeAprsOtaUploadError(w http.ResponseWriter, r *http.Request, s *Server, action string, err error) {
	status := 0
	switch {
	case errors.Is(err, aprsota.ErrUnknownService):
		status = http.StatusNotFound
	case errors.Is(err, aprsota.ErrUploadNotConfigured):
		status = http.StatusPreconditionFailed
	case errors.Is(err, aprsota.ErrUploadBusy):
		status = http.StatusConflict
	default:
		s.internalError(w, r, action, err)
		return
	}
	writeJSON(w, status, webtypes.ErrorResponse{Error: err.Error()})
}

// updateAprsOtaUploadCredentials stores the QRZ and eQSL credentials.
//
// @Summary  Update APRS OTA logbook upload credentials
// @Tags     aprs-ota
// @ID       updateAprsOtaUploadCredentials
// @Accept   json
// @Produce  json
// @Param    body body dto.AprsOtaUploadCredentialsRequest true "Credentials"
// @Success  200 {object} aprsota.ConfigView
// @Failure  400 {object} webtypes.ErrorResponse
// @Failure  409 {object} webtypes.ErrorResponse
// @Failure  500 {object} webtypes.ErrorResponse
// @Failure  503 {object} webtypes.ErrorResponse
// @Security CookieAuth
// @Router   /aprsota/uploads/config [put]
func (s *Server) updateAprsOtaUploadCredentials(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.requireAprsOta(w)
	if !ok {
		return
	}
	req, err := decodeJSON[dto.AprsOtaUploadCredentialsRequest](r)
	if err != nil {
		badRequest(w, err.Error())
		return
	}
	cfg, err := svc.UpdateUploadCredentials(r.Context(), aprsota.UploadCredentialsRequest{
		QRZKey:       req.QRZKey,
		ClearQRZ:     req.ClearQRZ,
		EQSLUser:     req.EQSLUser,
		EQSLPassword: req.EQSLPassword,
		ClearEQSL:    req.ClearEQSL,
	})
	if err != nil {
		writeAprsOtaUploadError(w, r, s, "update aprsota upload credentials", err)
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

// uploadAprsOtaLog sends the QSOs a logbook service has not accepted yet.
//
// @Summary  Upload the APRS OTA logbook to QRZ or eQSL
// @Tags     aprs-ota
// @ID       uploadAprsOtaLog
// @Accept   json
// @Produce  json
// @Param    service path string true "qrz or eqsl"
// @Param    body body dto.AprsOtaUploadRequest true "Upload options"
// @Success  200 {object} aprsota.UploadResult
// @Failure  400 {object} webtypes.ErrorResponse
// @Failure  404 {object} webtypes.ErrorResponse
// @Failure  409 {object} webtypes.ErrorResponse
// @Failure  412 {object} webtypes.ErrorResponse
// @Failure  500 {object} webtypes.ErrorResponse
// @Failure  503 {object} webtypes.ErrorResponse
// @Security CookieAuth
// @Router   /aprsota/uploads/{service} [post]
func (s *Server) uploadAprsOtaLog(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.requireAprsOta(w)
	if !ok {
		return
	}
	req, err := decodeJSON[dto.AprsOtaUploadRequest](r)
	if err != nil {
		badRequest(w, err.Error())
		return
	}
	res, err := svc.UploadLog(r.Context(), r.PathValue("service"), strings.TrimSpace(req.Band), s.version)
	if err != nil {
		writeAprsOtaUploadError(w, r, s, "upload aprsota log", err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// testAprsOtaUploadLogin checks QRZ or eQSL credentials without uploading.
//
// @Summary  Test APRS OTA logbook upload credentials
// @Tags     aprs-ota
// @ID       testAprsOtaUploadLogin
// @Accept   json
// @Produce  json
// @Param    service path string true "qrz or eqsl"
// @Param    body body dto.AprsOtaUploadCredentialsRequest true "Unsaved credentials; blank fields use the stored ones"
// @Success  200 {object} aprsota.LoginCheck
// @Failure  400 {object} webtypes.ErrorResponse
// @Failure  404 {object} webtypes.ErrorResponse
// @Failure  412 {object} webtypes.ErrorResponse
// @Failure  500 {object} webtypes.ErrorResponse
// @Failure  503 {object} webtypes.ErrorResponse
// @Security CookieAuth
// @Router   /aprsota/uploads/{service}/test [post]
func (s *Server) testAprsOtaUploadLogin(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.requireAprsOta(w)
	if !ok {
		return
	}
	req, err := decodeJSON[dto.AprsOtaUploadCredentialsRequest](r)
	if err != nil {
		badRequest(w, err.Error())
		return
	}
	res, err := svc.TestUploadLogin(r.Context(), r.PathValue("service"), aprsota.UploadCredentialsRequest{
		QRZKey:       req.QRZKey,
		EQSLUser:     req.EQSLUser,
		EQSLPassword: req.EQSLPassword,
	}, s.version)
	if err != nil {
		writeAprsOtaUploadError(w, r, s, "test aprsota upload login", err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// validateAprsOtaToken verifies an aprsota.org API token against GET /api/v1/client.
//
// @Summary  Validate aprsota.org API token
// @Tags     aprs-ota
// @ID       validateAprsOtaToken
// @Accept   json
// @Produce  json
// @Param    body body dto.AprsOtaValidateTokenRequest false "Optional token override"
// @Success  200 {object} aprsota.ClientInfo
// @Failure  400 {object} webtypes.ErrorResponse
// @Failure  401 {object} webtypes.ErrorResponse
// @Failure  412 {object} webtypes.ErrorResponse
// @Failure  500 {object} webtypes.ErrorResponse
// @Failure  503 {object} webtypes.ErrorResponse
// @Security CookieAuth
// @Router   /aprsota/api/validate [post]
func (s *Server) validateAprsOtaToken(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.requireAprsOta(w)
	if !ok {
		return
	}
	var req dto.AprsOtaValidateTokenRequest
	if r.ContentLength > 0 {
		decoded, err := decodeJSON[dto.AprsOtaValidateTokenRequest](r)
		if err != nil {
			badRequest(w, err.Error())
			return
		}
		req = decoded
	}
	info, err := svc.ValidateToken(r.Context(), req.APIToken)
	if err != nil {
		writeAprsOtaAPIError(w, r, s, "validate aprsota token", err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

// refreshAprsOtaNow polls /api/v1/now and returns the updated Snapshot.
//
// @Summary  Refresh live ops from aprsota.org HTTP API
// @Tags     aprs-ota
// @ID       refreshAprsOtaNow
// @Produce  json
// @Success  200 {object} aprsota.Snapshot
// @Failure  401 {object} webtypes.ErrorResponse
// @Failure  412 {object} webtypes.ErrorResponse
// @Failure  429 {object} webtypes.ErrorResponse
// @Failure  500 {object} webtypes.ErrorResponse
// @Failure  503 {object} webtypes.ErrorResponse
// @Security CookieAuth
// @Router   /aprsota/api/refresh [post]
func (s *Server) refreshAprsOtaNow(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.requireAprsOta(w)
	if !ok {
		return
	}
	snap, err := svc.RefreshNow(r.Context())
	if err != nil {
		writeAprsOtaAPIError(w, r, s, "refresh aprsota now", err)
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func parsePageParams(r *http.Request) (int, int) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	perPage, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
	return page, perPage
}

// listAprsOtaPlans returns upcoming planned ops from aprsota.org.
//
// @Summary  List upcoming planned APRS OTA ops
// @Tags     aprs-ota
// @ID       listAprsOtaPlans
// @Produce  json
// @Param    page     query int false "Page number"
// @Param    per_page query int false "Items per page"
// @Success  200 {object} aprsota.PlanPage
// @Failure  412 {object} webtypes.ErrorResponse
// @Failure  500 {object} webtypes.ErrorResponse
// @Failure  503 {object} webtypes.ErrorResponse
// @Security CookieAuth
// @Router   /aprsota/api/plans [get]
func (s *Server) listAprsOtaPlans(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.requireAprsOta(w)
	if !ok {
		return
	}
	page, perPage := parsePageParams(r)
	out, err := svc.ListPlans(r.Context(), page, perPage)
	if err != nil {
		writeAprsOtaAPIError(w, r, s, "list aprsota plans", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// listAprsOtaRecentOps returns recently ended ops from aprsota.org.
//
// @Summary  List recently completed APRS OTA ops
// @Tags     aprs-ota
// @ID       listAprsOtaRecentOps
// @Produce  json
// @Param    page     query int false "Page number"
// @Param    per_page query int false "Items per page"
// @Success  200 {object} aprsota.OpPage
// @Failure  412 {object} webtypes.ErrorResponse
// @Failure  500 {object} webtypes.ErrorResponse
// @Failure  503 {object} webtypes.ErrorResponse
// @Security CookieAuth
// @Router   /aprsota/api/recent [get]
func (s *Server) listAprsOtaRecentOps(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.requireAprsOta(w)
	if !ok {
		return
	}
	page, perPage := parsePageParams(r)
	out, err := svc.ListRecentOps(r.Context(), page, perPage)
	if err != nil {
		writeAprsOtaAPIError(w, r, s, "list aprsota recent ops", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// getAprsOtaOperator returns an operator's profile from aprsota.org.
//
// @Summary  Get APRS OTA operator profile
// @Tags     aprs-ota
// @ID       getAprsOtaOperator
// @Produce  json
// @Param    callsign path string true "Operator callsign"
// @Success  200 {object} aprsota.OperatorProfile
// @Failure  404 {object} webtypes.ErrorResponse
// @Failure  412 {object} webtypes.ErrorResponse
// @Failure  500 {object} webtypes.ErrorResponse
// @Failure  503 {object} webtypes.ErrorResponse
// @Security CookieAuth
// @Router   /aprsota/api/operators/{callsign} [get]
func (s *Server) getAprsOtaOperator(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.requireAprsOta(w)
	if !ok {
		return
	}
	callsign := r.PathValue("callsign")
	out, err := svc.GetOperator(r.Context(), callsign)
	if err != nil {
		writeAprsOtaAPIError(w, r, s, "get aprsota operator", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// getAprsOtaOperatorScoreboard returns an operator's leaderboard standings.
//
// @Summary  Get APRS OTA operator scoreboard
// @Tags     aprs-ota
// @ID       getAprsOtaOperatorScoreboard
// @Produce  json
// @Param    callsign path string true "Operator callsign"
// @Success  200 {object} aprsota.Scoreboard
// @Failure  404 {object} webtypes.ErrorResponse
// @Failure  412 {object} webtypes.ErrorResponse
// @Failure  500 {object} webtypes.ErrorResponse
// @Failure  503 {object} webtypes.ErrorResponse
// @Security CookieAuth
// @Router   /aprsota/api/operators/{callsign}/scoreboard [get]
func (s *Server) getAprsOtaOperatorScoreboard(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.requireAprsOta(w)
	if !ok {
		return
	}
	callsign := r.PathValue("callsign")
	out, err := svc.GetOperatorScoreboard(r.Context(), callsign)
	if err != nil {
		writeAprsOtaAPIError(w, r, s, "get aprsota operator scoreboard", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// getAprsOtaOpDetail returns a single op's summary and logbook from aprsota.org.
//
// @Summary  Get APRS OTA op detail
// @Tags     aprs-ota
// @ID       getAprsOtaOpDetail
// @Produce  json
// @Param    callsign path string true "Host callsign"
// @Param    number   path int    true "Op number"
// @Success  200 {object} aprsota.OpDetail
// @Failure  400 {object} webtypes.ErrorResponse
// @Failure  404 {object} webtypes.ErrorResponse
// @Failure  412 {object} webtypes.ErrorResponse
// @Failure  500 {object} webtypes.ErrorResponse
// @Failure  503 {object} webtypes.ErrorResponse
// @Security CookieAuth
// @Router   /aprsota/api/operators/{callsign}/ops/{number} [get]
func (s *Server) getAprsOtaOpDetail(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.requireAprsOta(w)
	if !ok {
		return
	}
	callsign := r.PathValue("callsign")
	num, err := strconv.Atoi(r.PathValue("number"))
	if err != nil || num <= 0 {
		badRequest(w, "invalid op number")
		return
	}
	out, err := svc.GetOperatorOp(r.Context(), callsign, num)
	if err != nil {
		writeAprsOtaAPIError(w, r, s, "get aprsota op detail", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
