const assert = require('node:assert/strict');
const { test } = require('node:test');
const { harness, connected, flush, plain } = require('./test-dom.cjs');

const capability = 'scanner/v1';
const selector = '[data-gfw-scan-input]';
const liveStart = '[data-gfw-scan-start]';
const livePreview = '[data-gfw-scan-preview]';
const liveClick = dialog => dialog.querySelector(liveStart).dispatchEvent({ type: 'click', isTrusted: true });
const request = (scan = {}) => ({ id: 'scan', scan: { title: 'Scan selected image', ...scan } });
const pngSelection = (width, height) => {
  const header = Buffer.alloc(33);
  Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]).copy(header);
  header.writeUInt32BE(13, 8);
  header.write('IHDR', 12);
  header.writeUInt32BE(width, 16);
  header.writeUInt32BE(height, 20);
  return new File([header], 'local.png', { type: 'image/png' });
};
const jpegSelection = (width, height) => {
  const header = Buffer.from([0xff, 0xd8, 0xff, 0xc0, 0, 8, 8, 0, 0, 0, 0, 1, 0xff, 0xda, 0, 2, 0]);
  header.writeUInt16BE(height, 7);
  header.writeUInt16BE(width, 9);
  return new File([header], 'local.jpg', { type: 'image/jpeg' });
};
const image = pngSelection(40, 40);
const deferred = () => {
  let resolve;
  const promise = new Promise(done => { resolve = done; });
  return { promise, resolve };
};
const provider = ({ document, window }) => {
  const original = document.createElement;
  document.createElement = tag => {
    const element = original(tag);
    if (tag === 'input') {
      element.files = { length: 0, item: () => null };
      element.oncancel = null;
    }
    return element;
  };
  const calls = { discovery: 0, create: [], detect: [] };
  window.ImageBitmap = class {
    constructor(width = 40, height = 40) { Object.assign(this, { width, height, closes: 0 }); }
    close() { this.closes++; }
  };
  calls.bitmap = new window.ImageBitmap();
  calls.formats = ['qr_code', 'data_matrix', 'itf'];
  calls.codes = [{ format: 'qr_code', rawValue: 'fixture' }];
  window.BarcodeDetector = class {
    static async getSupportedFormats() { calls.discovery++; return calls.formats; }
    constructor({ formats }) { this.formats = [...formats]; }
    async detect(bitmap) { calls.detect.push({ bitmap, formats: this.formats }); return calls.codes; }
  };
  window.createImageBitmap = async file => { calls.create.push(file); return calls.bitmap; };
  return calls;
};
const camera = ({ document, context }, calls) => {
  const create = document.createElement;
  document.createElement = tag => {
    const element = create(tag);
    if (tag === 'video') Object.assign(element, {
      srcObject: null, HAVE_CURRENT_DATA: 2, readyState: 2, videoWidth: 1280, videoHeight: 720,
      play: async () => {},
    });
    return element;
  };
  const track = () => ({ readyState: 'live', stops: 0, stop() { this.stops++; this.readyState = 'ended'; } });
  calls.tracks = [track(), track()];
  calls.stream = { getTracks: () => calls.tracks, getVideoTracks: () => calls.tracks };
  calls.grant = async () => calls.stream;
  calls.camera = [];
  context.navigator.mediaDevices = {
    getUserMedia: constraints => { calls.camera.push(plain(constraints)); return calls.grant(); },
    enumerateDevices: () => assert.fail('Scanner discovery enumerated devices'),
  };
  context.navigator.permissions = { query: () => assert.fail('Scanner discovery queried permission') };
};
const fixtureWith = (configure = () => {}) => {
  let calls;
  const fixture = harness({ setup(value) { calls = provider(value); configure(value, calls); } });
  const outcomes = [];
  return { ...fixture, calls, outcomes, async openScan(scan) {
    const dialog = fixture.open(request(scan), async result => outcomes.push(plain(result)), 'image-' + (outcomes.length + 1));
    await flush();
    return dialog;
  } };
};
const select = (input, files = [image], isTrusted = true) => {
  input.files = { length: files.length, item: index => files[index] };
  input.dispatchEvent({ type: 'change', isTrusted });
};

