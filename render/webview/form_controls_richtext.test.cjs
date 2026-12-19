const assert = require('node:assert/strict');
const { test } = require('node:test');
const components = require('./components.js');
const { connected, harness, flush, plain } = require('./test-dom.cjs');

test('webview hello advertises form controls, progress, and rich-text and falls back on legacy protocol rejection', async () => {
  const modern = await connected(async () => ({}));
  const caps = modern.commands[0].hello.capabilities;
  for (const name of ['number-field/v1', 'secure-text-field/v1', 'slider/v1', 'progress/v1', 'rich-text/v1']) {
    assert.equal(caps[name], 'available', `missing ${name}`);
  }
  modern.depart();

  const legacyFixture = harness();
  const { root, document, window } = legacyFixture;
  const form = document.createElement('form'); form.setAttribute('data-gfw-form', '');
  const status = document.createElement('p'); status.setAttribute('data-gfw-status', '');
  root.append(form, status);
  root.dataset.gfwConfig = JSON.stringify({ root: '/items', route: '/items', routes: [{ path: '/items', actions: [] }] });
  const hellos = [];
  window.__gofastr_transport = async (_, transport) => {
    const command = JSON.parse(transport.body);
    if (command.kind === 'hello') {
      hellos.push(command.hello.capabilities);
      if (hellos.length === 1) {
        return { ok: true, json: async () => ({ version: 1, error: { code: 'protocol', message: 'nativeui: invalid capability "number-field/v1"' } }) };
      }
      return { ok: true, json: async () => ({ version: 1, connection: 'legacy-conn', contract: { capabilities: command.hello.capabilities } }) };
    }
    if (command.kind === 'open') {
      return { ok: true, json: async () => ({ version: 1, instance: 'inst-legacy', screen: {} }) };
    }
    return { ok: true, json: async () => ({ version: 1 }) };
  };
  legacyFixture.load('webview.js');
  await flush();
  assert.equal(hellos.length, 2);
  assert.equal(hellos[0]['number-field/v1'], 'available');
  for (const name of ['number-field/v1', 'secure-text-field/v1', 'slider/v1', 'progress/v1', 'rich-text/v1']) {
    assert.equal(Object.hasOwn(hellos[1], name), false);
  }
  assert.equal(root.dataset.gfwInstance, 'inst-legacy');
  root.remove();
  legacyFixture.mutate();
});

test('number field selects inputmode for integer vs decimal, preserves partial edits, respects disabled, and shows validation errors', async () => {
  assert.equal(components.numberInputMode({ min: 0, max: 0 }), 'numeric');
  assert.equal(components.numberInputMode({ min: 0, max: 10, step: 1 }), 'numeric');
  assert.equal(components.numberInputMode({ min: -10.5, max: 10.5 }), 'decimal');
  assert.equal(components.numberInputMode({ min: -1, max: 1 }), 'decimal');
  assert.equal(components.numberInputMode({ min: 1, max: 10 }), 'decimal');

  let actionPayload = null;
  const fixture = await connected(async command => {
    if (command.kind === 'action') {
      actionPayload = command.values;
      return {
        error: { code: 'validation', message: 'Check the submitted controls and records.', fields: { offset: 'Enter a decimal number such as -1.5.' } },
      };
    }
    return {};
  }, {
    config: { routes: [{ path: '/items', actions: ['save'] }] },
    openScreen: { form: { fields: [] } },
    beforeRuntime(f) {
      f.form.replaceChildren();
      const wrap = f.document.createElement('div');
      wrap.className = 'gfw-field';
      wrap.setAttribute('data-gfw-kind', 'number');
      const num = f.document.createElement('input');
      num.setAttribute('id', 'gfw-field-0');
      num.setAttribute('type', 'text');
      num.setAttribute('inputmode', 'decimal');
      num.setAttribute('data-gfw-field', 'offset');
      num.value = num.defaultValue = '0.50';
      const err = f.document.createElement('p');
      err.setAttribute('id', 'gfw-field-0-error');
      err.setAttribute('data-gfw-field-error', 'offset');
      wrap.append(num, err);

      const ref = f.document.createElement('input');
      ref.setAttribute('type', 'text');
      ref.setAttribute('inputmode', 'numeric');
      ref.setAttribute('data-gfw-field', 'reference');
      ref.setAttribute('disabled', '');
      ref.value = ref.defaultValue = '0';

      f.form.append(wrap, ref);
      f.num = num;
      f.ref = ref;
      f.numError = err;
      f.opener.value = 'save';
    },
  });

  fixture.num.focus();
  fixture.num.value = '-1.';
  fixture.document.dispatchEvent({ type: 'input', target: fixture.num });
  fixture.ref.value = '99';
  fixture.document.dispatchEvent({ type: 'input', target: fixture.ref });
  components.setField(fixture.ref, '42');
  assert.equal(fixture.ref.value, '99'); // disabled setField did not mutate

  fixture.document.dispatchEvent({ type: 'submit', target: fixture.form, submitter: fixture.opener });
  await flush();
  assert.equal(actionPayload.offset, '-1.');
  assert.equal(fixture.num.value, '-1.');
  assert.equal(fixture.num.getAttribute('aria-invalid'), 'true');
  assert.equal(fixture.num.getAttribute('aria-describedby'), 'gfw-field-0-error');
  assert.equal(fixture.numError.textContent, 'Enter a decimal number such as -1.5.');
  assert.equal(fixture.document.activeElement, fixture.num);
  fixture.depart();
});

