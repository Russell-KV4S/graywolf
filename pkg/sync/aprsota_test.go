package sync

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/chrissnell/graywolf/pkg/aprs"
	"github.com/chrissnell/graywolf/pkg/aprsota"
	"github.com/chrissnell/graywolf/pkg/configstore"
	"github.com/chrissnell/graywolf/pkg/messages"
	"github.com/chrissnell/graywolf/pkg/stationcache"
)

type nopOtaSender struct{}

func (nopOtaSender) SendMessage(_ context.Context, req messages.SendMessageRequest) (*configstore.Message, error) {
	return &configstore.Message{Text: req.Text}, nil
}

func TestTwoDeviceAprsOtaSync(t *testing.T) {
	ctx := context.Background()
	relay := startMemoryRelay(t, "test-sync-token")
	defer relay.Close()

	device := func(name string) (*Engine, *aprsota.Service) {
		store, err := configstore.Open(filepath.Join(t.TempDir(), name+".db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.Close() })
		cfg, _ := store.GetSyncConfig(ctx)
		cfg.Enabled = true
		cfg.RelayURL = relay.URL
		cfg.AuthToken = "test-sync-token"
		cfg.Passphrase = "shared-passphrase"
		cfg.DeviceName = name
		if err := store.UpsertSyncConfig(ctx, cfg); err != nil {
			t.Fatal(err)
		}
		ota, err := aprsota.NewService(aprsota.ServiceConfig{DB: store.DB(), OurCall: func() string { return "KV4S" }})
		if err != nil {
			t.Fatal(err)
		}
		ota.SetMessageSender(nopOtaSender{})
		cache := stationcache.NewPersistentCache(nil)
		t.Cleanup(func() { cache.Close() })
		engine := NewEngine(store, cache, nil)
		engine.SetAprsOta(ota)
		return engine, ota
	}
	engA, otaA := device("a")
	engB, otaB := device("b")

	run := func(e *Engine) {
		t.Helper()
		if _, err := e.SyncNow(ctx); err != nil {
			t.Fatal(err)
		}
	}
	snap := func(s *aprsota.Service) *aprsota.Snapshot {
		t.Helper()
		out, err := s.Snapshot(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}

	reply := func(s *aprsota.Service, text, id string) {
		s.ObserveInboundMessage(ctx, nil, "OTA", aprsMessage(text, id))
	}

	// A hosts an op, gets a chaser and confirms them.
	reply(otaA, "KV4S is on the air from EM63qi. aprsota.org/KV4S", "1")
	reply(otaA, "DE KE4PIC EM97xe Thanks", "2")
	if !snap(otaA).State.Hosting {
		t.Fatal("device A should be hosting")
	}
	if _, err := otaA.SendCommand(ctx, aprsota.SendCommandRequest{Text: "QSL KE4PIC 73"}); err != nil {
		t.Fatal(err)
	}
	token := "aprsota_secret"
	off := false
	if _, err := otaA.UpdateConfig(ctx, aprsota.UpdateConfigRequest{APIToken: token, DefaultVia: "rf_only", AutoBeacon: &off}); err != nil {
		t.Fatal(err)
	}

	chase, qsl := "599 EM63", "73 thanks"
	if _, err := otaA.UpdateMessages(ctx, aprsota.UpdateMessagesRequest{ChaseMessage: &chase, QSLMessage: &qsl}); err != nil {
		t.Fatal(err)
	}

	run(engA)
	// An idle device syncing for the first time must receive, not overwrite.
	run(engB)
	b := snap(otaB)
	if !b.State.Hosting || b.Stats.Hosted != 1 || len(b.Feed) != len(snap(otaA).Feed) {
		t.Fatalf("B hosting=%v hosted=%d feed=%d", b.State.Hosting, b.Stats.Hosted, len(b.Feed))
	}
	if b.Config.DefaultVia != "rf_only" || b.Config.AutoBeacon || b.Config.HasToken {
		t.Fatalf("B config = %+v; want prefs without the token", b.Config)
	}

	if b.Config.ChaseMessage != chase || b.Config.QSLMessage != qsl {
		t.Fatalf("B messages = %q / %q", b.Config.ChaseMessage, b.Config.QSLMessage)
	}

	// Clearing one on B reaches A and leaves the other alone.
	time.Sleep(20 * time.Millisecond)
	blank := ""
	if _, err := otaB.UpdateMessages(ctx, aprsota.UpdateMessagesRequest{ChaseMessage: &blank}); err != nil {
		t.Fatal(err)
	}
	run(engB)
	run(engA)
	if got := snap(otaA).Config; got.ChaseMessage != "" || got.QSLMessage != qsl {
		t.Fatalf("A messages after clear = %q / %q", got.ChaseMessage, got.QSLMessage)
	}

	// Ending the op on B reaches A, and repeated passes add no duplicates.
	time.Sleep(20 * time.Millisecond)
	reply(otaB, "Op complete. 1 QSO", "3")
	if snap(otaB).State.Hosting {
		t.Fatal("device B should be off the air")
	}
	for range 3 {
		run(engB)
		run(engA)
	}
	a := snap(otaA)
	b = snap(otaB)
	if a.State.Hosting || b.State.Hosting {
		t.Fatalf("hosting after DONE: a=%v b=%v", a.State.Hosting, b.State.Hosting)
	}
	if a.Stats.Hosted != 1 || b.Stats.Hosted != 1 || len(a.Feed) != len(b.Feed) {
		t.Fatalf("diverged: a hosted=%d feed=%d, b hosted=%d feed=%d", a.Stats.Hosted, len(a.Feed), b.Stats.Hosted, len(b.Feed))
	}
	// Once settled there is nothing left to send.
	if data, _, err := otaA.ExportSync(ctx); err != nil || data != nil {
		t.Fatalf("expected nothing pending, got %+v err=%v", data, err)
	}
}

func aprsMessage(text, id string) *aprs.Message {
	return &aprs.Message{Addressee: "KV4S", Text: text, MessageID: id}
}
