package dto

import "github.com/chrissnell/graywolf/pkg/aprsota"

// AprsOtaCommandRequest sends a command to the OTA APRS bot.
type AprsOtaCommandRequest struct {
	Text string `json:"text"`
	Via  string `json:"via,omitempty"`
}

// AprsOtaBeaconRequest triggers a confirming position beacon.
type AprsOtaBeaconRequest struct {
	BeaconID uint32 `json:"beacon_id,omitempty"`
}

// AprsOtaConfigRequest updates APRS OTA settings and optional API token.
type AprsOtaConfigRequest struct {
	APIToken   string `json:"api_token,omitempty"`
	ClearToken bool   `json:"clear_token,omitempty"`
	APIBaseURL string `json:"api_base_url,omitempty"`
	DefaultVia string `json:"default_via,omitempty"`
	AutoBeacon *bool  `json:"auto_beacon,omitempty"`
	BeaconID   uint32 `json:"beacon_id,omitempty"`
}

// AprsOtaMessagesRequest changes the one-click messages. An omitted field keeps
// the stored value; a blank one removes it.
type AprsOtaMessagesRequest struct {
	ChaseMessage *string `json:"chase_message,omitempty"`
	QSLMessage   *string `json:"qsl_message,omitempty"`
}

// AprsOtaUploadCredentialsRequest changes the logbook upload credentials. Blank
// fields keep the stored value.
type AprsOtaUploadCredentialsRequest struct {
	QRZKey       string `json:"qrz_key,omitempty"`
	ClearQRZ     bool   `json:"clear_qrz,omitempty"`
	EQSLUser     string `json:"eqsl_user,omitempty"`
	EQSLPassword string `json:"eqsl_password,omitempty"`
	ClearEQSL    bool   `json:"clear_eqsl,omitempty"`
}

// AprsOtaUploadRequest starts a logbook upload.
type AprsOtaUploadRequest struct {
	Band string `json:"band,omitempty"`
}

// AprsOtaValidateTokenRequest tests a candidate or stored aprsota.org API token.
type AprsOtaValidateTokenRequest struct {
	APIToken string `json:"api_token,omitempty"`
}

// AprsOtaQSOsResponse wraps logged APRS OTA QSOs and aggregate statistics.
type AprsOtaQSOsResponse struct {
	QSOs  []aprsota.QSOEntry `json:"qsos"`
	Stats aprsota.Stats      `json:"stats"`
	// PendingUploads counts, per logbook service, the QSOs not yet accepted.
	PendingUploads map[string]int `json:"pending_uploads"`
}
