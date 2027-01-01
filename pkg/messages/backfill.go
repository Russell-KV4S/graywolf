package messages

import (
	"context"
	"strings"
	"time"

	"github.com/chrissnell/graywolf/pkg/configstore"
)

// backfillUnreadMaxAge limits which imported inbound messages count as
// unread, so a first fetch of old history doesn't light up the badge.
const backfillUnreadMaxAge = 7 * 24 * time.Hour

// BackfillMessage is one direct message obtained from an external
// history service.
type BackfillMessage struct {
	Outbound   bool
	From       string
	To         string
	Text       string
	MsgID      string
	ReplyAckID string
	At         time.Time
}

// ImportBackfill stores a historical direct message unless it is already
// known. It never transmits: no auto-ACK, no retry enrollment, and the
// inbound observers (Actions, APRS OTA) are not invoked. Reports whether
// a row was added.
func (s *Service) ImportBackfill(ctx context.Context, b BackfillMessage) (bool, error) {
	from := strings.ToUpper(strings.TrimSpace(b.From))
	to := strings.ToUpper(strings.TrimSpace(b.To))
	text := strings.TrimRight(b.Text, " ")
	if from == "" || to == "" || text == "" || b.At.IsZero() {
		return false, nil
	}
	if !b.Outbound && s.blockSet.Blocked(from) {
		return false, nil
	}
	at := b.At.UTC()
	existing, err := configstore.FindBackfillMatch(s.cfg.Store.db.WithContext(ctx), from, to, text, at, false)
	if err != nil || existing != nil {
		return false, err
	}

	row := &configstore.Message{
		Direction:  "in",
		FromCall:   from,
		ToCall:     to,
		Text:       text,
		MsgID:      b.MsgID,
		ReplyAckID: b.ReplyAckID,
		Source:     configstore.MessageSourceAprsFi,
		ThreadKind: ThreadKindDM,
		Kind:       MessageKindText,
		CreatedAt:  at,
	}
	if b.Outbound {
		row.Direction = "out"
		row.OurCall = baseCall(from)
		sent := at
		row.SentAt = &sent
	} else {
		row.OurCall = baseCall(to)
		received := at
		row.ReceivedAt = &received
		row.Unread = time.Since(at) < backfillUnreadMaxAge
		if tac, ok := ParseInvite(text); ok {
			row.Kind = MessageKindInvite
			row.InviteTactical = tac
		}
	}
	if err := s.cfg.Store.Insert(ctx, row); err != nil {
		return false, err
	}
	// Old or outbound history is announced as an update so it refreshes
	// open views without looking like new mail.
	event := EventMessageUpdated
	if row.Unread {
		event = EventMessageReceived
	}
	s.hub.Publish(Event{
		Type:       event,
		MessageID:  row.ID,
		ThreadKind: row.ThreadKind,
		ThreadKey:  row.ThreadKey,
		Timestamp:  time.Now().UTC(),
	})
	return true, nil
}

// adoptBackfill upgrades an aprs.fi-imported row in place when the same
// message is then heard live (the sender was still retrying), so the
// thread doesn't show it twice. On success live is replaced by the
// upgraded row.
func (s *Store) adoptBackfill(ctx context.Context, live *configstore.Message) (bool, error) {
	if live.ThreadKind != ThreadKindDM {
		return false, nil
	}
	db := s.db.WithContext(ctx)
	old, err := configstore.FindBackfillMatch(db, live.FromCall, live.ToCall, live.Text, live.CreatedAt, true)
	if err != nil || old == nil {
		return false, err
	}
	old.MsgID = live.MsgID
	old.ReplyAckID = live.ReplyAckID
	old.Source = live.Source
	old.Channel = live.Channel
	old.Path = live.Path
	old.Via = live.Via
	old.RawTNC2 = live.RawTNC2
	old.ReceivedAt = live.ReceivedAt
	if err := db.Save(old).Error; err != nil {
		return false, err
	}
	*live = *old
	return true, nil
}
