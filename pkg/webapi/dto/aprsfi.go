package dto

import "time"

// AprsFiConfigRequest updates aprs.fi backfill settings.
type AprsFiConfigRequest struct {
	Enabled     bool   `json:"enabled"`
	APIKey      string `json:"api_key"`       // empty keeps the saved key
	ClearAPIKey bool   `json:"clear_api_key"` // removes the saved key
	ExtraCalls  string `json:"extra_calls"`   // comma-separated call signs
}

// AprsFiConfigResponse reports aprs.fi backfill settings. The key itself
// is never returned.
type AprsFiConfigResponse struct {
	Enabled     bool       `json:"enabled"`
	HasAPIKey   bool       `json:"has_api_key"`
	ExtraCalls  string     `json:"extra_calls"`
	LastFetchAt *time.Time `json:"last_fetch_at,omitempty"`
	LastError   string     `json:"last_error,omitempty"`
}

// AprsFiTestRequest carries an optional unsaved key to verify.
type AprsFiTestRequest struct {
	APIKey string `json:"api_key"`
}

// AprsFiTestResponse reports a successful key test.
type AprsFiTestResponse struct {
	Found int `json:"found"` // messages aprs.fi returned for our calls
}

// AprsFiFetchRequest selects what to backfill.
type AprsFiFetchRequest struct {
	Peer  string `json:"peer"`  // empty fetches the inbox
	Force bool   `json:"force"` // operator pressed the button
}

// AprsFiFetchResponse summarizes a backfill.
type AprsFiFetchResponse struct {
	Imported int  `json:"imported"`
	Skipped  bool `json:"skipped"` // throttled; nothing was requested
}