test('secure text field masks by default, toggles accessibly, remasks on hide/leave, stays volatile, and clears on action success', async () => {
  const storage = new Map();
  let lastAction = null;
  let shouldFailValidation = true;
  const fixture = await connected(async command => {
    if (command.kind === 'action') {
      lastAction = command;
      if (shouldFailValidation) {
        return { error: { code: 'validation', message: 'Check the sample text.', fields: { sample: 'Type blue kite.' } } };
      }
      return { response: { announcement: 'Sample received.' } };
    }
    if (command.kind === 'complete') {
      return { response: { announcement: 'Sample received.' }, editor: { baseline: { note: '' }, values: { note: 'kept note' }, dirty: true, canLeave: false } };
    }
    if (command.kind === 'checkpoint') {
      return { editor: { baseline: { note: '' }, values: command.values, dirty: true, draftStored: true, canLeave: false } };
    }
    if (command.kind === 'leave') {
      return { editor: { baseline: { note: '' }, values: command.values, dirty: false, canLeave: true } };
    }
    return {};
  }, {
    config: {
      routes: [{ path: '/items', actions: ['submit'] }, { path: '/other', actions: [] }],
      draft: { key: 'secure-draft', changed: 'Draft saved.', message: 'Keep?', discard: 'Discard' },
    },
    openScreen: { form: { fields: [] } },
    openReply: { editor: { baseline: { note: '' }, values: { note: 'restored note', sample: 'tampered-secret' }, restored: true, dirty: true } },
    setup(f) {
      f.context.sessionStorage = {
        getItem: key => storage.get(key) ?? null,
        setItem: (key, value) => storage.set(key, value),
        removeItem: key => storage.delete(key),
      };
      storage.set('gofastr:webview:draft:secure-draft', JSON.stringify({ values: { note: 'session note', sample: 'leaked-session-secret' } }));
    },
    beforeRuntime(f) {
      f.form.replaceChildren();
      const wrap = f.document.createElement('div');
      wrap.className = 'gfw-field';
      const control = f.document.createElement('div');
      control.className = 'gfw-secure-control';
      const secure = f.document.createElement('input');
      secure.setAttribute('id', 'gfw-field-0');
      secure.setAttribute('type', 'password');
      secure.setAttribute('autocomplete', 'off');
      secure.setAttribute('spellcheck', 'false');
      secure.setAttribute('data-gfw-field', 'sample');
      secure.setAttribute('data-gfw-secure', 'true');
      secure.value = secure.defaultValue = '';
      const toggle = f.document.createElement('button');
      toggle.setAttribute('type', 'button');
      toggle.setAttribute('data-gfw-secure-toggle', 'sample');
      toggle.setAttribute('data-gfw-secure-label', 'Sample text');
      toggle.setAttribute('aria-pressed', 'false');
      toggle.setAttribute('aria-label', 'Show Sample text');
      toggle.textContent = 'Show';
      const err = f.document.createElement('p');
      err.setAttribute('id', 'gfw-field-0-error');
      err.setAttribute('data-gfw-field-error', 'sample');
      control.append(secure, toggle);
      wrap.append(control, err);

      const note = f.document.createElement('input');
      note.setAttribute('type', 'text');
      note.setAttribute('data-gfw-field', 'note');
      note.value = note.defaultValue = '';

      f.form.append(wrap, note);
      f.secure = secure;
      f.toggle = toggle;
      f.secureError = err;
      f.note = note;
      f.opener.value = 'submit';
    },
  });

  // Draft restoration restored only the ordinary note (never the secure field from sessionStorage or Go reply).
  assert.equal(fixture.secure.value, '');
  assert.equal(fixture.secure.getAttribute('type'), 'password');
  assert.equal(fixture.note.value, 'restored note');

  // Toggle Show/Hide accessibly.
  fixture.toggle.click();
  assert.equal(fixture.secure.getAttribute('type'), 'text');
  assert.equal(fixture.toggle.getAttribute('aria-pressed'), 'true');
  assert.equal(fixture.toggle.textContent, 'Hide');
  assert.equal(fixture.toggle.getAttribute('aria-label'), 'Hide Sample text');

  // Type a secret while revealed and edit ordinary note.
  const secret = ' blue kite ';
  fixture.secure.value = secret;
  fixture.document.dispatchEvent({ type: 'input', target: fixture.secure });
  fixture.note.value = 'kept note';
  fixture.document.dispatchEvent({ type: 'input', target: fixture.note });
  fixture.tick(250);
  await flush();

  // Secret must NEVER appear in sessionStorage, checkpoints, or status text — even while revealed!
  for (const stored of storage.values()) assert.equal(stored.includes('blue kite'), false);
  const checkpoints = fixture.commands.filter(cmd => cmd.kind === 'checkpoint');
  assert.ok(checkpoints.length >= 1);
  for (const cp of checkpoints) {
    assert.equal(Object.hasOwn(cp.values, 'sample'), false);
    assert.equal(cp.values.note, 'kept note');
  }
  assert.equal(fixture.status.textContent.includes('blue kite'), false);

  // Re-mask on visibilitychange (hidden) and pagehide.
  fixture.document.hidden = true;
  fixture.document.dispatchEvent({ type: 'visibilitychange' });
  assert.equal(fixture.secure.getAttribute('type'), 'password');
  assert.equal(fixture.toggle.getAttribute('aria-pressed'), 'false');
  assert.equal(fixture.toggle.getAttribute('aria-label'), 'Show Sample text');
  fixture.document.hidden = false;
  fixture.toggle.click();
  assert.equal(fixture.secure.getAttribute('type'), 'text');
  fixture.window.dispatchEvent({ type: 'pagehide' });
  assert.equal(fixture.secure.getAttribute('type'), 'password');
  assert.equal(fixture.toggle.getAttribute('aria-pressed'), 'false');

  // Validation error preserves input for editing without echoing secret.
  fixture.document.dispatchEvent({ type: 'submit', target: fixture.form, submitter: fixture.opener });
  await flush();
  assert.equal(lastAction.values.sample, secret);
  assert.equal(fixture.secure.value, secret);
  assert.equal(fixture.secure.getAttribute('aria-invalid'), 'true');
  assert.equal(fixture.secureError.textContent, 'Type blue kite.');
  assert.equal(fixture.status.textContent.includes('blue kite'), false);

  // Reveal again, then submit successfully -> clears AND re-masks; complete omits secret!
  fixture.toggle.click();
  assert.equal(fixture.secure.getAttribute('type'), 'text');
  shouldFailValidation = false;
  fixture.document.dispatchEvent({ type: 'submit', target: fixture.form, submitter: fixture.opener });
  await flush();
  assert.equal(lastAction.values.sample, secret);
  const completes = fixture.commands.filter(cmd => cmd.kind === 'complete');
  assert.ok(completes.length >= 1);
  for (const comp of completes) assert.equal(Object.hasOwn(comp.values, 'sample'), false);
  assert.equal(fixture.secure.value, '');
  assert.equal(fixture.secure.getAttribute('type'), 'password');
  assert.equal(fixture.toggle.getAttribute('aria-pressed'), 'false');
  assert.equal(fixture.toggle.getAttribute('aria-label'), 'Show Sample text');
  assert.equal(fixture.status.textContent, 'Sample received.');

  fixture.toggle.click();
  fixture.secure.value = 'still secret';
  fixture.document.dispatchEvent({ type: 'input', target: fixture.secure });
  assert.equal(fixture.secure.getAttribute('type'), 'text');
  fixture.depart();
  assert.equal(fixture.secure.value, '');
  assert.equal(fixture.secure.getAttribute('type'), 'password');
});