test('image discovery requires a secure context, picker and bitmap APIs, and a supported detector shape', async () => {
  const missing = [
    ({ window }) => { window.isSecureContext = false; },
    ({ window }) => { delete window.BarcodeDetector; },
    ({ window }) => { delete window.BarcodeDetector.getSupportedFormats; },
    ({ window }) => { delete window.BarcodeDetector.prototype.detect; },
    ({ window }) => { delete window.createImageBitmap; },
    ({ window }) => { delete window.ImageBitmap.prototype.close; },
    ({ context }) => { delete context.TextEncoder; },
    ({ document }) => {
      const create = document.createElement;
      document.createElement = tag => { const node = create(tag); delete node.oncancel; return node; };
    },
    ({ document }) => {
      const create = document.createElement;
      document.createElement = tag => { const node = create(tag); delete node.files; return node; };
    },
    (_, calls) => { calls.formats = { formats: ['qr_code'] }; },
    (_, calls) => { calls.formats = ['unknown', 'codabar', {}, null]; },
    ({ window }) => { window.BarcodeDetector.getSupportedFormats = async () => { throw new Error('unavailable'); }; },
  ];
  for (const configure of missing) {
    const fixture = fixtureWith(configure);
    const facts = await fixture.adapter.negotiate();
    assert.equal(facts.capabilities[capability], 'unavailable', configure.toString());
    assert.equal(facts.operations[capability], undefined);
    const dialog = await fixture.openScan();
    assert.equal(dialog.querySelector(selector), null);
    dialog.querySelector('[data-gfw-service-perform]').click();
    await flush();
    assert.equal(fixture.outcomes[0].status, 'unsupported');
    assert.equal(fixture.calls.create.length, 0);
  }
  const stalled = fixtureWith(({ window }) => { window.BarcodeDetector.getSupportedFormats = () => deferred().promise; });
  const facts = stalled.adapter.negotiate();
  assert.equal(stalled.tick(2000), true);
  assert.equal((await facts).capabilities[capability], 'unavailable');
});

test('a WebView without camera APIs offers image scanning and intersects requested formats', async () => {
  const fixture = fixtureWith(({ window }, calls) => {
    calls.formats = ['qr_code', 'qr_code', 'data_matrix', 'unknown'];
    calls.codes = [{ format: 'data_matrix', rawValue: 'ignored' }, { format: 'qr_code', rawValue: 'selected' }];
    window.__gofastrDeviceServices = {
      async capabilities() { return { [capability]: 'unavailable' }; },
      async perform() { assert.fail('Scan should use the browser API'); },
    };
  });
  const facts = await fixture.adapter.negotiate();
  assert.equal(facts.capabilities[capability], 'available');
  assert.deepEqual(plain(facts.operations), { [capability]: ['image'] });
  for (const scan of [{ mode: 'live' }, { mode: 'photo' }, { symbologies: ['pdf417'] }]) {
    const dialog = await fixture.openScan(scan);
    assert.equal(dialog.querySelector(selector), null);
    dialog.querySelector('[data-gfw-service-perform]').click();
    await flush();
    assert.equal(fixture.outcomes.at(-1).status, 'unsupported');
  }
  const dialog = await fixture.openScan({ symbologies: ['qr', 'pdf417'] });
  const input = dialog.querySelector(selector);
  assert.equal(input.getAttribute('accept'), 'image/png,image/jpeg');
  assert.equal(input.hasAttribute('capture'), false);
  assert.equal(input.hasAttribute('multiple'), false);
  select(input, [image], false);
  assert.equal(fixture.calls.create.length, 0);
  assert.equal(fixture.calls.discovery, 1);
  select(input);
  select(input);
  await flush();
  assert.deepEqual(fixture.calls.create, [image]);
  assert.deepEqual(plain(fixture.calls.detect.map(call => call.formats)), [['qr_code']]);
  assert.deepEqual(fixture.outcomes.at(-1), { status: 'completed', scan: { value: 'selected', symbology: 'qr' } });
  assert.equal(fixture.calls.bitmap.closes, 1);
  assert.equal(fixture.timers.size, 0);
});

