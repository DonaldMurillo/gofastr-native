const assert = require('node:assert/strict');
const { test } = require('node:test');
const { connected, flush } = require('./test-dom.cjs');

test('view/v1 buttons, tap gestures, switches, and destination links dispatch through the WebView runtime', async () => {
  const actions = [];
  const fixture = await connected(async (cmd) => {
    if (cmd.kind === 'action') {
      actions.push({ action: cmd.action, values: { ...(cmd.values || {}) } });
      return {
        version: 1,
        revision: cmd.revision,
        response: { version: 1, announcement: 'Updated' },
      };
    }
    if (cmd.kind === 'complete') {
      return {
        version: 1,
        revision: cmd.revision,
        response: { version: 1, announcement: 'Updated' },
      };
    }
    return {};
  }, {
    config: {
      route: '/board',
      routes: [
        { path: '/board', actions: ['inc', 'toggle'] },
        { path: '/details', actions: [] },
      ],
    },
  });

  const viewRoot = fixture.document.createElement('div');
  viewRoot.style = {};
  viewRoot.setAttribute('data-gfw-view', '');

  const btn = fixture.document.createElement('button');
  btn.setAttribute('type', 'button');
  btn.setAttribute('data-gfw-view-action', 'inc');
  btn.setAttribute('data-gfw-view-values', JSON.stringify({ seat: 'p1', delta: '2' }));
  viewRoot.append(btn);

  const sw = fixture.document.createElement('input');
  sw.setAttribute('type', 'checkbox');
  sw.setAttribute('data-gfw-view-switch', 'toggle');
  sw.setAttribute('data-gfw-view-values', JSON.stringify({ key: 'awake' }));
  sw.checked = true;
  viewRoot.append(sw);

  const link = fixture.document.createElement('a');
  link.setAttribute('href', '/details');
  link.setAttribute('data-gfw-view-dest', '/details');
  viewRoot.append(link);

  fixture.root.append(viewRoot);

  // 1. Click view button -> dispatches "inc" with parsed values
  btn.click();
  await flush();
  await flush();
  assert.equal(actions.length, 1);
  assert.equal(actions[0].action, 'inc');
  assert.equal(actions[0].values.seat, 'p1');
  assert.equal(actions[0].values.delta, '2');

  // 2. Toggle view switch -> dispatches "toggle" with checked="true"
  fixture.document.dispatchEvent({ type: 'change', target: sw });
  await flush();
  await flush();
  assert.equal(actions.length, 2);
  assert.equal(actions[1].action, 'toggle');
  assert.equal(actions[1].values.key, 'awake');
  assert.equal(actions[1].values.checked, 'true');

  // 3. Click destination link -> navigates via runtime
  link.click();
  await flush();
  assert.ok(fixture.navigations.some((nav) => nav[0] === '/details'), 'expected navigation to /details');

  fixture.depart();
});

