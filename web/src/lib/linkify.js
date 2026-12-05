// Splits plain text into runs of text and web links. APRS messages are too
// short for "https://", so the OTA bot sends bare addresses such as
// aprsota.org/KV4S. Bare names are limited to common domain endings so that
// ordinary typing ("ok.thanks", "146.52") stays text.
const LINK_RE =
  /(?:https?:\/\/[^\s<>"']+|(?<![\w@.\/-])(?:www\.)?(?:[a-z0-9](?:[a-z0-9-]*[a-z0-9])?\.)+(?:com|org|net|edu|gov|info|io|app|dev|us|uk|ca|de)(?![\w@-]|\.\w)(?::\d+)?(?:[\/?#][^\s<>"']*)?)/gi;

// Punctuation that ends a sentence rather than the address.
function trimEnd(url) {
  for (;;) {
    const last = url.at(-1);
    if ('.,;:!?'.includes(last)) url = url.slice(0, -1);
    else if (last === ')' && !url.includes('(')) url = url.slice(0, -1);
    else if (last === ']' && !url.includes('[')) url = url.slice(0, -1);
    else return url;
  }
}

/** @returns {{text: string, href?: string}[]} */
export function linkify(text) {
  const parts = [];
  let done = 0;
  for (const m of String(text ?? '').matchAll(LINK_RE)) {
    const url = trimEnd(m[0]);
    if (m.index > done) parts.push({ text: text.slice(done, m.index) });
    parts.push({ text: url, href: /^https?:\/\//i.test(url) ? url : `https://${url}` });
    done = m.index + url.length;
  }
  if (done < String(text ?? '').length) parts.push({ text: String(text).slice(done) });
  return parts;
}
