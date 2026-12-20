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

test('WebView scrolled-up reader with autoScroll=true stays scrolled up on growth and visualViewport shrink', async () => {
  const composer = { action: 'send', multiline: true, autoScroll: true };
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
  const textarea = fixture.screen.querySelector('[data-gfw-composer-input]');

  // Initial open auto-scrolls to bottom; now simulate the user scrolling up into history.
  assert.equal(scroller.scrollTop, 1600, 'initial open with autoScroll=true scrolls to bottom once');
  scroller.scrollTop = 100;

  // Growing the multiline textarea while scrolled up must not jump to bottom.
  textarea.value = 'Line 1\nLine 2\nLine 3';
  textarea.scrollHeight = 96;
  fixture.document.dispatchEvent({ type: 'input', target: textarea });
  assert.equal(textarea.style.height, '96px');
  assert.equal(scroller.scrollTop, 100, 'scrolled-up reader with autoScroll=true stays scrolled up on textarea growth');

  // Shrinking visualViewport while scrolled up must not jump to bottom.
  scroller.clientHeight = 350;
  visualViewport.height = 550;
  visualViewport.dispatchEvent({ type: 'resize' });
  assert.equal(scroller.scrollTop, 100, 'scrolled-up reader with autoScroll=true stays scrolled up on visualViewport shrink');

  // Once the reader scrolls back near bottom, both textarea growth and viewport shrink pin to bottom.
  scroller.clientHeight = 600;
  visualViewport.height = 800;
  visualViewport.dispatchEvent({ type: 'resize' });
  scroller.scrollTop = 980; // 1600 - 600 - 980 = 20 <= 64
  textarea.value = 'Line 1\nLine 2\nLine 3\nLine 4\nLine 5';
  textarea.scrollHeight = 120;
  fixture.document.dispatchEvent({ type: 'input', target: textarea });
  assert.equal(scroller.scrollTop, 1600, 'near-bottom reader with autoScroll=true pins on textarea growth');

  scroller.scrollTop = 980;
  scroller.clientHeight = 350;
  visualViewport.height = 550;
  visualViewport.dispatchEvent({ type: 'resize' });
  assert.equal(scroller.scrollTop, 1600, 'near-bottom reader with autoScroll=true pins on visualViewport shrink');
});

const buildSingleLineScreen = (fixture, composer) => {
  const { document, screen } = fixture;
  const transcript = document.createElement('pre');
  transcript.setAttribute('data-gfw-text', '');
  transcript.textContent = 'Welcome';
  screen.append(transcript);

  const form = document.createElement('form');
  form.setAttribute('data-gfw-composer', '');
  form.setAttribute('data-gfw-composer-action', composer.action);
  form.setAttribute('data-gfw-composer-key', composer.valueKey || 'body');

  const leadingActions = composer.leadingActions || [];
  const trailingActions = composer.trailingActions || [];
  const usesCard = Boolean(composer.multiline) || leadingActions.length > 0 || trailingActions.length > 0;

  const input = document.createElement('input');
  input.setAttribute('type', 'text');
  input.setAttribute('data-gfw-composer-input', '');

  const send = document.createElement('button');
  send.setAttribute('type', 'submit');
  send.setAttribute('data-gfw-composer-send', '');
  send.setAttribute('aria-label', composer.sendLabel || 'Send');

  if (!usesCard) {
    form.className = 'gfw-composer';
    form.setAttribute('class', 'gfw-composer');
    send.className = 'gfw-composer-send';
    send.setAttribute('class', 'gfw-composer-send');
    send.textContent = composer.sendLabel || 'Send';
    form.append(input, send);
    screen.append(form);
    return { transcript, form, input, send };
  }

  form.className = 'gfw-composer gfw-composer--card';
  form.setAttribute('class', 'gfw-composer gfw-composer--card');
  const card = document.createElement('div');
  card.className = 'gfw-composer-card';
  card.setAttribute('class', 'gfw-composer-card');

  const defaultSubmit = document.createElement('button');
  defaultSubmit.setAttribute('type', 'submit');
  defaultSubmit.className = 'gfw-composer-default-submit';
  defaultSubmit.setAttribute('class', 'gfw-composer-default-submit');
  defaultSubmit.setAttribute('value', composer.action);
  defaultSubmit.setAttribute('tabindex', '-1');
  defaultSubmit.setAttribute('aria-hidden', 'true');
  defaultSubmit.setAttribute('data-gfw-composer-default-submit', '');

  const rail = document.createElement('div');
  rail.className = 'gfw-composer-rail';
  rail.setAttribute('class', 'gfw-composer-rail');
  rail.setAttribute('data-gfw-composer-rail', '');

  if (leadingActions.length > 0) {
    const leading = document.createElement('div');
    leading.setAttribute('data-gfw-composer-leading', '');
    for (const act of leadingActions) {
      const btn = document.createElement('button');
      btn.setAttribute('type', 'submit');
      btn.setAttribute('data-gfw-composer-action-btn', act.id);
      btn.setAttribute('aria-label', act.label);
      if (act.disabled) btn.disabled = true;
      leading.append(btn);
    }
    rail.append(leading);
  }

  const trailing = document.createElement('div');
  trailing.setAttribute('data-gfw-composer-trailing', '');
  for (const act of trailingActions) {
    const btn = document.createElement('button');
    btn.setAttribute('type', 'submit');
    btn.setAttribute('data-gfw-composer-action-btn', act.id);
    btn.setAttribute('aria-label', act.label);
    if (act.disabled) btn.disabled = true;
    trailing.append(btn);
  }
  send.className = 'gfw-composer-send gfw-composer-send--circle';
  send.setAttribute('class', 'gfw-composer-send gfw-composer-send--circle');
  trailing.append(send);
  rail.append(trailing);

  card.append(input, defaultSubmit, rail);
  form.append(card);
  screen.append(form);
  return { transcript, form, input, send, defaultSubmit };
};

