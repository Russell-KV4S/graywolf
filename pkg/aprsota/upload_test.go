package aprsota

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chrissnell/graywolf/pkg/configstore"
)

func newUploadService(t *testing.T) *Service {
	t.Helper()
	// A file per call: OpenMemory databases share their contents.
	cs, err := configstore.Open(filepath.Join(t.TempDir(), "upload.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	svc, err := NewService(ServiceConfig{DB: cs.DB(), OurCall: func() string { return "KV4S-7" }})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	for i, call := range []string{"DL7PJ-9", "KM7BJY-7", "KJ5IMV-2"} {
		q := QSOEntry{Role: "host", Station: call, WorkedAt: time.Date(2026, 12, 4, 18, i, 0, 0, time.UTC)}
		if err := svc.store.InsertQSO(context.Background(), &q); err != nil {
			t.Fatalf("InsertQSO: %v", err)
		}
	}
	return svc
}

func TestUploadQRZ(t *testing.T) {
	ctx := context.Background()
	svc := newUploadService(t)
	if _, err := svc.UploadLog(ctx, UploadQRZ, "", "1.0"); !errors.Is(err, ErrUploadNotConfigured) {
		t.Fatalf("without a key: %v", err)
	}
	if _, err := svc.UpdateUploadCredentials(ctx, UploadCredentialsRequest{QRZKey: "ABCD-1234"}); err != nil {
		t.Fatalf("save key: %v", err)
	}

	replies := []string{
		"RESULT=OK&LOGID=1&COUNT=1",
		"RESULT=FAIL&REASON=Unable to add QSO to database: duplicate&EXTENDED=",
		"RESULT=FAIL&REASON=add_qso: outside date range",
	}
	var records []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.PostFormValue("KEY") != "ABCD-1234" || r.PostFormValue("ACTION") != "INSERT" {
			t.Errorf("bad form: %v", r.PostForm)
		}
		if r.UserAgent() != "graywolf/1.0" {
			t.Errorf("user agent = %q", r.UserAgent())
		}
		records = append(records, r.PostFormValue("ADIF"))
		_, _ = io.WriteString(w, replies[(len(records)-1)%len(replies)])
	}))
	defer srv.Close()
	svc.qrzURL = srv.URL

	res, err := svc.UploadLog(ctx, UploadQRZ, "70cm", "1.0")
	if err != nil {
		t.Fatalf("UploadLog: %v", err)
	}
	if res.Sent != 1 || res.Duplicates != 1 || res.Failed != 1 || res.Remaining != 1 || res.Stopped != "" {
		t.Fatalf("result = %+v", res)
	}
	for _, want := range []string{"<CALL:5>DL7PJ", "<BAND:4>70cm", "<MODE:3>PKT", "<EOR>"} {
		if !strings.Contains(records[0], want) {
			t.Errorf("record missing %q: %s", want, records[0])
		}
	}
	if strings.Contains(records[0], "<EOH>") {
		t.Errorf("QRZ record carries a header: %s", records[0])
	}

	// Only the rejected record goes again.
	records, replies = nil, []string{"RESULT=OK"}
	if res, err = svc.UploadLog(ctx, UploadQRZ, "", "1.0"); err != nil || res.Sent != 1 || len(records) != 1 {
		t.Fatalf("retry: %+v %v (%d requests)", res, err, len(records))
	}
	pending, err := svc.PendingUploads(ctx)
	if err != nil || pending[UploadQRZ] != 0 || pending[UploadEQSL] != 3 {
		t.Fatalf("pending = %v, %v", pending, err)
	}

	// Another key is another logbook.
	if _, err := svc.UpdateUploadCredentials(ctx, UploadCredentialsRequest{QRZKey: "WXYZ-9999"}); err != nil {
		t.Fatalf("change key: %v", err)
	}
	if pending, _ = svc.PendingUploads(ctx); pending[UploadQRZ] != 3 {
		t.Fatalf("pending after key change = %v", pending)
	}
}

