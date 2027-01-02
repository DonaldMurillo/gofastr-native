const assert = require('node:assert/strict');
const { test } = require('node:test');
const { harness, connected, flush, plain } = require('./test-dom.cjs');

const request = (kind, value) => ({ id: 'declared-go-continuation', [kind]: value });

test('calendar requests return unsupported without invoking a host', async () => {
  const fixture = harness({ setup({ window }) {
    window.__gofastrDeviceServices = {
      async capabilities() { return { 'calendar/v1': 'available' }; },
      async perform() { assert.fail('Calendar host must not run'); }
    };
  } });
  assert.equal((await fixture.adapter.capabilities())['calendar/v1'], 'unavailable');
  let observed;
  const dialog = fixture.open(request('calendar', { operation: 'edit', event: { title: 'Event', start: '2028-01-01T09:00:00Z', end: '2028-01-01T10:00:00Z', allDay: false } }), async result => { observed = plain(result); });
  dialog.querySelector('[data-gfw-service-perform]').click();
  await flush();
  assert.equal(observed.status, 'unsupported');
});

test('contacts require a native host and preserve completed selections only', async () => {
  const browser = harness();
  assert.equal((await browser.adapter.capabilities())['contacts/v1'], 'unavailable');
  let unsupported;
  browser.open(request('contacts', { multiple: false }), async result => { unsupported = result; })
    .querySelector('[data-gfw-service-perform]').click();
  await flush();
  assert.equal(unsupported.status, 'unsupported');
  const selection = { contacts: [{ id: 'opaque', givenName: 'Ada', familyName: 'Lovelace' }] };
  for (const result of [
    { status: 'completed', contacts: selection },
    { status: 'cancelled' },
    { status: 'cancelled', contacts: selection },
  ]) {
    let observed, calls = 0;
    const fixture = harness({ setup({ window }) {
      window.__gofastrDeviceServices = {
        async capabilities() { return { 'contacts/v1': 'available' }; },
        async perform() { calls++; return result; },
      };
    } });
    assert.equal((await fixture.adapter.capabilities())['contacts/v1'], 'available');
    fixture.open(request('contacts', { multiple: false }), async value => { observed = plain(value); })
      .querySelector('[data-gfw-service-perform]').click();
    await flush();
    assert.equal(calls, 1);
    assert.equal(observed.status, result.contacts && result.status !== 'completed' ? 'failed' : result.status);
    assert.deepEqual(observed.contacts, result.status === 'completed' ? selection : undefined);
  }
});
const audioFile = () => {
  const bytes = Buffer.alloc(80);
  Buffer.from([26, 69, 223, 163]).copy(bytes);
  bytes.write('webm', 8); bytes.write('OpusHead', 16); Buffer.from([24, 83, 128, 103]).copy(bytes, 32);
  return { name: 'recording.webm', mediaType: 'audio/webm', data: bytes.toString('base64') };
};
const microphone = fixture => {
  const tracks = [{ stopped: 0, stop() { this.stopped++; } }];
  let prompts = 0;
  const recorders = [];
  fixture.context.navigator.mediaDevices = { getUserMedia: async () => { prompts++; return { getTracks: () => tracks }; } };
  fixture.window.MediaRecorder = class {
    static isTypeSupported(type) { return type === 'audio/webm;codecs=opus'; }
    state = 'inactive';
    mimeType = 'audio/webm;codecs=opus';
    constructor() { recorders.push(this); }
    start() { this.state = 'recording'; }
    pause() { this.state = 'paused'; }
    resume() { this.state = 'recording'; }
    stop() {
      this.state = 'inactive';
      this.ondataavailable?.({ data: new Blob([Buffer.from(audioFile().data, 'base64')]) });
      this.onstop?.();
    }
  };
  return { tracks, recorders, get prompts() { return prompts; } };
};

test('capability discovery is truthful and never requests permission or writes on load', async () => {
  let mic;
  const fixture = harness({ setup(value) { mic = microphone(value); value.context.navigator.clipboard = { writeText: () => assert.fail('Not explicit') }; } });
  const facts = plain(await fixture.adapter.capabilities());
  assert.equal(facts['calendar/v1'], 'unavailable');
  assert.equal(facts['notifications/v1'], 'unavailable');
  assert.equal(facts['sharing/v1'], 'fallback');
  assert.equal(facts['clipboard/v1'], 'fallback');
  assert.equal(facts['audio/v1'], 'fallback');
  assert.equal(facts['live/v1'], 'available');
  assert.equal(mic.prompts, 0);
  assert.equal(fixture.objects.size, 0);
});

test('reply-capable WK host uses decoded canonical messages and explicit one-shot perform', async () => {
  const messages = [], outcomes = [];
  const fixture = harness({ setup({ window }) {
    window.webkit = { messageHandlers: { gofastrServices: { async postMessage(message) {
      messages.push(plain(message));
      return message.kind === 'capabilities' ? { 'notifications/v1': 'available', 'audio/v1': 'available', bad: 'available' } : { status: 'completed', identifier: 'reminder-1', permission: 'authorized' };
    } } } };
  } });
  assert.equal((await fixture.adapter.capabilities())['notifications/v1'], 'available');
  const definition = request('notification', { operation: 'status', identifier: 'reminder-1' });
  const dialog = fixture.open(definition, async result => outcomes.push(plain(result)));
  assert.equal(messages.length, 1);
  dialog.querySelector('[data-gfw-service-perform]').click();
  dialog.querySelector('[data-gfw-service-perform]').click();
  await flush();
  assert.deepEqual(messages, [{ kind: 'capabilities' }, { kind: 'perform', serviceId: 'opaque-service', request: definition }]);
  assert.deepEqual(outcomes, [{ status: 'completed', identifier: 'reminder-1', permission: 'authorized' }]);
  assert.equal(fixture.window.__gofastr_foreground.has(), false);
  assert.throws(() => fixture.open(definition), /not repeated/);
});

test('injected host rejects string/foreign byte results without replaying a device operation', async () => {
  for (const result of ['{"status":"completed"}', { status: 'completed', file: audioFile() }, { status: 'unknown' }]) {
    let calls = 0, observed;
    const fixture = harness({ setup({ window }) { window.__gofastrDeviceServices = { async capabilities() { return {}; }, async perform() { calls++; return result; } }; } });
    const dialog = fixture.open(undefined, async outcome => { observed = outcome; });
    dialog.querySelector('[data-gfw-service-perform]').click(); await flush();
    assert.equal(calls, 1);
    assert.equal(observed.status, 'failed');
    assert.equal(observed.file, undefined);
  }
});

test('IAP is explicitly unsupported even with a native WebView bridge', async () => {
  const outcomes = [];
  const fixture = harness({ setup({ window }) {
    window.__gofastrDeviceServices = {
      async capabilities() { return { 'iap/v1': 'available' }; },
      async perform() { assert.fail('WebView must never initiate a purchase'); },
    };
  } });
  assert.equal((await fixture.adapter.capabilities())['iap/v1'], 'unavailable');
  const dialog = fixture.open(request('iap', { operation: 'purchase', productId: 'demo.unlock' }), result => outcomes.push(plain(result)));
  assert.match(dialog.querySelector('[data-gfw-service-status]').textContent, /native iOS/);
  dialog.querySelector('[data-gfw-service-perform]').click();
  await flush();
  assert.deepEqual(outcomes, [{ status: 'unsupported', message: 'In-app purchases require the native iOS renderer.' }]);
});

test('unresponsive native capability discovery is bounded and does not call perform', async () => {
  const fixture = harness({ setup({ window }) { window.__gofastrDeviceServices = { capabilities: () => new Promise(() => {}), perform() { assert.fail('No load-time OS call'); } }; } });
  const discovery = fixture.adapter.capabilities();
  assert.equal(fixture.tick(2000), true);
  const facts = plain(await discovery);
  assert.equal(facts['notifications/v1'], 'unavailable');
  assert.equal(facts['audio/v1'], 'unavailable');
  assert.equal(facts['live/v1'], 'available');
});

test('plain-browser reminders report unsupported without timers or notification APIs', async () => {
  let outcome;
  const fixture = harness();
  const dialog = fixture.open(request('notification', { operation: 'schedule', date: '2099-01-01', time: '12:00' }), async value => { outcome = value; });
  assert.equal(fixture.timers.size, 0);
  assert.match(dialog.querySelector('[data-gfw-service-status]').textContent, /No timer/);
  dialog.querySelector('[data-gfw-service-perform]').click(); await flush();
  assert.equal(outcome.status, 'unsupported');
});

test('browser requests settle unsupported once and release foreground ownership with or without a host', async () => {
  for (const hosted of [false, true]) {
    for (const browser of [{ url: 'https://example.com' }, {}]) {
      const outcomes = [];
      const fixture = harness({ setup({ window }) {
        if (hosted) window.__gofastrDeviceServices = {
          async capabilities() { return { 'browser/v1': 'available' }; },
          perform() { assert.fail('Unsupported browser must not invoke a host'); }
        };
      } });
      assert.equal((await fixture.adapter.capabilities())['browser/v1'], 'unavailable');
      const dialog = fixture.open(request('browser', browser), async value => outcomes.push(plain(value)));
      assert.match(dialog.querySelector('[data-gfw-service-status]').textContent, /No page was opened/);
      const perform = dialog.querySelector('[data-gfw-service-perform]');
      assert.equal(perform.textContent, 'Continue');
      perform.click(); perform.click(); await flush();
      assert.equal(outcomes.length, 1);
      assert.equal(outcomes[0].status, 'unsupported');
      assert.match(outcomes[0].message, /No page was opened/);
      assert.equal(fixture.window.__gofastr_foreground.has(), false);
      assert.equal(fixture.adapter.has(), false);
    }
  }
});

test('browser requests reject mixed service kinds without claiming the foreground', () => {
  const fixture = harness();
  assert.throws(() => fixture.open({ id: 'mixed', browser: { url: 'https://example.com' }, clipboard: { text: 'copy' } }), /no new issued identity/);
  assert.equal(fixture.window.__gofastr_foreground.has(), false);
});

test('clipboard is write-only, explicit, once, and preserves local editor text', async () => {
  const writes = [], outcomes = [];
  const fixture = harness({ setup({ context }) { context.navigator.clipboard = { async writeText(text) { writes.push(text); }, readText() { assert.fail('No clipboard reads'); } }; } });
  const editor = fixture.document.createElement('textarea'); editor.value = 'Unsaved local text'; fixture.root.append(editor);
  const dialog = fixture.open(undefined, async value => outcomes.push(value));
  assert.deepEqual(writes, []);
  assert.equal(dialog.querySelector('[data-gfw-service-text]').value, 'Private <text>');
  dialog.querySelector('[data-gfw-service-perform]').click(); dialog.querySelector('[data-gfw-service-perform]').click(); await flush();
  assert.deepEqual(writes, ['Private <text>']);
  assert.equal(outcomes[0].status, 'completed');
  assert.equal(editor.value, 'Unsaved local text');
});