test('WebView single-line composer with enabled and disabled accessories submits Send on Enter', async () => {
  for (const scenario of [
    {
      name: 'enabled leading + trailing accessories',
      leadingActions: [{ id: 'attach', label: 'Attach', icon: 'file' }],
      trailingActions: [{ id: 'voice', label: 'Voice', icon: 'audio' }],
    },
    {
      name: 'disabled first leading accessory + enabled accessories',
      leadingActions: [
        { id: 'locked', label: 'Locked', icon: 'photo', disabled: true },
        { id: 'attach', label: 'Attach', icon: 'file' },
      ],
      trailingActions: [{ id: 'voice', label: 'Voice', icon: 'audio' }],
    },
  ]) {
    const dispatched = [];
    let transcriptText = 'Welcome';
    const composer = {
      action: 'send',
      valueKey: 'body',
      placeholder: 'Reply',
      sendLabel: 'Send',
      multiline: false,
      leadingActions: scenario.leadingActions,
      trailingActions: scenario.trailingActions,
    };
    const fixture = await connected(async payload => {
      if (payload.kind === 'action') {
        dispatched.push({ action: payload.action, values: payload.values });
        if (payload.action === 'send') transcriptText += '\n' + (payload.values?.body || '');
        return { response: { version: 1, announcement: 'Sent' } };
      }
      if (payload.kind === 'complete') return { response: { version: 1, announcement: 'Sent' } };
      if (payload.kind === 'open' || payload.kind === 'render-screen') {
        return { screen: { route: '/chat', title: 'Chat', text: transcriptText, composer } };
      }
      return {};
    }, {
      config: {
        route: '/chat',
        routes: [{ path: '/chat', actions: ['send', 'locked', 'attach', 'voice'] }],
        composer,
      },
      openScreen: { route: '/chat', title: 'Chat', text: 'Welcome', composer },
      beforeRuntime: f => { buildSingleLineScreen(f, composer); },
    });

    const form = fixture.screen.querySelector('[data-gfw-composer]');
    const input = form.querySelector('[data-gfw-composer-input]');
    const send = form.querySelector('[data-gfw-composer-send]');
    const defaultSubmit = form.querySelector('[data-gfw-composer-default-submit]');
    const submitters = [];
    form.requestSubmit = submitter => {
      submitters.push(submitter);
      fixture.document.dispatchEvent({ type: 'submit', target: form, submitter });
    };

    // Empty input: both send and defaultSubmit are disabled; Enter prevents default and submits nothing.
    assert.equal(send.disabled, true, `${scenario.name}: empty input disables send`);
    assert.equal(defaultSubmit.disabled, true, `${scenario.name}: empty input disables default submit`);
    const emptyEnter = { type: 'keydown', target: input, key: 'Enter' };
    fixture.document.dispatchEvent(emptyEnter);
    assert.equal(emptyEnter.defaultPrevented, true, `${scenario.name}: empty Enter prevents implicit submit`);
    assert.equal(submitters.length, 0);

    // Typed text: IME composition blocks Enter submission.
    input.value = 'Hello single line';
    fixture.document.dispatchEvent({ type: 'input', target: input });
    assert.equal(send.disabled, false);
    assert.equal(defaultSubmit.disabled, false);
    const composingEnter = { type: 'keydown', target: input, key: 'Enter', isComposing: true };
    fixture.document.dispatchEvent(composingEnter);
    assert.equal(Boolean(composingEnter.defaultPrevented), false, `${scenario.name}: isComposing Enter must not submit`);
    assert.equal(submitters.length, 0);

    // Non-composing Enter submits Send (never a leading or trailing accessory).
    const enter = { type: 'keydown', target: input, key: 'Enter' };
    fixture.document.dispatchEvent(enter);
    assert.equal(enter.defaultPrevented, true, `${scenario.name}: Enter prevents default browser submission`);
    assert.equal(submitters.length, 1);
    assert.equal(submitters[0], send, `${scenario.name}: Enter targets Send button explicitly`);
    await flush();
    await flush();
    assert.equal(dispatched.length, 1);
    assert.equal(dispatched[0].action, 'send', `${scenario.name}: dispatched primary send action`);
    assert.equal(dispatched[0].values.body, 'Hello single line');
    assert.equal(input.value, '');

    // Implicit submission with defaultSubmit (e.g. virtual keyboard Send) also dispatches Send.
    input.value = 'Implicit submit';
    fixture.document.dispatchEvent({ type: 'input', target: input });
    fixture.document.dispatchEvent({ type: 'submit', target: form, submitter: defaultSubmit });
    await flush();
    await flush();
    assert.equal(dispatched.length, 2);
    assert.equal(dispatched[1].action, 'send', `${scenario.name}: defaultSubmit dispatches primary send`);
    assert.equal(dispatched[1].values.body, 'Implicit submit');
  }
});