test('view/v1 hydrates CSP-safe data-gfw-vstyle, enforces GuardInset, fires OnHold repeat, and completes DragSource->DropTarget', async () => {
  const actions = [];
  const fixture = await connected(async (cmd) => {
    if (cmd.kind === 'action') {
      actions.push({ action: cmd.action, values: { ...(cmd.values || {}) } });
      return {
        version: 1,
        revision: cmd.revision,
        response: { version: 1, announcement: 'Updated' },
      };
    }
    if (cmd.kind === 'complete') {
      return {
        version: 1,
        revision: cmd.revision,
        response: { version: 1, announcement: 'Updated' },
      };
    }
    return {};
  }, {
    config: {
      route: '/gestures',
      routes: [
        { path: '/gestures', actions: ['tap', 'hold', 'drop'] },
      ],
    },
  });

  const viewRoot = fixture.document.createElement('div');
  viewRoot.style = {};
  viewRoot.setAttribute('data-gfw-view', '');
  viewRoot.setAttribute('data-gfw-vstyle', 'display:flex;flex-direction:column;background:linear-gradient(135deg, #111111 0%, #222222 100%);border:2.00px solid #38BDF8');

  const tapBox = fixture.document.createElement('div');
  tapBox.setAttribute('data-gfw-view-action', 'tap');
  tapBox.setAttribute('data-gfw-guard-inset', '20');
  tapBox.setAttribute('data-gfw-hold-action', 'hold');
  tapBox.setAttribute('data-gfw-hold-delay', '50');
  tapBox.setAttribute('data-gfw-hold-repeat', '50');
  tapBox.getBoundingClientRect = () => ({ left: 0, top: 0, right: 100, bottom: 100, width: 100, height: 100 });
  viewRoot.append(tapBox);

  const dragBox = fixture.document.createElement('div');
  dragBox.setAttribute('data-gfw-draggable', 'poison');
  dragBox.getBoundingClientRect = () => ({ left: 0, top: 120, right: 100, bottom: 180, width: 100, height: 60 });
  viewRoot.append(dragBox);

  const dropBox = fixture.document.createElement('div');
  dropBox.setAttribute('data-gfw-droptarget', 'drop');
  dropBox.setAttribute('data-gfw-drop-id', 'target-1');
  dropBox.setAttribute('data-gfw-drop-values', JSON.stringify({ zone: 'alpha' }));
  dropBox.getBoundingClientRect = () => ({ left: 0, top: 200, right: 100, bottom: 280, width: 100, height: 80 });
  viewRoot.append(dropBox);

  fixture.root.append(viewRoot);
  fixture.mutate();
  await flush();

  // 1. CSP-safe vstyle hydration applied via CSSOM
  assert.equal(viewRoot.style.display, 'flex');
  assert.equal(viewRoot.style['flex-direction'], 'column');
  assert.ok(String(viewRoot.style.background).includes('linear-gradient'));
  assert.equal(viewRoot.style.border, '2.00px solid #38BDF8');

  // 2. GuardInset ignores edge click (x=5 inside 20px inset), allows center click (x=50, y=50)
  fixture.document.dispatchEvent({ type: 'click', target: tapBox, clientX: 5, clientY: 50, detail: 1, preventDefault() {} });
  await flush();
  await flush();
  assert.equal(actions.length, 0, 'edge click inside guardInset should be ignored');

  fixture.document.dispatchEvent({ type: 'click', target: tapBox, clientX: 50, clientY: 50, detail: 1, preventDefault() {} });
  await flush();
  await flush();
  assert.equal(actions.length, 1);
  assert.equal(actions[0].action, 'tap');

  // 3. OnHold repeat fires multiple times while pointer stays down (using fake timers)
  fixture.document.dispatchEvent({ type: 'pointerdown', target: tapBox, pointerId: 1, button: 0, clientX: 50, clientY: 50, preventDefault() {} });
  assert.equal(fixture.tick(50), true, 'expected initial hold timer');
  await flush();
  await flush();
  assert.equal(fixture.tick(50), true, 'expected repeat hold timer');
  await flush();
  await flush();
  fixture.document.dispatchEvent({ type: 'pointerup', target: tapBox, pointerId: 1, clientX: 50, clientY: 50, preventDefault() {} });
  await flush();
  const holdCount = actions.filter((a) => a.action === 'hold').length;
  assert.equal(holdCount, 2, `expected 2 repeated hold actions, got ${holdCount}`);

  // 4. Draggable -> DropTarget dispatches drop action with dragPayload, dropTarget, count, remove
  fixture.document.dispatchEvent({ type: 'pointerdown', target: dragBox, pointerId: 2, button: 0, clientX: 50, clientY: 150, preventDefault() {} });
  fixture.document.dispatchEvent({ type: 'pointermove', target: dragBox, pointerId: 2, clientX: 50, clientY: 240, preventDefault() {} });
  fixture.document.dispatchEvent({ type: 'pointerup', target: dragBox, pointerId: 2, clientX: 50, clientY: 240, preventDefault() {} });
  await flush();
  await flush();
  const dropAction = actions.find((a) => a.action === 'drop');
  assert.ok(dropAction, 'expected drop action to fire');
  assert.equal(dropAction.values.dragPayload, 'poison');
  assert.equal(dropAction.values.dropTarget, 'target-1');
  assert.equal(dropAction.values.zone, 'alpha');
  assert.equal(dropAction.values.count, '1');
  assert.equal(dropAction.values.remove, 'false');

  fixture.depart();
});