test('manual clipboard fallback and permission denial are not reported as copying', async () => {
  for (const supported of [false, true]) {
    let result;
    const fixture = harness({ setup({ context }) { if (supported) context.navigator.clipboard = { async writeText() { throw new Error('denied'); } }; } });
    const dialog = fixture.open(undefined, async value => { result = value; });
    dialog.querySelector('[data-gfw-service-perform]').click(); await flush();
    assert.equal(result.status, supported ? 'denied' : 'unsupported');
  }
});

test('rich sharing preserves bytes and uses Web Share only after an explicit click', async () => {
  const calls = [];
  const fixture = harness({ setup({ context }) { context.navigator.canShare = () => true; context.navigator.share = async data => calls.push(data); } });
  const file = { name: 'note.txt', mediaType: 'text/plain', data: 'aGVsbG8=' };
  const dialog = fixture.open(request('share', { title: 'Note', text: 'Read this', files: [file] }));
  assert.equal(calls.length, 0);
  dialog.querySelector('[data-gfw-service-perform]').click(); await flush();
  assert.equal(calls.length, 1);
  assert.equal(calls[0].files[0].name, file.name);
  assert.equal(await calls[0].files[0].text(), 'hello');
});

test('download fallback is honestly labelled, explicit, bounded, and cleans object URLs', async () => {
  let outcome;
  const fixture = harness();
  const dialog = fixture.open(request('share', { title: 'Note', files: [{ name: 'note.txt', mediaType: 'text/plain', data: 'aGVsbG8=' }] }), async value => { outcome = value; });
  assert.equal(fixture.document.downloads.length, 0);
  assert.match(dialog.querySelector('[data-gfw-service-status]').textContent, /not sharing/);
  dialog.querySelector('[data-gfw-service-download]').click();
  assert.equal(fixture.document.downloads[0].name, 'note.txt');
  assert.equal(await fixture.objects.values().next().value.text(), 'hello');
  fixture.tick(0);
  assert.equal(fixture.objects.size, 0);
  dialog.querySelector('[data-gfw-service-perform]').click(); await flush();
  assert.equal(outcome.status, 'unsupported');
  assert.match(outcome.message, /not actual sharing/);
});

test('oversized and traversal share payloads never produce downloads', async () => {
  for (const files of [[{ name: '../private', mediaType: 'text/plain', data: 'aA==' }], Array.from({ length: 5 }, () => ({ name: 'note.txt', mediaType: 'text/plain', data: 'aA==' })),
    [{ name: 'large.txt', mediaType: 'text/plain', data: Buffer.alloc(1048577).toString('base64') }]]) {
    const fixture = harness(); let outcome;
    const dialog = fixture.open(request('share', { files }), async value => { outcome = value; });
    assert.equal(dialog.querySelector('[data-gfw-service-download]'), null);
    dialog.querySelector('[data-gfw-service-perform]').click(); await flush();
    assert.equal(outcome.status, 'failed');
  }
});

test('services share a foreground owner with presentations and files', () => {
  const fixture = harness();
  fixture.open();
  assert.throws(() => fixture.window.__gofastr_presentations.open({ root: fixture.root, presentation: {}, presentationId: 'p' }), /foreground/);
  assert.throws(() => fixture.window.__gofastr_files.open({ root: fixture.root, files: {}, fileId: 'f' }), /modal/);
  fixture.adapter.close(fixture.root);
  assert.equal(fixture.window.__gofastr_foreground.has(), false);
  fixture.window.__gofastr_foreground.claim({});
  assert.throws(() => fixture.open(undefined, undefined, 'different-id'), /foreground/);
});

test('uncertain settlement exposes completion-only recovery and never another perform', async () => {
  let copies = 0, writes = 0, reads = 0;
  const fixture = harness({ setup({ context }) { context.navigator.clipboard = { async writeText() { copies++; } }; } });
  const dialog = fixture.open(undefined, async () => { writes++; throw Object.assign(new Error('Unknown result'), { complete: async () => { reads++; } }); });
  dialog.querySelector('[data-gfw-service-perform]').click(); await flush();
  assert.equal(dialog.querySelector('[data-gfw-service-cancel]').disabled, true);
  assert.equal(dialog.querySelector('[data-gfw-service-perform]').disabled, true);
  assert.equal(dialog.querySelector('[data-gfw-service-complete]').hidden, false);
  dialog.querySelector('[data-gfw-service-complete]').click(); await flush();
  assert.deepEqual([copies, writes, reads], [1, 1, 1]);
  assert.equal(dialog.isConnected, false);
});

test('service command settlement uses opaque identity and latest values/revision with no write replay', async () => {
  let actionId, copies = 0, serviceId, checks = 0;
  const fixture = await connected(async command => {
    if (command.kind === 'action') { actionId = command.requestId; return { response: {} }; }
    if (command.kind === 'complete' && command.requestId === actionId) return { serviceId: 'issued-private', response: { service: request('clipboard', { text: 'Copy' }) } };
    if (command.kind === 'service-result') { serviceId = command.requestId; throw new Error('Lost write response'); }
    if (command.kind === 'complete' && command.requestId === serviceId) { checks++; if (checks < 3) throw new Error('Lost completion'); return { response: { announcement: 'Observed once' } }; }
    return {};
  }, { setup({ context }) { context.navigator.clipboard = { async writeText() { copies++; } }; } });
  const dialog = await fixture.launch();
  fixture.field.value = 'Newer text'; fixture.document.dispatchEvent({ type: 'input', target: fixture.field });
  dialog.querySelector('[data-gfw-service-perform]').click(); await flush();
  const write = fixture.commands.find(command => command.kind === 'service-result');
  assert.equal(write.serviceId, 'issued-private');
  assert.equal(write.values.title, 'Newer text');
  assert.equal(write.revision, 1);
  assert.notEqual(write.requestId, actionId);
  assert.equal(dialog.querySelector('[data-gfw-service-complete]').hidden, false);
  fixture.field.value = 'Newest during recovery'; fixture.document.dispatchEvent({ type: 'input', target: fixture.field });
  dialog.querySelector('[data-gfw-service-complete]').click(); await flush();
  assert.equal(fixture.commands.at(-1).kind, 'complete');
  if (dialog.isConnected) { dialog.querySelector('[data-gfw-service-complete]').click(); await flush(); }
  assert.equal(fixture.commands.filter(command => command.kind === 'service-result').length, 1);
  assert.equal(copies, 1);
  assert.equal(fixture.field.value, 'Newest during recovery');
  assert.equal(fixture.status.textContent, 'Observed once');
});

test('service cancellation reaches Go and releases ownership before a chained presentation', async () => {
  let actionId, responseId;
  const fixture = await connected(async command => {
    if (command.kind === 'action') { actionId = command.requestId; return { response: {} }; }
    if (command.kind === 'complete' && command.requestId === actionId) return { serviceId: 'service-1', response: { service: request('clipboard', { text: 'Private' }) } };
    if (command.kind === 'service-result') { responseId = command.requestId; return { response: {} }; }
    if (command.kind === 'complete' && command.requestId === responseId) return { presentationId: 'presentation-2', response: { presentation: { id: 'next', kind: 'alert', title: 'Cancelled honestly', choices: [{ id: 'ok', label: 'OK' }] } } };
    return { response: {} };
  });
  const service = await fixture.launch();
  service.querySelector('[data-gfw-service-cancel]').click(); await flush();
  assert.equal(fixture.commands.find(command => command.kind === 'service-result').serviceResult.status, 'cancelled');
  assert.equal(service.isConnected, false);
  assert.ok(fixture.document.querySelector('[data-gfw-presentation]'));
  assert.equal(fixture.window.__gofastr_foreground.has(), true);
  fixture.document.querySelector('[data-gfw-choice="ok"]').click(); await flush();
  assert.equal(fixture.window.__gofastr_foreground.has(), false);
  assert.equal(fixture.commands.filter(command => command.kind === 'action').length, 1);
});

test('recorder is explicit and implements pause/resume/stop/preview/accept with bounded bytes', async () => {
  let mic, outcome;
  const fixture = harness({ setup(value) { mic = microphone(value); } });
  const dialog = fixture.open(request('audio', { title: 'Record', maxSeconds: 60, maxBytes: 1048576 }), async value => { outcome = value; });
  assert.equal(mic.prompts, 0);
  assert.equal(dialog.querySelector('[data-gfw-audio-preview]').hidden, true);
  dialog.querySelector('[data-gfw-audio-record]').click(); await flush();
  assert.equal(mic.prompts, 1);
  assert.equal(mic.recorders[0].state, 'recording');
  dialog.querySelector('[data-gfw-audio-pause]').click(); assert.equal(mic.recorders[0].state, 'paused');
  dialog.querySelector('[data-gfw-audio-resume]').click(); assert.equal(mic.recorders[0].state, 'recording');
  dialog.querySelector('[data-gfw-audio-stop]').click(); await flush();
  assert.ok(mic.tracks[0].stopped);
  assert.equal(dialog.querySelector('[data-gfw-audio-preview]').hidden, false);
  assert.equal(outcome, undefined);
  dialog.querySelector('[data-gfw-audio-accept]').click(); await flush();
  assert.equal(outcome.status, 'completed');
  assert.equal(outcome.file.mediaType, 'audio/webm');
  assert.ok(outcome.durationMillis > 0 && outcome.durationMillis <= 60000);
  assert.equal(fixture.objects.size, 0);
  assert.equal(mic.recorders[0].onstop, null);
});

test('audio cancellation, background interruption, departure and late microphone grants clean resources', async () => {
  for (const reason of ['cancel', 'background', 'departure', 'late']) {
    let mic, outcome, grant;
    const fixture = harness({ setup(value) {
      mic = microphone(value);
      if (reason === 'late') value.context.navigator.mediaDevices.getUserMedia = () => new Promise(resolve => { grant = resolve; });
    } });
    const dialog = fixture.open(request('audio', { title: 'Record' }), async value => { outcome = value; });
    dialog.querySelector('[data-gfw-audio-record]').click(); await flush();
    if (reason === 'background') { fixture.document.hidden = true; fixture.document.dispatchEvent({ type: 'visibilitychange' }); }
    else if (reason === 'departure') { fixture.root.remove(); fixture.mutate(); }
    else dialog.querySelector('[data-gfw-service-cancel]').click();
    if (grant) grant({ getTracks: () => mic.tracks });
    await flush();
    assert.ok(mic.tracks[0].stopped, reason);
    assert.equal(fixture.objects.size, 0, reason);
    if (reason !== 'departure') { assert.equal(outcome.status, 'cancelled'); assert.equal(outcome.file, undefined); }
  }
});