test('WebView composer refresh reconciles accessory rails while preserving live input focus and value', async () => {
  const dispatched = [];
  let currentComposer = {
    action: 'send',
    valueKey: 'body',
    placeholder: 'Message',
    sendLabel: 'Send',
    multiline: true,
    leadingActions: [
      { id: 'attach', label: 'Attach file', icon: 'file' },
    ],
    trailingActions: [],
  };

  const fixture = await connected(async payload => {
    if (payload.kind === 'action') {
      dispatched.push(payload.action);
      if (payload.action === 'attach') {
        // Server replaces attach (leading) with voice (trailing) on refresh.
        currentComposer = {
          ...currentComposer,
          leadingActions: [],
          trailingActions: [
            { id: 'voice', label: 'Record voice', icon: 'audio' },
          ],
        };
      } else if (payload.action === 'voice') {
        // Server adds two leading actions and updates voice label, icon, and disabled state.
        currentComposer = {
          ...currentComposer,
          leadingActions: [
            { id: 'photo', label: 'Add photo', icon: 'photo' },
            { id: 'notes', label: 'Add note', icon: 'notes' },
          ],
          trailingActions: [
            { id: 'voice', label: 'Voice muted', icon: 'settings', disabled: true },
          ],
        };
      } else if (payload.action === 'photo') {
        // Server reorders leading actions and switches notes to a text-only button.
        currentComposer = {
          ...currentComposer,
          leadingActions: [
            { id: 'notes', label: 'Quick note', icon: '' },
            { id: 'photo', label: 'Camera roll', icon: 'photo' },
          ],
          trailingActions: [],
        };
      }
      return { response: { version: 1, announcement: 'Updated' } };
    }
    if (payload.kind === 'complete') return { response: { version: 1, announcement: 'Updated' } };
    if (payload.kind === 'open' || payload.kind === 'render-screen') {
      return { screen: { route: '/chat', title: 'Chat', text: 'Welcome', composer: currentComposer } };
    }
    return {};
  }, {
    config: {
      route: '/chat',
      routes: [{ path: '/chat', actions: ['send', 'attach', 'voice', 'photo', 'notes'] }],
      composer: currentComposer,
    },
    openScreen: { route: '/chat', title: 'Chat', text: 'Welcome', composer: currentComposer },
    beforeRuntime: f => { buildMultilineScreen(f, currentComposer); },
  });

  const form = fixture.screen.querySelector('[data-gfw-composer]');
  const liveTextarea = form.querySelector('[data-gfw-composer-input]');
  liveTextarea.focus();
  liveTextarea.value = 'Draft stays intact';
  fixture.document.dispatchEvent({ type: 'input', target: liveTextarea });

  // 1. Trigger attach -> server replaces attach with voice and empties leading rail.
  const attachBtn = form.querySelector('[data-gfw-composer-action-btn="attach"]');
  assert.ok(attachBtn);
  fixture.document.dispatchEvent({ type: 'submit', target: form, submitter: attachBtn });
  await flush();
  await flush();

  assert.equal(form.querySelector('[data-gfw-composer-input]'), liveTextarea, 'same textarea instance preserved');
  assert.equal(fixture.document.activeElement, liveTextarea, 'textarea keeps focus across refresh');
  assert.equal(liveTextarea.value, 'Draft stays intact', 'textarea draft preserved');
  assert.equal(form.querySelector('[data-gfw-composer-action-btn="attach"]'), null, 'old attach button removed');
  assert.equal(form.querySelector('[data-gfw-composer-leading]'), null, 'empty leading rail removed');

  const voiceBtn = form.querySelector('[data-gfw-composer-action-btn="voice"]');
  assert.ok(voiceBtn, 'new voice button inserted');
  assert.equal(voiceBtn.disabled, false);
  assert.equal(voiceBtn.getAttribute('aria-label'), 'Record voice');
  assert.equal(voiceBtn.getAttribute('title'), 'Record voice');
  assert.equal(voiceBtn.querySelector('svg')?.getAttribute('data-gfw-composer-icon'), 'audio');
  const trailingButtons = Array.from(form.querySelector('[data-gfw-composer-trailing]').children);
  assert.equal(trailingButtons[0], voiceBtn, 'voice precedes send in trailing rail');
  assert.equal(trailingButtons[1], form.querySelector('[data-gfw-composer-send]'));

  // 2. Newly inserted voice button is clickable and dispatches; refresh adds leading rail and updates voice.
  fixture.document.dispatchEvent({ type: 'submit', target: form, submitter: voiceBtn });
  await flush();
  await flush();
  assert.deepEqual(dispatched, ['attach', 'voice']);
  assert.equal(form.querySelector('[data-gfw-composer-input]'), liveTextarea);
  assert.equal(fixture.document.activeElement, liveTextarea);
  assert.equal(liveTextarea.value, 'Draft stays intact');

  const leadingRail = form.querySelector('[data-gfw-composer-leading]');
  assert.ok(leadingRail, 'leading rail created when actions added');
  assert.deepEqual(
    leadingRail.querySelectorAll('[data-gfw-composer-action-btn]').map(b => b.getAttribute('data-gfw-composer-action-btn')),
    ['photo', 'notes'],
  );
  const updatedVoice = form.querySelector('[data-gfw-composer-action-btn="voice"]');
  assert.equal(updatedVoice, voiceBtn, 'existing button updated in place');
  assert.equal(updatedVoice.disabled, true, 'disabled state updated');
  assert.equal(updatedVoice.getAttribute('aria-label'), 'Voice muted');
  assert.equal(updatedVoice.getAttribute('title'), 'Voice muted');
  assert.equal(updatedVoice.querySelector('svg')?.getAttribute('data-gfw-composer-icon'), 'settings');

  // Disabled voice button must not dispatch.
  fixture.document.dispatchEvent({ type: 'submit', target: form, submitter: updatedVoice });
  await flush();
  assert.deepEqual(dispatched, ['attach', 'voice']);

  // 3. Trigger photo -> server reorders leading actions, drops icon on notes, and removes voice.
  const photoBtn = form.querySelector('[data-gfw-composer-action-btn="photo"]');
  fixture.document.dispatchEvent({ type: 'submit', target: form, submitter: photoBtn });
  await flush();
  await flush();
  assert.deepEqual(dispatched, ['attach', 'voice', 'photo']);
  assert.equal(form.querySelector('[data-gfw-composer-action-btn="voice"]'), null, 'removed trailing action pruned');
  const reorderedLeading = form.querySelector('[data-gfw-composer-leading]').querySelectorAll('[data-gfw-composer-action-btn]');
  assert.deepEqual(reorderedLeading.map(b => b.getAttribute('data-gfw-composer-action-btn')), ['notes', 'photo']);
  assert.equal(reorderedLeading[0].querySelector('svg'), null, 'iconless action renders plain text');
  assert.equal(reorderedLeading[0].textContent, 'Quick note');
  assert.equal(reorderedLeading[1].getAttribute('aria-label'), 'Camera roll');
  assert.equal(fixture.document.activeElement, liveTextarea);
  assert.equal(liveTextarea.value, 'Draft stays intact');
});

