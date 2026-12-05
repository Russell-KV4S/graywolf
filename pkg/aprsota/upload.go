package aprsota

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Logbook services the local log can be uploaded to.
const (
	UploadQRZ  = "qrz"
	UploadEQSL = "eqsl"
)

const (
	defaultQRZURL  = "https://logbook.qrz.com/api"
	defaultEQSLURL = "https://www.eqsl.cc/qslcard/ImportADIF.cfm"
	// Reports the account's last upload date, so it checks a login without
	// writing anything.
	defaultEQSLCheckURL = "https://www.eqsl.cc/qslcard/DisplayLastUploadDate.cfm"

	// An upload stops after this many rejections in a row, so a problem that
	// affects every record does not hammer the service.
	maxConsecutiveFailures = 5
	maxUploadReply         = 64 << 10
	maxReasonLen           = 200
)

var (
	// ErrUploadNotConfigured means the service has no stored credentials.
	ErrUploadNotConfigured = errors.New("add your credentials for this service on the Settings tab first")
	// ErrUploadBusy means another upload is still running.
	ErrUploadBusy = errors.New("an upload is already running")
	// ErrUnknownService names a logbook service graywolf cannot upload to.
	ErrUnknownService = errors.New("unknown logbook service")
)

// UploadCredentialsRequest changes the stored logbook credentials. Blank
// fields leave the stored value alone.
type UploadCredentialsRequest struct {
	QRZKey       string
	ClearQRZ     bool
	EQSLUser     string
	EQSLPassword string
	ClearEQSL    bool
}

// LoginCheck is the answer to a credential test.
type LoginCheck struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
}

// UploadError is one record a service refused.
type UploadError struct {
	Station  string    `json:"station"`
	WorkedAt time.Time `json:"worked_at"`
	Reason   string    `json:"reason"`
}

// UploadResult summarizes one upload run.
type UploadResult struct {
	Service    string        `json:"service"`
	Sent       int           `json:"sent"`
	Duplicates int           `json:"duplicates"`
	Failed     int           `json:"failed"`
	Remaining  int           `json:"remaining"`
	Errors     []UploadError `json:"errors,omitempty"`
	// Stopped explains why the run ended early, when it did.
	Stopped string `json:"stopped,omitempty"`
}

type uploadOutcome int

const (
	uploadSent uploadOutcome = iota
	uploadDuplicate
	uploadRejected // this record only
	uploadFatal    // credentials, network or service trouble: stop the run
)

// uploadScope names the account a sent mark belongs to: the service plus a
// fingerprint of the QRZ key or eQSL user. It is empty without credentials.
// Marks are filed this way so they can sync between devices without the
// credentials, and so another account starts with nothing sent.
func uploadScope(cfg *Config, service string) string {
	var account string
	switch service {
	case UploadQRZ:
		account = cfg.QRZKey
	case UploadEQSL:
		account = strings.ToLower(cfg.EQSLUser)
	}
	if account == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(account))
	return service + ":" + hex.EncodeToString(sum[:8])
}

// adoptUploadMarks files marks saved without an account under the stored one.
func (s *Service) adoptUploadMarks(ctx context.Context, cfg *Config) error {
	for _, service := range []string{UploadQRZ, UploadEQSL} {
		if scope := uploadScope(cfg, service); scope != "" {
			if err := s.store.renameUploads(ctx, service, scope); err != nil {
				return err
			}
		}
	}
	return nil
}

// UpdateUploadCredentials stores the logbook credentials.
func (s *Service) UpdateUploadCredentials(ctx context.Context, req UploadCredentialsRequest) (ConfigView, error) {
	if !s.uploadMu.TryLock() {
		return ConfigView{}, ErrUploadBusy
	}
	defer s.uploadMu.Unlock()

	cfg, err := s.store.GetConfig(ctx)
	if err != nil {
		return ConfigView{}, err
	}
	if err := s.adoptUploadMarks(ctx, cfg); err != nil {
		return ConfigView{}, err
	}
	if req.ClearQRZ {
		cfg.QRZKey = ""
	} else if key := strings.TrimSpace(req.QRZKey); key != "" {
		cfg.QRZKey = key
	}
	if req.ClearEQSL {
		cfg.EQSLUser, cfg.EQSLPassword = "", ""
	} else {
		if user := strings.TrimSpace(req.EQSLUser); user != "" && !strings.EqualFold(user, cfg.EQSLUser) {
			cfg.EQSLUser, cfg.EQSLPassword = user, ""
		}
		if req.EQSLPassword != "" {
			cfg.EQSLPassword = req.EQSLPassword
		}
	}
	if err := s.store.SaveUploadCredentials(ctx, cfg); err != nil {
		return ConfigView{}, err
	}
	return configViewFromModel(cfg), nil
}

