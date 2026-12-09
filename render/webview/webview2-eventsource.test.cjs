// Tests for the WebView2 host's EventSource replacement
// (render/internal/webhost/eventsource.js), run with a fake chrome.webview.
const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const { runInNewContext } = require('node:vm');
const { randomUUID } = require('node:crypto');
const { test } = require('node:test');

const origin = 'https://app.gofastr.invalid';
const script = readFileSync(join(__dirname, '..', 'internal', 'webhost', 'eventsource.js'), 'utf8').replace('__ORIGIN__', JSON.stringify(origin));

const page = () => {
  const sent = [], listeners = [], timers = [];
  const window = {
    chrome: { webview: { postMessage: m => sent.push(JSON.parse(m)), addEventListener: (_, fn) => listeners.push(fn) } },
    EventSource: function Native() { throw new Error('native EventSource used'); },
  };
  const context = {
    window, location: { origin }, document: { baseURI: origin + '/' },
    URL, EventTarget, Event, MessageEvent, TextDecoder, atob,
    crypto: { randomUUID },
    setTimeout: (fn, ms) => { timers.push({ fn, ms }); return timers.length; },
    clearTimeout: id => { if (timers[id - 1]) timers[id - 1].fn = null; },
  };
  runInNewContext(script, context);
  const host = msg => { for (const fn of listeners) fn({ data: JSON.stringify(msg) }); };
  const data = (sid, text) => host({ stream: 'data', sid, data: Buffer.from(text).toString('base64') });
  const fire = () => { const t = timers.shift(); if (t && t.fn) t.fn(); return t; };
  return { window, sent, host, data, timers, fire };
};

const open = (p, url = '/events') => {
  const source = new p.window.EventSource(url);
  const messages = [], errors = [];
  source.onmessage = e => messages.push({ data: e.data, id: e.lastEventId });
  source.onerror = () => errors.push(source.readyState);
  return { source, messages, errors, sid: () => p.sent.filter(m => m.stream === 'open').at(-1).sid };
};

test('a CRLF split between chunks ends one line', () => {
  const p = page();
  const s = open(p);
  p.host({ stream: 'open', sid: s.sid(), status: 200, type: 'text/event-stream' });
  p.data(s.sid(), 'data: one\r');
  p.data(s.sid(), '\ndata: two\r\n\r\n');
  assert.deepEqual(s.messages, [{ data: 'one\ntwo', id: '' }]);
  // A lone CR still ends a line.
  p.data(s.sid(), 'data: three\r\r');
  assert.deepEqual(s.messages.at(-1), { data: 'three', id: '' });
});

test('an ended stream reconnects with the last event ID and retry delay', () => {
  const p = page();
  const s = open(p);
  const first = s.sid();
  p.host({ stream: 'open', sid: first, status: 200, type: 'text/event-stream' });
  p.data(first, 'retry: 500\nid: 7\ndata: a\n\n');
  p.host({ stream: 'end', sid: first });
  assert.deepEqual(s.errors, [0]); // CONNECTING while it waits
  assert.equal(p.timers[0].ms, 500);
  // Late data for the old stream is ignored.
  p.data(first, 'data: stale\n\n');
  assert.equal(s.messages.length, 1);
  p.fire();
  const again = p.sent.at(-1);
  assert.equal(again.stream, 'open');
  assert.notEqual(again.sid, first);
  assert.equal(again.lastEventId, '7');
  p.host({ stream: 'open', sid: again.sid, status: 200, type: 'text/event-stream' });
  p.data(again.sid, 'data: b\n\n');
  assert.deepEqual(s.messages.map(m => m.data), ['a', 'b']);
  assert.equal(s.source.readyState, 1);
});

test('close in the error handler stops the reconnect', () => {
  const p = page();
  const s = open(p);
  s.source.onerror = () => s.source.close();
  p.host({ stream: 'end', sid: s.sid() });
  assert.equal(s.source.readyState, 2);
  assert.equal(p.timers.length, 0);
});

test('close while waiting cancels the reconnect', () => {
  const p = page();
  const s = open(p);
  p.host({ stream: 'end', sid: s.sid() });
  const opens = p.sent.filter(m => m.stream === 'open').length;
  s.source.close();
  p.fire();
  assert.equal(p.sent.filter(m => m.stream === 'open').length, opens);
  assert.equal(s.source.readyState, 2);
});

test('a bad answer closes the source for good', () => {
  const p = page();
  const s = open(p);
  const sid = s.sid();
  p.host({ stream: 'open', sid, status: 204, type: '' });
  assert.equal(s.source.readyState, 2);
  assert.deepEqual(s.errors, [2]);
  assert.deepEqual(p.sent.at(-1), { stream: 'close', sid });
  assert.equal(p.timers.length, 0);
});