test('WebView single-line composer adds and removes card rails on refresh while preserving live input', async () => {
  let step = 0;
  let currentComposer = {
    action: 'send',
    valueKey: 'body',
    placeholder: 'Message',
    sendLabel: 'Send',
    multiline: false,
  };

  const fixture = await connected(async payload => {
    if (payload.kind === 'action') {
      step++;
      if (step === 1) {
        currentComposer = {
          ...currentComposer,
          leadingActions: [{ id: 'attach', label: 'Attach', icon: 'file' }],
          trailingActions: [{ id: 'voice', label: 'Voice', icon: 'audio' }],
        };
      } else if (step === 2) {
        currentComposer = {
          ...currentComposer,
          leadingActions: [],
          trailingActions: [],
        };
      }
      return { response: { version: 1, announcement: 'OK' } };
    }
    if (payload.kind === 'complete') return { response: { version: 1, announcement: 'OK' } };
    if (payload.kind === 'open' || payload.kind === 'render-screen') {
      return { screen: { route: '/chat', title: 'Chat', text: 'Welcome', composer: currentComposer } };
    }
    return {};
  }, {
    config: {
      route: '/chat',
      routes: [{ path: '/chat', actions: ['send', 'attach', 'voice'] }],
      composer: currentComposer,
    },
    openScreen: { route: '/chat', title: 'Chat', text: 'Welcome', composer: currentComposer },
    beforeRuntime: f => { buildSingleLineScreen(f, currentComposer); },
  });

  const form = fixture.screen.querySelector('[data-gfw-composer]');
  const liveInput = form.querySelector('[data-gfw-composer-input]');
  const send = form.querySelector('[data-gfw-composer-send]');

  assert.equal(form.querySelector('[data-gfw-composer-rail]'), null, 'plain bar starts without rail');
  liveInput.focus();
  liveInput.value = 'First message';
  fixture.document.dispatchEvent({ type: 'input', target: liveInput });

  // 1. Send refreshes composer from plain single-line bar -> single-line card with rails.
  fixture.document.dispatchEvent({ type: 'submit', target: form, submitter: send });
  await flush();
  await flush();

  assert.equal(form.querySelector('[data-gfw-composer-input]'), liveInput, 'same live input preserved on upgrade');
  assert.equal(fixture.document.activeElement, liveInput, 'focus restored on upgrade');
  assert.ok(form.querySelector('[data-gfw-composer-rail]'), 'rail container added');
  assert.ok(form.querySelector('[data-gfw-composer-default-submit]'), 'default submit added for single-line card');
  assert.ok(form.querySelector('[data-gfw-composer-action-btn="attach"]'));
  assert.ok(form.querySelector('[data-gfw-composer-action-btn="voice"]'));
  assert.ok(send.querySelector('svg'), 'send upgraded to circular arrow icon');

  // 2. Keep typing, trigger accessory action -> server clears all accessories back to plain bar.
  liveInput.value = 'Draft kept across downgrade';
  fixture.document.dispatchEvent({ type: 'input', target: liveInput });
  fixture.document.dispatchEvent({ type: 'submit', target: form, submitter: form.querySelector('[data-gfw-composer-action-btn="attach"]') });
  await flush();
  await flush();

  assert.equal(form.querySelector('[data-gfw-composer-input]'), liveInput, 'same live input preserved on downgrade');
  assert.equal(fixture.document.activeElement, liveInput, 'focus restored on downgrade');
  assert.equal(liveInput.value, 'Draft kept across downgrade');
  assert.equal(form.querySelector('[data-gfw-composer-rail]'), null, 'rail removed when cleared');
  assert.equal(form.querySelector('[data-gfw-composer-leading]'), null);
  assert.equal(form.querySelector('[data-gfw-composer-trailing]'), null);
  assert.equal(form.querySelector('[data-gfw-composer-default-submit]'), null);
  assert.equal(send.textContent, 'Send', 'send restored to text label');
});