test('live discovery checks secure camera, preview, policy and detector support without opening the camera', async () => {
  for (const [configure, modes] of [
    [() => {}, ['image', 'live']],
    [({ window }) => { delete window.createImageBitmap; }, ['live']],
    [({ window }) => { window.isSecureContext = false; }, undefined],
    [({ window }) => { delete window.BarcodeDetector; }, undefined],
    [(_, calls) => { calls.formats = ['unknown']; }, undefined],
    [({ context }) => { delete context.navigator.mediaDevices.getUserMedia; }, ['image']],
    [({ document }) => { document.featurePolicy = { allowsFeature: () => false }; }, ['image']],
    [({ document }) => { document.permissionsPolicy = { allowsFeature: name => name !== 'camera' }; }, ['image']],
    [({ document }) => {
      const create = document.createElement;
      document.createElement = tag => { const element = create(tag); delete element.srcObject; return element; };
    }, ['image']],
  ]) {
    const fixture = fixtureWith((value, calls) => { camera(value, calls); configure(value, calls); });
    const facts = await fixture.adapter.negotiate();
    assert.equal(facts.capabilities[capability], modes ? 'available' : 'unavailable');
    assert.deepEqual(plain(facts.operations)[capability], modes);
    const dialog = await fixture.openScan();
    assert.equal(!!dialog.querySelector(selector), !!modes?.includes('image'));
    assert.equal(!!dialog.querySelector(liveStart), !!modes && !modes.includes('image'));
    assert.deepEqual(fixture.calls.camera, []);
    dialog.querySelector('[data-gfw-service-cancel]').click();
    await flush();
  }
});

test('live scan rejects unmatched formats before opening the camera and never switches an explicit mode', async () => {
  const fixture = fixtureWith(camera);
  for (const scan of [{ mode: 'live', symbologies: ['pdf417'] }, { mode: 'photo' }]) {
    const dialog = await fixture.openScan(scan);
    assert.equal(dialog.querySelector(liveStart), null);
    assert.equal(dialog.querySelector(selector), null);
    dialog.querySelector('[data-gfw-service-perform]').click();
    await flush();
    assert.equal(fixture.outcomes.at(-1).status, 'unsupported');
  }
  assert.deepEqual(fixture.calls.camera, []);
});

test('a live scan uses one local ready frame at a time and releases tracks before the typed result', async () => {
  const pending = deferred();
  const fixture = fixtureWith((value, calls) => { camera(value, calls); calls.codes = pending.promise; });
  const dialog = await fixture.openScan({ mode: 'live', symbologies: ['qr', 'pdf417'] });
  const start = dialog.querySelector(liveStart);
  const video = dialog.querySelector(livePreview);
  start.click();
  assert.equal(fixture.calls.camera.length, 0);
  assert.equal(video.hidden, true);
  assert.equal(video.srcObject, null);
  video.readyState = 1;
  liveClick(dialog);
  liveClick(dialog);
  await flush();
  assert.equal(fixture.calls.camera.length, 1);
  assert.equal(fixture.calls.camera[0].audio, false);
  assert.equal(fixture.calls.camera[0].video.facingMode.ideal, 'environment');
  assert.equal(video.muted, true);
  assert.equal(video.hasAttribute('playsinline'), true);
  assert.equal(video.srcObject, fixture.calls.stream);
  assert.equal(video.hidden, false);
  assert.equal(fixture.document.activeElement, dialog.querySelector('[data-gfw-service-cancel]'));
  assert.equal(fixture.calls.detect.length, 0);
  video.readyState = 2;
  assert.equal(fixture.tick(100), true);
  assert.equal(fixture.calls.detect.length, 1);
  assert.equal(fixture.tick(100), false);
  pending.resolve([{ format: 'data_matrix', rawValue: 'ignored' }]);
  await flush();
  assert.deepEqual(fixture.outcomes, []);
  fixture.calls.codes = [{ format: 'qr_code', rawValue: 'first' }, { format: 'qr_code', rawValue: 'second' }];
  assert.equal(fixture.tick(100), true);
  await flush();
  assert.deepEqual(plain(fixture.calls.detect.map(call => call.formats)), [['qr_code'], ['qr_code']]);
  assert.ok(fixture.calls.detect.every(call => call.bitmap === video));
  assert.deepEqual(fixture.outcomes, [{ status: 'completed', scan: { value: 'first', symbology: 'qr' } }]);
  assert.deepEqual(fixture.calls.create, []);
  assert.equal(video.srcObject, null);
  assert.equal(video.isConnected, false);
  assert.equal(fixture.timers.size, 0);
  for (const track of fixture.calls.tracks) {
    assert.equal(track.stops, 1);
    assert.equal(track.onended, null);
    assert.equal(track.onmute, null);
  }
});

