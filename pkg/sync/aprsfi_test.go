package sync

import (
	"context"
	"testing"
	"time"

	"github.com/chrissnell/graywolf/pkg/configstore"
)

func TestMergePairsAprsFiCopies(t *testing.T) {
	ctx := context.Background()
	at := time.Now().UTC().Add(-time.Hour)
	real := configstore.Message{
		Direction: "in", OurCall: "N0CALL", PeerCall: "W1AW", FromCall: "W1AW", ToCall: "N0CALL",
		Text: "hi", MsgID: "7", Source: "rf", ThreadKind: "dm", ThreadKey: "W1AW",
		CreatedAt: at.Add(10 * time.Minute),
	}
	backfilled := real
	backfilled.MsgID, backfilled.Source, backfilled.CreatedAt = "", configstore.MessageSourceAprsFi, at
	backfilled.Unread = true

	for name, order := range map[string][2]configstore.Message{
		"backfill first": {backfilled, real},
		"real first":     {real, backfilled},
	} {
		t.Run(name, func(t *testing.T) {
			store, err := configstore.OpenMemory()
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			for _, m := range order {
				if _, err := mergeMessages(ctx, store, []configstore.Message{m}); err != nil {
					t.Fatal(err)
				}
			}
			var rows []configstore.Message
			if err := store.DB().Find(&rows).Error; err != nil {
				t.Fatal(err)
			}
			if len(rows) != 1 || rows[0].Source != "rf" || rows[0].MsgID != "7" {
				t.Fatalf("rows = %+v", rows)
			}
		})
	}
}
