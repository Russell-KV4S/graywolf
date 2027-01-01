import { test } from 'node:test';
import assert from 'node:assert/strict';
import { linkify } from './linkify.js';

const hrefs = (text) => linkify(text).filter((p) => p.href).map((p) => p.href);
const joined = (text) => linkify(text).map((p) => p.text).join('');

test('bare address from the OTA bot becomes a link', () => {
  const text = 'KV4S is on the air from EM63qi. aprsota.org/KV4S';
  assert.deepEqual(hrefs(text), ['https://aprsota.org/KV4S']);
  assert.equal(joined(text), text);
});

test('full addresses keep their scheme and lose sentence punctuation', () => {
  assert.deepEqual(hrefs('See http://example.com/a?b=1, then (www.qrz.com/db/KV4S).'), [
    'http://example.com/a?b=1',
    'https://www.qrz.com/db/KV4S',
  ]);
  assert.deepEqual(hrefs('Go to aprsota.org.'), ['https://aprsota.org']);
});

test('ordinary radio text stays text', () => {
  for (const text of [
    'QSL on 146.52 73.',
    'ok.thanks',
    'mail KV4S@winlink.org',
    'javascript:alert(1)',
    'file.community aprsota.org.example',
    '',
  ]) {
    assert.deepEqual(hrefs(text), [], text);
    assert.equal(joined(text), text);
  }
});