test('recorder hard time/byte limits never automatically accept a recording', async () => {
  for (const limit of ['seconds', 'bytes']) {
    let mic, outcome;
    const fixture = harness({ setup(value) { mic = microphone(value); } });
    const dialog = fixture.open(request('audio', { title: 'Record', maxSeconds: 1, maxBytes: limit === 'bytes' ? 16 : 1048576 }), async value => { outcome = value; });
    dialog.querySelector('[data-gfw-audio-record]').click(); await flush();
    assert.equal(fixture.tick(1000), true); await flush();
    assert.ok(mic.tracks[0].stopped);
    if (limit === 'bytes') { assert.equal(outcome.status, 'failed'); assert.equal(outcome.file, undefined); }
    else { assert.equal(outcome, undefined); assert.equal(dialog.querySelector('[data-gfw-audio-accept]').hidden, false); fixture.adapter.close(fixture.root); }
  }
});

test('cancelling an unaccepted preview revokes its URL and transfers no audio bytes', async () => {
  let outcome;
  const fixture = harness({ setup: microphone });
  const dialog = fixture.open(request('audio', { title: 'Record' }), async value => { outcome = value; });
  dialog.querySelector('[data-gfw-audio-record]').click(); await flush();
  dialog.querySelector('[data-gfw-audio-stop]').click(); await flush();
  assert.equal(fixture.objects.size, 1);
  dialog.querySelector('[data-gfw-service-cancel]').click(); await flush();
  assert.equal(outcome.status, 'cancelled');
  assert.equal(outcome.file, undefined);
  assert.equal(fixture.objects.size, 0);
});

test('unsupported insecure audio never asks for microphone access', async () => {
  let mic, outcome;
  const fixture = harness({ setup(value) { mic = microphone(value); value.window.isSecureContext = false; } });
  assert.equal((await fixture.adapter.capabilities())['audio/v1'], 'unavailable');
  const dialog = fixture.open(request('audio', { title: 'Record' }), async value => { outcome = value; });
  assert.equal(dialog.querySelector('[data-gfw-audio-record]'), null);
  dialog.querySelector('[data-gfw-service-perform]').click(); await flush();
  assert.equal(outcome.status, 'unsupported');
  assert.equal(mic.prompts, 0);
});

test('microphone track interruptions cancel rather than committing a partial recording', async () => {
  for (const event of ['onended', 'onmute']) {
    let mic, outcome;
    const fixture = harness({ setup(value) { mic = microphone(value); } });
    const dialog = fixture.open(request('audio', { title: 'Record' }), async value => { outcome = value; });
    dialog.querySelector('[data-gfw-audio-record]').click(); await flush();
    mic.tracks[0][event](); await flush();
    assert.equal(outcome.status, 'cancelled');
    assert.equal(outcome.file, undefined);
    assert.equal(mic.tracks[0].onended, null);
    assert.equal(mic.tracks[0].onmute, null);
    assert.equal(fixture.timers.size, 0);
  }
});

test('saved bounded audio has local native controls and releases playback on interruption/departure', () => {
  const fixture = harness();
  fixture.adapter.attachPlayback(fixture.screen, { id: 'saved-audio', name: 'Voice note', audio: { file: audioFile(), durationMillis: 1000 } });
  const player = fixture.document.querySelector('[data-gfw-audio-playback]');
  assert.equal(player.hasAttribute('controls'), true);
  assert.equal(player.getAttribute('preload'), 'none');
  assert.equal(fixture.objects.size, 1);
  fixture.mutate(); assert.equal(fixture.objects.size, 1);
  fixture.document.hidden = true; fixture.document.dispatchEvent({ type: 'visibilitychange' });
  assert.equal(fixture.objects.size, 0); assert.ok(player.pauses);
  fixture.document.hidden = false; fixture.document.dispatchEvent({ type: 'visibilitychange' });
  assert.equal(fixture.objects.size, 1);
  fixture.root.remove(); fixture.mutate(); assert.equal(fixture.objects.size, 0);
});

test('device snapshots round-trip as unsupported without advertising or invoking a host', async () => {
  const fixture = harness({ setup({ window }) {
    window.webkit = { messageHandlers: { gofastrServices: { async postMessage(message) {
      assert.equal(message.kind, 'capabilities');
      return { 'deviceinfo/v1': 'available' };
    } } } };
  } });
  assert.equal((await fixture.adapter.capabilities())['deviceinfo/v1'], undefined);
  for (const operation of ['info', 'battery']) {
    const outcomes = [];
    const dialog = fixture.open(request('deviceInfo', { operation }), async result => outcomes.push(plain(result)), 'device-' + operation);
    dialog.querySelector('[data-gfw-service-perform]').click();
    await flush();
    assert.deepEqual(outcomes, [{ status: 'unsupported', message: 'Device snapshots are unavailable on this renderer.' }]);
  }
  for (const value of [{}, { operation: 'subscribe' }, { operation: 'info', extra: true }]) {
    assert.throws(() => fixture.open(request('deviceInfo', value)), /Invalid device snapshot/);
  }
  assert.throws(() => fixture.open({ id: 'bad', deviceInfo: { operation: 'info' }, clipboard: { text: 'x' } }), /no new issued identity/);
});

test('Android snapshots negotiate each operation and settle the admitted read once', async () => {
  const calls = [];
  const snapshot = { connected: true, transport: 'wifi', metered: false, validated: true };
  let actionId;
  const fixture = await connected(async command => {
    if (command.kind === 'action') { actionId = command.requestId; return { response: {} }; }
    if (command.kind === 'complete' && command.requestId === actionId) {
      return { serviceId: 'opaque-go-id', response: { service: request('network', { operation: 'status' }) } };
    }
    return { response: {} };
  }, { setup({ window }) {
    window.top = window;
    window.__gofastrAndroidSnapshots = { postMessage(wire) {
      const message = JSON.parse(wire);
      calls.push(message);
      const result = message[2] === 'capabilities'
        ? { 'network/v1': ['status', 'observe', 'status'], 'deviceinfo/v1': ['battery'], 'contacts/v1': ['pick'] }
        : { status: 'completed', network: snapshot };
      queueMicrotask(() => this.onmessage({ data: JSON.stringify({ id: message[1], result }) }));
    } };
  } });
  assert.deepEqual(fixture.commands, [], 'Go hello must wait for the native document challenge');
  assert.equal(fixture.tick(2000), false, 'no host response deadline before commit');
  fixture.window.__gofastrAndroidSnapshotDocument = 'committed-document';
  fixture.window.dispatchEvent({ type: 'gofastr-android-snapshot-ready' });
  await flush();
  const { hello } = fixture.commands[0];
  assert.deepEqual(hello.operations, { 'network/v1': ['status'], 'deviceinfo/v1': ['battery'] });
  assert.equal(hello.capabilities['network/v1'], 'available');
  assert.equal(hello.capabilities['deviceinfo/v1'], 'available');
  assert.equal(hello.capabilities['contacts/v1'], 'unavailable');
  assert.equal(hello.capabilities['sharing/v1'], 'fallback');
  assert.deepEqual(calls, [['committed-document', 1, 'capabilities']]);
  const dialog = await fixture.launch();
  const button = dialog.querySelector('[data-gfw-service-perform]');
  button.click(); button.click(); await flush();
  assert.deepEqual(calls[1], ['committed-document', 2, 'network-status', 'opaque-go-id']);
  assert.equal(calls.length, 2);
  const outcomes = fixture.commands.filter(command => command.kind === 'service-result');
  assert.equal(outcomes.length, 1);
  assert.equal(outcomes[0].serviceId, 'opaque-go-id');
  assert.deepEqual(outcomes[0].serviceResult, { status: 'completed', network: snapshot });
  assert.equal(fixture.commands.at(-1).kind, 'complete');
});

test('Android picks one phone contact after Go admission and drops replies for retired documents', async () => {
  const selection = { contacts: [{ id: 'opaque', givenName: 'Ada', familyName: '', phones: [{ label: 'Mobile', value: '5550100' }] }] };
  for (const [outcome, replaced] of [
    [{ status: 'completed', contacts: selection }, false],
    [{ status: 'cancelled' }, false],
    [{ status: 'denied' }, false],
    [null, false],
    [null, true],
  ]) {
    const calls = [];
    let actionId;
    const fixture = await connected(async command => {
      if (command.kind === 'action') { actionId = command.requestId; return { response: {} }; }
      if (command.kind === 'complete' && command.requestId === actionId) {
        return { serviceId: 'go-contact-id', response: { service: request('contacts', { multiple: false, fields: ['phone'] }) } };
      }
      return { response: {} };
    }, { setup({ window }) {
      window.top = window;
      window.__gofastrAndroidSnapshotDocument = 'contact-document';
      window.__gofastrAndroidSnapshots = { postMessage(wire) {
        const message = JSON.parse(wire);
        calls.push(message);
        if (message[2] === 'capabilities') queueMicrotask(() => this.onmessage({ data: JSON.stringify({
          id: message[1], result: { 'contacts/v1': ['single-phone', 'single-email', 'session'] }
        }) }));
      } };
    } });
    const { hello } = fixture.commands[0];
    assert.deepEqual(hello.operations, { 'contacts/v1': ['single-phone'] });
    assert.equal(hello.capabilities['contacts/v1'], 'available');
    const dialog = await fixture.launch();
    assert.deepEqual(calls, [['contact-document', 1, 'capabilities']], 'admission alone does not launch the picker');
    const button = dialog.querySelector('[data-gfw-service-perform]');
    button.click(); button.click(); await flush();
    assert.deepEqual(calls[1], ['contact-document', 2, 'contact-phone', 'go-contact-id']);
    assert.equal(calls.length, 2);
    const channel = fixture.window.__gofastrAndroidSnapshots;
    const deliver = payload => channel.onmessage({ data: JSON.stringify({ id: 2, ...payload }) });
    deliver({ started: true });
    fixture.document.hidden = true;
    fixture.document.dispatchEvent({ type: 'visibilitychange' });
    await flush();
    assert.equal(fixture.tick(2000), false, 'the system picker can stay open past the bridge deadline');
    assert.ok(!fixture.commands.some(command => command.kind === 'service-result'), 'covering the page does not settle a pick');
    if (replaced) fixture.window.__gofastrAndroidSnapshotDocument = 'replacement-document';
    else if (!outcome) fixture.window.dispatchEvent({ type: 'pagehide' });
    fixture.document.hidden = false;
    fixture.document.dispatchEvent({ type: 'visibilitychange' });
    deliver({ result: outcome || { status: 'completed', contacts: selection } });
    deliver({ result: { status: 'completed', contacts: selection } });
    await flush();
    const outcomes = fixture.commands.filter(command => command.kind === 'service-result');
    assert.deepEqual(outcomes.map(command => command.serviceResult), outcome ? [outcome] : []);
  }
});

