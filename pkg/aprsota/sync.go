package aprsota

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// Cross-device sync for APRS OTA. pkg/sync carries SyncData inside its
// encrypted blobs; everything about what travels and how it merges lives here.
//
// Never synced: the aprsota.org API token, API base URL, OTA user id, the
// confirming-beacon choice and a pending beacon prompt. Those are credentials
// or describe one particular device.

const syncDedupWindow = 120 * time.Second

// SyncSession is the hosting/chasing session. The newer UpdatedAt wins.
type SyncSession struct {
	UpdatedAt time.Time `json:"updated_at"`
	State     *State    `json:"state"`
}

// SyncPrefs are the portable OTA preferences. The newer UpdatedAt wins.
type SyncPrefs struct {
	UpdatedAt  time.Time `json:"updated_at"`
	DefaultVia string    `json:"default_via"`
	AutoBeacon bool      `json:"auto_beacon"`
}

// SyncMessages are the one-click Chase and QSL messages. The newer UpdatedAt
// wins.
type SyncMessages struct {
	UpdatedAt time.Time `json:"updated_at"`
	Chase     string    `json:"chase"`
	QSL       string    `json:"qsl"`
}

// SyncUpload says a logbook service has accepted a QSO. Service carries the
// account fingerprint (see uploadScope), never the credentials. The QSO is
// named by its content because row IDs differ between devices.
type SyncUpload struct {
	Service    string    `json:"service"`
	Role       string    `json:"role"`
	Station    string    `json:"station"`
	Text       string    `json:"text"`
	WorkedAt   time.Time `json:"worked_at"`
	UploadedAt time.Time `json:"uploaded_at"`
}

// SyncData is one batch of APRS OTA changes. Logbook, award, console and
// upload rows are additive; session, preferences and messages are
// last-writer-wins.
type SyncData struct {
	Session    *SyncSession  `json:"session,omitempty"`
	Prefs      *SyncPrefs    `json:"prefs,omitempty"`
	Messages   *SyncMessages `json:"messages,omitempty"`
	LastSeenAt *time.Time    `json:"last_seen_at,omitempty"`
	QSOs       []QSOEntry    `json:"qsos,omitempty"`
	Awards     []AwardEntry  `json:"awards,omitempty"`
	Feed       []FeedEntry   `json:"feed,omitempty"`
	Uploads    []SyncUpload  `json:"uploads,omitempty"`
}

func (d *SyncData) empty() bool {
	return d.Session == nil && d.Prefs == nil && d.Messages == nil && d.LastSeenAt == nil &&
		len(d.QSOs) == 0 && len(d.Awards) == 0 && len(d.Feed) == 0 && len(d.Uploads) == 0
}

func qsoSyncKey(q QSOEntry) string {
	return fmt.Sprintf("q|%s|%s|%s|%d", q.Role, q.Station, q.Text, q.WorkedAt.Unix())
}

func awardSyncKey(a AwardEntry) string {
	return fmt.Sprintf("a|%s|%d", a.Name, a.EarnedAt.Unix())
}

func feedSyncKey(f FeedEntry) string {
	return fmt.Sprintf("f|%s|%s|%s|%s|%d", f.Kind, f.FromCall, f.MsgID, f.Text, f.CreatedAt.Unix())
}

func uploadSyncKey(service string, q QSOEntry) string {
	return "u|" + service + "|" + qsoSyncKey(q)
}

// matchQSO finds the local row for a QSO described by another device.
func matchQSO(qsos []QSOEntry, role, station, text string, workedAt time.Time) (QSOEntry, bool) {
	var best QSOEntry
	found := false
	for _, have := range qsos {
		gap := have.WorkedAt.Sub(workedAt).Abs()
		if have.Role == role && have.Station == station && have.Text == text && gap <= syncDedupWindow &&
			(!found || gap < best.WorkedAt.Sub(workedAt).Abs()) {
			best, found = have, true
		}
	}
	return best, found
}

func lastSeenSyncKey(t time.Time) string { return fmt.Sprintf("s|%d", t.UnixNano()) }

