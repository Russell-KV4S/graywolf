export const MAX_APRS_TEXT = 67;

const SYNONYMS = {
  QRV: 'HOST',
  QRT: 'DONE',
  'QRT?': 'TIME',
  QRX: 'PLAN',
  QST: 'BLAST',
  CANCEL: 'UNPLAN',
};

// Hover text for the command buttons, keyed by commandOf() names.
export const COMMAND_HELP = {
  HOST: 'Start hosting an op. Sent over RF only; a position beacon must follow within 5 minutes.',
  PING: 'Check that the bot hears you, and whether your message arrived by RF.',
  CQ: 'Ask the bot who is on the air right now.',
  TIME: 'While hosting: how long until your op goes off the air.',
  PLAN: 'Announce a future op. Opens a form for the start time and description.',
  BLAST: 'Send one message to everyone on an op. Opens a form for the message.',
  STAY: 'Add 30 minutes to your op (2 hours maximum).',
  CHASERS: 'List the chasers still waiting for your QSL.',
  DONE: 'End your op. Opens a form for an optional signoff.',
};

// Operator's saved default message per command dialog. CHASE and QSL are kept
// in the server config so they sync between devices (SYNCED_MESSAGE_FIELDS);
// the rest are kept in this browser.
export const SYNCED_MESSAGE_FIELDS = { CHASE: 'chase_message', QSL: 'qsl_message' };

// The saved CHASE or QSL default from the server config, or null.
export function syncedMessage(mode, config) {
  return config?.[SYNCED_MESSAGE_FIELDS[mode]] || null;
}

// CHASE and QSL defaults that an earlier version left in this browser, as an
// update request, or null when there is nothing to move to the server. Once the
// server holds a saved choice, even a blank one, it wins.
export function browserMessagesToImport(config, storage = globalThis.localStorage) {
  if (config?.messages_saved !== false) return null;
  const request = {};
  for (const [mode, field] of Object.entries(SYNCED_MESSAGE_FIELDS)) {
    const text = loadSavedMessage(mode, storage);
    if (text) request[field] = text;
  }
  return Object.keys(request).length ? request : null;
}

const SAVED_PREFIX = 'graywolf.aprsota.message.';

// Returns the saved text, or null when nothing is saved for this command.
export function loadSavedMessage(mode, storage = globalThis.localStorage) {
  try { return storage.getItem(SAVED_PREFIX + mode) ?? null; }
  catch { return null; }
}

// Saves text as the default for this command; blank text removes it.
// Returns what is saved afterwards.
export function saveMessage(mode, text, storage = globalThis.localStorage) {
  const body = String(text || '').trim();
  try {
    if (body) storage.setItem(SAVED_PREFIX + mode, body);
    else storage.removeItem(SAVED_PREFIX + mode);
  } catch {
    return loadSavedMessage(mode, storage);
  }
  return body || null;
}

// The command a one-click Chase or QSL sends from the saved default, or null
// when the dialog has to open: nothing saved, no station, or too long to send.
export function savedCommand(mode, target, config) {
  const build = { CHASE: buildChaseCommand, QSL: buildQslCommand }[mode];
  const text = build ? syncedMessage(mode, config) : null;
  if (!text || !String(target || '').trim()) return null;
  const command = build(target, text);
  return command.length > MAX_APRS_TEXT ? null : command;
}

export function baseCall(call) {
  return String(call || '').trim().toUpperCase().split('-')[0];
}

export function commandOf(text) {
  const words = String(text || '').trim().toUpperCase().split(/\s+/).filter(Boolean);
  if (words.length === 0) return '';
  let word = words[0];
  if (word.startsWith('@')) {
    return words.length > 1 && words[1] === 'QSL' ? 'QSL' : 'CHASE';
  }
  if (word !== 'QRT?') {
    word = word.replace(/!+$/, '');
  }
  return SYNONYMS[word] || word;
}

export function isRFOnlyCommand(textOrCmd) {
  const cmd = commandOf(textOrCmd);
  return cmd === 'HOST' || cmd === 'QSL';
}

export function buildHostCommand(description) {
  const desc = String(description || '').trim();
  return desc ? `HOST ${desc}` : 'HOST';
}

export function buildChaseCommand(station, text) {
  const call = String(station || '').trim().toUpperCase();
  const body = String(text || '').trim();
  return body ? `CHASE ${call} ${body}` : `CHASE ${call}`;
}

export function buildQslCommand(chaser, text) {
  const call = String(chaser || '').trim().toUpperCase();
  const body = String(text || '').trim();
  return body ? `QSL ${call} ${body}` : `QSL ${call}`;
}

