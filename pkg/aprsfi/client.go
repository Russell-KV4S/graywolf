// Package aprsfi backfills APRS direct messages from the aprs.fi API.
//
// The API's terms (https://aprs.fi/page/api) shape the design: each
// operator uses their own API key, requests happen only while a user is
// actively looking at messages (never on a timer), clients identify
// themselves in the User-Agent, back off after failures, and credit
// aprs.fi with a link in the UI.
package aprsfi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultBaseURL is the production API endpoint.
	DefaultBaseURL = "https://api.aprs.fi/api/get"
	// MaxRecipients is the API's limit on comma-separated dst values.
	MaxRecipients = 10

	requestTimeout  = 10 * time.Second
	maxResponseSize = 1 << 20
	homePage        = "https://github.com/Russell-KV4S/graywolf"
)

// Entry is one message returned by aprs.fi.
type Entry struct {
	From string
	To   string
	Text string
	At   time.Time
}

type client struct {
	http      *http.Client
	baseURL   string
	userAgent string
}

func newClient(baseURL, version string) *client {
	if version == "" {
		version = "dev"
	}
	return &client{
		http:      &http.Client{Timeout: requestTimeout},
		baseURL:   baseURL,
		userAgent: fmt.Sprintf("graywolf/%s (+%s)", version, homePage),
	}
}

// messages returns the latest messages (at most 10) addressed to any of dst.
func (c *client) messages(ctx context.Context, apiKey string, dst []string) ([]Entry, error) {
	q := url.Values{}
	q.Set("what", "msg")
	q.Set("dst", strings.Join(dst, ","))
	q.Set("apikey", apiKey)
	q.Set("format", "json")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"?"+q.Encode(), nil)
	if err != nil {
		return nil, errors.New("aprs.fi: could not build request")
	}
	req.Header.Set("User-Agent", c.userAgent)
	resp, err := c.http.Do(req)
	if err != nil {
		// *url.Error echoes the full URL, which contains the API key.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, fmt.Errorf("aprs.fi request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("aprs.fi returned HTTP %d", resp.StatusCode)
	}
	var body struct {
		Result      string `json:"result"`
		Description string `json:"description"`
		Entries     []struct {
			Time    json.Number `json:"time"`
			SrcCall string      `json:"srccall"`
			Dst     string      `json:"dst"`
			Message string      `json:"message"`
		} `json:"entries"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponseSize)).Decode(&body); err != nil {
		return nil, fmt.Errorf("aprs.fi: unreadable response: %w", err)
	}
	if body.Result != "ok" {
		desc := body.Description
		if desc == "" {
			desc = "request failed"
		}
		return nil, fmt.Errorf("aprs.fi: %s", desc)
	}
	out := make([]Entry, 0, len(body.Entries))
	for _, e := range body.Entries {
		secs, err := strconv.ParseInt(e.Time.String(), 10, 64)
		if err != nil || secs <= 0 {
			continue
		}
		out = append(out, Entry{
			From: strings.ToUpper(strings.TrimSpace(e.SrcCall)),
			To:   strings.ToUpper(strings.TrimSpace(e.Dst)),
			Text: e.Message,
			At:   time.Unix(secs, 0).UTC(),
		})
	}
	return out, nil
}