func sessionSignature(st *State) string {
	cp := *st
	cp.AwaitingBeacon = ""
	if len(cp.Chasers) == 0 {
		cp.Chasers = nil
	}
	b, _ := json.Marshal(cp)
	return string(b)
}

func prefsSignature(c *Config) string { return fmt.Sprintf("%s|%t", c.DefaultVia, c.AutoBeacon) }

// messagesSignature is never empty, so it differs from "nothing sent yet".
func messagesSignature(chase, qsl string) string { return fmt.Sprintf("%q|%q", chase, qsl) }

var (
	pristineSession = sessionSignature(NewState())
	pristinePrefs   = prefsSignature(&Config{DefaultVia: "is_fallback", AutoBeacon: true})
)

// syncBaseline returns the signature already shared with other devices. Before
// anything has been shared it is the untouched default, so a device that never
// used OTA does not overwrite a busy one with its empty session.
func syncBaseline(sent, pristine string) string {
	if sent == "" {
		return pristine
	}
	return sent
}

// ExportSync returns what has changed since the last committed export, or nil
// when there is nothing new. Call commit once the batch has been delivered.
// What has been sent is remembered in memory only, so the first export after a
// restart repeats the history; merging is idempotent.
func (s *Service) ExportSync(ctx context.Context) (*SyncData, func(), error) {
	qsos, err := s.store.ListQSOs(ctx, 0)
	if err != nil {
		return nil, nil, err
	}
	awards, err := s.store.ListAwards(ctx)
	if err != nil {
		return nil, nil, err
	}
	feed, err := s.store.ListFeed(ctx, 0)
	if err != nil {
		return nil, nil, err
	}
	cfg, err := s.store.GetConfig(ctx)
	if err != nil {
		return nil, nil, err
	}

	if err := s.adoptUploadMarks(ctx, cfg); err != nil {
		return nil, nil, err
	}
	uploads, err := s.store.listUploads(ctx)
	if err != nil {
		return nil, nil, err
	}

	s.mu.Lock()
	stateCopy := s.cloneStateLocked()
	s.mu.Unlock()
	stateAt, lastSeen, err := s.store.stateTimes(ctx)
	if err != nil {
		return nil, nil, err
	}
	stateCopy.AwaitingBeacon = ""

	s.syncMu.Lock()
	defer s.syncMu.Unlock()

	data := &SyncData{}
	var keys []string
	add := func(key string) bool {
		if s.syncSent[key] {
			return false
		}
		keys = append(keys, key)
		return true
	}
	for _, q := range qsos {
		if add(qsoSyncKey(q)) {
			data.QSOs = append(data.QSOs, q)
		}
	}
	byID := make(map[int64]QSOEntry, len(qsos))
	for _, q := range qsos {
		byID[q.ID] = q
	}
	for _, u := range uploads {
		q, ok := byID[u.QSOID]
		if ok && add(uploadSyncKey(u.Service, q)) {
			data.Uploads = append(data.Uploads, SyncUpload{
				Service: u.Service, Role: q.Role, Station: q.Station, Text: q.Text,
				WorkedAt: q.WorkedAt, UploadedAt: u.UploadedAt,
			})
		}
	}
	for _, a := range awards {
		if add(awardSyncKey(a)) {
			data.Awards = append(data.Awards, a)
		}
	}
	for _, f := range feed {
		if add(feedSyncKey(f)) {
			data.Feed = append(data.Feed, f)
		}
	}
	if lastSeen != nil && add(lastSeenSyncKey(*lastSeen)) {
		data.LastSeenAt = lastSeen
	}
	sessionSig := sessionSignature(stateCopy)
	if sessionSig != syncBaseline(s.syncSession, pristineSession) {
		data.Session = &SyncSession{UpdatedAt: stateAt, State: stateCopy}
	}
	prefsSig := prefsSignature(cfg)
	if prefsSig != syncBaseline(s.syncPrefs, pristinePrefs) {
		data.Prefs = &SyncPrefs{UpdatedAt: cfg.UpdatedAt, DefaultVia: cfg.DefaultVia, AutoBeacon: cfg.AutoBeacon}
	}
	// Messages never saved here stay out; saved-then-cleared ones still travel.
	messagesSig := messagesSignature(cfg.ChaseMessage, cfg.QSLMessage)
	if cfg.MessagesUpdatedAt != nil && messagesSig != s.syncMessages {
		data.Messages = &SyncMessages{UpdatedAt: *cfg.MessagesUpdatedAt, Chase: cfg.ChaseMessage, QSL: cfg.QSLMessage}
	}
	if data.empty() {
		return nil, func() {}, nil
	}

	commit := func() {
		s.syncMu.Lock()
		defer s.syncMu.Unlock()
		for _, k := range keys {
			s.syncSent[k] = true
		}
		if data.Session != nil {
			s.syncSession = sessionSig
		}
		if data.Prefs != nil {
			s.syncPrefs = prefsSig
		}
		if data.Messages != nil {
			s.syncMessages = messagesSig
		}
	}
	return data, commit, nil
}

