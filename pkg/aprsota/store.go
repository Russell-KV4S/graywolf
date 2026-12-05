package aprsota

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
)

const maxFeedEntries = 250

// Config holds persisted APRS OTA preferences and optional HTTP API credentials.
type Config struct {
	ID         uint32    `gorm:"primaryKey"`
	APIToken   string    `gorm:"column:api_token"`
	OTAUserID  string    `gorm:"column:ota_user_id"`
	APIBaseURL string    `gorm:"column:api_base_url"`
	DefaultVia string    `gorm:"column:default_via"`
	AutoBeacon bool      `gorm:"column:auto_beacon"`
	BeaconID   uint32    `gorm:"column:beacon_id"`
	UpdatedAt  time.Time `gorm:"column:updated_at"`

	// Logbook upload credentials. Never returned to the UI or synced.
	QRZKey       string `gorm:"column:qrz_key"`
	EQSLUser     string `gorm:"column:eqsl_user"`
	EQSLPassword string `gorm:"column:eqsl_password"`

	// One-click messages, synced between devices. MessagesUpdatedAt is separate
	// from UpdatedAt so that saving them does not make the preferences newer; it
	// is nil until they are first saved.
	ChaseMessage      string     `gorm:"column:chase_message"`
	QSLMessage        string     `gorm:"column:qsl_message"`
	MessagesUpdatedAt *time.Time `gorm:"column:messages_updated_at"`
}

func (Config) TableName() string { return "aprs_ota_config" }

type stateRow struct {
	ID              uint32     `gorm:"primaryKey"`
	Hosting         bool       `gorm:"column:hosting"`
	HostStartedAt   *time.Time `gorm:"column:host_started_at"`
	HostUntil       *time.Time `gorm:"column:host_until"`
	HostDescription string     `gorm:"column:host_description"`
	Chasing         string     `gorm:"column:chasing"`
	ChasingSince    *time.Time `gorm:"column:chasing_since"`
	AwaitingBeacon  string     `gorm:"column:awaiting_beacon"`
	ChasersJSON     string     `gorm:"column:chasers_json"`
	WorkedJSON      string     `gorm:"column:worked_json"`
	OpEndJSON       string     `gorm:"column:op_end_json"`
	OpSinceJSON     string     `gorm:"column:op_since_json"`
	LastSeenAt      *time.Time `gorm:"column:last_seen_at"`
	UpdatedAt       time.Time  `gorm:"column:updated_at"`
}

func (stateRow) TableName() string { return "aprs_ota_state" }

type qsoRow struct {
	ID         int64     `gorm:"primaryKey;autoIncrement"`
	Role       string    `gorm:"column:role"`
	Station    string    `gorm:"column:station"`
	BaseCall   string    `gorm:"column:base_call"`
	Grid       string    `gorm:"column:grid"`
	MyGrid     string    `gorm:"column:my_grid"`
	DistanceKm *float64  `gorm:"column:distance_km"`
	Text       string    `gorm:"column:text"`
	WorkedAt   time.Time `gorm:"column:worked_at"`
	CreatedAt  time.Time `gorm:"column:created_at"`
}

func (qsoRow) TableName() string { return "aprs_ota_qsos" }

// AwardEntry represents an earned APRS OTA achievement/award.
type AwardEntry struct {
	ID       int64     `json:"id"`
	Name     string    `json:"name"`
	EarnedAt time.Time `json:"earned_at"`
}

func (AwardEntry) TableName() string { return "aprs_ota_awards" }

// FeedEntry represents one item in the OTA bot conversation console.
type FeedEntry struct {
	ID        int64     `json:"id"`
	Kind      string    `json:"kind"` // "in" | "out" | "data" | "note"
	FromCall  string    `json:"from_call"`
	Text      string    `json:"text"`
	Via       string    `json:"via"`
	MsgID     string    `json:"msg_id"`
	CreatedAt time.Time `json:"created_at"`
}