test('slotted components inside data-gfw-view clear Loading text and mount in place without duplicating', async () => {
  const fixture = await connected(async () => ({}), {
    config: {
      route: '/slot',
      componentExtensions: ['example.slot/v1'],
      routes: [{ path: '/slot', actions: [] }],
    },
    openScreen: {
      components: [{ id: 'slot-qr', name: 'example.slot/v1', payload: '{"ok":true}' }],
    },
    setup({ window, root, document }) {
      window.__gofastr_component_extension_definitions = [{
        name: 'example.slot/v1',
        capabilities: () => ({ 'example.slot/v1': 'available' }),
        mount(container) {
          const el = document.createElement('span');
          el.textContent = 'Mounted OK';
          container.replaceChildren(el);
          return { update() {}, dispose() { el.remove(); } };
        },
      }];
      const viewRoot = document.createElement('div');
      viewRoot.setAttribute('data-gfw-view', '');
      const slotHost = document.createElement('div');
      slotHost.setAttribute('data-gfw-component', 'slot-qr');
      slotHost.setAttribute('data-gfw-component-name', 'example.slot/v1');
      slotHost.textContent = 'Loading component…';
      viewRoot.append(slotHost);
      root.append(viewRoot);
    },
  });

  await flush();
  await flush();
  const hosts = fixture.root.querySelectorAll('[data-gfw-component="slot-qr"]');
  assert.equal(hosts.length, 1, 'slotted component should not be duplicated');
  assert.equal(hosts[0].textContent, 'Mounted OK');
  assert.ok(!fixture.root.textContent.includes('Loading component…'), 'Loading placeholder should be cleared');
  fixture.depart();
});

test('unsupported extension service settles cleanly as unsupported without busy race', async () => {
  const settled = [];
  const fixture = await connected(async (cmd) => {
    if (cmd.kind === 'action') {
      return {
        version: 1,
        revision: cmd.revision,
        serviceId: 'svc-1',
        response: {
          version: 1,
          service: { id: 'nearby', extension: { name: 'gofastr.nearby/v1', payload: '{}' } },
        },
      };
    }
    if (cmd.kind === 'service-result') {
      settled.push(cmd.serviceResult);
      return {
        version: 1,
        revision: cmd.revision,
        response: { version: 1, announcement: 'Settled unsupported' },
      };
    }
    if (cmd.kind === 'complete') {
      if (settled.length > 0) {
        return { version: 1, revision: cmd.revision, response: { version: 1, announcement: 'Settled unsupported' } };
      }
      return {
        version: 1,
        revision: cmd.revision,
        serviceId: 'svc-1',
        response: {
          version: 1,
          service: { id: 'nearby', extension: { name: 'gofastr.nearby/v1', payload: '{}' } },
        },
      };
    }
    return {};
  }, {
    config: {
      route: '/nearby',
      routes: [{ path: '/nearby', actions: ['start'] }],
    },
  });

  const viewRoot = fixture.document.createElement('div');
  viewRoot.style = {};
  viewRoot.setAttribute('data-gfw-view', '');
  const btn = fixture.document.createElement('button');
  btn.setAttribute('type', 'button');
  btn.setAttribute('data-gfw-view-action', 'start');
  viewRoot.append(btn);
  fixture.root.append(viewRoot);

  btn.click();
  await flush();
  await flush();
  await flush();
  assert.equal(settled.length, 1, 'expected unsupported service-result to settle');
  assert.equal(settled[0].status, 'unsupported');
  fixture.depart();
});