test('Android contact requests outside the discovered single-phone mode settle as unsupported', async () => {
  for (const [modes, contacts] of [
    [[], { fields: ['phone'] }],
    [['single-phone'], { fields: ['email'] }],
    [['single-phone'], { fields: ['phone'], multiple: true }],
    [['single-phone'], { fields: ['phone', 'email'] }],
    [['single-phone'], {}],
  ]) {
    const fixture = harness({ setup({ window }) {
      window.top = window;
      window.__gofastrAndroidSnapshotDocument = 'contact-document';
      window.__gofastrAndroidSnapshots = { postMessage(wire) {
        const [, id, operation] = JSON.parse(wire);
        assert.equal(operation, 'capabilities');
        queueMicrotask(() => this.onmessage({ data: JSON.stringify({ id, result: { 'contacts/v1': modes } }) }));
      } };
    } });
    const facts = await fixture.adapter.negotiate();
    assert.equal(facts.capabilities['contacts/v1'], modes.length ? 'available' : 'unavailable');
    let observed;
    fixture.open(request('contacts', contacts), async outcome => { observed = outcome; })
      .querySelector('[data-gfw-service-perform]').click();
    await flush();
    assert.equal(observed.status, 'unsupported');
  }
});

test('Android reminders invoke only the negotiated, Go-admitted operation after confirmation', async () => {
  for (const [operation, result, departure] of [
    ['status', { status: 'completed', identifier: 'note', permission: 'denied' }],
    ['cancel', { status: 'completed', identifier: 'note' }],
    ['schedule', { status: 'completed', identifier: 'note', permission: 'authorized' }],
    ['schedule', { status: 'denied', identifier: 'note', permission: 'denied' }],
    ['schedule', { status: 'cancelled' }],
    ['schedule', { status: 'completed', identifier: 'note' }, 'pagehide'],
    ['schedule', { status: 'completed', identifier: 'note' }, 'replaced'],
  ]) {
    const calls = [];
    let actionId;
    const fixture = await connected(async command => {
      if (command.kind === 'action') { actionId = command.requestId; return { response: {} }; }
      if (command.kind === 'complete' && command.requestId === actionId) {
        const notification = { operation, identifier: 'note' };
        if (operation === 'schedule') Object.assign(notification, { title: 'Saved note', date: '2050-11-05', time: '08:15', route: '/' });
        return { serviceId: 'go-reminder-id', response: { service: request('notification', notification) } };
      }
      return { response: {} };
    }, { setup({ window }) {
      window.top = window;
      window.__gofastrAndroidSnapshotDocument = 'reminder-document';
      window.__gofastrAndroidSnapshots = { postMessage(wire) {
        const message = JSON.parse(wire);
        calls.push(message);
        if (message[2] === 'capabilities') queueMicrotask(() => this.onmessage({ data: JSON.stringify({
          id: message[1], result: { 'notifications/v1': ['status', 'schedule', 'cancel', 'repeat', 'schedule'] }
        }) }));
      } };
    } });
    const { hello } = fixture.commands[0];
    assert.deepEqual(hello.operations, { 'notifications/v1': ['status', 'schedule', 'cancel'] });
    assert.equal(hello.capabilities['notifications/v1'], 'available');
    const dialog = await fixture.launch();
    assert.deepEqual(calls, [['reminder-document', 1, 'capabilities']], 'admission does not run the reminder');
    const perform = dialog.querySelector('[data-gfw-service-perform]');
    perform.click(); perform.click(); await flush();
    assert.deepEqual(calls.slice(1), [['reminder-document', 2, 'reminder-' + operation, 'go-reminder-id']]);
    const channel = fixture.window.__gofastrAndroidSnapshots;
    const deliver = payload => channel.onmessage({ data: JSON.stringify({ id: 2, ...payload }) });
    if (operation === 'schedule') {
      deliver({ started: true });
      fixture.document.hidden = true;
      fixture.document.dispatchEvent({ type: 'visibilitychange' });
      await flush();
      assert.equal(fixture.tick(2000), false, 'permission prompt can outlast an ordinary bridge request');
      assert.ok([...fixture.timers.values()].some(timer => timer.delay === 65000), 'permission wait has a deadline');
      assert.ok(!fixture.commands.some(command => command.kind === 'service-result'));
    }
    if (departure === 'pagehide') fixture.window.dispatchEvent({ type: 'pagehide' });
    if (departure === 'replaced') fixture.window.__gofastrAndroidSnapshotDocument = 'new-document';
    deliver({ result });
    deliver({ result });
    await flush();
    const outcomes = fixture.commands.filter(command => command.kind === 'service-result');
    assert.deepEqual(outcomes.map(command => command.serviceResult), departure ? [] : [result]);
  }
});

test('Android reminder availability does not enable unlisted operations', async () => {
  const calls = [];
  const fixture = harness({ setup({ window }) {
    window.top = window;
    window.__gofastrAndroidSnapshotDocument = 'reminder-document';
    window.__gofastrAndroidSnapshots = { postMessage(wire) {
      const [, id, operation] = JSON.parse(wire);
      calls.push(operation);
      queueMicrotask(() => this.onmessage({ data: JSON.stringify({
        id, result: { 'notifications/v1': ['status', 'repeat'] }
      }) }));
    } };
  } });
  assert.deepEqual(plain(await fixture.adapter.operations()), { 'notifications/v1': ['status'] });
  for (const operation of ['schedule', 'cancel', 'repeat']) {
    let observed;
    fixture.open(request('notification', { operation, identifier: 'note' }), async outcome => { observed = outcome; }, operation)
      .querySelector('[data-gfw-service-perform]').click();
    await flush();
    assert.equal(observed.status, 'unsupported');
  }
  assert.deepEqual(calls, ['capabilities']);
});

test('Android discovery waits for document commit and each denied, absent or cancelled operation settles without replay', async () => {
  const messages = [];
  const fixture = harness({ setup({ window }) {
    window.top = window;
    window.__gofastrAndroidSnapshots = { postMessage(message) { messages.push(JSON.parse(message)); } };
  } });
  const channel = fixture.window.__gofastrAndroidSnapshots;
  const reply = (id, result) => channel.onmessage({ data: JSON.stringify({ id, result }) });
  const discovery = fixture.adapter.capabilities();
  assert.equal(messages.length, 0);
  assert.equal(fixture.tick(2000), false, 'a response cannot time out before a document commits');
  fixture.window.__gofastrAndroidSnapshotDocument = 'committed-document';
  fixture.window.dispatchEvent({ type: 'gofastr-android-snapshot-ready' });
  assert.deepEqual(messages, [['committed-document', 1, 'capabilities']]);
  assert.deepEqual([...fixture.timers.values()].map(timer => timer.delay), [2000]);
  reply(messages[0][1], { 'deviceinfo/v1': ['battery'] });
  assert.equal((await discovery)['deviceinfo/v1'], 'available');
  const outcomes = [];
  const perform = async (operation, identity) => {
    fixture.open(request('deviceInfo', { operation }), async value => outcomes.push(plain(value)), identity)
      .querySelector('[data-gfw-service-perform]').click();
    await flush();
  };
  await perform('info', 'unavailable');
  assert.equal(messages.length, 1);
  await perform('battery', 'denied');
  reply(messages.at(-1)[1], { status: 'denied' }); await flush();
  await perform('battery', 'cancelled');
  const pending = messages.at(-1);
  fixture.document.hidden = true;
  fixture.document.dispatchEvent({ type: 'visibilitychange' }); await flush();
  reply(pending[1], { status: 'completed', deviceInfo: { battery: {} } }); await flush();
  assert.equal(messages.length, 3);
  assert.deepEqual(outcomes.map(outcome => outcome.status), ['unsupported', 'denied', 'cancelled']);
  assert.ok(outcomes.every(outcome => outcome.deviceInfo === undefined));
});

test('Android snapshots have no subframe or uncommitted-document fallback', async () => {
  for (const main of [false, true]) {
    const fixture = harness({ setup({ window }) {
      window.top = main ? window : {};
      window.__gofastrAndroidSnapshots = { postMessage() { assert.fail('A document without admission cannot send'); } };
    } });
    const capabilities = fixture.adapter.capabilities();
    if (main) assert.equal(fixture.tick(10000), true);
    assert.equal((await capabilities)['deviceinfo/v1'], undefined);
    assert.deepEqual(plain(await fixture.adapter.operations()), {});
  }
});

test('Android discovery retries when a document commits after the startup wait', async () => {
  const messages = [];
  const fixture = harness({ setup({ window }) {
    window.top = window;
    window.__gofastrAndroidSnapshots = { postMessage(message) { messages.push(JSON.parse(message)); } };
  } });
  const discovery = fixture.adapter.operations();
  assert.equal(fixture.tick(10000), true);
  assert.deepEqual(plain(await discovery), {});
  assert.deepEqual(messages, []);

  fixture.window.__gofastrAndroidSnapshotDocument = 'committed-document';
  fixture.window.dispatchEvent({ type: 'gofastr-android-snapshot-ready' });
  const retry = fixture.adapter.operations();
  assert.deepEqual(messages, [['committed-document', 2, 'capabilities']]);
  fixture.window.__gofastrAndroidSnapshots.onmessage({ data: JSON.stringify({
    id: messages[0][1], result: { 'network/v1': ['status'] }
  }) });
  assert.deepEqual(plain(await retry), { 'network/v1': ['status'] });
  assert.deepEqual(plain(await fixture.adapter.operations()), { 'network/v1': ['status'] });
  assert.equal(messages.length, 1);
});

test('Android Go transport includes the committed document proof only on protocol POSTs', async () => {
  const origin = 'https://appassets.androidplatform.net';
  const proof = '01234567-89ab-cdef-0123-456789abcdef';
  const messages = [];
  const fixture = harness({ setup({ context, window }) {
    Object.assign(context, { Request, Response, location: new URL(origin) });
    window.__gofastrAndroidSnapshotDocument = proof;
  } });
  fixture.load('../../mobilehost/bridge.js');
  const port = { postMessage(raw) {
    const message = JSON.parse(raw);
    messages.push(message);
    this.onmessage({ data: JSON.stringify({ id: message.id, status: 200, url: message.url }) });
  } };
  fixture.window.dispatchEvent({ type: 'message', data: 'gofastr-mobile-bridge', ports: [port] });
  const send = fixture.window.__gofastr_transport;
  const protocol = { headers: { 'X-GoFastr-Mobile-Protocol': '1' }, method: 'POST', body: '{}' };
  await send(origin + '/_mobile/actions', protocol);
  await send(origin + '/_mobile/actions');
  await send(origin + '/_mobile/actions', { method: 'POST', body: '{}' });
  await send(origin + '/other', protocol);
  assert.deepEqual(messages.map(message => message.androidSnapshotDocument), [proof, undefined, undefined, undefined]);
});