test('an unconfirmed action clears and re-masks a revealed secure field', async t => {
  const outcomes = [
    { name: 'explicit unknown', completeReads: 0 },
    { name: 'both replies lost', completeReads: 1 },
    { name: 'stale completion reads exhausted', completeReads: 2, completion: { error: { code: 'stale', message: 'Read current revision.' } } },
    { name: 'no completion record', completeReads: 1, completion: { error: { code: 'pending', message: 'No completed action is available for this request.' } } },
  ];
  for (const { name, completeReads, completion } of outcomes) await t.test(name, async () => {
    const unknownFixture = await connected(async command => {
      if (command.kind === 'action') {
        if (completeReads) throw new Error('Action reply lost.');
        return { error: { code: 'unknown', message: 'The save outcome is unknown.' }, editor: { unknown: true } };
      }
      if (command.kind === 'complete') {
        if (completion) return completion;
        throw new Error('Completion reply lost.');
      }
      return {};
    }, {
      config: { routes: [{ path: '/items', actions: ['submit'] }] },
      openScreen: { form: { fields: [] } },
      beforeRuntime(f) {
        f.form.replaceChildren();
        const s = f.document.createElement('input');
        s.setAttribute('type', 'password');
        s.setAttribute('data-gfw-field', 'sample');
        s.setAttribute('data-gfw-secure', 'true');
        s.value = s.defaultValue = '';
        const t = f.document.createElement('button');
        t.setAttribute('type', 'button');
        t.setAttribute('data-gfw-secure-toggle', 'sample');
        t.setAttribute('data-gfw-secure-label', 'Sample');
        t.setAttribute('aria-pressed', 'false');
        t.textContent = 'Show';
        f.form.append(s, t);
        f.s = s; f.t = t; f.opener.value = 'submit';
      },
    });
    unknownFixture.t.click();
    unknownFixture.s.value = 'transient secret';
    unknownFixture.document.dispatchEvent({ type: 'input', target: unknownFixture.s });
    assert.equal(unknownFixture.s.getAttribute('type'), 'text');
    unknownFixture.document.dispatchEvent({ type: 'submit', target: unknownFixture.form, submitter: unknownFixture.opener });
    await flush();
    assert.equal(unknownFixture.commands.find(command => command.kind === 'action')?.values.sample, 'transient secret');
    assert.equal(unknownFixture.commands.filter(command => command.kind === 'complete').length, completeReads);
    assert.equal(unknownFixture.s.value, '');
    assert.equal(unknownFixture.s.getAttribute('type'), 'password');
    assert.equal(unknownFixture.t.getAttribute('aria-pressed'), 'false');
    unknownFixture.depart();
  });
});