test('keyboard Enter/Space on view/v1 card preserves focus across same-route refresh', async () => {
  const actions = [];
  const fixture = await connected(async (cmd) => {
    if (cmd.kind === 'action') {
      actions.push(cmd.action);
      return { version: 1, revision: cmd.revision, response: { version: 1, announcement: 'Tapped' } };
    }
    if (cmd.kind === 'complete') {
      return { version: 1, revision: cmd.revision, response: { version: 1, announcement: 'Tapped' } };
    }
    return {};
  }, {
    config: {
      route: '/cards',
      routes: [{ path: '/cards', actions: ['tap'] }],
    },
  });

  const makeCard = (label) => {
    const viewRoot = fixture.document.createElement('div');
    viewRoot.setAttribute('data-gfw-view', '');
    const card = fixture.document.createElement('div');
    card.setAttribute('role', 'button');
    card.setAttribute('tabindex', '0');
    card.setAttribute('data-gfw-vid', 'tap-card');
    card.setAttribute('data-gfw-view-action', 'tap');
    card.textContent = label;
    viewRoot.append(card);
    return { viewRoot, card };
  };

  const first = makeCard('Taps: 0');
  fixture.root.append(first.viewRoot);
  first.card.focus();
  assert.equal(fixture.document.activeElement, first.card);

  // Press Enter on focused card -> triggers action + same-route refresh
  fixture.document.dispatchEvent({ type: 'keydown', key: 'Enter', target: first.card, preventDefault() {} });
  await flush();
  await flush();
  assert.equal(actions.length, 1);

  // Simulate SPA swap replacing the view tree and moving focus to <main> before gofastr:navigate
  const main = fixture.document.createElement('main');
  fixture.document.body.append(main);
  first.viewRoot.remove();
  const second = makeCard('Taps: 1');
  fixture.root.append(second.viewRoot);
  main.focus();
  assert.equal(fixture.document.activeElement, main);

  fixture.window.dispatchEvent({ type: 'gofastr:navigate', detail: { prevPath: '/cards' } });
  await flush();
  assert.equal(fixture.document.activeElement, second.card, 'expected focus to restore onto refreshed tap card');

  // Press Space on the restored focused card -> activates again
  fixture.document.dispatchEvent({ type: 'keydown', key: ' ', target: fixture.document.activeElement, preventDefault() {} });
  await flush();
  await flush();
  assert.equal(actions.length, 2, 'expected Space to activate restored card a second time');
  fixture.depart();
});

test('view-patch/v1 applies incremental refresh-view patches in place without replacing keyed DOM nodes', async () => {
  const initialView = {
    kind: 'vstack',
    id: 'root',
    children: [
      { kind: 'text', id: 'drop0', text: 'TEMP' },
      { kind: 'text', id: 'score', text: '40' },
      { kind: 'badge', id: 'status', label: 'READY' },
      { kind: 'button', id: 'inc-btn', label: 'Inc', action: 'inc', values: { step: '1' } },
    ],
  };
  const actions = [];
  let refreshCount = 0;
  const fixture = await connected(async (cmd) => {
    if (cmd.kind === 'action') {
      actions.push({ action: cmd.action, values: { ...(cmd.values || {}) } });
      return { version: 1, revision: cmd.revision, response: { version: 1, announcement: 'Updated' } };
    }
    if (cmd.kind === 'complete') {
      return { version: 1, revision: cmd.revision, response: { version: 1, announcement: 'Updated' } };
    }
    if (cmd.kind === 'refresh-view') {
      refreshCount++;
      if (refreshCount === 1) {
        assert.equal(cmd.viewRevision, 1);
        return {
          version: 1,
          revision: cmd.revision,
          changed: true,
          dataVersion: 'v2',
          viewRevision: 2,
          viewPatch: {
            baseRevision: 1,
            ops: [
              { op: 'remove', path: [], index: 0 },
              { op: 'reorder', path: [], order: [1, 0, 2] },
              { op: 'insert', path: [], index: 0, node: { kind: 'text', id: 'ins0', text: 'FIRST' } },
              { op: 'set-label', path: [1], label: 'LIVE' },
              { op: 'set-text', path: [2], text: '39' },
              { op: 'set-label', path: [3], label: 'Boost' },
              { op: 'set-gestures', path: [3], action: 'boost', values: { step: '5' } },
            ],
          },
        };
      }
      assert.equal(cmd.viewRevision, 2);
      if (refreshCount === 3) {
        return { changed: true, viewRevision: 4, viewPatch: {
          baseRevision: 3, ops: [{ op: 'set-label', path: [3], label: 'Wrong baseline' }],
        } };
      }
      return { version: 1, revision: cmd.revision, changed: false, dataVersion: 'v2', viewRevision: 2 };
    }
    return {};
  }, {
    config: {
      route: '/patch',
      routes: [{ path: '/patch', actions: ['inc', 'boost'] }],
    },
    openScreen: { view: initialView },
    openReply: { viewRevision: 1 },
  });

  const helloCmd = fixture.commands.find((c) => c.kind === 'hello');
  assert.equal(helloCmd?.hello?.capabilities?.['view-patch/v1'], 'available', 'expected view-patch/v1 capability');

  const viewRoot = fixture.document.createElement('div');
  viewRoot.setAttribute('data-gfw-view', '');
  const stack = fixture.document.createElement('div');
  stack.setAttribute('data-gfw-vkind', 'vstack');
  stack.setAttribute('data-gfw-vid', 'root');

  const drop0El = fixture.document.createElement('div');
  drop0El.setAttribute('data-gfw-vkind', 'text');
  drop0El.setAttribute('data-gfw-vid', 'drop0');
  drop0El.textContent = 'TEMP';

  const scoreEl = fixture.document.createElement('div');
  scoreEl.setAttribute('data-gfw-vkind', 'text');
  scoreEl.setAttribute('data-gfw-vid', 'score');
  scoreEl.textContent = '40';

  const statusEl = fixture.document.createElement('span');
  statusEl.setAttribute('data-gfw-vkind', 'badge');
  statusEl.setAttribute('data-gfw-vid', 'status');
  statusEl.textContent = 'READY';

  const btnEl = fixture.document.createElement('button');
  btnEl.setAttribute('type', 'button');
  btnEl.setAttribute('data-gfw-vkind', 'button');
  btnEl.setAttribute('data-gfw-vid', 'inc-btn');
  btnEl.setAttribute('data-gfw-view-action', 'inc');
  btnEl.setAttribute('data-gfw-view-values', JSON.stringify({ step: '1' }));
  btnEl.textContent = 'Inc';

  stack.append(drop0El, scoreEl, statusEl, btnEl);
  viewRoot.append(stack);
  fixture.root.append(viewRoot);

  btnEl.click();
  await flush();
  await flush();

  assert.equal(refreshCount, 1, 'expected refresh-view command after action');
  assert.equal(fixture.navigations.length, 0, 'in-place patch should not trigger full-page navigation');
  assert.equal(stack.children.length, 4, 'expected 4 children after index-0 remove + insert');
  assert.equal(stack.children[0].textContent, 'FIRST');
  assert.strictEqual(stack.children[1], statusEl, 'reordered keyed badge element should be reused in place');
  assert.strictEqual(stack.children[2], scoreEl, 'reordered keyed score element should be reused in place');
  assert.strictEqual(stack.children[3], btnEl, 'keyed button element should be reused in place');
  assert.equal(statusEl.textContent, 'LIVE');
  assert.equal(scoreEl.textContent, '39');
  assert.equal(btnEl.textContent, 'Boost');

  // Clicking the retained button must now invoke the patched action and values ("boost", step="5").
  btnEl.click();
  await flush();
  await flush();
  assert.equal(actions.length, 2);
  assert.equal(actions[1].action, 'boost');
  assert.equal(actions[1].values.step, '5');

  btnEl.click();
  await flush();
  await flush();
  assert.equal(refreshCount, 3);
  assert.equal(btnEl.textContent, 'Boost', 'mismatched patch must leave the mounted tree alone');
  assert.equal(fixture.navigations.length, 1, 'mismatched patch should request a full refresh');
  fixture.depart();
});