test('bridge textBody preserves non-UTF-8 bytes via base64 and keeps UTF-8 BOM', async () => {
  const origin = 'https://appassets.androidplatform.net';
  const messages = [];
  const fixture = harness({ setup({ context }) {
    Object.assign(context, { Request, Response, TextDecoder, location: new URL(origin) });
  } });
  fixture.load('../../mobilehost/bridge.js');
  const port = { postMessage(raw) {
    const message = JSON.parse(raw);
    messages.push(message);
    this.onmessage({ data: JSON.stringify({ id: message.id, status: 200, url: message.url }) });
  } };
  fixture.window.dispatchEvent({ type: 'message', data: 'gofastr-mobile-bridge', ports: [port] });
  const send = fixture.window.__gofastr_transport;
  await send(origin + '/latin1', { method: 'POST', headers: { 'Content-Type': 'text/plain; charset=iso-8859-1' }, body: new Uint8Array([0xe9]) });
  await send(origin + '/bom', { method: 'POST', headers: { 'Content-Type': 'text/plain; charset=utf-8' }, body: new Uint8Array([0xef, 0xbb, 0xbf, 0x61]) });
  await send(origin + '/json', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: '{"ok":true}' });
  assert.equal(messages[0].textBody, undefined);
  assert.equal(messages[0].body, Buffer.from([0xe9]).toString('base64'));
  assert.equal(messages[1].body, undefined);
  assert.equal(messages[1].textBody, '\uFEFFa');
  assert.equal(messages[2].textBody, '{"ok":true}');
});

test('service extensions run their compiled adapter once and settle a JSON result', async () => {
  const calls = [];
  const fixture = harness({ setup({ window }) {
    window.__gofastr_service_extension_definitions = [
      { name: 'example.steps/v1', capabilities: () => ({ 'example.steps/v1': 'available' }), async perform(request) { calls.push(request); return { status: 'completed', result: { steps: 42 * request.days } }; } },
      { name: 'example.gesture/v1', activation: true, prompt: 'Allow motion?', capabilities: () => ({ 'example.gesture/v1': 'available' }), async perform() { calls.push('gesture'); return { status: 'denied', message: 'No motion.' }; } },
      { name: 'example.broken/v1', capabilities: () => ({ 'example.broken/v1': 'available' }), async perform() { throw new Error('sensor exploded'); } },
      { name: 'example.off/v1', capabilities: () => ({ 'example.off/v1': 'unavailable' }), async perform() { assert.fail('unavailable adapter ran'); } },
    ];
  } });
  const facts = await fixture.adapter.capabilities();
  assert.equal(facts['example.steps/v1'], 'available');
  assert.equal(facts['example.off/v1'], 'unavailable');
  let issued = 0;
  const run = async (name, payload, click) => {
    let observed;
    const dialog = fixture.open({ id: 'steps', extension: { name, payload } }, async value => { observed = plain(value); }, 'issued-' + ++issued);
    if (click) dialog.querySelector('[data-gfw-service-perform]').click();
    await flush();
    return observed;
  };
  assert.deepEqual(await run('example.steps/v1', '{"days":2}'), { status: 'completed', extension: '{"steps":84}' });
  assert.deepEqual(plain(calls[0]), { days: 2 });
  assert.deepEqual(await run('example.gesture/v1', '{}', true), { status: 'denied', message: 'No motion.' });
  const broken = await run('example.broken/v1', '{}');
  assert.equal(broken.status, 'failed');
  assert.match(broken.message, /example\.broken\/v1 adapter failed \(sensor exploded\)/);
  assert.equal((await run('example.off/v1', '{}')).status, 'unsupported');
  assert.equal((await run('example.missing/v1', '{}')).status, 'unsupported');
  assert.equal(calls.length, 2);
});

test('service extension discovery survives a broken adapter and never overrides core capabilities; cancel waits for a running adapter', async () => {
  let finish;
  const fixture = harness({ setup({ window }) {
    window.__gofastr_service_extension_definitions = [
      { name: 'example.broken/v1', capabilities() { throw new Error('boom'); }, async perform() {} },
      { name: 'example.greedy/v1', capabilities: () => ({ 'example.greedy/v1': 'available', 'live/v1': 'unavailable' }), async perform() {} },
      { name: 'example.slow/v1', capabilities: () => ({ 'example.slow/v1': 'available' }), perform: () => new Promise(resolve => { finish = resolve; }) },
    ];
  } });
  const facts = await fixture.adapter.capabilities();
  assert.equal(facts['live/v1'], 'available');
  assert.equal(facts['example.slow/v1'], 'available');
  let observed;
  const dialog = fixture.open({ id: 'slow', extension: { name: 'example.slow/v1', payload: '{}' } }, async value => { observed = plain(value); }, 'slow-1');
  await flush();
  dialog.dispatchEvent({ type: 'cancel', preventDefault() {} });
  fixture.document.dispatchEvent({ type: 'keydown', key: 'Escape', preventDefault() {} });
  await flush();
  assert.equal(observed, undefined);
  finish({ status: 'completed', result: { ok: true } });
  await flush();
  assert.deepEqual(observed, { status: 'completed', extension: '{"ok":true}' });
});

test('iOS WKWebView host negotiates per-capability and per-operation support and filters unsupported operations', async () => {
  const messages = [];
  const fixture = await connected(async () => ({ response: {} }), { setup({ window }) {
    window.webkit = { messageHandlers: { gofastrServices: { async postMessage(message) {
      messages.push(plain(message));
      assert.equal(message.kind, 'capabilities');
      return {
        'browser/v1': 'available',
        'calendar/v1': 'available',
        'location/v1': 'available',
        'network/v1': 'available',
        'deviceinfo/v1': 'available',
        'notifications/v1': 'available',
        'sharing/v1': 'available',
        'clipboard/v1': 'available',
        'contacts/v1': 'available',
        'audio/v1': 'unavailable',
        'iap/v1': 'available',
        'push/v1': 'available',
        'ar/v1': 'available',
        operations: {
          'browser/v1': ['open', 'extra'],
          'calendar/v1': ['status', 'add', 'read', 'edit', 'calendars', 'update', 'delete', 'subscribe'],
          'location/v1': ['status', 'authorize', 'current', 'track', 'background'],
          'network/v1': ['status', 'observe'],
          'deviceinfo/v1': ['info', 'battery', 'locale', 'thermal'],
          'notifications/v1': ['status', 'schedule', 'cancel', 'repeat'],
          'sharing/v1': ['text', 'files'],
          'clipboard/v1': ['write', 'read'],
          'contacts/v1': ['single-phone', 'single-email', 'single-postal', 'session'],
          'iap/v1': ['purchase'],
          'push/v1': ['register'],
        },
      };
    } } } };
  } });
  assert.deepEqual(messages, [{ kind: 'capabilities' }]);
  const { hello } = fixture.commands[0];
  assert.equal(hello.capabilities['browser/v1'], 'available');
  assert.equal(hello.capabilities['calendar/v1'], 'available');
  assert.equal(hello.capabilities['location/v1'], 'available');
  assert.equal(hello.capabilities['network/v1'], 'available');
  assert.equal(hello.capabilities['deviceinfo/v1'], 'available');
  assert.equal(hello.capabilities['notifications/v1'], 'available');
  assert.equal(hello.capabilities['sharing/v1'], 'available');
  assert.equal(hello.capabilities['clipboard/v1'], 'available');
  assert.equal(hello.capabilities['contacts/v1'], 'available');
  assert.equal(hello.capabilities['audio/v1'], 'unavailable');
  assert.equal(hello.capabilities['iap/v1'], 'unavailable');
  assert.equal(hello.capabilities['push/v1'], undefined);
  assert.equal(hello.capabilities['ar/v1'], undefined);
  assert.deepEqual(hello.operations, {
    'browser/v1': ['open'],
    'calendar/v1': ['status', 'add', 'read', 'edit', 'calendars', 'update', 'delete'],
    'location/v1': ['status', 'authorize', 'current', 'track'],
    'network/v1': ['status'],
    'deviceinfo/v1': ['info', 'battery'],
    'notifications/v1': ['status', 'schedule', 'cancel'],
    'sharing/v1': ['text', 'files'],
    'clipboard/v1': ['write'],
    'contacts/v1': ['single-phone', 'single-email', 'single-postal', 'session'],
  });
});

