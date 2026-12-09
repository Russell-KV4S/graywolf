package messages

import (
	"context"
	"testing"
	"time"
)

func TestImportBackfillDedupsAndAdopts(t *testing.T) {
	ctx := context.Background()
	svc, _, _, cleanup := buildService(t)
	defer cleanup()

	b := BackfillMessage{From: "W1AW", To: "N0CALL", Text: "hello", At: time.Now().UTC().Add(-10 * time.Minute)}
	added, err := svc.ImportBackfill(ctx, b)
	if err != nil || !added {
		t.Fatalf("first import: %v %v", added, err)
	}
	later := b
	later.At = b.At.Add(5 * time.Minute)
	if added, err = svc.ImportBackfill(ctx, later); err != nil || added {
		t.Fatalf("duplicate imported: %v %v", added, err)
	}

	// The same message then arrives live: the row is upgraded, not doubled.
	live := seedMsg("in", "N0CALL", "W1AW", "N0CALL", "hello", "42")
	live.ThreadKind = ThreadKindDM
	ok, err := svc.cfg.Store.adoptBackfill(ctx, live)
	if err != nil || !ok {
		t.Fatalf("adopt: %v %v", ok, err)
	}
	rows, _, err := svc.cfg.Store.List(ctx, Filter{Limit: 10})
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows = %d %v", len(rows), err)
	}
	if rows[0].Source != "rf" || rows[0].MsgID != "42" || !rows[0].Unread {
		t.Fatalf("row = %+v", rows[0])
	}

	// A deleted message must stay deleted.
	if err := svc.cfg.Store.SoftDelete(ctx, rows[0].ID); err != nil {
		t.Fatal(err)
	}
	if added, err = svc.ImportBackfill(ctx, b); err != nil || added {
		t.Fatalf("deleted message resurrected: %v %v", added, err)
	}
}

func TestImportBackfillOutboundAndOld(t *testing.T) {
	ctx := context.Background()
	svc, _, _, cleanup := buildService(t)
	defer cleanup()

	for _, b := range []BackfillMessage{
		{Outbound: true, From: "N0CALL", To: "W1AW", Text: "sent elsewhere", At: time.Now()},
		{From: "W1AW", To: "N0CALL", Text: "ancient", At: time.Now().Add(-30 * 24 * time.Hour)},
	} {
		if added, err := svc.ImportBackfill(ctx, b); err != nil || !added {
			t.Fatalf("import %q: %v %v", b.Text, added, err)
		}
	}
	rows, _, err := svc.cfg.Store.List(ctx, Filter{Limit: 10})
	if err != nil || len(rows) != 2 {
		t.Fatalf("rows = %d %v", len(rows), err)
	}
	for _, r := range rows {
		if r.ThreadKey != "W1AW" || r.Unread || r.NextRetryAt != nil {
			t.Fatalf("row = %+v", r)
		}
	}
	due, err := svc.cfg.Store.ListRetryDue(ctx, time.Now().Add(time.Hour))
	if err != nil || len(due) != 0 {
		t.Fatalf("backfilled row queued for retry: %v %v", due, err)
	}
}