test('slider maps min/max/step, clamps and snaps, updates output and form map, and gates disabled/busy states', async () => {
  assert.equal(components.snapSlider('0', '-12', '12', '3'), '0');
  assert.equal(components.snapSlider('4', '-12', '12', '3'), '3');
  assert.equal(components.snapSlider('5', '-12', '12', '3'), '6');
  assert.equal(components.snapSlider('-99', '-12', '12', '3'), '-12');
  assert.equal(components.snapSlider('99', '-12', '12', '3'), '12');
  assert.equal(components.snapSlider('not-a-number', '-12', '12', '3'), '-12');

  let releaseAction;
  let submittedValues = null;
  const fixture = await connected(async command => {
    if (command.kind === 'action') {
      submittedValues = command.values;
      await new Promise(resolve => { releaseAction = resolve; });
      return { response: { announcement: 'Gain saved.' } };
    }
    if (command.kind === 'complete') return { response: { announcement: 'Gain saved.' } };
    return {};
  }, {
    config: { routes: [{ path: '/items', actions: ['save'] }] },
    openScreen: { form: { fields: [] } },
    beforeRuntime(f) {
      f.form.replaceChildren();
      const wrap = f.document.createElement('div');
      wrap.className = 'gfw-field';
      const slider = f.document.createElement('input');
      slider.setAttribute('type', 'range');
      slider.setAttribute('min', '-12');
      slider.setAttribute('max', '12');
      slider.setAttribute('step', '3');
      slider.setAttribute('data-gfw-field', 'gain');
      slider.setAttribute('aria-label', 'Gain (dB)');
      slider.value = slider.defaultValue = '0';
      const output = f.document.createElement('output');
      output.setAttribute('data-gfw-slider-output', 'gain');
      output.textContent = '0';
      wrap.append(slider, output);

      const refWrap = f.document.createElement('div');
      refWrap.className = 'gfw-field';
      const refSlider = f.document.createElement('input');
      refSlider.setAttribute('type', 'range');
      refSlider.setAttribute('min', '-12');
      refSlider.setAttribute('max', '12');
      refSlider.setAttribute('step', '3');
      refSlider.setAttribute('data-gfw-field', 'reference');
      refSlider.setAttribute('disabled', '');
      refSlider.value = refSlider.defaultValue = '0';
      const refOutput = f.document.createElement('output');
      refOutput.setAttribute('data-gfw-slider-output', 'reference');
      refOutput.textContent = '0';
      refWrap.append(refSlider, refOutput);

      f.form.append(wrap, refWrap);
      f.slider = slider;
      f.output = output;
      f.refSlider = refSlider;
      f.refOutput = refOutput;
      f.opener.value = 'save';
    },
  });

  // Live edit snaps to nearest step, updates <output> and aria-valuetext.
  fixture.slider.value = '7';
  fixture.document.dispatchEvent({ type: 'input', target: fixture.slider });
  assert.equal(fixture.slider.value, '6');
  assert.equal(fixture.slider.getAttribute('aria-valuetext'), '6');
  assert.equal(fixture.output.textContent, '6');

  // Out-of-bounds edit clamps to max.
  fixture.slider.value = '100';
  fixture.document.dispatchEvent({ type: 'input', target: fixture.slider });
  assert.equal(fixture.slider.value, '12');
  assert.equal(fixture.output.textContent, '12');

  // Disabled slider ignores setField and input.
  components.setField(fixture.refSlider, '9');
  assert.equal(fixture.refSlider.value, '0');
  assert.equal(fixture.refOutput.textContent, '0');

  // Submitting gates slider disabled while busy, propagates canonical form value map, and restores disabled states.
  fixture.document.dispatchEvent({ type: 'submit', target: fixture.form, submitter: fixture.opener });
  await flush();
  assert.equal(fixture.slider.disabled, true);
  assert.equal(fixture.refSlider.disabled, true);
  assert.equal(submittedValues.gain, '12');
  assert.equal(submittedValues.reference, '0');

  releaseAction();
  await flush();
  assert.equal(fixture.slider.disabled, false);
  assert.equal(fixture.refSlider.disabled, true);
  fixture.depart();
});