test('WebView composer refresh navigates cleanly when Multiline toggles between false and true', async () => {
  let multiline = false;
  const makeComposer = () => ({
    action: 'send',
    valueKey: 'body',
    placeholder: 'Message',
    sendLabel: 'Send',
    multiline,
  });

  const fixture = await connected(async payload => {
    if (payload.kind === 'action') {
      multiline = true;
      return { response: { version: 1, announcement: 'Switched' } };
    }
    if (payload.kind === 'complete') return { response: { version: 1, announcement: 'Switched' } };
    if (payload.kind === 'open' || payload.kind === 'render-screen') {
      return { screen: { route: '/chat', title: 'Chat', text: 'Welcome', composer: makeComposer() } };
    }
    return {};
  }, {
    config: {
      route: '/chat',
      routes: [{ path: '/chat', actions: ['send'] }],
      composer: makeComposer(),
    },
    openScreen: { route: '/chat', title: 'Chat', text: 'Welcome', composer: makeComposer() },
    beforeRuntime: f => { buildSingleLineScreen(f, makeComposer()); },
  });

  const form = fixture.screen.querySelector('[data-gfw-composer]');
  const input = form.querySelector('[data-gfw-composer-input]');
  const send = form.querySelector('[data-gfw-composer-send]');
  input.value = 'Switch mode';
  fixture.document.dispatchEvent({ type: 'input', target: input });
  fixture.document.dispatchEvent({ type: 'submit', target: form, submitter: send });
  await flush();
  await flush();

  assert.equal(fixture.navigations.length, 1, 'toggling multiline triggers structural navigation');
  assert.equal(fixture.navigations[0][0], '/chat');
});