test('data-gfw-motion drives pan transform, composed self/cross-node bindings, snap settle, and onSnap action', async () => {
  const actions = [];
  const fixture = await connected(async (cmd) => {
    if (cmd.kind === 'action') {
      actions.push({ action: cmd.action, values: { ...(cmd.values || {}) } });
      return { version: 1, revision: cmd.revision, response: { version: 1, announcement: 'Snapped' } };
    }
    if (cmd.kind === 'complete') {
      return { version: 1, revision: cmd.revision, response: { version: 1, announcement: 'Snapped' } };
    }
    return {};
  }, {
    config: {
      route: '/motion',
      routes: [{ path: '/motion', actions: ['snap'] }],
    },
  });

  const viewRoot = fixture.document.createElement('div');
  viewRoot.setAttribute('data-gfw-view', '');

  const header = fixture.document.createElement('div');
  header.style = {};
  header.setAttribute('data-gfw-vid', 'hdr');
  header.textContent = 'Header';

  const drawer = fixture.document.createElement('div');
  drawer.style = {};
  drawer.setAttribute('data-gfw-vid', 'drawer');
  drawer.setAttribute('data-gfw-motion', JSON.stringify({
    axis: 'x',
    minX: -120,
    maxX: 0,
    rubberBand: true,
    snapPoints: [{ id: 'closed', x: 0 }, { id: 'open', x: -120 }],
    initialSnapId: 'closed',
    onSnap: { action: 'snap', values: { side: 'right' } },
    bindings: [
      { targetId: 'hdr', input: 'progress', property: 'opacity', inputMin: 0, inputMax: 1, outputMin: 0.4, outputMax: 1.0, clamp: true },
      { input: 'press', property: 'scale', inputMin: 0, inputMax: 1, outputMin: 1.0, outputMax: 0.95, clamp: true },
      { input: 'tx', property: 'rotationDeg', inputMin: -120, inputMax: 0, outputMin: -6, outputMax: 0, clamp: true },
    ],
  }));

  viewRoot.append(header, drawer);
  fixture.root.append(viewRoot);
  fixture.mutate();
  await flush();

  // Initial closed snap at x=0 -> progress = 1.0 -> header opacity 1.000, drawer composed transform keeps translate3d + rotate + scale
  assert.equal(drawer.style.transform, 'translate3d(0.00px, 0.00px, 0) rotate(0.0deg) scale(1.000)');
  assert.equal(header.style.opacity, '1.000');

  // Pan left by 90px -> drawer composes pan translate3d + rotationDeg + press scale into one transform
  fixture.document.dispatchEvent({ type: 'pointerdown', target: drawer, pointerId: 7, button: 0, clientX: 200, clientY: 50, preventDefault() {} });
  fixture.document.dispatchEvent({ type: 'pointermove', target: drawer, pointerId: 7, clientX: 110, clientY: 50, preventDefault() {} });
  assert.equal(drawer.style.transform, 'translate3d(-90.00px, 0.00px, 0) rotate(-4.5deg) scale(0.950)');
  assert.equal(header.style.opacity, '0.550');

  // Release -> settles to "open" (-120), restores scale to 1.000, and dispatches onSnap action
  fixture.document.dispatchEvent({ type: 'pointerup', target: drawer, pointerId: 7, clientX: 110, clientY: 50, preventDefault() {} });
  await flush();
  await flush();
  assert.equal(drawer.style.transform, 'translate3d(-120.00px, 0.00px, 0) rotate(-6.0deg) scale(1.000)');
  assert.equal(header.style.opacity, '0.400');
  assert.equal(actions.length, 1);
  assert.equal(actions[0].action, 'snap');
  assert.equal(actions[0].values.side, 'right');
  assert.equal(actions[0].values.snapId, 'open');
  assert.equal(actions[0].values.x, '-120');

  fixture.depart();
});

