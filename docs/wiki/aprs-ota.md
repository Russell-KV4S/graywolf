# APRS OTA (`aprsota.org`)

Graywolf integrates with [APRS On The Air](https://aprsota.org/) using both the 100% off-grid **APRS bot protocol** (over RF or APRS-IS) and the optional authenticated **HTTP JSON API** (`/api/v1/*`).

## Dual-path architecture

1. **RF / APRS Bot Path (zero-config, works off-grid)**
   - Outbound commands (`HOST`, `CHASE`, `QSL`, `STAY`, `DONE`, `PLAN`, `UNPLAN`, `BLAST`, `PING`, `HELP`, and machine forms `CQ!`, `INFO!`, `CHASERS!`, `TIME!`) are sent to the `OTA` addressee through `messages.Service.SendMessage`.
   - `HOST` and `QSL` (including `@CALL QSL ...`) always force `messages.FallbackPolicyRFOnly` per aprsota.org rule #3.
   - Per-command sliding-window rate limits are enforced in `pkg/aprsota/limiter.go` before transmitting.
   - Inbound replies from `OTA` are observed via `messages.InboundObserver` in `pkg/messages/router.go` (`Router.classify` invokes `ObserveInboundMessage` on non-duplicate DMs), updating session state, logging chased/hosted QSOs, recording awards, and optionally auto-sending a confirming position beacon via `beacon.Scheduler.SendNow` (`HOST` prompts refuse `is_only` beacons).
   - Hosted QSOs are logged when we send `QSL`, not on a bot confirmation (success is silent). Repeat sends still transmit but log only once per base callsign per op (`Service.logHostQSO`; without a known op start the window is `MaxOpMinutes`).

2. **Optional HTTP JSON API (`/api/v1/*`)**
   - Optional for Graywolf, but every `/api/v1/*` endpoint needs a token (only `/api/v1/openapi.json` is open). Tokens are free but issued by email from the aprsota.org operator, per project, so a user cannot self-serve one. Handbook: <https://aprsota.org/handbook/api> (pages `api-now`, `api-operators`, `api-ops`, `api-objects` list the endpoints and field shapes).
   - Treat the token as a secret: never commit it (tests use dummy values like `aprsota_good`), never put it in a URL or ship it to the browser. It lives in `aprs_ota_config` and is never synced.
   - Configured in Settings with a Bearer token (`aprsota_...`) and an auto-generated opaque UUIDv4 `OTA-User` header (no PII; aprsota.org forbids callsigns or any personal identifier there, 64 chars max).
   - Response shapes follow the handbook: for example `OpDetail.countries` is a count (integer), not a list. When aprsota.org adds fields the structs in `httpapi.go` can ignore them (`/api/v1` only grows).
   - `pkg/aprsota/httpapi.go` executes all `aprsota.org` requests server-side (aprsota.org sends no CORS headers; raw `api_token` is never returned to the browser).
   - Honors `ETag` / `If-None-Match` (`304`), `Cache-Control` `max-age`, `429 Retry-After`, and enforces a 60-second poll floor on `/api/v1/now`.
   - Live ops from `/api/v1/now` merge with RF `CQ!`/`INFO!` ops in `Service.Snapshot`.

## OTA bot traffic stays out of Messages

Bot DMs are still stored in the `messages` table (ack correlation and retries
need them), but while the OTA service is wired `pkg/webapi` leaves the `dm:OTA`
thread out of `GET /api/messages` (unless a `thread_key` or `peer` is given),
`GET /api/messages/conversations` and `GET /api/messages/events`
(`Server.ownedByAprsOta`). That covers the unread badge, popups and Android
notifications. A new inbox-style message surface must apply the same filter.
Commands typed into the Messages compose box to `OTA` transmit, but only the
replies appear in the Bot Console.

## ADIF export

`ExportADIF` (`pkg/aprsota/adif.go`) always writes `BAND`, defaulting to `2m`
when `GET /api/aprsota/qsos/adif` gets no `band`. QRZ rejects records with
neither `BAND` nor `FREQ`, and its error says "Record is missing MODE
information".

QSOs store no band. The Logbook tab picks one for the whole export
(`ADIF_BANDS` in `web/src/lib/aprsOtaHelpers.js`), remembered in localStorage.

## Logbook uploads (QRZ, eQSL)

`pkg/aprsota/upload.go` backs `PUT /api/aprsota/uploads/config` and
`POST /api/aprsota/uploads/{qrz|eqsl}`. Uploads are manual only.

- `POST /api/aprsota/uploads/{service}/test` checks a login without uploading:
  QRZ `ACTION=STATUS`; eQSL a form POST to `DisplayLastUploadDate.cfm` (their
  doc only shows GET; POST keeps the password out of URLs).
- One record per request. QRZ: form POST to `logbook.qrz.com/api`
  (`KEY`, `ACTION=INSERT`, `ADIF`). eQSL: multipart file `Filename` to
  `ImportADIF.cfm` with `EQSL_USER`/`EQSL_PSWD` in the ADIF header
  (spec: <https://www.eqsl.cc/qslcard/ImportADIF.txt>).
- Accepted and duplicate records are marked in `aprs_ota_uploads`; rejected
  ones are retried on the next run. Its `service` column holds `uploadScope`:
  the service plus a fingerprint of the QRZ key or eQSL user, so another
  account starts with nothing sent. Plain `qrz`/`eqsl` rows from older builds
  are adopted by the stored account (`adoptUploadMarks`).
- Login or service errors stop the run, as do 5 rejections in a row.
- Credentials sit in `aprs_ota_config`, are never returned to the browser or
  synced, and the upload client refuses redirects.
- Neither parser has been checked against a live reply from the services;
  QRZ's follows open-source clients.

## Links in the Bot Console

`web/src/components/LinkedText.svelte` (rules in `web/src/lib/linkify.js`)
links `http(s)` addresses and bare domains with common endings. The Android
shell sends any non-local link to the browser
(`webview/ExternalLinks.kt`, `MainActivity.shouldOverrideUrlLoading`).

## Device sync

`pkg/aprsota/sync.go` (`ExportSync` / `MergeSync`) feeds `pkg/sync.Engine`
(`SetAprsOta`, wired in `pkg/app/wiring.go`). The batch travels as the
`aprs_ota` field of the encrypted **bulletins** blob, so existing
`graywolf-syncd` relays need no upgrade; a new blob kind would be rejected by
them and fail the whole sync pass.

- Logbook, awards and console rows are additive, deduplicated within 120 s.
- Sent marks sync too (`uploads`), naming the QSO by content. A device shows
  them only while it holds the same QRZ key or eQSL user.
- The one-click Chase and QSL messages sync (`messages`), last-writer-wins on
  their own `messages_updated_at`. Never saved means never sent; a cleared
  message does travel.
- Session (hosting, chasing, chasers, worked) and preferences (default
  transport, auto-beacon) are last-writer-wins. `aprs_ota_state.updated_at`
  only advances when the session really changes.
- Never synced: API token, API base URL, OTA user id, confirming-beacon
  choice, pending beacon prompt. Merging never transmits.
- What was already sent is held in memory, so the first pass after a restart
  repeats the history. A device on an older build skips the data and will not
  re-read it until a peer restarts and sends it again.

## Database (migrations 35-37)

Migration 37 adds `chase_message`, `qsl_message` and `messages_updated_at`.
Migration 36 adds the upload credential columns and `aprs_ota_uploads`.
Migration 35 (`pkg/configstore/migrate_aprs_ota.go`) creates five tables via raw SQL (not in `AutoMigrate`):
- `aprs_ota_config` (singleton `id = 1`)
- `aprs_ota_state` (singleton `id = 1`)
- `aprs_ota_qsos`
- `aprs_ota_awards`
- `aprs_ota_feed`

## Wiring & REST surface

- App wiring: `pkg/app/wiring.go` (`wireAprsOta` runs before `wireMessages` so `messages.ServiceConfig.InboundObserver` receives `a.aprsOtaSvc`; `SetMessageSender(a.msgSvc)` binds the outbound path right after `wireMessages`; `apiSrv.SetAprsOtaService` exposes HTTP handlers).
- REST handlers: `pkg/webapi/aprsota.go`, DTOs in `pkg/webapi/dto/aprsota.go`, `@ID` constants in `pkg/webapi/docs/op_ids.go`.
- Frontend: `web/src/routes/AprsOta.svelte` (`/aprs-ota`), `web/src/components/aprsota/*`, `web/src/api/aprsota.js`, `web/src/lib/aprsOtaHelpers.js`, `web/src/lib/stores/aprsOta.svelte.js` (`App.svelte` starts `aprsOtaStore.startPolling()` at 30s on boot to drive the Sidebar unread indicator).
- Live ops auto refresh: the server never polls `/api/v1/now` by itself. `AprsOta.svelte` `autoRefreshLive` calls `POST /api/aprsota/api/refresh` every 65 s (just over the client's 60 s floor) while the page is visible and a token is set. Without a token nothing is automatic, because `CQ!` transmits.
- Bot reply unread count: `AprsOta.svelte` `markConsoleRead` runs on opening the Bot Console, after every snapshot reload and on `visibilitychange`, so replies arriving while the console is on screen are read at once; hidden windows keep them unread. Command button hover text lives in `COMMAND_HELP` (`aprsOtaHelpers.js`). `OtaActionModal` saves a per-command default message. `CHASE` and `QSL` defaults live in `aprs_ota_config` (`PUT /api/aprsota/messages`); other commands use this browser's localStorage (`graywolf.aprsota.message.<MODE>`, `loadSavedMessage`/`saveMessage`). `AprsOta.svelte` moves older browser-held `CHASE`/`QSL` defaults to the server on first load (`browserMessagesToImport`). With a `CHASE` or `QSL` default saved, those buttons transmit it without opening the dialog (`savedCommand`); `OtaSettingsTab` edits and clears both.