test('WebView composer header reconciles without clearing draft text and dispatches header button actions', async () => {
  const dispatched = [];
  let hasHeader = true;
  const makeComposer = () => ({
    action: 'send',
    valueKey: 'body',
    placeholder: 'Message',
    sendLabel: 'Send',
    multiline: true,
    header: hasHeader ? {
      kind: 'hstack',
      id: 'quote_row',
      children: [
        { kind: 'text', id: 'quote_txt', text: 'Replying to message #1' },
        { kind: 'button', id: 'quote_dismiss', label: 'Dismiss', action: 'clear_quote' },
      ],
    } : undefined,
  });

  const fixture2 = await connected(async payload => {
    if (payload.kind === 'action') {
      dispatched.push({ action: payload.action, values: payload.values });
      if (payload.action === 'clear_quote') hasHeader = false;
      return { response: { version: 1 } };
    }
    if (payload.kind === 'complete') return { response: { version: 1 } };
    if (payload.kind === 'open' || payload.kind === 'render-screen') {
      return { screen: { route: '/chat', title: 'Chat', text: 'Welcome', composer: makeComposer() } };
    }
    return {};
  }, {
    config: {
      route: '/chat',
      routes: [{ path: '/chat', actions: ['send', 'clear_quote'] }],
      composer: makeComposer(),
    },
    openScreen: { route: '/chat', title: 'Chat', text: 'Welcome', composer: makeComposer() },
    beforeRuntime: f => {
      const { form: fm } = buildMultilineScreen(f, makeComposer());
      const card = fm.children[0];
      const hdr = f.document.createElement('div');
      hdr.setAttribute('data-gfw-composer-header', '');
      const btn = f.document.createElement('button');
      btn.setAttribute('type', 'button');
      btn.setAttribute('data-gfw-view-action', 'clear_quote');
      btn.textContent = 'Dismiss';
      hdr.append(btn);
      card.insertBefore(hdr, card.children[0]);
    },
  });

  const form2 = fixture2.screen.querySelector('[data-gfw-composer]');
  const ta2 = form2.querySelector('[data-gfw-composer-input]');
  ta2.value = 'Unsent draft message';
  fixture2.document.dispatchEvent({ type: 'input', target: ta2 });

  const dismissBtn = form2.querySelector('[data-gfw-composer-header]')?.querySelector('[data-gfw-view-action="clear_quote"]');
  assert.ok(dismissBtn, 'header dismiss button present');
  fixture2.document.dispatchEvent({ type: 'click', target: dismissBtn, preventDefault() {} });
  await flush();
  await flush();
  await flush();

  assert.ok(dispatched.some(d => d.action === 'clear_quote'), 'clicking header button dispatched clear_quote');
  assert.equal(form2.querySelector('[data-gfw-composer-header]'), null, 'header removed on refresh');
  assert.equal(ta2.value, 'Unsent draft message', 'draft text preserved across header removal');
});

test('WebView composer header retains local state and the mounted component across refreshes', async () => {
  let revision = 0;
  let mounts = 0;
  const actions = [];
  const component = () => ({ id: 'header-info', name: 'example.slot/v1', payload: String(revision) });
  const composer = () => ({
    action: 'send',
    multiline: true,
    header: {
      kind: 'vstack', id: 'shared',
      localState: { count: { type: 'number', number: 0 } },
      children: [
        { kind: 'button', id: 'increment', label: 'Increment', localMutation: { key: 'count', op: 'increment' } },
        { kind: 'text', id: 'count', bindings: { textTemplate: 'Header {{count}}' } },
        { kind: 'text', id: 'revision', text: 'Revision ' + revision },
        { kind: 'slot', id: 'slot', componentId: 'header-info' },
      ],
    },
  });
  const screen = () => ({
    route: '/chat', title: 'Chat', text: 'Welcome', composer: composer(), components: [component()],
  });
  const fixture = await connected(async payload => {
    if (payload.kind === 'action') {
      actions.push(payload.action);
      revision++;
      return { response: { version: 1 } };
    }
    if (payload.kind === 'complete') return { response: { version: 1 } };
    if (payload.kind === 'render-screen') return { screen: screen() };
    return {};
  }, {
    config: {
      route: '/chat', routes: [{ path: '/chat', actions: ['send', 'refresh_header'] }],
      componentExtensions: ['example.slot/v1'], composer: composer(),
    },
    openScreen: screen(),
    setup({ window }) {
      window.__gofastr_component_extension_definitions = [{
        name: 'example.slot/v1',
        capabilities: () => ({ 'example.slot/v1': 'available' }),
        mount(container, snapshot) {
          mounts++;
          const update = snapshot => { container.textContent = 'Component ' + snapshot.payload; };
          update(snapshot);
          return { update, dispose() {} };
        },
      }];
    },
    beforeRuntime(f) { buildMultilineScreen(f, composer()); },
  });
  const { document, root } = fixture;
  const form = root.querySelector('[data-gfw-composer]');
  const input = form.querySelector('[data-gfw-composer-input]');
  const header = form.querySelector('[data-gfw-composer-header]');
  const slot = header.querySelector('[data-gfw-component="header-info"]');
  assert.match(header.textContent, /Header 0/);
  assert.equal(slot.textContent, 'Component 0');
  assert.equal(root.querySelectorAll('[data-gfw-component="header-info"]').length, 1);
  assert.equal(mounts, 1);

  input.value = 'Draft';
  input.focus();
  const increment = header.querySelector('button');
  document.dispatchEvent({ type: 'click', target: increment, preventDefault() {} });
  assert.deepEqual(actions, [], 'an increment stays local to the header');
  assert.match(header.textContent, /Header 1/);

  const refresh = document.createElement('button');
  refresh.setAttribute('data-gfw-view-action', 'refresh_header');
  root.append(refresh);
  document.dispatchEvent({ type: 'click', target: refresh, preventDefault() {} });
  await flush();
  await flush();
  assert.deepEqual(actions, ['refresh_header']);
  assert.match(header.textContent, /Header 1/);
  assert.match(header.textContent, /Revision 1/);
  assert.equal(header.querySelector('[data-gfw-component="header-info"]'), slot);
  assert.equal(slot.textContent, 'Component 1');
  assert.equal(mounts, 1);
  assert.equal(form.querySelector('[data-gfw-composer-input]'), input);
  assert.equal(input.value, 'Draft');
  assert.equal(document.activeElement, input);
  fixture.depart();
});

