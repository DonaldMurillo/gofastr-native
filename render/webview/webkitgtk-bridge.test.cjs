// Tests for the WebKitGTK host's bridge relay (render/webkitgtk/
// bridge-page.js and bridge-world.js): the page's world and the isolated
// world share one document, as two vm contexts here, and only the
// isolated world has the message handler.
const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const { runInNewContext } = require('node:vm');
const { test } = require('node:test');

const dir = join(__dirname, '..', 'webkitgtk');
const pageJS = readFileSync(join(dir, 'bridge-page.js'), 'utf8');
const worldJS = readFileSync(join(dir, 'bridge-world.js'), 'utf8');

const relay = (handler) => {
  const document = new EventTarget();
  const page = { document, CustomEvent, Promise, JSON, Map, Object, TypeError, Error, String };
  page.window = page;
  const world = { document, CustomEvent, JSON, String, window: { webkit: { messageHandlers: { gofastr: handler } } } };
  runInNewContext(worldJS, world);
  runInNewContext(pageJS, page);
  return { page, document };
};

test('a message reaches the handler and its reply resolves the promise', async () => {
  const got = [];
  const { page } = relay({ postMessage: async (m) => { got.push(m); return 'reply to ' + m; } });
  const channel = page.window.webkit.messageHandlers.gofastr;
  const [a, b] = await Promise.all([channel.postMessage('one'), channel.postMessage('two')]);
  assert.deepEqual(got, ['one', 'two']);
  assert.equal(a, 'reply to one');
  assert.equal(b, 'reply to two');
});

test('a refused message rejects the promise', async () => {
  const { page } = relay({ postMessage: () => Promise.reject(new Error('not from the app')) });
  await assert.rejects(page.window.webkit.messageHandlers.gofastr.postMessage('x'), /not from the app/);
});

test('only strings are sent', async () => {
  const got = [];
  const { page } = relay({ postMessage: async (m) => { got.push(m); return ''; } });
  await assert.rejects(page.window.webkit.messageHandlers.gofastr.postMessage({ a: 1 }), TypeError);
  assert.deepEqual(got, []);
});

test('the page cannot replace the channel', () => {
  const { page } = relay({ postMessage: async () => '' });
  const channel = page.window.webkit.messageHandlers.gofastr;
  assert.throws(() => { 'use strict'; page.window.webkit = {}; });
  assert.equal(page.window.webkit.messageHandlers.gofastr, channel);
});

test('malformed events are ignored', async () => {
  const got = [];
  const { page, document } = relay({ postMessage: async (m) => { got.push(m); return 'ok'; } });
  document.dispatchEvent(new CustomEvent('__gofastr_bridge_request', { detail: 'not json' }));
  document.dispatchEvent(new CustomEvent('__gofastr_bridge_request', { detail: JSON.stringify({ seq: 9, message: 5 }) }));
  document.dispatchEvent(new CustomEvent('__gofastr_bridge_reply', { detail: '{' }));
  document.dispatchEvent(new CustomEvent('__gofastr_bridge_reply', { detail: JSON.stringify({ seq: 42, ok: true, value: 'stray' }) }));
  assert.deepEqual(got, []);
  assert.equal(await page.window.webkit.messageHandlers.gofastr.postMessage('after'), 'ok');
});

test('the page script keeps a channel that is already there', () => {
  const document = new EventTarget();
  const existing = { postMessage: () => Promise.resolve('native') };
  const page = { document, CustomEvent, Promise, JSON, Map, Object, TypeError, Error, String };
  page.window = page;
  page.webkit = { messageHandlers: { gofastr: existing } };
  runInNewContext(pageJS, page);
  assert.equal(page.window.webkit.messageHandlers.gofastr, existing);
});

test('the world script does nothing without the handler', () => {
  const document = new EventTarget();
  let listened = false;
  document.addEventListener = () => { listened = true; };
  runInNewContext(worldJS, { document, CustomEvent, JSON, String, window: {} });
  assert.equal(listened, false);
});