func TestUploadMarksSync(t *testing.T) {
	ctx := context.Background()
	from, to := newUploadService(t), newUploadService(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "RESULT=OK&LOGID=1&COUNT=1")
	}))
	defer srv.Close()
	from.qrzURL = srv.URL
	setKey := func(s *Service, req UploadCredentialsRequest) {
		t.Helper()
		if _, err := s.UpdateUploadCredentials(ctx, req); err != nil {
			t.Fatalf("credentials: %v", err)
		}
	}
	pendingQRZ := func(s *Service) int {
		t.Helper()
		p, err := s.PendingUploads(ctx)
		if err != nil {
			t.Fatalf("PendingUploads: %v", err)
		}
		return p[UploadQRZ]
	}
	setKey(from, UploadCredentialsRequest{QRZKey: "ABCD-1234"})
	if _, err := from.UploadLog(ctx, UploadQRZ, "2m", "1.0"); err != nil {
		t.Fatalf("UploadLog: %v", err)
	}

	data, commit, err := from.ExportSync(ctx)
	if err != nil || data == nil || len(data.Uploads) != 3 {
		t.Fatalf("export: %+v %v", data, err)
	}
	commit()
	blob, err := json.Marshal(data)
	if err != nil || strings.Contains(string(blob), "ABCD-1234") {
		t.Fatalf("key in sync data: %s %v", blob, err)
	}
	if again, _, err := from.ExportSync(ctx); err != nil || again != nil {
		t.Fatalf("second export: %+v %v", again, err)
	}

	// Marks arrive before this device has the key, and apply once it does.
	if n, err := to.MergeSync(ctx, data); err != nil || n < 3 {
		t.Fatalf("merge: %d %v", n, err)
	}
	if got := pendingQRZ(to); got != 3 {
		t.Fatalf("pending without a key = %d", got)
	}
	setKey(to, UploadCredentialsRequest{QRZKey: "ABCD-1234"})
	if got := pendingQRZ(to); got != 0 {
		t.Fatalf("pending with the same key = %d", got)
	}
	setKey(to, UploadCredentialsRequest{QRZKey: "WXYZ-9999"})
	if got := pendingQRZ(to); got != 3 {
		t.Fatalf("pending with another key = %d", got)
	}
	// Repeating the batch changes nothing and does not mark the other account.
	if n, err := to.MergeSync(ctx, data); err != nil || n != 0 {
		t.Fatalf("repeat merge: %d %v", n, err)
	}
	if got := pendingQRZ(to); got != 3 {
		t.Fatalf("pending after repeat = %d", got)
	}
}

func TestUploadMarksAdopted(t *testing.T) {
	ctx := context.Background()
	svc := newUploadService(t)
	if _, err := svc.UpdateUploadCredentials(ctx, UploadCredentialsRequest{QRZKey: "ABCD-1234"}); err != nil {
		t.Fatalf("save key: %v", err)
	}
	qsos, err := svc.store.ListQSOs(ctx, 0)
	if err != nil {
		t.Fatalf("ListQSOs: %v", err)
	}
	// A mark saved by an earlier release names no account.
	if err := svc.store.MarkUploaded(ctx, qsos[0].ID, UploadQRZ, time.Now()); err != nil {
		t.Fatalf("MarkUploaded: %v", err)
	}
	pending, err := svc.PendingUploads(ctx)
	if err != nil || pending[UploadQRZ] != 2 {
		t.Fatalf("pending = %v %v", pending, err)
	}
	if _, err := svc.UpdateUploadCredentials(ctx, UploadCredentialsRequest{QRZKey: "WXYZ-9999"}); err != nil {
		t.Fatalf("change key: %v", err)
	}
	if pending, err = svc.PendingUploads(ctx); err != nil || pending[UploadQRZ] != 3 {
		t.Fatalf("pending for the new key = %v %v", pending, err)
	}
}

func TestUploadEQSL(t *testing.T) {
	ctx := context.Background()
	svc := newUploadService(t)
	view, err := svc.UpdateUploadCredentials(ctx, UploadCredentialsRequest{EQSLUser: "KV4S", EQSLPassword: "p w<&"})
	if err != nil || view.EQSLUser != "KV4S" || !view.HasEQSLPassword {
		t.Fatalf("save login: %+v %v", view, err)
	}
	reply := "<!-- Reply form eQSL.cc ADIF Real-time Interface -->\n<BODY>\nResult: 1 out of 1 records added<BR>\n</BODY>"
	var file string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f, _, err := r.FormFile("Filename")
		if err != nil {
			t.Errorf("FormFile: %v", err)
			return
		}
		b, _ := io.ReadAll(f)
		file = string(b)
		_, _ = io.WriteString(w, reply)
	}))
	defer srv.Close()
	svc.eqslURL = srv.URL

	res, err := svc.UploadLog(ctx, UploadEQSL, "2m", "1.0")
	if err != nil || res.Sent != 3 || res.Remaining != 0 {
		t.Fatalf("UploadLog: %+v %v", res, err)
	}
	for _, want := range []string{"<EQSL_USER:4>KV4S", "<EQSL_PSWD:5>p w<&", "<EOH>", "<BAND:2>2m", "<EOR>"} {
		if !strings.Contains(file, want) {
			t.Errorf("file missing %q: %s", want, file)
		}
	}

	// A bad login stops at the first record and marks nothing.
	if _, err := svc.UpdateUploadCredentials(ctx, UploadCredentialsRequest{EQSLUser: "N0CALL", EQSLPassword: "x"}); err != nil {
		t.Fatalf("change login: %v", err)
	}
	reply = "<BODY>Error: No match on eQSL_User/eQSL_Pswd<BR></BODY>"
	res, err = svc.UploadLog(ctx, UploadEQSL, "2m", "1.0")
	if err != nil || res.Remaining != 3 || res.Failed != 0 || !strings.Contains(res.Stopped, "No match") {
		t.Fatalf("bad login: %+v %v", res, err)
	}
}