test('WebView composer triggers: popover keyboard nav, inline token serialization, sheet, direct action, and queryAction', async () => {
  const dispatched = [];
  let serverItems = [
    { id: 'u1', label: 'Alice Chen', subtitle: 'Design', badge: 'lead', tint: '#3B82F6', keywords: 'ui ux', insertText: '<@u1>', tokenLabel: '@Alice' },
    { id: 'u2', label: 'Bob Lee', subtitle: 'Infra', badge: 'ops', action: 'invite_member', values: { role: 'editor' } },
  ];
  const makeComposer = () => ({
    action: 'send',
    valueKey: 'body',
    placeholder: 'Message',
    sendLabel: 'Send',
    multiline: true,
    triggers: [
      { prefix: '@', label: 'Members', presentation: 'popover', queryAction: 'search_members', items: serverItems },
      { prefix: '[[', label: 'Docs', presentation: 'sheet', items: [{ id: 'd1', label: 'Launch Plan', insertText: '[[d1]]', tokenLabel: 'Launch Plan', tint: '#10B981' }] },
      { prefix: '/', label: 'Commands', presentation: 'action', action: 'open_commands' },
    ],
  });

  const fixture = await connected(async payload => {
    if (payload.kind === 'action') {
      dispatched.push({ action: payload.action, values: payload.values });
      return { response: { version: 1 } };
    }
    if (payload.kind === 'complete') return { response: { version: 1 } };
    if (payload.kind === 'open' || payload.kind === 'render-screen') {
      return { screen: { route: '/chat', title: 'Chat', text: 'Welcome', composer: makeComposer() } };
    }
    return {};
  }, {
    config: {
      route: '/chat',
      routes: [{ path: '/chat', actions: ['send', 'search_members', 'invite_member', 'open_commands'] }],
      composer: makeComposer(),
    },
    openScreen: { route: '/chat', title: 'Chat', text: 'Welcome', composer: makeComposer() },
    beforeRuntime: f => { buildMultilineScreen(f, makeComposer()); },
  });

  const form = fixture.screen.querySelector('[data-gfw-composer]');
  const textarea = form.querySelector('[data-gfw-composer-input]');
  const send = form.querySelector('[data-gfw-composer-send]');

  // 1. Popover opens on @, ArrowDown moves selection, ArrowUp returns, Enter inserts inline token.
  textarea.value = 'Hi @';
  textarea.selectionStart = 4;
  textarea.selectionEnd = 4;
  fixture.document.dispatchEvent({ type: 'input', target: textarea });
  let pop = form.querySelector('[data-gfw-composer-popover]');
  assert.ok(pop, 'popover opens on @');
  let opts = pop.querySelectorAll('[data-gfw-composer-trigger-item]');
  assert.equal(opts.length, 2);
  assert.equal(opts[0].getAttribute('aria-selected'), 'true');

  let prevented = false;
  fixture.document.dispatchEvent({ type: 'keydown', key: 'ArrowDown', target: textarea, preventDefault() { prevented = true; } });
  assert.equal(prevented, true);
  opts = form.querySelectorAll('[data-gfw-composer-trigger-item]');
  assert.equal(opts[1].getAttribute('aria-selected'), 'true');

  fixture.document.dispatchEvent({ type: 'keydown', key: 'ArrowUp', target: textarea, preventDefault() {} });
  fixture.document.dispatchEvent({ type: 'keydown', key: 'Enter', target: textarea, preventDefault() {} });

  assert.equal(form.querySelector('[data-gfw-composer-popover]'), null, 'Enter selects item and closes popover');
  assert.equal(textarea.value, 'Hi @Alice ', 'display value uses tokenLabel');
  assert.ok(form.querySelector('[data-gfw-composer-token="<@u1>"]'), 'token pill rendered with wire attribute');

  // 2. Submitting form serializes inline token to exact wire insertText!
  textarea.value = 'Hi @Alice please review';
  fixture.document.dispatchEvent({ type: 'input', target: textarea });
  fixture.document.dispatchEvent({ type: 'submit', target: form, submitter: send });
  await flush();
  await flush();
  await flush();
  const sent = dispatched.find(d => d.action === 'send');
  assert.ok(sent, 'send action dispatched');
  assert.equal(sent.values.body, 'Hi <@u1> please review', 'inline token serialized to wire insertText on submit');
  assert.equal(textarea.value, '', 'input cleared after send');
  assert.equal(form.querySelector('[data-gfw-composer-tokens]'), null, 'token pills cleared after send');

  // 3. Action-only item removes trigger query and dispatches item.action with values + trigger + itemId.
  textarea.value = 'Ask @ops';
  textarea.selectionStart = 8;
  textarea.selectionEnd = 8;
  fixture.document.dispatchEvent({ type: 'input', target: textarea });
  opts = form.querySelectorAll('[data-gfw-composer-trigger-item]');
  assert.equal(opts.length, 1);
  assert.equal(opts[0].getAttribute('data-gfw-composer-trigger-item'), 'u2');
  fixture.document.dispatchEvent({ type: 'keydown', key: 'Enter', target: textarea, preventDefault() {} });
  await flush();
  await flush();
  assert.equal(textarea.value, 'Ask ', 'action-only item removes trigger query');
  const invited = dispatched.find(d => d.action === 'invite_member');
  assert.ok(invited, 'invite_member dispatched');
  assert.equal(invited.values.role, 'editor');
  assert.equal(invited.values.trigger, '@');
  assert.equal(invited.values.itemId, 'u2');

  // 4. Escape dismisses popover cleanly.
  textarea.value = 'Ping @al';
  textarea.selectionStart = 8;
  textarea.selectionEnd = 8;
  fixture.document.dispatchEvent({ type: 'input', target: textarea });
  assert.ok(form.querySelector('[data-gfw-composer-popover]'));
  fixture.document.dispatchEvent({ type: 'keydown', key: 'Escape', target: textarea, preventDefault() {} });
  assert.equal(form.querySelector('[data-gfw-composer-popover]'), null, 'Escape dismisses popover');

  // 5. Sheet trigger [[ opens searchable modal sheet, Enter inserts token.
  textarea.value = 'See [[Launch';
  textarea.selectionStart = 12;
  textarea.selectionEnd = 12;
  fixture.document.dispatchEvent({ type: 'input', target: textarea });
  const sheet = fixture.root.querySelector('[data-gfw-composer-sheet]');
  assert.ok(sheet, 'sheet opens on [[');
  const search = sheet.querySelector('[data-gfw-composer-sheet-search]');
  assert.equal(search.value, 'Launch');
  fixture.document.dispatchEvent({ type: 'keydown', key: 'Enter', target: search, preventDefault() {} });
  assert.equal(fixture.root.querySelector('[data-gfw-composer-sheet]'), null, 'sheet closes on Enter');
  assert.equal(textarea.value, 'See Launch Plan ', 'sheet item inserted tokenLabel');

  // 6. Direct action trigger / removes prefix and dispatches immediately without picker.
  textarea.value = '/';
  textarea.selectionStart = 1;
  textarea.selectionEnd = 1;
  fixture.document.dispatchEvent({ type: 'input', target: textarea });
  await flush();
  await flush();
  assert.equal(textarea.value, '', 'action trigger removes prefix');
  assert.equal(form.querySelector('[data-gfw-composer-popover]'), null);
  const cmd = dispatched.find(d => d.action === 'open_commands');
  assert.ok(cmd && cmd.values.trigger === '/', 'direct action trigger dispatched with trigger=/');

  // 7. Debounced queryAction dispatches {trigger, query}.
  textarea.value = '@ali';
  textarea.selectionStart = 4;
  textarea.selectionEnd = 4;
  fixture.document.dispatchEvent({ type: 'input', target: textarea });
  fixture.tick(180);
  await flush();
  await flush();
  const queryCall = dispatched.find(d => d.action === 'search_members' && d.values.query === 'ali');
  assert.ok(queryCall && queryCall.values.trigger === '@', 'debounced queryAction dispatched');
});