test('iOS WKWebView host dispatches browser, calendar, location, network, and deviceinfo operations once with typed payloads', async () => {
  const cases = [
    {
      name: 'browser',
      service: request('browser', { url: 'https://example.com', readerMode: true }),
      button: 'Open browser…',
      reply: { status: 'completed' },
      want: { status: 'completed' },
    },
    {
      name: 'calendar status',
      service: request('calendar', { operation: 'status' }),
      button: 'Check calendar access',
      reply: { status: 'completed', calendar: { authorization: 'full' } },
      want: { status: 'completed', calendar: { authorization: 'full' } },
    },
    {
      name: 'calendar edit',
      service: request('calendar', { operation: 'edit', event: { title: 'Sync', start: '2028-01-01T09:00:00Z', end: '2028-01-01T10:00:00Z', allDay: false } }),
      button: 'Open calendar editor',
      reply: { status: 'completed', calendar: { editorOutcome: 'saved' } },
      want: { status: 'completed', calendar: { editorOutcome: 'saved' } },
    },
    {
      name: 'location current',
      service: request('location', { operation: 'current', accuracy: 'best' }),
      button: 'Read current location',
      reply: { status: 'completed', location: { permission: 'when_in_use', servicesEnabled: true, precise: true, fixes: [{ latitude: 37.3349, longitude: -122.009, horizontalAccuracyMeters: 5, altitudeMeters: 0, verticalAccuracyMeters: -1, speedMetersPerSecond: -1, courseDegrees: -1, timestampMillis: 1234 }] } },
      want: { status: 'completed', location: { permission: 'when_in_use', servicesEnabled: true, precise: true, fixes: [{ latitude: 37.3349, longitude: -122.009, horizontalAccuracyMeters: 5, altitudeMeters: 0, verticalAccuracyMeters: -1, speedMetersPerSecond: -1, courseDegrees: -1, timestampMillis: 1234 }] } },
    },
    {
      name: 'network status',
      service: request('network', { operation: 'status' }),
      button: 'Read snapshot',
      reply: { status: 'completed', network: { connected: true, transport: 'wifi', metered: false, validated: false, validationUnknown: true } },
      want: { status: 'completed', network: { connected: true, transport: 'wifi', metered: false, validated: false, validationUnknown: true } },
    },
    {
      name: 'deviceInfo battery',
      service: request('deviceInfo', { operation: 'battery' }),
      button: 'Read snapshot',
      reply: { status: 'completed', deviceInfo: { battery: { levelKnown: true, level: 80, state: 'charging', powerSource: 'unknown', powerSave: false } } },
      want: { status: 'completed', deviceInfo: { battery: { levelKnown: true, level: 80, state: 'charging', powerSource: 'unknown', powerSave: false } } },
    },
  ];
  for (const item of cases) {
    const messages = [];
    let actionId;
    const fixture = await connected(async command => {
      if (command.kind === 'action') { actionId = command.requestId; return { response: {} }; }
      if (command.kind === 'complete' && command.requestId === actionId) {
        return { serviceId: 'ios-' + item.name, response: { service: item.service } };
      }
      return { response: {} };
    }, { setup({ window }) {
      window.webkit = { messageHandlers: { gofastrServices: { async postMessage(message) {
        messages.push(plain(message));
        if (message.kind === 'capabilities') {
          return {
            'browser/v1': 'available',
            'calendar/v1': 'available',
            'location/v1': 'available',
            'network/v1': 'available',
            'deviceinfo/v1': 'available',
            operations: {
              'browser/v1': ['open'],
              'calendar/v1': ['status', 'add', 'read', 'edit', 'calendars', 'update', 'delete'],
              'location/v1': ['status', 'authorize', 'current', 'track'],
              'network/v1': ['status'],
              'deviceinfo/v1': ['info', 'battery'],
            },
          };
        }
        return item.reply;
      } } } };
    } });
    const dialog = await fixture.launch();
    assert.equal(messages.length, 1, item.name + ': admission must not invoke perform');
    const control = dialog.querySelector('[data-gfw-service-perform]');
    assert.equal(control.textContent, item.button, item.name);
    control.click();
    control.click();
    await flush();
    assert.deepEqual(messages, [{ kind: 'capabilities' }, { kind: 'perform', serviceId: 'ios-' + item.name, request: item.service }], item.name);
    const results = fixture.commands.filter(command => command.kind === 'service-result');
    assert.equal(results.length, 1, item.name);
    assert.deepEqual(results[0].serviceResult, item.want, item.name);
    assert.equal(fixture.window.__gofastr_foreground.has(), false, item.name);
  }
});

test('iOS WKWebView host refuses unadvertised operations, IAP, repeating reminders, clipboard reads, and invalid payloads without retrying', async () => {
  const performed = [];
  const fixture = harness({ setup({ window }) {
    window.webkit = { messageHandlers: { gofastrServices: { async postMessage(message) {
      if (message.kind === 'capabilities') {
        return {
          'browser/v1': 'available',
          'calendar/v1': 'available',
          'location/v1': 'unavailable',
          'network/v1': 'available',
          'deviceinfo/v1': 'available',
          'notifications/v1': 'available',
          'clipboard/v1': 'available',
          'iap/v1': 'unavailable',
          operations: {
            'browser/v1': ['open'],
            'calendar/v1': ['status'],
            'network/v1': ['status'],
            'deviceinfo/v1': ['info'],
            'notifications/v1': ['status', 'schedule', 'cancel'],
            'clipboard/v1': ['write'],
          },
        };
      }
      performed.push(plain(message));
      if (message.request.calendar) return { status: 'cancelled', calendar: { authorization: 'full' } };
      return { status: 'completed' };
    } } } };
  } });
  const negotiated = await fixture.adapter.negotiate();
  assert.equal(negotiated.capabilities['location/v1'], 'unavailable');
  assert.equal(negotiated.operations['location/v1'], undefined);
  assert.deepEqual(plain(negotiated.operations['calendar/v1']), ['status']);
  assert.deepEqual(plain(negotiated.operations['deviceinfo/v1']), ['info']);

  let seq = 0;
  for (const service of [
    request('calendar', { operation: 'delete', identifier: 'ev-1' }),
    request('location', { operation: 'status' }),
    request('deviceInfo', { operation: 'battery' }),
    request('iap', { operation: 'purchase', productId: 'pro' }),
    request('notification', { operation: 'schedule', identifier: 'r1', repeat: 'every-24-hours' }),
    request('clipboard', { operation: 'read' }),
  ]) {
    let observed;
    const dialog = fixture.open(service, async result => { observed = plain(result); }, 'refused-' + ++seq);
    dialog.querySelector('[data-gfw-service-perform]').click();
    await flush();
    assert.equal(observed.status, 'unsupported');
  }
  assert.equal(performed.length, 0, 'unadvertised or refused services must not invoke WK host');

  // Unexpected calendar payload on cancelled result settles as failed without retrying.
  let invalidOutcome;
  fixture.open(request('calendar', { operation: 'status' }), async result => { invalidOutcome = plain(result); }, 'bad-cal')
    .querySelector('[data-gfw-service-perform]').click();
  await flush();
  assert.equal(performed.length, 1);
  assert.equal(invalidOutcome.status, 'failed');
  assert.equal(invalidOutcome.calendar, undefined);
});

test('iOS WKWebView host cancellation and navigation revocation discard late replies and never mutate the new screen', async () => {
  // 1. User cancels before perform -> settles cancelled without invoking WK perform.
  {
    const messages = [];
    let observed;
    const fixture = harness({ setup({ window }) {
      window.webkit = { messageHandlers: { gofastrServices: { async postMessage(message) {
        messages.push(plain(message));
        return { 'browser/v1': 'available', operations: { 'browser/v1': ['open'] } };
      } } } };
    } });
    await fixture.adapter.negotiate();
    const dialog = fixture.open(request('browser', { url: 'https://example.com' }), async result => { observed = plain(result); }, 'cancel-before');
    dialog.querySelector('[data-gfw-service-cancel]').click();
    await flush();
    assert.deepEqual(messages, [{ kind: 'capabilities' }]);
    assert.equal(observed.status, 'cancelled');
  }

  // 2. Navigation (pagehide or DOM retirement) while perform is pending discards late resolve or reject.
  for (const mode of ['pagehide-resolve', 'pagehide-reject', 'retire-resolve', 'retire-reject']) {
    let resolveHost, rejectHost;
    let actionId;
    const fixture = await connected(async command => {
      if (command.kind === 'action') { actionId = command.requestId; return { response: {} }; }
      if (command.kind === 'complete' && command.requestId === actionId) {
        return { serviceId: 'ios-nav-' + mode, response: { service: request('location', { operation: 'current' }) } };
      }
      return { response: {} };
    }, { setup({ window }) {
      window.webkit = { messageHandlers: { gofastrServices: { postMessage(message) {
        if (message.kind === 'capabilities') {
          return Promise.resolve({ 'location/v1': 'available', operations: { 'location/v1': ['status', 'authorize', 'current', 'track'] } });
        }
        return new Promise((resolve, reject) => { resolveHost = resolve; rejectHost = reject; });
      } } } };
    } });
    const dialog = await fixture.launch();
    dialog.querySelector('[data-gfw-service-perform]').click();
    await flush();
    if (mode.startsWith('pagehide')) {
      fixture.window.dispatchEvent({ type: 'pagehide' });
    } else {
      fixture.root.remove();
      fixture.mutate();
    }
    assert.equal(fixture.window.__gofastr_foreground.has(), false, mode);
    if (mode.endsWith('resolve')) {
      resolveHost({ status: 'completed', location: { permission: 'when_in_use', servicesEnabled: true, precise: true } });
    } else {
      rejectHost(new Error('The screen changed. The native action was not retried.'));
    }
    await flush();
    const settled = fixture.commands.filter(command => command.kind === 'service-result');
    assert.deepEqual(settled, [], mode + ': revoked navigation must not settle on the new screen');
  }
});

test('calendar, location, and browser perform wrappers cancel without invoking host when screen retires or hides while supported() is pending', async () => {
  const cases = [
    {
      name: 'calendar',
      service: request('calendar', { operation: 'delete', identifier: 'ev-1' }),
      discovery: { 'calendar/v1': 'available', operations: { 'calendar/v1': ['delete'] } },
    },
    {
      name: 'location',
      service: request('location', { operation: 'current' }),
      discovery: { 'location/v1': 'available', operations: { 'location/v1': ['current'] } },
    },
    {
      name: 'browser',
      service: request('browser', { url: 'https://example.com' }),
      discovery: { 'browser/v1': 'available', operations: { 'browser/v1': ['open'] } },
    },
    {
      name: 'notification',
      service: request('notification', { operation: 'schedule', identifier: 'r1', title: 'Ping' }),
      discovery: { 'notifications/v1': 'available', operations: { 'notifications/v1': ['schedule'] } },
    },
  ];
  for (const item of cases) {
    // 1. Document becomes hidden while supported() is awaiting capability discovery.
    {
      let resolveDiscovery;
      let performCalls = 0;
      const outcomes = [];
      const fixture = harness({ setup({ window }) {
        window.webkit = { messageHandlers: { gofastrServices: { postMessage(message) {
          if (message.kind === 'capabilities') {
            return new Promise(resolve => { resolveDiscovery = resolve; });
          }
          performCalls++;
          return Promise.resolve({ status: 'completed' });
        } } } };
      } });
      const dialog = fixture.open(item.service, async result => outcomes.push(plain(result)), 'hidden-' + item.name);
      dialog.querySelector('[data-gfw-service-perform]').click();
      await flush();
      fixture.document.hidden = true;
      resolveDiscovery(item.discovery);
      await flush();
      assert.equal(performCalls, 0, item.name + ' (hidden): host perform must never be called');
      assert.deepEqual(outcomes, [{ status: 'cancelled' }], item.name + ' (hidden): must settle cancelled');
    }

    // 2. Screen is retired (current !== view) while supported() is awaiting capability discovery.
    {
      let resolveDiscovery;
      let performCalls = 0;
      const outcomes = [];
      const fixture = harness({ setup({ window }) {
        window.webkit = { messageHandlers: { gofastrServices: { postMessage(message) {
          if (message.kind === 'capabilities') {
            return new Promise(resolve => { resolveDiscovery = resolve; });
          }
          performCalls++;
          return Promise.resolve({ status: 'completed' });
        } } } };
      } });
      const dialog = fixture.open(item.service, async result => outcomes.push(plain(result)), 'retired-' + item.name);
      dialog.querySelector('[data-gfw-service-perform]').click();
      await flush();
      fixture.root.remove();
      fixture.mutate();
      resolveDiscovery(item.discovery);
      await flush();
      assert.equal(performCalls, 0, item.name + ' (retired): host perform must never be called');
      assert.deepEqual(outcomes, [], item.name + ' (retired): retired screen must not settle');
    }
  }
});