func (FeedEntry) TableName() string { return "aprs_ota_feed" }

// Stats summarizes the local APRS OTA logbook.
type Stats struct {
	Total          int       `json:"total"`
	Chased         int       `json:"chased"`
	Hosted         int       `json:"hosted"`
	UniqueStations int       `json:"unique_stations"`
	Today          int       `json:"today"`
	Furthest       *QSOEntry `json:"furthest,omitempty"`
}

// Store persists APRS OTA config, session state, QSOs, awards, and bot feed.
type Store struct {
	db *gorm.DB
}

// NewStore wraps db for APRS OTA persistence.
func NewStore(db *gorm.DB) *Store {
	return &Store{db: db}
}

func newRandomUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("ota-%d", time.Now().UnixNano())
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return hex.EncodeToString(b[:4]) + "-" + hex.EncodeToString(b[4:6]) + "-" +
		hex.EncodeToString(b[6:8]) + "-" + hex.EncodeToString(b[8:10]) + "-" + hex.EncodeToString(b[10:])
}

// GetConfig returns the singleton Config, seeding it on first read.
func (s *Store) GetConfig(ctx context.Context) (*Config, error) {
	var cfg Config
	err := s.db.WithContext(ctx).First(&cfg, 1).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		cfg = Config{
			ID:         1,
			OTAUserID:  newRandomUUID(),
			APIBaseURL: DefaultAPIBaseURL,
			DefaultVia: "is_fallback",
			AutoBeacon: true,
			UpdatedAt:  time.Now().UTC(),
		}
		if err := s.db.WithContext(ctx).Create(&cfg).Error; err != nil {
			return nil, err
		}
		return &cfg, nil
	}
	if err != nil {
		return nil, err
	}
	if cfg.OTAUserID == "" {
		cfg.OTAUserID = newRandomUUID()
		_ = s.db.WithContext(ctx).Model(&Config{}).Where("id = 1").Update("ota_user_id", cfg.OTAUserID).Error
	}
	if cfg.APIBaseURL == "" {
		cfg.APIBaseURL = DefaultAPIBaseURL
	}
	if cfg.DefaultVia == "" {
		cfg.DefaultVia = "is_fallback"
	}
	return &cfg, nil
}

// SaveConfig updates the singleton Config row.
func (s *Store) SaveConfig(ctx context.Context, cfg *Config) error {
	if _, err := s.GetConfig(ctx); err != nil {
		return err
	}
	return s.db.WithContext(ctx).Model(&Config{}).Where("id = 1").Updates(map[string]any{
		"api_token":    cfg.APIToken,
		"api_base_url": cfg.APIBaseURL,
		"default_via":  cfg.DefaultVia,
		"auto_beacon":  cfg.AutoBeacon,
		"beacon_id":    cfg.BeaconID,
		"updated_at":   time.Now().UTC(),
	}).Error
}

// SaveUploadCredentials stores the logbook credentials in cfg.
func (s *Store) SaveUploadCredentials(ctx context.Context, cfg *Config) error {
	return s.db.WithContext(ctx).Model(&Config{}).Where("id = 1").Updates(map[string]any{
		"qrz_key":       cfg.QRZKey,
		"eqsl_user":     cfg.EQSLUser,
		"eqsl_password": cfg.EQSLPassword,
		"updated_at":    time.Now().UTC(),
	}).Error
}

// SaveMessages stores the one-click messages in cfg as changed at at.
func (s *Store) SaveMessages(ctx context.Context, cfg *Config, at time.Time) error {
	return s.db.WithContext(ctx).Model(&Config{}).Where("id = 1").UpdateColumns(map[string]any{
		"chase_message":       cfg.ChaseMessage,
		"qsl_message":         cfg.QSLMessage,
		"messages_updated_at": at.UTC(),
	}).Error
}

type uploadRow struct {
	QSOID      int64     `gorm:"column:qso_id"`
	Service    string    `gorm:"column:service"`
	UploadedAt time.Time `gorm:"column:uploaded_at"`
}

