const assert = require('node:assert/strict');
const { test } = require('node:test');
const { connected, flush, Target } = require('./test-dom.cjs');

const buildMultilineScreen = (fixture, composer, options = {}) => {
  const { document, screen } = fixture;
  const scroller = document.createElement('div');
  scroller.setAttribute('data-gfw-scroll-id', 'chat-scroll');
  scroller.style = { flexDirection: 'column' };
  scroller.scrollHeight = options.scrollHeight ?? 1200;
  scroller.clientHeight = options.clientHeight ?? 600;
  scroller.scrollTop = options.scrollTop ?? 600;

  const transcript = document.createElement('pre');
  transcript.setAttribute('data-gfw-text', '');
  transcript.textContent = 'Welcome';
  scroller.append(transcript);
  screen.append(scroller);

  const form = document.createElement('form');
  form.setAttribute('data-gfw-composer', '');
  form.setAttribute('data-gfw-composer-action', composer.action);
  form.setAttribute('data-gfw-composer-key', composer.valueKey || 'body');
  if (composer.autoScroll) form.setAttribute('data-gfw-composer-autoscroll', 'true');
  if (composer.multiline) form.setAttribute('data-gfw-composer-multiline', 'true');

  const card = document.createElement('div');
  card.setAttribute('class', 'gfw-composer-card');

  const textarea = document.createElement('textarea');
  textarea.setAttribute('data-gfw-composer-input', '');
  textarea.style = {};
  textarea.scrollHeight = 28;
  textarea.offsetHeight = 28;

  const rail = document.createElement('div');
  const leading = document.createElement('div');
  leading.setAttribute('data-gfw-composer-leading', '');
  const actionButtons = {};
  for (const act of composer.leadingActions || []) {
    const btn = document.createElement('button');
    btn.setAttribute('type', 'submit');
    btn.setAttribute('data-gfw-composer-action-btn', act.id);
    btn.setAttribute('aria-label', act.label);
    if (act.disabled) btn.disabled = true;
    leading.append(btn);
    actionButtons[act.id] = btn;
  }

  const trailing = document.createElement('div');
  trailing.setAttribute('data-gfw-composer-trailing', '');
  for (const act of composer.trailingActions || []) {
    const btn = document.createElement('button');
    btn.setAttribute('type', 'submit');
    btn.setAttribute('data-gfw-composer-action-btn', act.id);
    btn.setAttribute('aria-label', act.label);
    if (act.disabled) btn.disabled = true;
    trailing.append(btn);
    actionButtons[act.id] = btn;
  }

  const send = document.createElement('button');
  send.setAttribute('type', 'submit');
  send.setAttribute('class', 'gfw-composer-send gfw-composer-send--circle');
  send.classList = { contains: name => name === 'gfw-composer-send--circle' };
  send.setAttribute('data-gfw-composer-send', '');
  send.setAttribute('aria-label', composer.sendLabel || 'Send');
  trailing.append(send);

  rail.append(leading, trailing);
  card.append(textarea, rail);
  form.append(card);
  screen.append(form);

  return { scroller, transcript, form, textarea, send, actionButtons };
};