test('live camera denial, missing hardware and setup failures have distinct outcomes', async () => {
  for (const [name, status] of [['NotAllowedError', 'denied'], ['NotFoundError', 'unsupported'], ['NotReadableError', 'failed']]) {
    const fixture = fixtureWith((value, calls) => {
      camera(value, calls);
      calls.grant = async () => { throw Object.assign(new Error('private browser details'), { name }); };
    });
    liveClick(await fixture.openScan({ mode: 'live' }));
    await flush();
    assert.equal(fixture.outcomes[0]?.status, status);
    assert.equal(fixture.outcomes[0]?.permission, status === 'denied' ? 'camera' : undefined);
    assert.equal(fixture.outcomes[0]?.scan, undefined);
    assert.doesNotMatch(fixture.outcomes[0].message, /private/);
    assert.equal(fixture.calls.detect.length, 0);
    assert.equal(fixture.timers.size, 0);
  }
  for (const [prepare, detected] of [
    [video => { video.play = async () => { throw new Error('playback failed'); }; }, false],
    [video => { video.videoWidth = 4097; }, false],
    [(_, calls) => { calls.codes = {}; }, true],
  ]) {
    const fixture = fixtureWith(camera);
    const dialog = await fixture.openScan({ mode: 'live' });
    prepare(dialog.querySelector(livePreview), fixture.calls);
    liveClick(dialog);
    await flush();
    assert.equal(fixture.outcomes[0]?.status, 'failed');
    assert.equal(fixture.calls.detect.length, Number(detected));
    assert.ok(fixture.calls.tracks.every(track => track.stops === 1));
    assert.equal(fixture.timers.size, 0);
  }
});

test('late camera grants are stopped after cancellation or timeout, including after a later dialog opens', async () => {
  for (const [interrupt, status] of [
    [(_, dialog) => dialog.querySelector('[data-gfw-service-cancel]').click(), 'cancelled'],
    [fixture => assert.equal(fixture.tick(30000), true), 'failed'],
  ]) {
    const pending = deferred();
    const fixture = fixtureWith((value, calls) => { camera(value, calls); calls.grant = () => pending.promise; });
    const dialog = await fixture.openScan({ mode: 'live' });
    liveClick(dialog);
    interrupt(fixture, dialog);
    await flush();
    const next = await fixture.openScan({ mode: 'live' });
    pending.resolve(fixture.calls.stream);
    await flush();
    assert.equal(next.isConnected, true);
    assert.equal(next.querySelector(livePreview).srcObject, null);
    assert.ok(fixture.calls.tracks.every(track => track.stops === 1));
    assert.equal(fixture.calls.detect.length, 0);
    assert.deepEqual(fixture.outcomes.map(outcome => outcome.status), [status]);
    assert.equal(fixture.timers.size, 0);
  }
});

test('losing a live scan releases the preview immediately and discards in-flight detections', async () => {
  for (const [interrupt, status] of [
    [(_, dialog) => dialog.querySelector('[data-gfw-service-cancel]').click(), 'cancelled'],
    [(_, dialog) => dialog.dispatchEvent({ type: 'keydown', key: 'Escape' }), 'cancelled'],
    [fixture => { fixture.document.hidden = true; fixture.document.dispatchEvent({ type: 'visibilitychange' }); }, 'cancelled'],
    [fixture => fixture.window.dispatchEvent({ type: 'pagehide' }), 'cancelled'],
    [(fixture, dialog) => { dialog.remove(); fixture.mutate(); }, 'cancelled'],
    [fixture => fixture.calls.tracks[0].onended(), 'cancelled'],
    [fixture => fixture.calls.tracks[0].onmute(), 'cancelled'],
    [fixture => { fixture.root.remove(); fixture.mutate(); }, undefined],
    [fixture => assert.equal(fixture.tick(30000), true), 'failed'],
  ]) {
    const pending = deferred();
    const fixture = fixtureWith((value, calls) => { camera(value, calls); calls.codes = pending.promise; });
    const dialog = await fixture.openScan({ mode: 'live' });
    const video = dialog.querySelector(livePreview);
    liveClick(dialog);
    await flush();
    assert.equal(fixture.calls.detect.length, 1);
    interrupt(fixture, dialog);
    assert.ok(fixture.calls.tracks.every(track => track.stops === 1));
    assert.equal(video.srcObject, null);
    pending.resolve([{ format: 'qr_code', rawValue: 'stale' }]);
    await flush();
    assert.deepEqual(fixture.outcomes.map(outcome => outcome.status), status ? [status] : []);
    assert.equal(fixture.outcomes[0]?.scan, undefined);
    assert.equal(fixture.timers.size, 0);
    assert.equal(fixture.window.__gofastr_foreground.has(), false);
  }
});