// listUploads returns every sent mark.
func (s *Store) listUploads(ctx context.Context) ([]uploadRow, error) {
	var rows []uploadRow
	err := s.db.WithContext(ctx).
		Raw("SELECT qso_id, service, uploaded_at FROM aprs_ota_uploads ORDER BY qso_id, service").
		Scan(&rows).Error
	return rows, err
}

// renameUploads moves the sent marks filed under from to to.
func (s *Store) renameUploads(ctx context.Context, from, to string) error {
	return s.db.WithContext(ctx).
		Exec("UPDATE OR REPLACE aprs_ota_uploads SET service = ? WHERE service = ?", to, from).Error
}

// UploadedQSOs returns the IDs of the QSOs marked as accepted under service.
func (s *Store) UploadedQSOs(ctx context.Context, service string) (map[int64]bool, error) {
	var ids []int64
	err := s.db.WithContext(ctx).
		Raw("SELECT qso_id FROM aprs_ota_uploads WHERE service = ?", service).
		Scan(&ids).Error
	if err != nil {
		return nil, err
	}
	out := make(map[int64]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}
	return out, nil
}

// MarkUploaded records that service accepted the QSO.
func (s *Store) MarkUploaded(ctx context.Context, qsoID int64, service string, at time.Time) error {
	return s.db.WithContext(ctx).Exec(
		"INSERT OR REPLACE INTO aprs_ota_uploads (qso_id, service, uploaded_at) VALUES (?, ?, ?)",
		qsoID, service, at.UTC(),
	).Error
}

// LoadState returns the persisted State and LastSeenAt timestamp.
func (s *Store) LoadState(ctx context.Context, now time.Time) (*State, *time.Time, error) {
	var row stateRow
	err := s.db.WithContext(ctx).First(&row, 1).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		row = stateRow{
			ID:          1,
			ChasersJSON: "[]",
			WorkedJSON:  "{}",
			OpEndJSON:   "{}",
			OpSinceJSON: "{}",
			UpdatedAt:   now.UTC(),
		}
		if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
			return nil, nil, err
		}
		return NewState(), nil, nil
	}
	if err != nil {
		return nil, nil, err
	}

	st := NewState()
	st.Hosting = row.Hosting && row.HostUntil != nil && row.HostUntil.After(now)
	if st.Hosting {
		st.HostStartedAt = row.HostStartedAt
		st.HostUntil = row.HostUntil
		st.HostDescription = row.HostDescription
		_ = json.Unmarshal([]byte(row.ChasersJSON), &st.Chasers)
	}
	st.Chasing = row.Chasing
	st.ChasingSince = row.ChasingSince
	st.AwaitingBeacon = row.AwaitingBeacon
	_ = json.Unmarshal([]byte(row.WorkedJSON), &st.Worked)
	_ = json.Unmarshal([]byte(row.OpEndJSON), &st.OpEnd)
	_ = json.Unmarshal([]byte(row.OpSinceJSON), &st.OpSince)
	st.ensureMaps()

	// Prune stale entries older than 4 hours.
	cutoff := now.Add(-time.Duration(2*MaxOpMinutes) * time.Minute)
	for k, v := range st.Worked {
		if v.Before(cutoff) {
			delete(st.Worked, k)
		}
	}
	for k, v := range st.OpEnd {
		if v.Before(cutoff) {
			delete(st.OpEnd, k)
		}
	}
	for k, v := range st.OpSince {
		if v.Before(cutoff) {
			delete(st.OpSince, k)
		}
	}
	st.Expire(now)
	return st, row.LastSeenAt, nil
}