// TestUploadLogin asks a service whether the credentials work, without sending
// any contact. Blank fields in req fall back to the stored ones.
func (s *Service) TestUploadLogin(ctx context.Context, service string, req UploadCredentialsRequest, version string) (*LoginCheck, error) {
	if service != UploadQRZ && service != UploadEQSL {
		return nil, ErrUnknownService
	}
	cfg, err := s.store.GetConfig(ctx)
	if err != nil {
		return nil, err
	}
	agent := "graywolf/" + sanitizeADIFASCII(version)

	if service == UploadQRZ {
		key := orDefault(strings.TrimSpace(req.QRZKey), cfg.QRZKey)
		if key == "" {
			return nil, ErrUploadNotConfigured
		}
		form := url.Values{"KEY": {key}, "ACTION": {"STATUS"}}
		body, err := s.postUpload(ctx, s.qrzURL, "application/x-www-form-urlencoded", agent, strings.NewReader(form.Encode()))
		if err != nil {
			return &LoginCheck{Message: "QRZ: " + clipReason(err.Error())}, nil
		}
		return parseQRZStatus(body), nil
	}

	user := orDefault(strings.TrimSpace(req.EQSLUser), cfg.EQSLUser)
	password := req.EQSLPassword
	// The stored password belongs to the stored user only.
	if password == "" && strings.EqualFold(user, cfg.EQSLUser) {
		password = cfg.EQSLPassword
	}
	if user == "" || password == "" {
		return nil, ErrUploadNotConfigured
	}
	// POST keeps the password out of URLs and server logs.
	form := url.Values{"Username": {user}, "Password": {password}}
	body, err := s.postUpload(ctx, s.eqslCheckURL, "application/x-www-form-urlencoded", agent, strings.NewReader(form.Encode()))
	if err != nil {
		return &LoginCheck{Message: "eQSL: " + clipReason(err.Error())}, nil
	}
	return parseEQSLCheck(body), nil
}

var qrzCallRe = regexp.MustCompile(`(?:^|&|=)CALLSIGN=([A-Za-z0-9/-]+)`)

// parseQRZStatus reads the answer to ACTION=STATUS.
func parseQRZStatus(body string) *LoginCheck {
	outcome, reason := parseQRZReply(body)
	if outcome != uploadSent {
		return &LoginCheck{Message: clipReason(orDefault(reason, "QRZ did not accept the key"))}
	}
	message := "QRZ accepted the key."
	decoded, err := url.QueryUnescape(strings.TrimSpace(body))
	if err != nil {
		decoded = body
	}
	if m := qrzCallRe.FindStringSubmatch(decoded); m != nil {
		message = "QRZ accepted the key for the " + strings.ToUpper(m[1]) + " logbook."
	}
	return &LoginCheck{OK: true, Message: message}
}

// parseEQSLCheck reads DisplayLastUploadDate's page
// (https://www.eqsl.cc/qslcard/DisplayLastUploadDate.txt).
func parseEQSLCheck(body string) *LoginCheck {
	text := eqslText(body)
	for _, line := range strings.Split(text, "\n") {
		line = strings.Join(strings.Fields(line), " ")
		if i := strings.Index(line, "Error:"); i >= 0 {
			return &LoginCheck{Message: clipReason("eQSL " + line[i:])}
		}
		if i := strings.Index(line, "Your last ADIF upload was"); i >= 0 {
			return &LoginCheck{OK: true, Message: clipReason("eQSL login works. " + line[i:])}
		}
		if strings.Contains(line, "Last upload date/time unknown") {
			return &LoginCheck{OK: true, Message: "eQSL login works. No earlier upload is on record."}
		}
	}
	return &LoginCheck{Message: "eQSL sent an unexpected reply"}
}

// eqslText reduces one of eQSL's HTML pages to plain lines.
func eqslText(body string) string {
	text := htmlComment.ReplaceAllString(body, " ")
	text = htmlBreak.ReplaceAllString(text, "\n")
	return html.UnescapeString(htmlTag.ReplaceAllString(text, " "))
}

