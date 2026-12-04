package configstore

import (
	"context"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
)

// MessageSourceAprsFi is the Message.Source value for rows imported from
// the aprs.fi message API rather than heard on RF or APRS-IS.
const MessageSourceAprsFi = "afi"

// BackfillMatchWindow bounds how far apart two timestamps for the same
// direct message may be when one copy came from aprs.fi. aprs.fi records
// when it first heard a message and usually carries no APRS message id,
// while a local row may be stamped by a much later retry.
const BackfillMatchWindow = time.Hour

// AprsFiConfig is the singleton (id=1) aprs.fi message-backfill
// configuration. It is device-local and never leaves this install.
type AprsFiConfig struct {
	ID      uint32 `gorm:"primaryKey" json:"-"`
	Enabled bool   `gorm:"not null;default:false" json:"enabled"`
	// APIKey is the operator's personal aprs.fi API key.
	APIKey string `gorm:"column:api_key;size:128;not null;default:''" json:"-"`
	// ExtraCalls is a comma-separated list of additional call signs
	// (typically other SSIDs) whose inbound messages are backfilled.
	ExtraCalls  string     `gorm:"size:128;not null;default:''" json:"extra_calls"`
	LastFetchAt *time.Time `json:"last_fetch_at,omitempty"`
	LastError   string     `gorm:"size:256;not null;default:''" json:"last_error"`
	CreatedAt   time.Time  `json:"-"`
	UpdatedAt   time.Time  `json:"-"`
}

// TableName pins the table name.
func (AprsFiConfig) TableName() string { return "aprsfi_configs" }

// GetAprsFiConfig returns the singleton, or a zero (disabled) value when
// it has never been saved.
func (s *Store) GetAprsFiConfig(ctx context.Context) (*AprsFiConfig, error) {
	var c AprsFiConfig
	err := s.db.WithContext(ctx).First(&c, 1).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return &AprsFiConfig{ID: 1}, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// UpsertAprsFiConfig saves the editable fields on row id=1.
func (s *Store) UpsertAprsFiConfig(ctx context.Context, cfg *AprsFiConfig) error {
	cur, err := s.GetAprsFiConfig(ctx)
	if err != nil {
		return err
	}
	cur.Enabled = cfg.Enabled
	cur.APIKey = cfg.APIKey
	cur.ExtraCalls = cfg.ExtraCalls
	cur.LastError = ""
	return s.db.WithContext(ctx).Save(cur).Error
}

// UpdateAprsFiState records the outcome of a fetch.
func (s *Store) UpdateAprsFiState(ctx context.Context, fetchedAt time.Time, lastErr string) error {
	if len(lastErr) > 256 {
		lastErr = lastErr[:256]
	}
	return s.db.WithContext(ctx).Model(&AprsFiConfig{}).Where("id = 1").
		UpdateColumns(map[string]any{"last_fetch_at": fetchedAt, "last_error": lastErr}).Error
}

// FindBackfillMatch looks for a direct message with the same sender,
// addressee and text within BackfillMatchWindow of at. Soft-deleted rows
// are included so a deleted message is never re-imported. When
// onlyAprsFi is set, only live (not deleted) aprs.fi rows match.
// Returns (nil, nil) when there is none.
func FindBackfillMatch(db *gorm.DB, from, to, text string, at time.Time, onlyAprsFi bool) (*Message, error) {
	q := db.Where("thread_kind = ? AND from_call = ? AND to_call = ? AND RTRIM(text) = ? AND created_at BETWEEN ? AND ?",
		"dm", from, to, strings.TrimRight(text, " "),
		at.UTC().Add(-BackfillMatchWindow), at.UTC().Add(BackfillMatchWindow))
	if onlyAprsFi {
		q = q.Where("source = ?", MessageSourceAprsFi)
	} else {
		q = q.Unscoped()
	}
	var m Message
	err := q.Order("id ASC").Limit(1).Find(&m).Error
	if err != nil || m.ID == 0 {
		return nil, err
	}
	return &m, nil
}