test('WebView multiline composer: Enter inserts newline, Cmd/Ctrl+Enter submits, accessories dispatch, and scroll pins', async () => {
  const dispatched = [];
  let transcriptText = 'Welcome';
  const composer = {
    action: 'send',
    valueKey: 'body',
    placeholder: 'Ask anything',
    sendLabel: 'Send',
    autoScroll: true,
    multiline: true,
    maxLength: 200,
    leadingActions: [
      { id: 'attach', label: 'Attach', icon: 'file' },
      { id: 'locked', label: 'Locked', icon: 'photo', disabled: true },
    ],
    trailingActions: [
      { id: 'voice', label: 'Voice', icon: 'audio' },
    ],
  };

  let visualViewport;
  const fixture = await connected(async payload => {
    if (payload.kind === 'action') {
      dispatched.push({ action: payload.action, values: payload.values });
      if (payload.action === 'send') {
        transcriptText += '\n' + (payload.values?.body || '');
      }
      return { response: { version: 1, announcement: 'Done' } };
    }
    if (payload.kind === 'complete') {
      return { response: { version: 1, announcement: 'Done' } };
    }
    if (payload.kind === 'open' || payload.kind === 'render-screen') {
      return {
        screen: {
          route: '/chat',
          title: 'Chat',
          text: transcriptText,
          composer,
        },
      };
    }
    return {};
  }, {
    config: {
      route: '/chat',
      routes: [{ path: '/chat', actions: ['send', 'attach', 'locked', 'voice'] }],
      composer,
    },
    openScreen: {
      route: '/chat',
      title: 'Chat',
      text: 'Welcome',
      composer,
    },
    beforeRuntime: f => {
      visualViewport = new Target();
      visualViewport.height = 800;
      f.window.visualViewport = visualViewport;
      buildMultilineScreen(f, composer);
    },
  });

  const scroller = fixture.screen.querySelector('[data-gfw-scroll-id]');
  const transcript = fixture.screen.querySelector('[data-gfw-text]');
  const form = fixture.screen.querySelector('[data-gfw-composer]');
  const textarea = form.querySelector('[data-gfw-composer-input]');
  const send = form.querySelector('[data-gfw-composer-send]');
  const attachBtn = form.querySelector('[data-gfw-composer-action-btn="attach"]');
  const lockedBtn = form.querySelector('[data-gfw-composer-action-btn="locked"]');
  const voiceBtn = form.querySelector('[data-gfw-composer-action-btn="voice"]');

  // Initial disabled states.
  assert.equal(send.disabled, true, 'empty multiline composer disables send');
  assert.equal(attachBtn.disabled, false, 'enabled leading action is enabled');
  assert.equal(lockedBtn.disabled, true, 'disabled leading action stays disabled');
  assert.equal(voiceBtn.disabled, false, 'enabled trailing action is enabled');

  // Typing multiline text auto-grows textarea (capped at 120px) and enables send.
  textarea.value = 'Line 1\nLine 2\n<b>safe</b>';
  textarea.scrollHeight = 76;
  scroller.scrollTop = 580; // near bottom (1200 - 600 - 580 = 20 <= 64)
  fixture.document.dispatchEvent({ type: 'input', target: textarea });
  assert.equal(send.disabled, false);
  assert.equal(textarea.style.height, '76px');
  assert.equal(textarea.style.overflowY, 'hidden');
  assert.equal(scroller.scrollTop, 1200, 'growing multiline composer pins scroll to bottom');

  // Overflowing past ~5 lines caps height at 120px and enables internal scrolling.
  textarea.scrollHeight = 200;
  fixture.document.dispatchEvent({ type: 'input', target: textarea });
  assert.equal(textarea.style.height, '120px');
  assert.equal(textarea.style.overflowY, 'auto');

  // Plain Enter in multiline textarea does NOT preventDefault or submit.
  let requestSubmits = 0;
  form.requestSubmit = submitter => {
    requestSubmits++;
    fixture.document.dispatchEvent({ type: 'submit', target: form, submitter });
  };
  const plainEnter = { type: 'keydown', target: textarea, key: 'Enter', metaKey: false, ctrlKey: false };
  fixture.document.dispatchEvent(plainEnter);
  assert.equal(Boolean(plainEnter.defaultPrevented), false, 'plain Enter inserts newline instead of submitting');
  assert.equal(requestSubmits, 0);

  // Cmd+Enter prevents default and submits with embedded newlines preserved.
  const cmdEnter = { type: 'keydown', target: textarea, key: 'Enter', metaKey: true, ctrlKey: false };
  fixture.document.dispatchEvent(cmdEnter);
  assert.equal(cmdEnter.defaultPrevented, true, 'Cmd+Enter prevents default');
  assert.equal(requestSubmits, 1);
  await flush();
  await flush();
  assert.equal(dispatched.length, 1);
  assert.equal(dispatched[0].action, 'send');
  assert.equal(dispatched[0].values.body, 'Line 1\nLine 2\n<b>safe</b>');
  assert.equal(textarea.value, '', 'confirmed send clears textarea');
  assert.ok(transcript.textContent.includes('<b>safe</b>'), 'refreshed text stays plain text (XSS safe)');

  // Ctrl+Enter also submits.
  textarea.value = 'Ctrl line 1\nCtrl line 2';
  textarea.scrollHeight = 52;
  fixture.document.dispatchEvent({ type: 'input', target: textarea });
  const ctrlEnter = { type: 'keydown', target: textarea, key: 'Enter', metaKey: false, ctrlKey: true };
  fixture.document.dispatchEvent(ctrlEnter);
  assert.equal(ctrlEnter.defaultPrevented, true, 'Ctrl+Enter prevents default');
  await flush();
  await flush();
  assert.equal(dispatched.length, 2);
  assert.equal(dispatched[1].values.body, 'Ctrl line 1\nCtrl line 2');

  // Enabled leading/trailing accessory actions dispatch; disabled action is ignored.
  fixture.document.dispatchEvent({ type: 'submit', target: form, submitter: attachBtn });
  await flush();
  await flush();
  assert.equal(dispatched.length, 3);
  assert.equal(dispatched[2].action, 'attach');

  fixture.document.dispatchEvent({ type: 'submit', target: form, submitter: voiceBtn });
  await flush();
  await flush();
  assert.equal(dispatched.length, 4);
  assert.equal(dispatched[3].action, 'voice');

  fixture.document.dispatchEvent({ type: 'submit', target: form, submitter: lockedBtn });
  await flush();
  assert.equal(dispatched.length, 4, 'disabled accessory action must not dispatch');

  // visualViewport shrink (soft keyboard opening) pins scroll container to bottom.
  scroller.clientHeight = 320;
  scroller.scrollTop = 600; // was at bottom before 280px shrink
  visualViewport.height = 520;
  visualViewport.dispatchEvent({ type: 'resize' });
  assert.equal(scroller.scrollTop, 1200, 'visualViewport shrink pins scroller to bottom');
});

test('WebView visualViewport shrink does not jump scrolled-up reader when autoScroll is false', async () => {
  const composer = { action: 'send', multiline: true, autoScroll: false };
  let visualViewport;
  const fixture = await connected(async () => ({}), {
    config: {
      route: '/chat',
      routes: [{ path: '/chat', actions: ['send'] }],
      composer,
    },
    beforeRuntime: f => {
      visualViewport = new Target();
      visualViewport.height = 800;
      f.window.visualViewport = visualViewport;
      buildMultilineScreen(f, composer, { scrollHeight: 1600, clientHeight: 600, scrollTop: 100 });
    },
  });

  const scroller = fixture.screen.querySelector('[data-gfw-scroll-id]');
  scroller.clientHeight = 350;
  visualViewport.height = 550;
  visualViewport.dispatchEvent({ type: 'resize' });
  assert.equal(scroller.scrollTop, 100, 'scrolled-up reader with autoScroll=false is not jumped to bottom');
});
