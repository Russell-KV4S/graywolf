package aprsfi

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/chrissnell/graywolf/pkg/configstore"
	"github.com/chrissnell/graywolf/pkg/messages"
)

const (
	// autoInterval is the minimum spacing between UI-driven fetches of
	// the same inbox or conversation.
	autoInterval = 5 * time.Minute
	// manualInterval throttles the explicit "fetch now" button.
	manualInterval = 10 * time.Second
	maxBackoff     = time.Hour
)

var (
	// ErrNotConfigured means backfill is disabled or lacks a key or call sign.
	ErrNotConfigured = errors.New("aprs.fi backfill is not configured")

	callRe = regexp.MustCompile(`^[A-Z0-9]{1,6}(-[A-Z0-9]{1,2})?$`)
	// ackRe matches bare ack/rej frames.
	ackRe = regexp.MustCompile(`^(ack|rej)[A-Za-z0-9]{1,5}(\}[A-Za-z0-9]{0,5})?$`)
	// idRe matches a trailing {msgid or {msgid}replyack suffix.
	idRe = regexp.MustCompile(`\{([A-Za-z0-9]{1,5})(?:\}([A-Za-z0-9]{0,5}))?$`)
)

// Importer stores backfilled messages. *messages.Service satisfies it.
type Importer interface {
	ImportBackfill(ctx context.Context, b messages.BackfillMessage) (bool, error)
}

// Result summarizes one fetch.
type Result struct {
	Imported int
	Skipped  bool // throttled; nothing was requested
}

// Service runs on-demand backfill. It has no timers of its own.
type Service struct {
	store    *configstore.Store
	importer Importer
	client   *client
	now      func() time.Time

	mu           sync.Mutex // serializes fetches
	last         map[string]time.Time
	failures     int
	blockedUntil time.Time
}

// NewService constructs the backfill service.
func NewService(store *configstore.Store, importer Importer, version string) *Service {
	return &Service{
		store:    store,
		importer: importer,
		client:   newClient(DefaultBaseURL, version),
		now:      time.Now,
		last:     map[string]time.Time{},
	}
}