test('progress renders determinate, clamped, and indeterminate states with accessible labels and refreshes in place', async () => {
  const fixture = harness();
  const container = fixture.document.createElement('section');
  container.setAttribute('data-gfw-progress', '');
  fixture.root.append(container);
  const { renderProgress } = fixture.window.__gofastr_rendering;

  // Determinate 0%.
  renderProgress(container, { label: 'Files copied', value: 0, max: 4 });
  const bar = container.querySelector('progress');
  const label = container.querySelector('[data-gfw-progress-label]');
  const status = container.querySelector('[data-gfw-progress-status]');
  assert.ok(bar);
  assert.equal(bar.getAttribute('value'), '0');
  assert.equal(bar.getAttribute('max'), '4');
  assert.equal(label.textContent, 'Files copied');
  assert.equal(bar.getAttribute('aria-labelledby'), label.getAttribute('id'));
  assert.equal(bar.getAttribute('aria-label'), 'Files copied');
  assert.equal(status.textContent, '0 of 4 (0%)');

  // In-place update to partial 50% keeps the exact <progress> element.
  renderProgress(container, { label: 'Files copied', value: 2, max: 4 });
  assert.equal(container.querySelector('progress'), bar);
  assert.equal(bar.getAttribute('value'), '2');
  assert.equal(status.textContent, '2 of 4 (50%)');

  // 100% and clamping above max / below 0.
  renderProgress(container, { label: 'Files copied', value: 4, max: 4 });
  assert.equal(bar.getAttribute('value'), '4');
  assert.equal(status.textContent, '4 of 4 (100%)');
  renderProgress(container, { label: 'Files copied', value: 10, max: 4 });
  assert.equal(bar.getAttribute('value'), '4');
  assert.equal(status.textContent, '4 of 4 (100%)');
  renderProgress(container, { label: 'Files copied', value: -3, max: 4 });
  assert.equal(bar.getAttribute('value'), '0');
  assert.equal(status.textContent, '0 of 4 (0%)');

  // Indeterminate: value attribute MUST be absent per HTML spec.
  renderProgress(container, { label: 'Syncing' });
  assert.equal(container.querySelector('progress'), bar);
  assert.equal(bar.hasAttribute('value'), false);
  assert.equal(bar.hasAttribute('max'), false);
  assert.equal(status.textContent, 'In progress');
  assert.equal(bar.getAttribute('aria-valuetext'), 'In progress');

  // Connected action refreshes progress in place while keeping button focus.
  let step = 0;
  const live = await connected(async command => {
    if (command.kind === 'action') { step = 1; return { response: {} }; }
    if (command.kind === 'complete') return { response: {} };
    if (command.kind === 'render-screen') return { screen: { progress: { label: 'Files copied', value: step, max: 4 } } };
    return {};
  }, {
    config: { routes: [{ path: '/items', actions: ['advance'] }], progress: { label: 'Files copied', value: 0, max: 4 } },
    openScreen: { progress: { label: 'Files copied', value: 0, max: 4 } },
    beforeRuntime(f) {
      f.form.replaceChildren();
      f.opener.value = 'advance';
      f.opener.focus();
    },
  });
  const liveBar = live.root.querySelector('progress');
  assert.equal(liveBar.getAttribute('value'), '0');
  live.document.dispatchEvent({ type: 'submit', target: live.form, submitter: live.opener });
  await flush();
  assert.equal(live.root.querySelector('progress'), liveBar);
  assert.equal(liveBar.getAttribute('value'), '1');
  assert.equal(live.root.querySelector('[data-gfw-progress-status]').textContent, '1 of 4 (25%)');
  assert.equal(live.document.activeElement, live.opener);
  live.depart();
});

