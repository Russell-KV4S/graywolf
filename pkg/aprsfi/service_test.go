package aprsfi

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/chrissnell/graywolf/pkg/configstore"
	"github.com/chrissnell/graywolf/pkg/messages"
)

type fakeImporter struct{ got []messages.BackfillMessage }

func (f *fakeImporter) ImportBackfill(_ context.Context, b messages.BackfillMessage) (bool, error) {
	f.got = append(f.got, b)
	return true, nil
}

func newTestService(t *testing.T, handler http.HandlerFunc) (*Service, *fakeImporter) {
	t.Helper()
	store, err := configstore.OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ctx := context.Background()
	if err := store.UpsertStationConfig(ctx, configstore.StationConfig{Callsign: "K0ABC-1"}); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertAprsFiConfig(ctx, &configstore.AprsFiConfig{Enabled: true, APIKey: "secretkey", ExtraCalls: "K0ABC-7"}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	imp := &fakeImporter{}
	s := NewService(store, imp, "1.2.3")
	s.client.baseURL = srv.URL
	return s, imp
}

func reply(w io.Writer, rows ...[3]string) {
	var parts []string
	for i, r := range rows {
		parts = append(parts, fmt.Sprintf(`{"messageid":"%d","time":"%d","srccall":%q,"dst":%q,"message":%q}`,
			i, 1700000000+i, r[0], r[1], r[2]))
	}
	fmt.Fprintf(w, `{"command":"get","result":"ok","entries":[%s]}`, strings.Join(parts, ","))
}

func TestFetchInbox(t *testing.T) {
	s, imp := newTestService(t, func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("dst"); got != "K0ABC-1,K0ABC,K0ABC-7" {
			t.Errorf("dst = %q", got)
		}
		if ua := r.Header.Get("User-Agent"); !strings.HasPrefix(ua, "graywolf/1.2.3 (+") {
			t.Errorf("user agent = %q", ua)
		}
		reply(w,
			[3]string{"W1AW", "K0ABC-1", "hello{12}34"},
			[3]string{"W1AW", "K0ABC-1", "ack55"},
			[3]string{"K0ABC-1", "K0ABC-7", "from this station"},
			[3]string{"W1AW", "K0ZZZ", "not ours"},
		)
	})
	res, err := s.Fetch(context.Background(), "", false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Imported != 1 || len(imp.got) != 1 {
		t.Fatalf("imported %d: %+v", res.Imported, imp.got)
	}
	m := imp.got[0]
	if m.Outbound || m.Text != "hello" || m.MsgID != "12" || m.ReplyAckID != "34" {
		t.Fatalf("message = %+v", m)
	}
	again, err := s.Fetch(context.Background(), "", false)
	if err != nil || !again.Skipped {
		t.Fatalf("second fetch not throttled: %+v %v", again, err)
	}
}

func TestFetchThreadKeepsOnlyOurSends(t *testing.T) {
	s, imp := newTestService(t, func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("dst"); got != "W1AW" {
			t.Errorf("dst = %q", got)
		}
		reply(w,
			[3]string{"K0ABC-1", "W1AW", "mine"},
			[3]string{"K0ABC-9", "W1AW", "my other radio"},
			[3]string{"N5XYZ", "W1AW", "someone else"},
		)
	})
	if _, err := s.Fetch(context.Background(), "w1aw", false); err != nil {
		t.Fatal(err)
	}
	if len(imp.got) != 2 || !imp.got[0].Outbound || !imp.got[1].Outbound {
		t.Fatalf("got %+v", imp.got)
	}
}

func TestFetchFailureBacksOffAndHidesKey(t *testing.T) {
	s, _ := newTestService(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"result":"fail","description":"authentication failed: wrong API key"}`)
	})
	now := time.Now()
	s.now = func() time.Time { return now }
	if _, err := s.Fetch(context.Background(), "", false); err == nil || !strings.Contains(err.Error(), "wrong API key") {
		t.Fatalf("err = %v", err)
	}
	res, err := s.Fetch(context.Background(), "W1AW", false)
	if err != nil || !res.Skipped {
		t.Fatalf("not backed off: %+v %v", res, err)
	}

	s.client.baseURL = "http://127.0.0.1:1"
	_, err = s.Fetch(context.Background(), "N5XYZ", true)
	if err == nil || strings.Contains(err.Error(), "secretkey") {
		t.Fatalf("transport error leaks key or missing: %v", err)
	}
}
