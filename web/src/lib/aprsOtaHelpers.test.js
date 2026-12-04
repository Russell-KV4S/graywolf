import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import {
  commandOf,
  isRFOnlyCommand,
  buildHostCommand,
  buildChaseCommand,
  buildQslCommand,
  sortOps,
  formatMinutesLeft,
  formatOtaDistance,
  adifFilename,
  loadAdifBand,
  saveAdifBand,
  loadSavedMessage,
  saveMessage,
  savedCommand,
  uploadSummary,
} from './aprsOtaHelpers.js';

describe('aprsOtaHelpers', () => {
  it('detects commands, synonyms, and RF-only commands', () => {
    assert.equal(commandOf('qrv POTA'), 'HOST');
    assert.equal(commandOf('qrt?'), 'TIME');
    assert.equal(commandOf('cq!'), 'CQ');
    assert.equal(commandOf('@K0TFU-6 hello'), 'CHASE');
    assert.equal(commandOf('@K0TFU-6 QSL 73'), 'QSL');
    assert.equal(isRFOnlyCommand('HOST hill'), true);
    assert.equal(isRFOnlyCommand('QSL W1ABC 73'), true);
    assert.equal(isRFOnlyCommand('CHASE K0TFU-6 hi'), false);
  });

  it('builds bot command strings cleanly', () => {
    assert.equal(buildHostCommand('  Oak Mountain '), 'HOST Oak Mountain');
    assert.equal(buildChaseCommand('k0tfu-6', 'hi'), 'CHASE K0TFU-6 hi');
    assert.equal(buildQslCommand('w1xyz-5', '73'), 'QSL W1XYZ-5 73');
  });

  it('sorts unworked and soonest-expiring ops first', () => {
    const sorted = sortOps([
      { station: 'W1AAA-1', worked: true, minutes_left: 5 },
      { station: 'K0BBB-2', worked: false, minutes_left: 40 },
      { station: 'N0CCC-3', worked: false, minutes_left: 12 },
    ]);
    assert.deepEqual(sorted.map((o) => o.station), ['N0CCC-3', 'K0BBB-2', 'W1AAA-1']);
  });

  it('formats minutes, distances, and ADIF filenames', () => {
    assert.equal(formatMinutesLeft(75), '1h 15m left');
    assert.equal(formatMinutesLeft(0), 'expiring');
    assert.equal(formatOtaDistance(100, 'metric'), '100 km');
    assert.equal(formatOtaDistance(100, 'imperial'), '62 mi');
    assert.equal(adifFilename('KV4S-7', new Date('2026-12-02T12:00:00Z')), 'KV4S_APRSOTA_2026-12-02.adi');
  });
});

it('saved default messages are kept per command and cleared by blank text', () => {
  const data = new Map();
  const storage = {
    getItem: (k) => (data.has(k) ? data.get(k) : null),
    setItem: (k, v) => data.set(k, v),
    removeItem: (k) => data.delete(k),
  };
  assert.equal(loadSavedMessage('QSL', storage), null);
  assert.equal(saveMessage('QSL', '  Thanks! 73 ', storage), 'Thanks! 73');
  assert.equal(loadSavedMessage('QSL', storage), 'Thanks! 73');
  assert.equal(loadSavedMessage('CHASE', storage), null);
  assert.equal(saveMessage('QSL', '', storage), null);
  assert.equal(loadSavedMessage('QSL', storage), null);
});

it('one-click Chase and QSL send only a saved default that fits', () => {
  const data = new Map();
  const storage = {
    getItem: (k) => (data.has(k) ? data.get(k) : null),
    setItem: (k, v) => data.set(k, v),
    removeItem: (k) => data.delete(k),
  };
  assert.equal(savedCommand('CHASE', 'DL7PJ-9', storage), null);
  saveMessage('CHASE', '599 EM63', storage);
  assert.equal(savedCommand('CHASE', 'dl7pj-9', storage), 'CHASE DL7PJ-9 599 EM63');
  assert.equal(savedCommand('QSL', 'DL7PJ-9', storage), null);
  assert.equal(savedCommand('CHASE', '', storage), null);
  saveMessage('CHASE', 'x'.repeat(60), storage);
  assert.equal(savedCommand('CHASE', 'DL7PJ-9', storage), null);
  saveMessage('HOST', 'POTA', storage);
  assert.equal(savedCommand('HOST', 'DL7PJ-9', storage), null);
});

describe('ADIF export band', () => {
  it('defaults to 2m and remembers a valid choice', () => {
    const data = new Map();
    const storage = { getItem: (k) => data.get(k) ?? null, setItem: (k, v) => data.set(k, v) };
    assert.equal(loadAdifBand(storage), '2m');
    saveAdifBand('70cm', storage);
    assert.equal(loadAdifBand(storage), '70cm');
    saveAdifBand('bogus', storage);
    assert.equal(loadAdifBand(storage), '2m');
  });
});

it('summarizes a logbook upload', () => {
  assert.equal(uploadSummary({ sent: 3, duplicates: 0, failed: 0, remaining: 0 }), '3 sent');
  assert.equal(
    uploadSummary({ sent: 1, duplicates: 2, failed: 1, remaining: 4 }),
    '1 sent, 2 already there, 1 rejected, 4 still to send',
  );
});