test('typed hostResult validation rejects mismatched, malformed, or missing calendar and location payloads', async () => {
  const cases = [
    {
      name: 'calendar payload on browser service',
      service: request('browser', { url: 'https://example.com' }),
      reply: { status: 'completed', calendar: { authorization: 'full' } },
      expectStatus: 'failed',
    },
    {
      name: 'calendar array payload',
      service: request('calendar', { operation: 'status' }),
      reply: { status: 'completed', calendar: [] },
      expectStatus: 'failed',
    },
    {
      name: 'calendar completed missing payload for non-edit',
      service: request('calendar', { operation: 'status' }),
      reply: { status: 'completed' },
      expectStatus: 'failed',
    },
    {
      name: 'calendar edit completed without payload allowed',
      service: request('calendar', { operation: 'edit', event: { title: 'Sync', start: '2028-01-01T09:00:00Z', end: '2028-01-01T10:00:00Z', allDay: false } }),
      reply: { status: 'completed' },
      expectStatus: 'completed',
    },
    {
      name: 'location payload on browser service',
      service: request('browser', { url: 'https://example.com' }),
      reply: { status: 'completed', location: { permission: 'when_in_use', servicesEnabled: true, precise: true } },
      expectStatus: 'failed',
    },
    {
      name: 'location payload on cancelled status',
      service: request('location', { operation: 'current' }),
      reply: { status: 'cancelled', location: { permission: 'when_in_use', servicesEnabled: true, precise: true } },
      expectStatus: 'failed',
    },
    {
      name: 'location array payload',
      service: request('location', { operation: 'status' }),
      reply: { status: 'completed', location: [] },
      expectStatus: 'failed',
    },
    {
      name: 'location completed missing payload',
      service: request('location', { operation: 'status' }),
      reply: { status: 'completed' },
      expectStatus: 'failed',
    },
  ];
  for (const item of cases) {
    let observed;
    let calls = 0;
    const fixture = harness({ setup({ window }) {
      window.webkit = { messageHandlers: { gofastrServices: { async postMessage(message) {
        if (message.kind === 'capabilities') {
          return {
            'browser/v1': 'available',
            'calendar/v1': 'available',
            'location/v1': 'available',
            operations: {
              'browser/v1': ['open'],
              'calendar/v1': ['status', 'edit'],
              'location/v1': ['status', 'current'],
            },
          };
        }
        calls++;
        return item.reply;
      } } } };
    } });
    await fixture.adapter.negotiate();
    fixture.open(item.service, async result => { observed = plain(result); }, 'typed-' + item.name)
      .querySelector('[data-gfw-service-perform]').click();
    await flush();
    assert.equal(calls, 1, item.name);
    assert.equal(observed.status, item.expectStatus, item.name);
    if (item.expectStatus === 'failed') {
      assert.equal(observed.calendar, undefined, item.name);
      assert.equal(observed.location, undefined, item.name);
    }
  }
});

test('snapshot native operation gate only dispatches operations advertised by the native host', async () => {
  const nativePerforms = [];
  const snapshotMessages = [];
  const token = '01234567-89ab-cdef-0123-456789abcdef';
  const battery = { levelKnown: true, level: 92, state: 'discharging', powerSource: 'battery', powerSave: false };
  const fixture = harness({ setup({ window }) {
    window.top = window;
    window.__gofastrAndroidSnapshotDocument = token;
    window.webkit = { messageHandlers: { gofastrServices: { async postMessage(message) {
      if (message.kind === 'capabilities') {
        return {
          'network/v1': 'available',
          'deviceinfo/v1': 'available',
          operations: {
            'network/v1': ['status'],
            'deviceinfo/v1': ['info'],
          },
        };
      }
      nativePerforms.push(plain(message));
      return { status: 'completed', deviceInfo: { battery } };
    } } } };
    window.__gofastrAndroidSnapshots = {
      postMessage(raw) {
        const parsed = JSON.parse(raw);
        snapshotMessages.push(parsed);
        const [, id, op] = parsed;
        if (op === 'capabilities') {
          this.onmessage({ data: JSON.stringify({ id, result: { 'deviceinfo/v1': ['battery'] } }) });
          return;
        }
        if (op === 'battery') {
          this.onmessage({ data: JSON.stringify({ id, result: { status: 'completed', deviceInfo: { battery } } }) });
        }
      },
    };
  } });
  await fixture.adapter.negotiate();
  let observed;
  fixture.open(request('deviceInfo', { operation: 'battery' }), async result => { observed = plain(result); }, 'snap-gate-1')
    .querySelector('[data-gfw-service-perform]').click();
  await flush();
  assert.deepEqual(nativePerforms, [], 'native host must not be called for an unadvertised snapshot operation');
  assert.equal(snapshotMessages.some(([, , op, sid]) => op === 'battery' && sid === 'snap-gate-1'), true);
  assert.deepEqual(observed, { status: 'completed', deviceInfo: { battery } });
});

test('Android WebView negotiates expanded native operations and filters disallowed or empty capabilities', async () => {
  const full = harness({ setup({ window }) {
    window.top = window;
    window.__gofastrAndroidSnapshotDocument = 'android-expanded-doc';
    window.__gofastrAndroidSnapshots = {
      postMessage(wire) {
        const [, id, op] = JSON.parse(wire);
        assert.equal(op, 'capabilities');
        queueMicrotask(() => this.onmessage({ data: JSON.stringify({ id, result: {
          'network/v1': ['status', 'observe'],
          'deviceinfo/v1': ['info', 'battery', 'locale', 'thermal', 'observe-thermal'],
          'contacts/v1': ['single-phone', 'session'],
          'notifications/v1': ['status', 'schedule', 'cancel', 'repeat'],
          'clipboard/v1': ['read', 'write', 'read-image', 'write-image'],
          'sharing/v1': ['text', 'files'],
          'open-url/v1': ['open', 'extra'],
          'browser/v1': ['open', 'extra'],
          'app-settings/v1': ['open-app', 'extra'],
          'iap/v1': ['purchase'],
          'ar/v1': ['place'],
          'speech-recognition/v1': ['recognize'],
          'bluetooth-le/v1': ['scan'],
          'secure-storage/v1': ['get'],
        } }) }));
      },
    };
  } });
  const negotiated = plain(await full.adapter.negotiate());
  assert.deepEqual(negotiated.operations, {
    'network/v1': ['status'],
    'deviceinfo/v1': ['info', 'battery', 'locale', 'thermal'],
    'contacts/v1': ['single-phone'],
    'notifications/v1': ['status', 'schedule', 'cancel'],
    'clipboard/v1': ['read', 'write'],
    'sharing/v1': ['text'],
    'open-url/v1': ['open'],
    'browser/v1': ['open'],
    'app-settings/v1': ['open-app'],
  });
  for (const cap of Object.keys(negotiated.operations)) {
    assert.equal(negotiated.capabilities[cap], 'available', cap + ' should be available');
  }
  assert.equal(negotiated.capabilities['iap/v1'], 'unavailable');
  for (const disallowed of ['ar/v1', 'speech-recognition/v1', 'bluetooth-le/v1', 'secure-storage/v1']) {
    assert.equal(negotiated.capabilities[disallowed], undefined, disallowed + ' must not be advertised');
    assert.equal(negotiated.operations[disallowed], undefined, disallowed + ' operations must not be advertised');
  }

  const empty = harness({ setup({ window }) {
    window.top = window;
    window.__gofastrAndroidSnapshotDocument = 'android-empty-doc';
    window.__gofastrAndroidSnapshots = {
      postMessage(wire) {
        const [, id] = JSON.parse(wire);
        queueMicrotask(() => this.onmessage({ data: JSON.stringify({ id, result: {
          'clipboard/v1': [],
          'sharing/v1': [],
          'open-url/v1': [],
          'browser/v1': [],
          'app-settings/v1': [],
        } }) }));
      },
    };
  } });
  const emptyNegotiated = plain(await empty.adapter.negotiate());
  assert.deepEqual(emptyNegotiated.operations, {});
  for (const cap of ['clipboard/v1', 'sharing/v1', 'open-url/v1', 'browser/v1', 'app-settings/v1']) {
    assert.equal(emptyNegotiated.capabilities[cap], 'unavailable', cap + ' empty array should be unavailable');
  }
});