// PendingUploads counts, per service, the QSOs it has not accepted yet.
func (s *Service) PendingUploads(ctx context.Context) (map[string]int, error) {
	qsos, err := s.store.ListQSOs(ctx, 0)
	if err != nil {
		return nil, err
	}
	cfg, err := s.store.GetConfig(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.adoptUploadMarks(ctx, cfg); err != nil {
		return nil, err
	}
	out := make(map[string]int, 2)
	for _, service := range []string{UploadQRZ, UploadEQSL} {
		done, err := s.store.UploadedQSOs(ctx, uploadScope(cfg, service))
		if err != nil {
			return nil, err
		}
		out[service] = len(pendingQSOs(qsos, done))
	}
	return out, nil
}

// pendingQSOs returns the uploadable QSOs not in done, oldest first.
func pendingQSOs(qsos []QSOEntry, done map[int64]bool) []QSOEntry {
	var out []QSOEntry
	for _, q := range qsos {
		if !done[q.ID] && strings.TrimSpace(q.Station) != "" && !q.WorkedAt.IsZero() {
			out = append(out, q)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].WorkedAt.Before(out[j].WorkedAt) })
	return out
}

// UploadLog sends every QSO the service has not accepted yet, one record per
// request, and remembers the ones it takes.
func (s *Service) UploadLog(ctx context.Context, service, band, version string) (*UploadResult, error) {
	if service != UploadQRZ && service != UploadEQSL {
		return nil, ErrUnknownService
	}
	if !s.uploadMu.TryLock() {
		return nil, ErrUploadBusy
	}
	defer s.uploadMu.Unlock()

	cfg, err := s.store.GetConfig(ctx)
	if err != nil {
		return nil, err
	}
	if (service == UploadQRZ && cfg.QRZKey == "") ||
		(service == UploadEQSL && (cfg.EQSLUser == "" || cfg.EQSLPassword == "")) {
		return nil, ErrUploadNotConfigured
	}
	qsos, err := s.store.ListQSOs(ctx, 0)
	if err != nil {
		return nil, err
	}
	if err := s.adoptUploadMarks(ctx, cfg); err != nil {
		return nil, err
	}
	scope := uploadScope(cfg, service)
	done, err := s.store.UploadedQSOs(ctx, scope)
	if err != nil {
		return nil, err
	}
	pending := pendingQSOs(qsos, done)
	band = adifBand(band)
	me, myCall := adifCalls(s.ourCall())
	agent := "graywolf/" + sanitizeADIFASCII(version)

	res := &UploadResult{Service: service, Remaining: len(pending)}
	inARow := 0
	for _, q := range pending {
		if ctx.Err() != nil {
			res.Stopped = "upload cancelled"
			break
		}
		record := adifRecord(q, me, myCall, band)
		var outcome uploadOutcome
		var reason string
		if service == UploadQRZ {
			outcome, reason = s.sendQRZ(ctx, cfg.QRZKey, record, agent)
		} else {
			outcome, reason = s.sendEQSL(ctx, cfg.EQSLUser, cfg.EQSLPassword, record, agent)
		}
		reason = clipReason(reason)

		if outcome == uploadFatal {
			res.Stopped = reason
			break
		}
		if outcome == uploadRejected {
			res.Failed++
			res.Errors = append(res.Errors, UploadError{Station: q.Station, WorkedAt: q.WorkedAt, Reason: reason})
			if inARow++; inARow >= maxConsecutiveFailures {
				res.Stopped = fmt.Sprintf("stopped after %d rejections in a row", inARow)
				break
			}
			continue
		}
		inARow = 0
		// The service has the record now, so note it even if the caller has gone.
		if err := s.store.MarkUploaded(context.WithoutCancel(ctx), q.ID, scope, s.nowFn()); err != nil {
			return nil, err
		}
		res.Remaining--
		if outcome == uploadDuplicate {
			res.Duplicates++
		} else {
			res.Sent++
		}
	}
	return res, nil
}

// sendQRZ inserts one record through the QRZ Logbook API.
func (s *Service) sendQRZ(ctx context.Context, key, record, agent string) (uploadOutcome, string) {
	form := url.Values{"KEY": {key}, "ACTION": {"INSERT"}, "ADIF": {record}}
	body, err := s.postUpload(ctx, s.qrzURL, "application/x-www-form-urlencoded", agent, strings.NewReader(form.Encode()))
	if err != nil {
		return uploadFatal, "QRZ: " + err.Error()
	}
	return parseQRZReply(body)
}