test('rich text renders literal text nodes and coalesced bold runs safely, skips malformed spans, and preserves selection on unchanged refresh', async () => {
  const fixture = harness();
  const container = fixture.document.createElement('div');
  container.setAttribute('data-gfw-rich-text', '');
  fixture.root.append(container);
  const { normalizeRichText, renderRichText } = fixture.window.__gofastr_rendering;

  // Normalization skips malformed entries and coalesces adjacent bold/plain runs.
  const runs = normalizeRichText([
    { text: 'Sat', bold: true },
    null,
    42,
    { text: '' },
    { text: 123, bold: true },
    { text: 'urday', bold: true },
    { text: '\n<script>alert(1)</script>', bold: false },
    { text: ' literal', bold: 'true' },
  ]);
  assert.deepEqual(plain(runs), [
    { text: 'Saturday', bold: true },
    { text: '\n<script>alert(1)</script> literal', bold: false },
  ]);

  // DOM rendering uses text nodes + <strong> only, never HTML interpretation.
  assert.equal(renderRichText(container, [
    { text: 'Sat', bold: true },
    { text: 'urday', bold: true },
    { text: '\n<script>evil()</script><img onerror=1>' },
  ]), true);
  assert.equal(container.querySelectorAll('script').length, 0);
  assert.equal(container.querySelectorAll('img').length, 0);
  const strongs = container.querySelectorAll('strong');
  assert.equal(strongs.length, 1);
  assert.equal(strongs[0].textContent, 'Saturday');
  assert.equal(container.childNodes.length, 2);
  assert.equal(container.childNodes[0], strongs[0]);
  assert.equal(container.childNodes[1].nodeType, 3);
  assert.equal(container.childNodes[1].data, '\n<script>evil()</script><img onerror=1>');

  // Unchanged refresh returns false and preserves exact child node references (preserving selection!).
  const firstChild = container.childNodes[0];
  const secondChild = container.childNodes[1];
  assert.equal(renderRichText(container, [
    { text: 'Saturday', bold: true },
    { text: '\n<script>evil()</script><img onerror=1>' },
  ]), false);
  assert.equal(container.childNodes[0], firstChild);
  assert.equal(container.childNodes[1], secondChild);

  // Connected action refreshes rich text in place when changed.
  let revised = false;
  const live = await connected(async command => {
    if (command.kind === 'action') { revised = true; return { response: {} }; }
    if (command.kind === 'complete') return { response: {} };
    if (command.kind === 'render-screen') {
      return {
        screen: { richText: [{ text: 'Saturday', bold: true }, { text: revised ? '\nNoon to 6 p.m.' : '\n10 a.m. to 4 p.m.' }] },
      };
    }
    return {};
  }, {
    config: {
      routes: [{ path: '/items', actions: ['update'] }],
      richText: [{ text: 'Saturday', bold: true }, { text: '\n10 a.m. to 4 p.m.' }],
    },
    openScreen: { richText: [{ text: 'Saturday', bold: true }, { text: '\n10 a.m. to 4 p.m.' }] },
    beforeRuntime(f) {
      f.form.replaceChildren();
      f.opener.value = 'update';
    },
  });
  const notice = live.root.querySelector('[data-gfw-rich-text]');
  assert.equal(notice.textContent, 'Saturday\n10 a.m. to 4 p.m.');
  live.document.dispatchEvent({ type: 'submit', target: live.form, submitter: live.opener });
  await flush();
  assert.equal(live.root.querySelector('[data-gfw-rich-text]'), notice);
  assert.equal(notice.textContent, 'Saturday\nNoon to 6 p.m.');
  assert.equal(notice.querySelectorAll('strong').length, 1);
  live.depart();
});

test('full snapshots hide omitted progress and a change from rich text navigates before binding', async () => {
  const progress = { label: 'Copying', value: 1, max: 2 };
  const richText = [{ text: 'Starting' }];
  let step = 0;
  const fixture = await connected(async command => {
    if (command.kind === 'action') { step++; return { response: {} }; }
    if (command.kind === 'complete') return { response: {} };
    if (command.kind === 'render-screen') {
      const screen = step === 1 ? { richText } : { progress };
      return { screen: { route: '/items', title: 'Copy files', ...screen } };
    }
    return {};
  }, {
    config: { routes: [{ path: '/items', actions: ['advance'] }], progress, richText },
    openScreen: { route: '/items', title: 'Copy files', progress, richText },
    beforeRuntime(f) { f.form.replaceChildren(); f.opener.value = 'advance'; },
  });
  const click = async () => {
    fixture.document.dispatchEvent({ type: 'submit', target: fixture.form, submitter: fixture.opener });
    await flush();
  };
  const progressSection = fixture.root.querySelector('[data-gfw-progress]');
  const richSection = fixture.root.querySelector('[data-gfw-rich-text]');
  await click();
  assert.equal(progressSection.hidden, true);
  assert.equal(richSection.hidden, false);
  await click();
  assert.equal(fixture.root.dataset.gfwInstance, 'instance-1');
  assert.equal(fixture.navigations.at(-1)?.[0], '/items');
  assert.equal(fixture.commands.filter(command => command.kind === 'open').length, 1);
  fixture.depart();
});