test('Android WebView dispatches locale, thermal, clipboard, share-text, open-url, browser, and app-settings once', async () => {
  const cases = [
    {
      name: 'locale',
      service: request('deviceInfo', { operation: 'locale' }),
      wireOp: 'locale',
      reply: { status: 'completed', deviceInfo: { locale: { languageTag: 'fr-CA', timeZone: 'America/New_York' } } },
    },
    {
      name: 'thermal',
      service: request('deviceInfo', { operation: 'thermal' }),
      wireOp: 'thermal',
      reply: { status: 'completed', deviceInfo: { thermal: { pressure: 'moderate' } } },
    },
    {
      name: 'clipboard read',
      service: request('clipboard', { operation: 'read' }),
      wireOp: 'clipboard-read',
      reply: { status: 'completed', clipboard: { text: 'copied note' } },
    },
    {
      name: 'clipboard write',
      service: request('clipboard', { operation: 'write', text: 'hello' }),
      wireOp: 'clipboard-write',
      reply: { status: 'completed', message: 'Copied to clipboard.' },
    },
    {
      name: 'clipboard legacy write',
      service: request('clipboard', { text: 'legacy hello' }),
      wireOp: 'clipboard-write',
      reply: { status: 'completed', message: 'Copied to clipboard.' },
    },
    {
      name: 'share text',
      service: request('share', { title: 'Note', text: 'Share body' }),
      wireOp: 'share-text',
      interactive: true,
      reply: { status: 'completed', message: 'Share sheet closed.' },
    },
    {
      name: 'open url',
      service: request('openURL', { url: 'https://example.com/docs' }),
      wireOp: 'open-url',
      reply: { status: 'completed', message: 'Link handed off to Android.' },
    },
    {
      name: 'browser open',
      service: request('browser', { url: 'https://example.com/read', dismissLabel: 'done' }),
      wireOp: 'browser-open',
      interactive: true,
      reply: { status: 'completed', message: 'Browser closed.' },
    },
    {
      name: 'app settings',
      service: request('appSettings', { operation: 'open-app' }),
      wireOp: 'app-settings-open',
      reply: { status: 'completed', appSettings: { handedOff: true } },
    },
  ];
  for (const item of cases) {
    const calls = [];
    let actionId;
    const fixture = await connected(async command => {
      if (command.kind === 'action') { actionId = command.requestId; return { response: {} }; }
      if (command.kind === 'complete' && command.requestId === actionId) {
        return { serviceId: 'go-' + item.wireOp, response: { service: item.service } };
      }
      return { response: {} };
    }, { setup({ window }) {
      window.top = window;
      window.__gofastrAndroidSnapshotDocument = 'android-doc';
      window.__gofastrAndroidSnapshots = {
        postMessage(wire) {
          const parsed = JSON.parse(wire);
          calls.push(parsed);
          if (parsed[2] === 'capabilities') {
            queueMicrotask(() => this.onmessage({ data: JSON.stringify({ id: parsed[1], result: {
              'deviceinfo/v1': ['info', 'battery', 'locale', 'thermal'],
              'clipboard/v1': ['read', 'write'],
              'sharing/v1': ['text'],
              'open-url/v1': ['open'],
              'browser/v1': ['open'],
              'app-settings/v1': ['open-app'],
            } }) }));
            return;
          }
          if (!item.interactive) {
            queueMicrotask(() => {
              this.onmessage({ data: JSON.stringify({ id: parsed[1], result: item.reply }) });
              this.onmessage({ data: JSON.stringify({ id: parsed[1], result: item.reply }) });
            });
          }
        },
      };
    } });
    const dialog = await fixture.launch();
    const button = dialog.querySelector('[data-gfw-service-perform]');
    button.click(); button.click(); await flush();
    assert.deepEqual(calls.slice(1), [['android-doc', 2, item.wireOp, 'go-' + item.wireOp]], item.name);
    if (item.interactive) {
      const channel = fixture.window.__gofastrAndroidSnapshots;
      channel.onmessage({ data: JSON.stringify({ id: 2, started: true }) });
      fixture.document.hidden = true;
      fixture.document.dispatchEvent({ type: 'visibilitychange' });
      await flush();
      assert.equal(fixture.tick(2000), false, item.name + ' interactive flow should outlast 2s timeout');
      fixture.document.hidden = false;
      fixture.document.dispatchEvent({ type: 'visibilitychange' });
      channel.onmessage({ data: JSON.stringify({ id: 2, result: item.reply }) });
      channel.onmessage({ data: JSON.stringify({ id: 2, result: item.reply }) });
      await flush();
    }
    const outcomes = fixture.commands.filter(command => command.kind === 'service-result');
    assert.equal(outcomes.length, 1, item.name + ' must settle once');
    assert.deepEqual(outcomes[0].serviceResult, item.reply, item.name);
  }
});

test('Android WebView refuses unadvertised operations, unsupported payloads, hidden calls, and retired interactive replies', async () => {
  const calls = [];
  const fixture = harness({ setup({ window }) {
    window.top = window;
    window.__gofastrAndroidSnapshotDocument = 'restricted-doc';
    window.__gofastrAndroidSnapshots = {
      postMessage(wire) {
        const parsed = JSON.parse(wire);
        calls.push(parsed);
        if (parsed[2] === 'capabilities') {
          queueMicrotask(() => this.onmessage({ data: JSON.stringify({ id: parsed[1], result: {
            'deviceinfo/v1': ['info', 'battery', 'locale'],
            'clipboard/v1': ['write'],
            'sharing/v1': [],
            'open-url/v1': [],
            'browser/v1': [],
            'app-settings/v1': [],
          } }) }));
        }
      },
    };
  } });
  await fixture.adapter.negotiate();
  const refused = [
    request('deviceInfo', { operation: 'thermal' }),
    request('clipboard', { operation: 'read' }),
    request('clipboard', { operation: 'read-image' }),
    request('clipboard', { operation: 'write-image', image: { mediaType: 'image/png', data: 'AA==' } }),
    request('share', { text: 'hello' }),
    request('share', { text: 'with file', files: [{ name: 'a.txt', mediaType: 'text/plain', data: 'YQ==' }] }),
    request('openURL', { url: 'https://example.com' }),
    request('browser', { url: 'https://example.com' }),
    request('appSettings', { operation: 'open-app' }),
    request('iap', { operation: 'entitlements' }),
  ];
  let seq = 0;
  for (const service of refused) {
    let observed;
    fixture.open(service, async outcome => { observed = plain(outcome); }, 'refused-' + ++seq)
      .querySelector('[data-gfw-service-perform]').click();
    await flush();
    assert.equal(observed.status, 'unsupported', 'service #' + seq);
  }
  assert.equal(calls.length, 1, 'refused/unadvertised operations must not message the Android host');

  // Hidden document cancels an advertised write without messaging the host.
  fixture.document.hidden = true;
  let hiddenOutcome;
  fixture.open(request('clipboard', { operation: 'write', text: 'hidden' }), async outcome => { hiddenOutcome = plain(outcome); }, 'hidden-write')
    .querySelector('[data-gfw-service-perform]').click();
  await flush();
  assert.equal(hiddenOutcome.status, 'cancelled');
  assert.equal(calls.length, 1);

  // Malformed clipboard / appSettings payloads are rejected as failed without leaking fields.
  const badReplies = [
    { name: 'clipboard read missing payload', service: request('clipboard', { operation: 'read' }), reply: { status: 'completed' } },
    { name: 'clipboard payload on write', service: request('clipboard', { operation: 'write', text: 'x' }), reply: { status: 'completed', clipboard: { text: 'x' } } },
    { name: 'clipboard payload on cancelled', service: request('clipboard', { operation: 'read' }), reply: { status: 'cancelled', clipboard: { text: 'leak' } } },
    { name: 'appSettings missing handoff', service: request('appSettings', { operation: 'open-app' }), reply: { status: 'completed' } },
    { name: 'appSettings false handoff', service: request('appSettings', { operation: 'open-app' }), reply: { status: 'completed', appSettings: { handedOff: false } } },
    { name: 'appSettings with permission', service: request('appSettings', { operation: 'open-app' }), reply: { status: 'completed', permission: 'authorized', appSettings: { handedOff: true } } },
    { name: 'appSettings payload on cancelled', service: request('appSettings', { operation: 'open-app' }), reply: { status: 'cancelled', appSettings: { handedOff: true } } },
  ];
  for (const item of badReplies) {
    let observed;
    const badHost = harness({ setup({ window }) {
      window.top = window;
      window.__gofastrAndroidSnapshotDocument = 'bad-reply-doc';
      window.__gofastrAndroidSnapshots = {
        postMessage(wire) {
          const [, id, op] = JSON.parse(wire);
          const result = op === 'capabilities'
            ? { 'clipboard/v1': ['read', 'write'], 'app-settings/v1': ['open-app'] }
            : item.reply;
          queueMicrotask(() => this.onmessage({ data: JSON.stringify({ id, result }) }));
        },
      };
    } });
    await badHost.adapter.negotiate();
    badHost.open(item.service, async outcome => { observed = plain(outcome); }, 'bad-' + item.name)
      .querySelector('[data-gfw-service-perform]').click();
    await flush();
    assert.equal(observed.status, 'failed', item.name);
    assert.equal(observed.clipboard, undefined, item.name);
    assert.equal(observed.appSettings, undefined, item.name);
  }

  // Retired interactive browser/share requests drop late replies on pagehide or document replacement.
  for (const [service, mode] of [
    [request('browser', { url: 'https://example.com' }), 'pagehide'],
    [request('share', { text: 'drop me' }), 'replaced'],
  ]) {
    let settled = 0;
    const live = harness({ setup({ window }) {
      window.top = window;
      window.__gofastrAndroidSnapshotDocument = 'live-doc';
      window.__gofastrAndroidSnapshots = {
        postMessage(wire) {
          const [, id, op] = JSON.parse(wire);
          if (op === 'capabilities') {
            queueMicrotask(() => this.onmessage({ data: JSON.stringify({ id, result: { 'browser/v1': ['open'], 'sharing/v1': ['text'] } }) }));
          }
        },
      };
    } });
    await live.adapter.negotiate();
    live.open(service, async () => { settled++; }, 'retire-' + mode)
      .querySelector('[data-gfw-service-perform]').click();
    await flush();
    const channel = live.window.__gofastrAndroidSnapshots;
    channel.onmessage({ data: JSON.stringify({ id: 2, started: true }) });
    if (mode === 'pagehide') live.window.dispatchEvent({ type: 'pagehide' });
    else live.window.__gofastrAndroidSnapshotDocument = 'next-doc';
    channel.onmessage({ data: JSON.stringify({ id: 2, result: { status: 'completed' } }) });
    await flush();
    assert.equal(settled, 0, mode + ' must discard late interactive reply');
  }
});

test('Android WebView cancels or drops openURL, appSettings, and share when hidden or retired while supported() is pending', async () => {
  const cases = [
    { name: 'openURL', service: request('openURL', { url: 'https://example.com' }) },
    { name: 'appSettings', service: request('appSettings', { operation: 'open-app' }) },
    { name: 'share', service: request('share', { text: 'hello' }) },
  ];
  for (const item of cases) {
    for (const mode of ['hidden', 'retired']) {
      const hostOps = [];
      let resolveCaps;
      let settled;
      const fixture = harness({ setup({ window }) {
        window.top = window;
        window.__gofastrAndroidSnapshotDocument = 'pending-cap-doc';
        window.__gofastrAndroidSnapshots = {
          postMessage(wire) {
            const [, id, op] = JSON.parse(wire);
            hostOps.push(op);
            if (op === 'capabilities') {
              resolveCaps = () => this.onmessage({ data: JSON.stringify({ id, result: {
                'open-url/v1': ['open'],
                'app-settings/v1': ['open-app'],
                'sharing/v1': ['text'],
              } }) });
            }
          },
        };
      } });
      const root = fixture.open(item.service, async outcome => { settled = plain(outcome); }, `pending-${item.name}-${mode}`);
      root.querySelector('[data-gfw-service-perform]').click();
      assert.equal(typeof resolveCaps, 'function', `${item.name} ${mode}: capabilities requested`);
      if (mode === 'hidden') fixture.document.hidden = true;
      else { fixture.root.remove(); fixture.mutate(); }
      resolveCaps();
      await flush();
      assert.deepEqual(hostOps, ['capabilities'], `${item.name} ${mode}: must not message Android host after ${mode}`);
      if (mode === 'hidden') {
        assert.equal(settled?.status, 'cancelled', `${item.name} hidden: expected cancelled settlement`);
      } else {
        assert.equal(settled, undefined, `${item.name} retired: retired screen must not settle`);
      }
    }
  }
});