// ParseCalls splits a comma/space separated call sign list, uppercasing
// and de-duplicating, and rejects anything that isn't a call sign.
func ParseCalls(list string) ([]string, error) {
	var out []string
	for _, f := range strings.FieldsFunc(strings.ToUpper(list), func(r rune) bool {
		return r == ',' || r == ' '
	}) {
		if !callRe.MatchString(f) {
			return nil, fmt.Errorf("%q is not a valid call sign", f)
		}
		if !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	return out, nil
}

func baseOf(call string) string {
	base, _, _ := strings.Cut(call, "-")
	return base
}

// identity returns the station call and every call treated as "mine":
// the station call, its base call, and the configured extras.
func (s *Service) identity(ctx context.Context, cfg *configstore.AprsFiConfig) (string, []string, error) {
	st, err := s.store.GetStationConfig(ctx)
	if err != nil {
		return "", nil, err
	}
	station := strings.ToUpper(strings.TrimSpace(st.Callsign))
	if !callRe.MatchString(station) || station == "N0CALL" {
		return "", nil, fmt.Errorf("%w: set the station call sign first", ErrNotConfigured)
	}
	extras, err := ParseCalls(cfg.ExtraCalls)
	if err != nil {
		return "", nil, err
	}
	calls := []string{station}
	for _, c := range append([]string{baseOf(station)}, extras...) {
		if !slices.Contains(calls, c) {
			calls = append(calls, c)
		}
	}
	if len(calls) > MaxRecipients {
		calls = calls[:MaxRecipients]
	}
	return station, calls, nil
}

// Test verifies an API key with one inbox request, importing nothing.
// An empty apiKey tests the saved one. Returns the number of messages.
func (s *Service) Test(ctx context.Context, apiKey string) (int, error) {
	cfg, err := s.store.GetAprsFiConfig(ctx)
	if err != nil {
		return 0, err
	}
	if apiKey == "" {
		apiKey = cfg.APIKey
	}
	if apiKey == "" {
		return 0, fmt.Errorf("%w: enter an API key", ErrNotConfigured)
	}
	_, calls, err := s.identity(ctx, cfg)
	if err != nil {
		return 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := s.client.messages(ctx, apiKey, calls)
	return len(entries), err
}

// Reset clears throttling and backoff, for use after a config change.
func (s *Service) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.last = map[string]time.Time{}
	s.failures = 0
	s.blockedUntil = time.Time{}
}

// Fetch backfills the inbox (peer == "") or one direct conversation.
//
// The API can only be queried by recipient. The inbox fetch asks for
// messages to our calls. A conversation fetch asks for messages to the
// peer and keeps those sent by us, which recovers messages sent from
// another radio or app. Each request returns at most 10 messages.
func (s *Service) Fetch(ctx context.Context, peer string, force bool) (Result, error) {
	cfg, err := s.store.GetAprsFiConfig(ctx)
	if err != nil {
		return Result{}, err
	}
	if !cfg.Enabled || cfg.APIKey == "" {
		return Result{}, ErrNotConfigured
	}
	station, mine, err := s.identity(ctx, cfg)
	if err != nil {
		return Result{}, err
	}
	peer = strings.ToUpper(strings.TrimSpace(peer))
	if peer != "" && !callRe.MatchString(peer) {
		return Result{}, fmt.Errorf("%w: %q is not a call sign", ErrNotConfigured, peer)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	interval := autoInterval
	if force {
		interval = manualInterval
	}
	if (!force && now.Before(s.blockedUntil)) || now.Sub(s.last[peer]) < interval {
		return Result{Skipped: true}, nil
	}
	s.last[peer] = now

	dst := mine
	if peer != "" {
		dst = []string{peer}
	}
	entries, err := s.client.messages(ctx, cfg.APIKey, dst)
	if err != nil {
		s.failures++
		backoff := time.Minute << min(s.failures-1, 6)
		s.blockedUntil = now.Add(min(backoff, maxBackoff))
		_ = s.store.UpdateAprsFiState(ctx, now.UTC(), err.Error())
		return Result{}, err
	}
	s.failures = 0
	s.blockedUntil = time.Time{}

	var res Result
	// Oldest first so row ids follow chronology.
	slices.SortStableFunc(entries, func(a, b Entry) int { return a.At.Compare(b.At) })
	for _, e := range entries {
		msg, ok := classify(e, peer, station, mine)
		if !ok {
			continue
		}
		added, err := s.importer.ImportBackfill(ctx, msg)
		if err != nil {
			_ = s.store.UpdateAprsFiState(ctx, now.UTC(), err.Error())
			return res, err
		}
		if added {
			res.Imported++
		}
	}
	_ = s.store.UpdateAprsFiState(ctx, now.UTC(), "")
	return res, nil
}

// classify turns an API entry into an importable message, or rejects it.
func classify(e Entry, peer, station string, mine []string) (messages.BackfillMessage, bool) {
	text := strings.TrimRight(e.Text, " \r\n")
	if text == "" || ackRe.MatchString(text) || !callRe.MatchString(e.From) || !callRe.MatchString(e.To) {
		return messages.BackfillMessage{}, false
	}
	b := messages.BackfillMessage{From: e.From, To: e.To, At: e.At}
	if m := idRe.FindStringSubmatch(text); m != nil {
		b.MsgID, b.ReplyAckID = m[1], m[2]
		text = strings.TrimSuffix(text, m[0])
	}
	b.Text = text
	if peer == "" {
		// Inbound: addressed to one of our calls, not sent by this station.
		return b, slices.Contains(mine, e.To) && e.From != station
	}
	// Outbound: addressed to the peer and sent by one of our calls. Other
	// SSIDs of our base call count as us unless the peer shares that base.
	if e.To != peer || e.From == peer {
		return b, false
	}
	b.Outbound = true
	ours := slices.Contains(mine, e.From) ||
		(baseOf(e.From) == baseOf(station) && baseOf(peer) != baseOf(station))
	return b, ours
}