// SaveState persists State into the singleton aprs_ota_state row.
func (s *Store) SaveState(ctx context.Context, st *State, lastSeen *time.Time) error {
	if _, _, err := s.LoadState(ctx, time.Now().UTC()); err != nil {
		return err
	}
	chasersB, _ := json.Marshal(append([]string{}, st.Chasers...))
	workedB, _ := json.Marshal(st.Worked)
	opEndB, _ := json.Marshal(st.OpEnd)
	opSinceB, _ := json.Marshal(st.OpSince)

	updates := map[string]any{
		"hosting":          st.Hosting,
		"host_started_at":  st.HostStartedAt,
		"host_until":       st.HostUntil,
		"host_description": st.HostDescription,
		"chasing":          st.Chasing,
		"chasing_since":    st.ChasingSince,
		"awaiting_beacon":  st.AwaitingBeacon,
		"chasers_json":     string(chasersB),
		"worked_json":      string(workedB),
		"op_end_json":      string(opEndB),
		"op_since_json":    string(opSinceB),
		"updated_at":       time.Now().UTC(),
	}
	if lastSeen != nil {
		updates["last_seen_at"] = *lastSeen
	}
	// updated_at records when the session itself last changed (device sync
	// compares it), so a save that changes nothing must not advance it.
	var row stateRow
	if err := s.db.WithContext(ctx).First(&row, 1).Error; err != nil {
		return err
	}
	if row.Hosting == st.Hosting && sameTime(row.HostStartedAt, st.HostStartedAt) &&
		sameTime(row.HostUntil, st.HostUntil) && row.HostDescription == st.HostDescription &&
		row.Chasing == st.Chasing && sameTime(row.ChasingSince, st.ChasingSince) &&
		row.AwaitingBeacon == st.AwaitingBeacon && row.ChasersJSON == string(chasersB) &&
		row.WorkedJSON == string(workedB) && row.OpEndJSON == string(opEndB) &&
		row.OpSinceJSON == string(opSinceB) {
		updates["updated_at"] = row.UpdatedAt
	}
	return s.db.WithContext(ctx).Model(&stateRow{}).Where("id = 1").UpdateColumns(updates).Error
}

func sameTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

// MarkRead updates last_seen_at to now.
func (s *Store) MarkRead(ctx context.Context, now time.Time) error {
	if _, _, err := s.LoadState(ctx, now); err != nil {
		return err
	}
	return s.db.WithContext(ctx).Model(&stateRow{}).Where("id = 1").UpdateColumn("last_seen_at", now.UTC()).Error
}

// InsertQSO persists a QSO entry and returns its assigned ID.
func (s *Store) InsertQSO(ctx context.Context, q *QSOEntry) error {
	row := qsoRow{
		Role:       q.Role,
		Station:    q.Station,
		BaseCall:   BaseCall(q.Station),
		Grid:       q.Grid,
		MyGrid:     q.MyGrid,
		DistanceKm: q.DistanceKm,
		Text:       q.Text,
		WorkedAt:   q.WorkedAt.UTC(),
		CreatedAt:  time.Now().UTC(),
	}
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		return err
	}
	q.ID = row.ID
	q.BaseCall = row.BaseCall
	return nil
}

// ListQSOs returns logged QSOs ordered newest first.
func (s *Store) ListQSOs(ctx context.Context, limit int) ([]QSOEntry, error) {
	var rows []qsoRow
	q := s.db.WithContext(ctx).Order("worked_at DESC, id DESC")
	if limit > 0 {
		q = q.Limit(limit)
	}
	if err := q.Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]QSOEntry, len(rows))
	for i, r := range rows {
		out[i] = QSOEntry{
			ID:         r.ID,
			Role:       r.Role,
			Station:    r.Station,
			BaseCall:   r.BaseCall,
			Grid:       r.Grid,
			MyGrid:     r.MyGrid,
			DistanceKm: r.DistanceKm,
			Text:       r.Text,
			WorkedAt:   r.WorkedAt,
		}
	}
	return out, nil
}

// LastChaseWorkedAt returns the most recent chase QSO timestamp for station, if any.
func (s *Store) LastChaseWorkedAt(ctx context.Context, station string) (*time.Time, error) {
	return s.lastWorkedAt(ctx, "chase", station)
}