test('progress can appear and disappear on an open editor without replacing its controls', async () => {
  let reads = 0;
  const fixture = await connected(async command => {
    if (command.kind === 'action' || command.kind === 'complete') return { response: {} };
    if (command.kind === 'render-media') {
      const screen = { route: '/items', title: '' };
      if (++reads === 1) screen.progress = { label: 'Copying', value: 1, max: 2 };
      return { screen };
    }
    return {};
  }, {
    openScreen: { route: '/items', title: 'Copy files', form: { fields: [{ key: 'title', kind: 'text', label: 'Title', value: 'Saved title' }] } },
    config: { routes: [{ path: '/items', actions: ['advance'] }] },
    beforeRuntime(f) { f.opener.value = 'advance'; },
  });
  const field = fixture.form.querySelector('[data-gfw-field]');
  field.value = 'Unsaved draft';
  const instance = fixture.root.dataset.gfwInstance;
  assert.equal(fixture.root.querySelector('[data-gfw-progress]'), null);
  await fixture.launch();
  assert.equal(fixture.root.querySelector('[data-gfw-progress-status]').textContent, '1 of 2 (50%)');
  await fixture.launch();
  assert.equal(fixture.root.querySelector('[data-gfw-progress]').hidden, true);
  assert.equal(fixture.form.querySelector('[data-gfw-field]'), field);
  assert.equal(field.value, 'Unsaved draft');
  assert.equal(fixture.root.dataset.gfwInstance, instance);
  fixture.depart();
});

test('Back after a download leaves while the file preview refresh is pending', async () => {
  const fileScreen = {
    route: '/items/42', title: 'Photo', filePreview: { file: { name: 'photo.jpg', mediaType: 'image/jpeg' } },
  };
  let actionId;
  let finishRefresh;
  const fixture = await connected(async command => {
    if (command.kind === 'action') actionId = command.requestId;
    if (command.kind === 'complete' && command.requestId === actionId) {
      return { fileId: 'export-issued', response: { files: {
        id: 'export-photo', export: { name: 'photo.jpg', mediaType: 'image/jpeg', data: 'aGVsbG8=' },
      } } };
    }
    if (command.kind === 'render-screen') return new Promise(resolve => { finishRefresh = resolve; });
    return { response: {} };
  }, {
    config: { route: fileScreen.route, routes: [{ path: '/items/42', actions: ['show'] }, { path: '/items', actions: [] }] },
    openScreen: fileScreen,
    beforeRuntime(f) { f.form.replaceChildren(); },
  });

  await fixture.launch();
  fixture.root.querySelector('[data-gfw-file-download]').click();
  await flush();
  assert.equal(fixture.root.querySelector('[data-gfw-file]'), null);
  assert.equal(typeof finishRefresh, 'function');

  const back = fixture.document.createElement('a');
  back.setAttribute('href', '/items');
  back.setAttribute('class', 'gfm-back');
  fixture.screen.append(back);
  back.click();
  await flush();
  assert.equal(fixture.navigations[0]?.[0], '/items');

  finishRefresh({ screen: { ...fileScreen, title: 'New title' } });
  await flush();
  assert.equal(fixture.root.dataset.gfwInstance, 'instance-1');
  assert.deepEqual(fixture.navigations.map(([path]) => path), ['/items']);
  fixture.depart();
});