// MergeSync applies a batch from another device and returns the number of
// local changes. It never transmits anything.
func (s *Service) MergeSync(ctx context.Context, data *SyncData) (int, error) {
	if data == nil {
		return 0, nil
	}
	changed := 0
	var received []string

	qsos, err := s.store.ListQSOs(ctx, 0)
	if err != nil {
		return 0, err
	}
	for _, in := range data.QSOs {
		dup := false
		for _, have := range qsos {
			if have.Role == in.Role && have.Station == in.Station && have.Text == in.Text &&
				have.WorkedAt.Sub(in.WorkedAt).Abs() <= syncDedupWindow {
				// Remember our own copy so it is not echoed back.
				received = append(received, qsoSyncKey(have))
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		row := in
		row.ID = 0
		if err := s.store.InsertQSO(ctx, &row); err != nil {
			return changed, err
		}
		qsos = append(qsos, row)
		received = append(received, qsoSyncKey(row))
		changed++
	}

	// After the QSOs, so marks find rows that arrived in this batch.
	marks := make(map[string]map[int64]bool)
	for _, in := range data.Uploads {
		q, ok := matchQSO(qsos, in.Role, in.Station, in.Text, in.WorkedAt)
		if !ok {
			continue
		}
		done := marks[in.Service]
		if done == nil {
			if done, err = s.store.UploadedQSOs(ctx, in.Service); err != nil {
				return changed, err
			}
			marks[in.Service] = done
		}
		if !done[q.ID] {
			if err := s.store.MarkUploaded(ctx, q.ID, in.Service, in.UploadedAt); err != nil {
				return changed, err
			}
			done[q.ID] = true
			changed++
		}
		received = append(received, uploadSyncKey(in.Service, q))
	}

	awards, err := s.store.ListAwards(ctx)
	if err != nil {
		return changed, err
	}
	for _, in := range data.Awards {
		dup := false
		for _, have := range awards {
			if have.Name == in.Name && have.EarnedAt.Sub(in.EarnedAt).Abs() <= syncDedupWindow {
				received = append(received, awardSyncKey(have))
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		row, err := s.store.InsertAward(ctx, in.Name, in.EarnedAt)
		if err != nil {
			return changed, err
		}
		awards = append(awards, *row)
		received = append(received, awardSyncKey(*row))
		changed++
	}

	feed, err := s.store.ListFeed(ctx, 0)
	if err != nil {
		return changed, err
	}
	for _, in := range data.Feed {
		dup := false
		for _, have := range feed {
			if have.Kind == in.Kind && have.FromCall == in.FromCall && have.MsgID == in.MsgID && have.Text == in.Text &&
				have.CreatedAt.Sub(in.CreatedAt).Abs() <= syncDedupWindow {
				received = append(received, feedSyncKey(have))
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		row := in
		row.ID = 0
		if err := s.store.AppendFeed(ctx, &row); err != nil {
			return changed, err
		}
		feed = append(feed, row)
		received = append(received, feedSyncKey(row))
		changed++
	}

	stateAt, lastSeen, err := s.store.stateTimes(ctx)
	if err != nil {
		return changed, err
	}
	if data.LastSeenAt != nil && (lastSeen == nil || data.LastSeenAt.After(*lastSeen)) {
		seen := data.LastSeenAt.UTC()
		s.mu.Lock()
		s.lastSeenAt = &seen
		s.mu.Unlock()
		if err := s.store.MarkRead(ctx, seen); err != nil {
			return changed, err
		}
		received = append(received, lastSeenSyncKey(seen))
		changed++
	}

	sessionSig := ""
	if in := data.Session; in != nil && in.State != nil {
		s.mu.Lock()
		// A session nothing has happened to yet yields to any other device.
		untouched := sessionSignature(s.state) == pristineSession
		if (untouched || in.UpdatedAt.After(stateAt)) && sessionSignature(s.state) != sessionSignature(in.State) {
			next := *in.State
			next.ensureMaps()
			for call, when := range s.state.Worked {
				if when.After(next.Worked[call]) {
					next.Worked[call] = when
				}
			}
			// The beacon prompt belongs to the device the bot is waiting on.
			next.AwaitingBeacon = s.state.AwaitingBeacon
			next.Expire(s.nowFn())
			s.state = &next
			stateCopy := s.cloneStateLocked()
			if err := s.store.saveStateAt(ctx, stateCopy, in.UpdatedAt); err != nil {
				s.mu.Unlock()
				return changed, err
			}
			sessionSig = sessionSignature(stateCopy)
			changed++
		}
		s.mu.Unlock()
	}

	prefsSig := ""
	if in := data.Prefs; in != nil {
		current, err := s.store.GetConfig(ctx)
		if err != nil {
			return changed, err
		}
		next := Config{DefaultVia: in.DefaultVia, AutoBeacon: in.AutoBeacon}
		untouched := prefsSignature(current) == pristinePrefs
		if (untouched || in.UpdatedAt.After(current.UpdatedAt)) && prefsSignature(current) != prefsSignature(&next) {
			if err := s.store.savePrefsAt(ctx, in.DefaultVia, in.AutoBeacon, in.UpdatedAt); err != nil {
				return changed, err
			}
			prefsSig = prefsSignature(&next)
			changed++
		}
	}

	messagesSig := ""
	if in := data.Messages; in != nil {
		current, err := s.store.GetConfig(ctx)
		if err != nil {
			return changed, err
		}
		sig := messagesSignature(in.Chase, in.QSL)
		at := current.MessagesUpdatedAt
		if at == nil || (in.UpdatedAt.After(*at) && sig != messagesSignature(current.ChaseMessage, current.QSLMessage)) {
			next := Config{ChaseMessage: in.Chase, QSLMessage: in.QSL}
			if err := s.store.SaveMessages(ctx, &next, in.UpdatedAt); err != nil {
				return changed, err
			}
			messagesSig = sig
			changed++
		}
	}

	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	for _, k := range received {
		s.syncSent[k] = true
	}
	if sessionSig != "" {
		s.syncSession = sessionSig
	}
	if prefsSig != "" {
		s.syncPrefs = prefsSig
	}
	if messagesSig != "" {
		s.syncMessages = messagesSig
	}
	return changed, nil
}

// stateTimes returns when the session last changed and when the console was
// last read.
func (s *Store) stateTimes(ctx context.Context) (time.Time, *time.Time, error) {
	if _, _, err := s.LoadState(ctx, time.Now().UTC()); err != nil {
		return time.Time{}, nil, err
	}
	var row stateRow
	if err := s.db.WithContext(ctx).First(&row, 1).Error; err != nil {
		return time.Time{}, nil, err
	}
	return row.UpdatedAt, row.LastSeenAt, nil
}

// saveStateAt persists a session received from another device, keeping that
// device's change time so it is not treated as a newer local edit.
func (s *Store) saveStateAt(ctx context.Context, st *State, at time.Time) error {
	if err := s.SaveState(ctx, st, nil); err != nil {
		return err
	}
	return s.db.WithContext(ctx).Model(&stateRow{}).Where("id = 1").UpdateColumn("updated_at", at.UTC()).Error
}

func (s *Store) savePrefsAt(ctx context.Context, via string, autoBeacon bool, at time.Time) error {
	return s.db.WithContext(ctx).Model(&Config{}).Where("id = 1").UpdateColumns(map[string]any{
		"default_via": via,
		"auto_beacon": autoBeacon,
		"updated_at":  at.UTC(),
	}).Error
}