// LastHostWorkedAt returns the most recent hosted QSO timestamp for station, if any.
func (s *Store) LastHostWorkedAt(ctx context.Context, station string) (*time.Time, error) {
	return s.lastWorkedAt(ctx, "host", station)
}

func (s *Store) lastWorkedAt(ctx context.Context, role, station string) (*time.Time, error) {
	var row qsoRow
	err := s.db.WithContext(ctx).
		Where("role = ? AND base_call = ?", role, BaseCall(station)).
		Order("worked_at DESC").
		First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	t := row.WorkedAt
	return &t, nil
}

// InsertAward persists an earned award.
func (s *Store) InsertAward(ctx context.Context, name string, earnedAt time.Time) (*AwardEntry, error) {
	row := AwardEntry{Name: name, EarnedAt: earnedAt.UTC()}
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

// ListAwards returns earned awards newest first.
func (s *Store) ListAwards(ctx context.Context) ([]AwardEntry, error) {
	var rows []AwardEntry
	if err := s.db.WithContext(ctx).Order("earned_at DESC, id DESC").Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// AppendFeed inserts a feed entry and trims older rows beyond maxFeedEntries.
func (s *Store) AppendFeed(ctx context.Context, entry *FeedEntry) error {
	if entry.CreatedAt.IsZero() {
		entry.CreatedAt = time.Now().UTC()
	}
	if err := s.db.WithContext(ctx).Create(entry).Error; err != nil {
		return err
	}
	// Keep newest maxFeedEntries rows.
	return s.db.WithContext(ctx).Exec(
		`DELETE FROM aprs_ota_feed WHERE id NOT IN (SELECT id FROM aprs_ota_feed ORDER BY created_at DESC, id DESC LIMIT ?)`,
		maxFeedEntries,
	).Error
}

// ListFeed returns feed entries in chronological order (oldest first, newest at bottom).
func (s *Store) ListFeed(ctx context.Context, limit int) ([]FeedEntry, error) {
	if limit <= 0 {
		limit = maxFeedEntries
	}
	var rows []FeedEntry
	if err := s.db.WithContext(ctx).Order("created_at DESC, id DESC").Limit(limit).Find(&rows).Error; err != nil {
		return nil, err
	}
	// Reverse to chronological order.
	for i, j := 0, len(rows)-1; i < j; i, j = i+1, j-1 {
		rows[i], rows[j] = rows[j], rows[i]
	}
	return rows, nil
}

// CountUnread returns the number of inbound ("in") feed messages newer than lastSeen.
func (s *Store) CountUnread(ctx context.Context, lastSeen *time.Time) (int, error) {
	var count int64
	q := s.db.WithContext(ctx).Model(&FeedEntry{}).Where("kind = ?", "in")
	if lastSeen != nil {
		q = q.Where("created_at > ?", lastSeen.UTC())
	}
	if err := q.Count(&count).Error; err != nil {
		return 0, err
	}
	return int(count), nil
}

// ComputeStats calculates aggregate logbook statistics.
func ComputeStats(qsos []QSOEntry, now time.Time) Stats {
	dayStart := time.Date(now.UTC().Year(), now.UTC().Month(), now.UTC().Day(), 0, 0, 0, 0, time.UTC)
	st := Stats{Total: len(qsos)}
	stations := make(map[string]struct{})
	var furthest *QSOEntry
	for i := range qsos {
		q := qsos[i]
		if q.Role == "chase" {
			st.Chased++
		} else if q.Role == "host" {
			st.Hosted++
		}
		if q.BaseCall != "" {
			stations[q.BaseCall] = struct{}{}
		}
		if !q.WorkedAt.Before(dayStart) {
			st.Today++
		}
		if q.DistanceKm != nil && (furthest == nil || *q.DistanceKm > *furthest.DistanceKm) {
			cp := q
			furthest = &cp
		}
	}
	st.UniqueStations = len(stations)
	st.Furthest = furthest
	return st
}