test('a detached motion settle cannot dispatch on another screen', async () => {
  const actions = [];
  const frames = [];
  const fixture = await connected(async (cmd) => {
    if (cmd.kind === 'open') return { instance: 'replacement', screen: {} };
    if (cmd.kind === 'action') actions.push(cmd);
    return {};
  }, {
    config: { route: '/motion', routes: [{ path: '/motion', actions: ['snap'] }] },
    beforeRuntime({ context }) {
      context.requestAnimationFrame = callback => frames.push(callback);
    },
  });
  const drawer = fixture.document.createElement('div');
  drawer.style = {};
  drawer.setAttribute('data-gfw-motion', JSON.stringify({
    axis: 'x', minX: -120, maxX: 0, springDurationMs: 50,
    snapPoints: [{ id: 'closed', x: 0 }, { id: 'open', x: -120 }],
    onSnap: { action: 'snap' },
  }));
  fixture.root.append(drawer);
  for (const [type, clientX] of [['pointerdown', 200], ['pointermove', 110], ['pointerup', 110]]) {
    fixture.document.dispatchEvent({ type, target: drawer, pointerId: 7, button: 0, clientX, clientY: 50, preventDefault() {} });
  }
  assert.equal(frames.length, 1, 'snap should have scheduled an animation');

  const replacement = fixture.document.createElement('div');
  replacement.setAttribute('data-gfw-screen', '');
  replacement.dataset.gfwConfig = fixture.root.dataset.gfwConfig;
  const form = fixture.document.createElement('form');
  form.setAttribute('data-gfw-form', '');
  const status = fixture.document.createElement('div');
  status.setAttribute('data-gfw-status', '');
  replacement.append(form, status);
  fixture.document.body.append(replacement);
  fixture.depart();
  await flush();
  assert.equal(replacement.dataset.gfwInstance, 'replacement', 'new screen should be active');
  fixture.context.Date = class extends Date { static now() { return Date.now() + 1000; } };
  frames.shift()();
  await flush();
  assert.equal(frames.length, 0, 'the detached animation should stop');
  assert.equal(actions.length, 0, 'a removed node must not dispatch on the replacement screen');
  replacement.remove();
  fixture.mutate();
});