test('combobox filters live, selects via keyboard and click, ignores disabled options, clears optional values, and submits hidden value', async () => {
  let submittedValues = null;
  const fixture = await connected(async command => {
    if (command.kind === 'action') {
      submittedValues = command.values;
      return { response: { announcement: 'Saved' } };
    }
    if (command.kind === 'complete') {
      return { response: { announcement: 'Saved' } };
    }
    return {};
  }, {
    config: { routes: [{ path: '/items', actions: ['save'] }] },
    openScreen: { form: { fields: [] } },
    beforeRuntime(f) {
      f.form.replaceChildren();
      const wrap = f.document.createElement('div');
      wrap.className = 'gfw-field';
      wrap.setAttribute('data-gfw-kind', 'combobox');

      const box = f.document.createElement('div');
      box.className = 'gfw-combobox';
      box.setAttribute('data-gfw-combobox', 'project');

      const control = f.document.createElement('div');
      control.className = 'gfw-combobox-control';

      const input = f.document.createElement('input');
      input.setAttribute('id', 'gfw-field-0');
      input.setAttribute('type', 'text');
      input.setAttribute('role', 'combobox');
      input.setAttribute('aria-autocomplete', 'list');
      input.setAttribute('aria-expanded', 'false');
      input.setAttribute('aria-controls', 'gfw-field-0-listbox');
      input.setAttribute('data-gfw-combobox-input', 'project');
      input.value = input.defaultValue = 'Alpha Launch';

      const clear = f.document.createElement('button');
      clear.setAttribute('type', 'button');
      clear.setAttribute('data-gfw-combobox-clear', 'project');
      clear.setAttribute('aria-label', 'Clear Project');
      clear.textContent = '×';
      control.append(input, clear);

      const hidden = f.document.createElement('input');
      hidden.setAttribute('type', 'hidden');
      hidden.setAttribute('name', 'project');
      hidden.setAttribute('data-gfw-field', 'project');
      hidden.setAttribute('data-gfw-combobox-value', 'true');
      hidden.value = hidden.defaultValue = 'alpha';

      const listbox = f.document.createElement('ul');
      listbox.setAttribute('id', 'gfw-field-0-listbox');
      listbox.setAttribute('role', 'listbox');
      listbox.setAttribute('data-gfw-combobox-listbox', 'project');
      listbox.hidden = true;

      const makeOpt = (idx, value, label, selected, disabled = false) => {
        const li = f.document.createElement('li');
        li.setAttribute('id', `gfw-field-0-opt-${idx}`);
        li.setAttribute('role', 'option');
        li.setAttribute('data-gfw-combobox-option', '');
        li.setAttribute('data-gfw-value', value);
        li.setAttribute('data-gfw-label', label);
        li.setAttribute('aria-selected', String(selected));
        if (disabled) li.setAttribute('aria-disabled', 'true');
        li.textContent = label;
        return li;
      };
      const optAlpha = makeOpt(0, 'alpha', 'Alpha Launch', true);
      const optBeta = makeOpt(1, 'beta', 'Beta Migration', false);
      const optOld = makeOpt(2, 'old', 'Old Archive', false, true);
      const empty = f.document.createElement('li');
      empty.setAttribute('data-gfw-combobox-empty', '');
      empty.hidden = true;
      empty.textContent = 'No matches';

      listbox.append(optAlpha, optBeta, optOld, empty);
      box.append(control, hidden, listbox);
      wrap.append(box);
      f.form.append(wrap);

      f.combo = { box, input, clear, hidden, listbox, optAlpha, optBeta, optOld, empty };
      f.opener.value = 'save';
    },
  });

  const { input, clear, hidden, listbox, optAlpha, optBeta, optOld, empty } = fixture.combo;

  // Focus opens listbox with all options visible.
  input.focus();
  assert.equal(input.getAttribute('aria-expanded'), 'true');
  assert.equal(listbox.hidden, false);
  assert.equal(empty.hidden, true);

  // Live filtering matches case-insensitively on label and value.
  input.value = 'MIGRA';
  fixture.document.dispatchEvent({ type: 'input', target: input });
  assert.equal(optAlpha.hidden, true);
  assert.equal(optBeta.hidden, false);
  assert.equal(optOld.hidden, true);
  assert.equal(empty.hidden, true);

  // Unmatched query displays empty state.
  input.value = 'no-match-xyz';
  fixture.document.dispatchEvent({ type: 'input', target: input });
  assert.equal(optBeta.hidden, true);
  assert.equal(empty.hidden, false);

  // Escape closes listbox and restores committed option label.
  fixture.document.dispatchEvent({ type: 'keydown', target: input, key: 'Escape' });
  assert.equal(listbox.hidden, true);
  assert.equal(input.getAttribute('aria-expanded'), 'false');
  assert.equal(input.value, 'Alpha Launch');
  assert.equal(hidden.value, 'alpha');

  // ArrowDown + Enter selects Beta Migration via keyboard.
  fixture.document.dispatchEvent({ type: 'keydown', target: input, key: 'ArrowDown' });
  assert.equal(listbox.hidden, false);
  assert.equal(input.getAttribute('aria-activedescendant'), 'gfw-field-0-opt-1');
  fixture.document.dispatchEvent({ type: 'keydown', target: input, key: 'Enter' });
  assert.equal(hidden.value, 'beta');
  assert.equal(input.value, 'Beta Migration');
  assert.equal(listbox.hidden, true);
  assert.equal(optBeta.getAttribute('aria-selected'), 'true');

  // Disabled option ignores click.
  input.focus();
  optOld.click();
  assert.equal(hidden.value, 'beta');

  // Form submission carries committed hidden combobox value.
  fixture.document.dispatchEvent({ type: 'submit', target: fixture.form, submitter: fixture.opener });
  await flush();
  assert.equal(submittedValues.project, 'beta');

  // Clear button resets optional combobox to empty and hides itself.
  assert.equal(clear.hidden, false);
  clear.click();
  assert.equal(hidden.value, '');
  assert.equal(input.value, '');
  assert.equal(clear.hidden, true);

  // setField updates hidden value, visible input, and clear button together.
  components.setField(hidden, 'alpha');
  assert.equal(hidden.value, 'alpha');
  assert.equal(input.value, 'Alpha Launch');
  assert.equal(clear.hidden, false);

  fixture.depart();
});