test('a live scan stops the camera when its preview leaves the dialog or the dialog closes', async () => {
  for (const [name, interrupt, settle] of [
    ['preview removed from an open dialog', (fixture, dialog) => {
      dialog.querySelector(livePreview).remove();
      fixture.mutate();
      assert.equal(dialog.open, true);
    }],
    ['dialog closed by page script', (_, dialog) => {
      dialog.close();
      dialog.dispatchEvent({ type: 'close' });
    }],
    // A close event is delivered as a later task; detection that resolves first must not settle a result.
    ['dialog closed before its close event', (_, dialog) => dialog.close(), true],
  ]) {
    const pending = deferred();
    const fixture = fixtureWith((value, calls) => { camera(value, calls); calls.codes = pending.promise; });
    const dialog = await fixture.openScan({ mode: 'live' });
    const video = dialog.querySelector(livePreview);
    liveClick(dialog);
    await flush();
    assert.equal(fixture.calls.detect.length, 1, name);
    interrupt(fixture, dialog);
    pending.resolve([{ format: 'qr_code', rawValue: 'stale' }]);
    if (settle) await flush();
    assert.ok(fixture.calls.tracks.every(track => track.stops === 1), name);
    assert.equal(video.srcObject, null, name);
    await flush();
    assert.deepEqual(fixture.outcomes.map(outcome => outcome.status), ['cancelled'], name);
    assert.equal(fixture.outcomes[0].scan, undefined, name);
    assert.equal(fixture.calls.detect.length, 1, name);
    assert.equal(fixture.timers.size, 0, name);
    assert.equal(fixture.window.__gofastr_foreground.has(), false, name);
  }
});

test('barcode values use shared symbology names and byte limits', async () => {
  const fixture = fixtureWith((_, calls) => {
    calls.formats.push('upc_a');
    calls.codes = [
      null, { format: 'qr_code', rawValue: '\uD800' }, { format: 'qr_code', rawValue: 'é'.repeat(2049) },
      { format: 'itf', rawValue: '123456' }, { format: 'upc_a', rawValue: '036000291452' },
    ];
  });
  select((await fixture.openScan({ mode: 'image' })).querySelector(selector));
  await flush();
  assert.deepEqual(fixture.outcomes, [{ status: 'completed', scan: { value: '0036000291452', symbology: 'ean13' } }]);
  fixture.calls.bitmap = new fixture.window.ImageBitmap();
  fixture.calls.codes = [{ format: 'data_matrix', rawValue: '😀\n' + 'x'.repeat(4091) }];
  select((await fixture.openScan()).querySelector(selector));
  await flush();
  assert.deepEqual(fixture.outcomes.at(-1), { status: 'completed', scan: { value: fixture.calls.codes[0].rawValue, symbology: 'datamatrix' } });
});

test('picker cancellation is distinct from an image with no code or an invalid provider result', async () => {
  const fixture = fixtureWith();
  for (const cancel of [input => input.dispatchEvent({ type: 'cancel', isTrusted: true }), input => select(input, [])]) {
    cancel((await fixture.openScan()).querySelector(selector));
    await flush();
    assert.deepEqual(fixture.outcomes.at(-1), { status: 'cancelled', message: 'Scan cancelled.' });
    assert.equal(fixture.calls.create.length, 0);
  }
  for (const [codes, message] of [
    [[], 'No supported code was found in the image.'],
    [{ codes: [] }, 'The image could not be scanned.'],
  ]) {
    fixture.calls.codes = codes;
    fixture.calls.bitmap = new fixture.window.ImageBitmap();
    select((await fixture.openScan()).querySelector(selector));
    await flush();
    assert.deepEqual(fixture.outcomes.at(-1), { status: 'failed', message });
    assert.equal(fixture.calls.bitmap.closes, 1);
  }
});

test('file byte and bitmap dimension limits stop work before detection', async () => {
  const fixture = fixtureWith();
  for (const files of [[{ size: 16 * 1024 * 1024 + 1 }], [new File([], 'empty.png')], [image, image]]) {
    select((await fixture.openScan()).querySelector(selector), files);
    await flush();
    assert.equal(fixture.outcomes.at(-1).status, 'failed');
  }
  assert.equal(fixture.calls.create.length, 0);
  for (const [width, height] of [[4097, 1], [4096, 4096], [0, 40]]) {
    fixture.calls.bitmap = new fixture.window.ImageBitmap(width, height);
    select((await fixture.openScan()).querySelector(selector));
    await flush();
    assert.equal(fixture.outcomes.at(-1).status, 'failed');
    assert.equal(fixture.calls.bitmap.closes, 1);
  }
  assert.equal(fixture.calls.detect.length, 0);
});