// parseQRZReply reads QRZ's "RESULT=OK&LOGID=1&COUNT=1" style answer.
func parseQRZReply(body string) (uploadOutcome, string) {
	fields := map[string]string{}
	for _, pair := range strings.Split(strings.TrimSpace(body), "&") {
		name, value, ok := strings.Cut(pair, "=")
		if !ok {
			continue
		}
		if decoded, err := url.QueryUnescape(value); err == nil {
			value = decoded
		}
		fields[strings.ToUpper(strings.TrimSpace(name))] = strings.TrimSpace(value)
	}
	result := strings.ToUpper(fields["RESULT"])
	reason := fields["REASON"]
	lower := strings.ToLower(reason)
	switch {
	case result == "OK" || result == "REPLACE":
		return uploadSent, ""
	case result == "AUTH":
		return uploadFatal, "QRZ refused the API key: " + orDefault(reason, "check the key and your QRZ subscription")
	case result != "FAIL":
		return uploadFatal, "QRZ sent an unexpected reply"
	case strings.Contains(lower, "duplicate"):
		return uploadDuplicate, ""
	case strings.Contains(lower, "api key") || strings.Contains(lower, "subscri"):
		return uploadFatal, "QRZ: " + reason
	default:
		return uploadRejected, orDefault(reason, "rejected without a reason")
	}
}

// sendEQSL uploads one record through eQSL's ADIF import interface
// (https://www.eqsl.cc/qslcard/ImportADIF.txt). The credentials travel in the
// ADIF header of the posted file.
func (s *Service) sendEQSL(ctx context.Context, user, password, record, agent string) (uploadOutcome, string) {
	// adifField would rewrite the password, so these two are written verbatim.
	file := fmt.Sprintf("graywolf upload\n<EQSL_USER:%d>%s <EQSL_PSWD:%d>%s %s<EOH>\n%s\n",
		len(user), user, len(password), password, adifField("PROGRAMID", "graywolf"), record)

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("Filename", "graywolf.adi")
	if err == nil {
		_, err = io.WriteString(part, file)
	}
	if err == nil {
		err = mw.Close()
	}
	if err != nil {
		return uploadFatal, "eQSL: " + err.Error()
	}
	reply, err := s.postUpload(ctx, s.eqslURL, mw.FormDataContentType(), agent, &body)
	if err != nil {
		return uploadFatal, "eQSL: " + err.Error()
	}
	return parseEQSLReply(reply)
}

var (
	htmlComment  = regexp.MustCompile(`(?s)<!--.*?-->`)
	htmlBreak    = regexp.MustCompile(`(?i)<(br|p|/p|/div|/tr|/li|/h[1-6])\b[^>]*>`)
	htmlTag      = regexp.MustCompile(`<[^>]*>`)
	eqslResultRe = regexp.MustCompile(`(?i)Result:\s*(\d+)\s+out of\s+(\d+)\s+records? added`)
)

// parseEQSLReply reads the HTML page eQSL answers an import with.
func parseEQSLReply(body string) (uploadOutcome, string) {
	text := eqslText(body)
	var warning, failure string
	for _, line := range strings.Split(text, "\n") {
		line = strings.Join(strings.Fields(line), " ")
		if i := strings.Index(line, "Error:"); i >= 0 && failure == "" {
			failure = line[i:]
		}
		if i := strings.Index(line, "Warning:"); i >= 0 && warning == "" {
			warning = line[i:]
		}
	}
	if failure != "" {
		return uploadFatal, "eQSL " + failure
	}
	if strings.Contains(strings.ToLower(warning), "duplicate") {
		return uploadDuplicate, ""
	}
	m := eqslResultRe.FindStringSubmatch(text)
	switch {
	case m != nil && m[1] != "0":
		return uploadSent, ""
	case warning != "":
		return uploadRejected, warning
	case m != nil:
		return uploadRejected, "eQSL did not add the record"
	default:
		return uploadFatal, "eQSL sent an unexpected reply"
	}
}

func (s *Service) postUpload(ctx context.Context, target, contentType, agent string, body io.Reader) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("User-Agent", agent)
	resp, err := s.uploadHTTP.Do(req)
	if err != nil {
		return "", fmt.Errorf("could not reach the service: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("service answered HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxUploadReply))
	if err != nil {
		return "", fmt.Errorf("reading the reply: %w", err)
	}
	return string(b), nil
}

// newUploadClient never follows redirects: the request body holds credentials.
func newUploadClient() *http.Client {
	return &http.Client{
		Timeout: 30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func orDefault(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

func clipReason(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > maxReasonLen {
		return string(r[:maxReasonLen]) + "..."
	}
	return s
}
