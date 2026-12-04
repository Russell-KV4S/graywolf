package sync

import (
	"time"

	"github.com/chrissnell/graywolf/pkg/aprs"
	"github.com/chrissnell/graywolf/pkg/aprsota"
	"github.com/chrissnell/graywolf/pkg/configstore"
	"github.com/chrissnell/graywolf/pkg/stationcache"
)

const (
	kindMessages  = "messages"
	kindBulletins = "bulletins"
	kindRxHistory = "rx_history"
	kindSettings  = "settings"
)

type MessagesPayload struct {
	Schema   int                   `json:"schema"`
	Messages []configstore.Message `json:"messages"`
}

type BulletinsPayload struct {
	Schema    int                    `json:"schema"`
	Bulletins []configstore.Bulletin `json:"bulletins"`
	// AprsOta rides in the bulletins blob because deployed relays reject
	// unknown X-Blob-Kind values; older clients ignore the field.
	AprsOta *aprsota.SyncData `json:"aprs_ota,omitempty"`
}

type SyncedPosition struct {
	Lat       float64   `json:"lat"`
	Lon       float64   `json:"lon"`
	Alt       float64   `json:"alt,omitempty"`
	HasAlt    bool      `json:"has_alt,omitempty"`
	Speed     float64   `json:"speed,omitempty"`
	Course    int       `json:"course,omitempty"`
	HasCourse bool      `json:"has_course,omitempty"`
	Via       string    `json:"via,omitempty"`
	Path      []string  `json:"path,omitempty"`
	Hops      int       `json:"hops,omitempty"`
	Direction string    `json:"direction,omitempty"`
	Gated     bool      `json:"gated,omitempty"`
	Channel   uint32    `json:"channel,omitempty"`
	Comment   string    `json:"comment,omitempty"`
	Timestamp time.Time `json:"timestamp"`
}

type SyncedStation struct {
	Key        string                `json:"key"`
	Callsign   string                `json:"callsign"`
	IsObject   bool                  `json:"is_object,omitempty"`
	Source     string                `json:"source,omitempty"`
	Symbol     [2]byte               `json:"symbol"`
	StatusCode int                   `json:"status_code"`
	StatusText string                `json:"status_text,omitempty"`
	Weather    *stationcache.Weather `json:"weather,omitempty"`
	Device     *aprs.DeviceInfo      `json:"device,omitempty"`
	Positions  []SyncedPosition      `json:"positions"`
}

type RxHistoryPayload struct {
	Schema   int             `json:"schema"`
	Stations []SyncedStation `json:"stations"`
}

type SettingsPayload struct {
	Schema             int                             `json:"schema"`
	UpdatedAt          time.Time                       `json:"updated_at"`
	Favorites          []configstore.FavoriteStation   `json:"favorites"`
	Exclusions         []configstore.ExcludedStation   `json:"exclusions"`
	TacticalCallsigns  []configstore.TacticalCallsign  `json:"tactical_callsigns"`
	BlockedCallsigns   []configstore.BlockedCallsign   `json:"blocked_callsigns"`
	ConversationPrefs  []configstore.ConversationPrefs `json:"conversation_prefs"`
	Units              *configstore.UnitsConfig        `json:"units,omitempty"`
	Theme              *configstore.ThemeConfig        `json:"theme,omitempty"`
	MessagePreferences *configstore.MessagePreferences `json:"message_preferences,omitempty"`
}

// HealthResponse mirrors GET /v1/health on graywolf-syncd.
type HealthResponse struct {
	OK        bool   `json:"ok"`
	Vault     string `json:"vault"`
	LatestSeq int64  `json:"latest_seq"`
	BlobCount int64  `json:"blob_count"`
	UsedBytes int64  `json:"used_bytes"`
}

// SyncSummary reports counts processed during a single SyncNow pass.
type SyncSummary struct {
	PulledBlobs     int        `json:"pulled_blobs"`
	MergedMessages  int        `json:"merged_messages"`
	MergedBulletins int        `json:"merged_bulletins"`
	MergedStations  int        `json:"merged_stations"`
	SettingsApplied bool       `json:"settings_applied"`
	PushedMessages  int        `json:"pushed_messages"`
	PushedBulletins int        `json:"pushed_bulletins"`
	PushedStations  int        `json:"pushed_stations"`
	PushedSettings  bool       `json:"pushed_settings"`
	LatestSeq       int64      `json:"latest_seq"`
	SyncedAt        *time.Time `json:"synced_at,omitempty"`
}