func TestParseUploadReplies(t *testing.T) {
	for body, want := range map[string]uploadOutcome{
		"Warning: Y=2026 Bad record: Duplicate<BR>Result: 0 out of 1 records added<BR>": uploadDuplicate,
		"Warning: Bad Band/Freq<BR>Result: 0 out of 1 records added<BR>":                uploadRejected,
		"Caution: ProgramID or Logger not found<BR>Result: 1 out of 1 records added":    uploadSent,
		"<html>maintenance</html>": uploadFatal,
	} {
		if got, _ := parseEQSLReply(body); got != want {
			t.Errorf("eQSL %q = %d, want %d", body, got, want)
		}
	}
	for body, want := range map[string]uploadOutcome{
		"RESULT=AUTH&REASON=invalid":                  uploadFatal,
		"RESULT=FAIL&REASON=invalid api key":          uploadFatal,
		"RESULT=REPLACE&COUNT=1":                      uploadSent,
		"<html>blocked</html>":                        uploadFatal,
		"RESULT=FAIL&REASON=QRZ Internal Error: nope": uploadRejected,
	} {
		if got, _ := parseQRZReply(body); got != want {
			t.Errorf("QRZ %q = %d, want %d", body, got, want)
		}
	}
}

func TestUploadLoginCheck(t *testing.T) {
	ctx := context.Background()
	svc := newUploadService(t)
	var reply string
	var form url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.RawQuery != "" {
			t.Errorf("request = %s %s", r.Method, r.URL)
		}
		_ = r.ParseForm()
		form = r.PostForm
		_, _ = io.WriteString(w, reply)
	}))
	defer srv.Close()
	svc.qrzURL, svc.eqslCheckURL = srv.URL, srv.URL

	if _, err := svc.TestUploadLogin(ctx, UploadQRZ, UploadCredentialsRequest{}, "1.0"); !errors.Is(err, ErrUploadNotConfigured) {
		t.Fatalf("without a key: %v", err)
	}
	reply = "RESULT=OK&DATA=BOOKID=1&CALLSIGN=kv4s&COUNT=25"
	got, err := svc.TestUploadLogin(ctx, UploadQRZ, UploadCredentialsRequest{QRZKey: "K1"}, "1.0")
	if err != nil || !got.OK || !strings.Contains(got.Message, "KV4S") || form.Get("ACTION") != "STATUS" || form.Get("ADIF") != "" {
		t.Fatalf("QRZ good key: %+v %v %v", got, err, form)
	}
	reply = "RESULT=AUTH&REASON=invalid api key"
	if got, _ = svc.TestUploadLogin(ctx, UploadQRZ, UploadCredentialsRequest{QRZKey: "K2"}, "1.0"); got.OK {
		t.Fatalf("QRZ bad key: %+v", got)
	}

	if _, err := svc.UpdateUploadCredentials(ctx, UploadCredentialsRequest{EQSLUser: "KV4S", EQSLPassword: "pw"}); err != nil {
		t.Fatalf("save login: %v", err)
	}
	reply = "<BODY>Your last ADIF upload was 04-Dec-2026 at 02:00 PM GMT<P></BODY>"
	got, err = svc.TestUploadLogin(ctx, UploadEQSL, UploadCredentialsRequest{}, "1.0")
	if err != nil || !got.OK || form.Get("Password") != "pw" {
		t.Fatalf("eQSL stored login: %+v %v", got, err)
	}
	reply = "<BODY>Error: No match on Username/Password (and QTHNickname, if defined)</BODY>"
	if got, _ = svc.TestUploadLogin(ctx, UploadEQSL, UploadCredentialsRequest{EQSLPassword: "bad"}, "1.0"); got.OK || !strings.Contains(got.Message, "No match") {
		t.Fatalf("eQSL bad password: %+v", got)
	}
	// Another user never borrows the stored password.
	if _, err := svc.TestUploadLogin(ctx, UploadEQSL, UploadCredentialsRequest{EQSLUser: "N0CALL"}, "1.0"); !errors.Is(err, ErrUploadNotConfigured) {
		t.Fatalf("other user: %v", err)
	}
}