test('declared JPEG and PNG pixel limits are checked before bitmap decoding', async () => {
  const fixture = fixtureWith();
  for (const file of [pngSelection(4097, 1), pngSelection(4096, 4096), jpegSelection(1, 4097),
    jpegSelection(4096, 4096), new File([Uint8Array.of(1)], 'invalid.png', { type: 'image/png' })]) {
    select((await fixture.openScan()).querySelector(selector), [file]);
    await flush();
    assert.equal(fixture.outcomes.at(-1).status, 'failed');
  }
  assert.equal(fixture.calls.create.length, 0);
  assert.equal(fixture.calls.detect.length, 0);
  const jpeg = jpegSelection(40, 40);
  select((await fixture.openScan()).querySelector(selector), [jpeg]);
  await flush();
  assert.deepEqual(fixture.calls.create, [jpeg]);
  assert.equal(fixture.outcomes.at(-1).status, 'completed');
});

test('a picker may return before the document becomes visible again', async () => {
  const fixture = fixtureWith();
  const dialog = await fixture.openScan();
  fixture.document.hidden = true;
  fixture.document.dispatchEvent({ type: 'visibilitychange' });
  select(dialog.querySelector(selector));
  assert.equal(fixture.calls.create.length, 0);
  assert.deepEqual(fixture.outcomes, []);
  fixture.document.hidden = false;
  fixture.document.dispatchEvent({ type: 'visibilitychange' });
  await flush();
  assert.equal(fixture.outcomes[0].status, 'completed');
});

test('cancel, backgrounding, pagehide, root retirement and timeout discard late scanner work', async () => {
  for (const [interrupt, expected, duringDecode] of [
    [(_, dialog) => dialog.querySelector('[data-gfw-service-cancel]').click(), 'cancelled', false],
    [fixture => { fixture.document.hidden = true; fixture.document.dispatchEvent({ type: 'visibilitychange' }); }, 'cancelled', true],
    [fixture => fixture.window.dispatchEvent({ type: 'pagehide' }), 'cancelled', true],
    [fixture => { fixture.root.remove(); fixture.mutate(); }, undefined, false],
    [fixture => assert.equal(fixture.tick(10000), true), 'failed', true],
  ]) {
    const pending = deferred();
    const fixture = fixtureWith(({ window }, calls) => {
      if (duringDecode) calls.codes = pending.promise;
      else window.createImageBitmap = () => pending.promise;
    });
    const dialog = await fixture.openScan();
    select(dialog.querySelector(selector));
    await flush();
    interrupt(fixture, dialog);
    await flush();
    assert.equal(fixture.calls.bitmap.closes, duringDecode ? 1 : 0);
    assert.equal(fixture.outcomes[0]?.status, expected);
    pending.resolve(duringDecode ? [{ format: 'qr_code', rawValue: 'late' }] : fixture.calls.bitmap);
    await flush();
    assert.equal(fixture.calls.bitmap.closes, 1);
    assert.equal(fixture.outcomes.length, expected ? 1 : 0);
    assert.equal(fixture.outcomes[0]?.scan, undefined);
    assert.equal(fixture.document.querySelector(selector), null);
    assert.equal(fixture.timers.size, 0);
  }
});

test('the renderer settles only the decoded value and symbology on the issued Go continuation', async () => {
  let actionId, calls;
  const fixture = await connected(async command => {
    if (command.kind === 'action') actionId = command.requestId;
    if (command.kind === 'complete' && command.requestId === actionId) {
      return { serviceId: 'issued-id', response: { service: request({ mode: 'image' }) } };
    }
    return { response: {} };
  }, { setup(value) { calls = provider(value); } });
  assert.equal(fixture.commands[0].hello.capabilities[capability], 'available');
  assert.deepEqual(fixture.commands[0].hello.operations, { [capability]: ['image'] });
  const dialog = await fixture.launch();
  assert.equal(calls.create.length, 0);
  select(dialog.querySelector(selector));
  await flush();
  assert.equal(fixture.commands.at(-1).kind, 'complete');
  const outcome = fixture.commands.filter(command => command.kind === 'service-result');
  assert.equal(outcome.length, 1);
  assert.equal(outcome[0].serviceId, 'issued-id');
  assert.deepEqual(outcome[0].serviceResult, { status: 'completed', scan: { value: 'fixture', symbology: 'qr' } });
});