export function buildDoneCommand(signoff) {
  const body = String(signoff || '').trim();
  return body ? `DONE ${body}` : 'DONE';
}

const pad2 = (n) => String(n).padStart(2, '0');

// Value for a datetime-local input (browser local time), e.g. "2026-12-05T12:30".
export function toLocalInputValue(date) {
  return `${date.getFullYear()}-${pad2(date.getMonth() + 1)}-${pad2(date.getDate())}T${pad2(date.getHours())}:${pad2(date.getMinutes())}`;
}

// Converts a datetime-local value (browser local time) to the UTC form the
// PLAN command takes, e.g. "2026-12-05T18:30Z". Returns '' when unparseable.
export function localInputToPlanUtc(value) {
  const m = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})/.exec(String(value || ''));
  if (!m) return '';
  const d = new Date(+m[1], +m[2] - 1, +m[3], +m[4], +m[5]);
  if (Number.isNaN(d.getTime())) return '';
  return `${d.getUTCFullYear()}-${pad2(d.getUTCMonth() + 1)}-${pad2(d.getUTCDate())}T${pad2(d.getUTCHours())}:${pad2(d.getUTCMinutes())}Z`;
}

export function buildPlanCommand(when, description) {
  const w = String(when || '').trim();
  const d = String(description || '').trim();
  return ['PLAN', w, d].filter(Boolean).join(' ');
}

export function buildBlastCommand(text, target = '') {
  const t = String(target || '').trim().toUpperCase();
  const body = String(text || '').trim();
  return t ? `BLAST ${t} ${body}`.trim() : `BLAST ${body}`.trim();
}

export function sortOps(ops) {
  if (!Array.isArray(ops)) return [];
  return [...ops].sort((a, b) => {
    if (Boolean(a.worked) !== Boolean(b.worked)) {
      return a.worked ? 1 : -1;
    }
    const ma = a.minutes_left;
    const mb = b.minutes_left;
    if ((ma == null) !== (mb == null)) {
      return ma != null ? -1 : 1;
    }
    if (ma != null && mb != null && ma !== mb) {
      return ma - mb;
    }
    return String(a.station || '').localeCompare(String(b.station || ''));
  });
}

export function formatMinutesLeft(minutes) {
  if (minutes == null) return '—';
  const m = Number(minutes);
  if (!Number.isFinite(m) || m <= 0) return 'expiring';
  if (m >= 60) {
    const h = Math.floor(m / 60);
    const rem = m % 60;
    return rem ? `${h}h ${rem}m left` : `${h}h left`;
  }
  return `${m}m left`;
}

export function formatOtaDistance(km, unitSystem = 'imperial') {
  if (km == null || !Number.isFinite(Number(km))) return '';
  const val = Number(km);
  if (unitSystem === 'metric') {
    return `${val < 10 ? val.toFixed(1) : Math.round(val)} km`;
  }
  const mi = val * 0.621371;
  return `${mi < 10 ? mi.toFixed(1) : Math.round(mi)} mi`;
}

export function adifFilename(callsign, date = new Date()) {
  const base = baseCall(callsign) || 'APRS';
  const yyyy = date.getUTCFullYear();
  const mm = String(date.getUTCMonth() + 1).padStart(2, '0');
  const dd = String(date.getUTCDate()).padStart(2, '0');
  return `${base}_APRSOTA_${yyyy}-${mm}-${dd}.adi`;
}

// ADIF band names offered for logbook export. QSOs do not record a band, so the
// operator picks it; the choice is remembered on this device.
export const ADIF_BANDS = [
  '160m', '80m', '60m', '40m', '30m', '20m', '17m', '15m', '12m', '10m',
  '6m', '4m', '2m', '1.25m', '70cm', '33cm', '23cm', '13cm',
];

const ADIF_BAND_KEY = 'graywolf.aprsota.adifBand';

export function loadAdifBand(storage = globalThis.localStorage) {
  try {
    const band = storage?.getItem(ADIF_BAND_KEY);
    return ADIF_BANDS.includes(band) ? band : '2m';
  } catch {
    return '2m';
  }
}

export function saveAdifBand(band, storage = globalThis.localStorage) {
  try {
    storage?.setItem(ADIF_BAND_KEY, band);
  } catch {
    // Storage can be blocked; the choice then lasts until reload.
  }
}

// One-line outcome of a logbook upload (aprsota.UploadResult).
export function uploadSummary(result) {
  const parts = [`${result?.sent || 0} sent`];
  if (result?.duplicates) parts.push(`${result.duplicates} already there`);
  if (result?.failed) parts.push(`${result.failed} rejected`);
  if (result?.remaining) parts.push(`${result.remaining} still to send`);
  return parts.join(', ');
}
