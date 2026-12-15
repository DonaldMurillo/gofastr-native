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

const actionResponder = (actions) => async (cmd) => {
  if (cmd.kind === 'action') {
    // Drop the fixture form's own field; the view action values are what matter here.
    const { title: _title, ...values } = cmd.values || {};
    actions.push({ action: cmd.action, values });
    return { version: 1, revision: cmd.revision, response: { version: 1, announcement: 'Updated' } };
  }
  if (cmd.kind === 'complete') {
    return { version: 1, revision: cmd.revision, response: { version: 1, announcement: 'Updated' } };
  }
  return {};
};

const el = (doc, tag, attrs = {}, text) => {
  const node = doc.createElement(tag);
  for (const [name, value] of Object.entries(attrs)) node.setAttribute(name, value);
  if (text !== undefined) node.textContent = text;
  return node;
};

const barLabels = (host) => {
  const bar = host.children.find((child) => child.hasAttribute('data-gfw-a11y'));
  return bar ? bar.children.map((button) => button.textContent) : null;
};
const barButton = (host, label) => host.children.find((child) => child.hasAttribute('data-gfw-a11y'))
  .children.find((button) => button.textContent === label);

test('view/v1 group hosts expose keyboard actions for tap, hold, drop, remove and snap with pointer-path values', async () => {
  const actions = [];
  const fixture = await connected(actionResponder(actions), {
    config: { route: '/a11y', routes: [{ path: '/a11y', actions: ['tap', 'hold', 'reset', 'seat', 'discard', 'snap'] }] },
  });
  const doc = fixture.document;
  const viewRoot = el(doc, 'div', { 'data-gfw-view': '' });
  const card = el(doc, 'div', {
    'data-gfw-vid': 'card', 'data-gfw-vkind': 'box', role: 'group', 'data-gfw-a11y-host': '',
    'data-gfw-view-action': 'tap', 'data-gfw-view-values': JSON.stringify({ seat: 'p1' }),
    'data-gfw-hold-action': 'hold', 'data-gfw-hold-values': JSON.stringify({ seat: 'p1', long: 'true' }),
    'data-gfw-draggable': 'chip-7', 'data-gfw-multi-remove': 'true', 'data-gfw-exclude-target': 'trash',
    'data-gfw-vchecked': '', 'data-gfw-vhint': 'Counts one point',
  });
  card.append(
    el(doc, 'div', { 'data-gfw-vkind': 'text' }, 'Seven'),
    el(doc, 'div', { 'data-gfw-vkind': 'vector', 'aria-hidden': 'true' }),
    el(doc, 'button', { type: 'button', 'data-gfw-vkind': 'button', 'data-gfw-view-action': 'reset' }, 'Reset'),
  );
  const seatA = el(doc, 'div', { 'data-gfw-droptarget': 'seat', 'data-gfw-drop-id': 'seatA', 'data-gfw-drop-banner': 'Seat A', 'data-gfw-drop-values': JSON.stringify({ table: '1' }) });
  const seatB = el(doc, 'div', { 'data-gfw-droptarget': 'seat', 'data-gfw-drop-id': 'seat_b' });
  const trash = el(doc, 'div', { 'data-gfw-droptarget': 'discard', 'data-gfw-drop-id': 'trash' });
  const closed = el(doc, 'div', { 'data-gfw-droptarget': 'seat', 'data-gfw-drop-id': 'closed', 'data-gfw-vdisabled': '' });
  const lockedBtn = el(doc, 'button', { type: 'button', disabled: '', 'data-gfw-droptarget': 'seat', 'data-gfw-drop-id': 'locked_btn', 'data-gfw-drop-banner': 'Locked button' }, 'Locked button');
  seatA.getBoundingClientRect = () => ({ left: 0, top: 200, right: 100, bottom: 260, width: 100, height: 60 });
  seatB.getBoundingClientRect = () => ({ left: 0, top: 300, right: 100, bottom: 360, width: 100, height: 60 });
  trash.getBoundingClientRect = () => ({ left: 0, top: 400, right: 100, bottom: 460, width: 100, height: 60 });
  closed.getBoundingClientRect = () => ({ left: 0, top: 500, right: 100, bottom: 560, width: 100, height: 60 });
  lockedBtn.getBoundingClientRect = () => ({ left: 0, top: 600, right: 100, bottom: 660, width: 100, height: 60 });
  const drawer = el(doc, 'div', {
    'data-gfw-vid': 'drawer', role: 'group', 'data-gfw-a11y-host': '', 'aria-label': 'Row',
    'data-gfw-motion': JSON.stringify({
      axis: 'x', minX: -120, maxX: 0,
      snapPoints: [{ id: 'closed', x: 0 }, { id: 'half-open', x: -60.4 }, { x: 4 }],
      onSnap: { action: 'snap', values: { row: 'r1' } },
    }),
  });
  drawer.style = {};
  viewRoot.append(card, seatA, seatB, trash, closed, lockedBtn, drawer);
  fixture.root.append(viewRoot);
  fixture.mutate();
  await flush();

  assert.ok(card.children[0].hasAttribute('data-gfw-a11y'), 'actions bar should be the host\'s first child');
  assert.deepEqual(barLabels(card), ['Seven', 'Hold', 'Drop on Seat A', 'Remove from Seat A', 'Drop on seat b', 'Remove from seat b']);
  const primary = barButton(card, 'Seven');
  assert.equal(primary.tagName, 'BUTTON');
  assert.equal(primary.getAttribute('aria-pressed'), 'true');
  assert.equal(primary.getAttribute('aria-description'), 'Counts one point');
  assert.equal(primary.getAttribute('data-gfw-a11y-for'), 'card');
  assert.deepEqual(barLabels(drawer), ['Move to closed', 'Move to half open']);

  const run = async (button) => {
    button.focus();
    button.click();
    await flush();
    await flush();
  };
  // A pointer click on the primary button must not start the host's drag.
  for (const type of ['pointerdown', 'pointerup']) {
    doc.dispatchEvent({ type, target: primary, pointerId: 1, button: 0, clientX: 10, clientY: 10, preventDefault() {} });
  }
  await run(primary);
  await run(barButton(card, 'Hold'));
  await run(barButton(card, 'Drop on Seat A'));
  await run(barButton(card, 'Remove from Seat A'));
  await run(barButton(drawer, 'Move to half open'));
  assert.deepEqual(actions, [
    { action: 'tap', values: { seat: 'p1' } },
    { action: 'hold', values: { seat: 'p1', long: 'true' } },
    { action: 'seat', values: { table: '1', dragPayload: 'chip-7', dropTarget: 'seatA', count: '1', remove: 'false' } },
    { action: 'seat', values: { table: '1', dragPayload: 'chip-7', dropTarget: 'seatA', count: '-1', remove: 'true' } },
    { action: 'snap', values: { row: 'r1', snapId: 'half-open', x: '-60', y: '0' } },
  ]);
  assert.equal(drawer.style.transform, 'translate3d(-60.40px, 0.00px, 0)');

  // Hydrating again keeps the same buttons, so keyboard focus survives refreshes.
  const before = card.children[0].children.slice();
  fixture.mutate();
  await flush();
  assert.deepEqual(card.children[0].children, before);

  // The pointer path skips the ExcludeTargetID and disabled targets (including native disabled buttons), and outlines the hovered target.
  actions.length = 0;
  for (const [y, expectHover] of [[430, false], [530, false], [630, false], [330, true]]) {
    fixture.document.dispatchEvent({ type: 'pointerdown', target: card.children[1], pointerId: 4, button: 0, clientX: 50, clientY: 20, preventDefault() {} });
    fixture.document.dispatchEvent({ type: 'pointermove', target: card.children[1], pointerId: 4, clientX: 50, clientY: y, preventDefault() {} });
    assert.equal(seatB.hasAttribute('data-gfw-drop-hover'), expectHover);
    assert.equal(trash.hasAttribute('data-gfw-drop-hover') || closed.hasAttribute('data-gfw-drop-hover') || lockedBtn.hasAttribute('data-gfw-drop-hover'), false);
    fixture.document.dispatchEvent({ type: 'pointerup', target: card.children[1], pointerId: 4, clientX: 50, clientY: y, preventDefault() {} });
    assert.equal(seatB.hasAttribute('data-gfw-drop-hover'), false, 'drop hover should clear on release');
    fixture.timers.clear();
    await flush();
    await flush();
  }
  assert.deepEqual(actions, [{ action: 'seat', values: { dragPayload: 'chip-7', dropTarget: 'seat_b', count: '1', remove: 'false' } }]);

  // A drop button whose native control target becomes disabled before activation must not dispatch.
  actions.length = 0;
  seatA.setAttribute('disabled', '');
  await run(barButton(card, 'Drop on Seat A'));
  assert.deepEqual(actions, [], 'drop onto a natively disabled target must be rejected');
  fixture.depart();
});

test('disabled view/v1 nodes send no tap, hold, drag or snap from pointer, keyboard or actions bar', async () => {
  const actions = [];
  const fixture = await connected(actionResponder(actions), {
    config: { route: '/a11y', routes: [{ path: '/a11y', actions: ['tap', 'hold', 'outer', 'seat', 'snap'] }] },
  });
  const doc = fixture.document;
  const viewRoot = el(doc, 'div', { 'data-gfw-view': '' });
  const host = el(doc, 'div', {
    'data-gfw-vid': 'off', role: 'group', 'data-gfw-a11y-host': '', 'aria-disabled': 'true', 'data-gfw-vdisabled': '',
    'data-gfw-view-action': 'tap', 'data-gfw-hold-action': 'hold', 'data-gfw-hold-delay': '50', 'data-gfw-draggable': 'x',
    'data-gfw-motion': JSON.stringify({ axis: 'x', minX: -120, maxX: 0, snapPoints: [{ id: 'open', x: -120 }], onSnap: { action: 'snap' } }),
  });
  host.append('Locked');
  host.style = {};
  const outer = el(doc, 'div', { role: 'button', tabindex: '0', 'data-gfw-view-action': 'outer' });
  const inner = el(doc, 'div', { role: 'button', tabindex: '0', 'aria-disabled': 'true', 'data-gfw-vdisabled': '', 'data-gfw-view-action': 'tap' }, 'Inner');
  const dropOnly = el(doc, 'div', { 'data-gfw-droptarget': 'seat', 'data-gfw-drop-id': 'seat', 'data-gfw-vdisabled': '' }, 'Closed seat');
  const dragOnly = el(doc, 'div', { 'data-gfw-draggable': 'locked', 'data-gfw-vdisabled': '' });
  const dragLabel = el(doc, 'span', {}, 'Locked card');
  dragOnly.append(dragLabel);
  outer.append(inner, dropOnly, dragOnly);
  const seat = el(doc, 'div', { 'data-gfw-droptarget': 'seat', 'data-gfw-drop-id': 'open-seat' });
  seat.getBoundingClientRect = () => ({ left: 0, top: 400, right: 100, bottom: 460, width: 100, height: 60 });
  viewRoot.append(host, outer, seat);
  fixture.root.append(viewRoot);
  fixture.mutate();
  await flush();

  assert.deepEqual(barLabels(host), ['Locked'], 'a disabled host offers only its labeled primary button');
  const primary = barButton(host, 'Locked');
  assert.equal(primary.getAttribute('aria-disabled'), 'true');
  primary.click();
  fixture.document.dispatchEvent({ type: 'click', target: host, clientX: 50, clientY: 50, detail: 1, preventDefault() {} });
  fixture.document.dispatchEvent({ type: 'keydown', key: 'Enter', target: inner, preventDefault() {} });
  fixture.document.dispatchEvent({ type: 'click', target: inner, clientX: 50, clientY: 50, detail: 1, preventDefault() {} });
  dragLabel.click();
  fixture.document.dispatchEvent({ type: 'pointerdown', target: host, pointerId: 1, button: 0, clientX: 50, clientY: 20, preventDefault() {} });
  assert.equal(fixture.tick(50), false, 'a disabled node must not start a hold');
  fixture.document.dispatchEvent({ type: 'pointermove', target: host, pointerId: 1, clientX: 50, clientY: 430, preventDefault() {} });
  fixture.document.dispatchEvent({ type: 'pointerup', target: host, pointerId: 1, clientX: 50, clientY: 430, preventDefault() {} });
  await flush();
  await flush();
  assert.equal(host.style.transform, 'translate3d(0.00px, 0.00px, 0)', 'a disabled motion node must not move');
  assert.deepEqual(actions, []);

  // A disabled drop target inside a tappable card does not block the card's tap.
  fixture.document.dispatchEvent({ type: 'click', target: dropOnly, clientX: 50, clientY: 50, detail: 1, preventDefault() {} });
  await flush();
  await flush();
  assert.deepEqual(actions, [{ action: 'outer', values: {} }]);
  fixture.depart();
});

test('keyboard input on a focusable group descendant does not activate the group', async () => {
  const actions = [];
  const fixture = await connected(actionResponder(actions), {
    config: { route: '/cards', routes: [{ path: '/cards', actions: ['tap'] }] },
  });
  const doc = fixture.document;
  const viewRoot = el(doc, 'div', { 'data-gfw-view': '' });
  const host = el(doc, 'div', {
    'data-gfw-vid': 'card', role: 'group', 'data-gfw-a11y-host': '', 'data-gfw-view-action': 'tap',
  });
  const scroll = el(doc, 'div', { 'data-gfw-vkind': 'scroll', tabindex: '0' }, 'Scrollable');
  host.append(scroll);
  viewRoot.append(host);
  fixture.root.append(viewRoot);
  fixture.mutate();
  await flush();
  scroll.focus();
  for (const key of ['Enter', ' ']) {
    doc.dispatchEvent({ type: 'keydown', key, target: scroll, preventDefault() {} });
    await flush();
  }
  assert.deepEqual(actions, []);
  assert.strictEqual(doc.activeElement, scroll);
  host.children[0].children[0].click();
  await flush();
  assert.deepEqual(actions, [{ action: 'tap', values: {} }]);
  fixture.depart();
});

test('reduced motion settles a ViewMotion pointer drag at once without animation frames', async () => {
  const actions = [];
  const frames = [];
  const fixture = await connected(actionResponder(actions), {
    config: { route: '/motion', routes: [{ path: '/motion', actions: ['snap'] }] },
    beforeRuntime({ context }) {
      context.requestAnimationFrame = (callback) => frames.push(callback);
      context.window.matchMedia = (query) => ({ matches: query === '(prefers-reduced-motion: reduce)' });
    },
  });
  const viewRoot = el(fixture.document, 'div', { 'data-gfw-view': '' });
  const drawer = el(fixture.document, 'div', {
    'data-gfw-motion': JSON.stringify({ axis: 'x', minX: -120, maxX: 0, snapPoints: [{ id: 'closed', x: 0 }, { id: 'open', x: -120 }], onSnap: { action: 'snap' } }),
  });
  drawer.style = {};
  viewRoot.append(drawer);
  fixture.root.append(viewRoot);
  fixture.mutate();
  await flush();
  for (const [type, clientX] of [['pointerdown', 200], ['pointermove', 110], ['pointerup', 110]]) {
    fixture.document.dispatchEvent({ type, target: drawer, pointerId: 3, button: 0, clientX, clientY: 50, preventDefault() {} });
  }
  await flush();
  await flush();
  assert.equal(frames.length, 0, 'reduced motion must not schedule a spring');
  assert.equal(drawer.style.transform, 'translate3d(-120.00px, 0.00px, 0)');
  assert.deepEqual(actions, [{ action: 'snap', values: { snapId: 'open', x: '-120', y: '0' } }]);
  fixture.depart();
});

test('the JS view builder emits the same roles and ARIA state as the Go markup', async () => {
  const actions = [];
  const nextView = {
    kind: 'vstack', id: 'root', children: [
      { kind: 'box', id: 'card', checked: true, accessibilityHint: 'Counts one point',
        gestures: { onTap: { action: 'tap' } },
        children: [{ kind: 'text', id: 'card-text', text: 'Seven' }, { kind: 'button', id: 'reset', label: 'Reset', action: 'tap' }] },
      { kind: 'box', id: 'simple', checked: true, accessibilityHint: 'Opens the seat',
        gestures: { onTap: { action: 'tap' } }, children: [{ kind: 'text', text: 'Simple' }] },
      { kind: 'box', id: 'off', disabled: true, gestures: { onTap: { action: 'tap' } }, children: [{ kind: 'text', text: 'Off' }] },
      { kind: 'text', id: 'note', text: 'Plain', accessibilityHint: 'Read only' },
      { kind: 'switch', id: 'mute', label: 'Mute', accessibilityLabel: 'Mute sound', accessibilityHint: 'Silences alerts', action: 'tap', checked: true },
      { kind: 'switch', id: 'bare', label: 'Vibrate', action: 'tap' },
      { kind: 'vector', id: 'deco', pathData: 'M0 0 L1 1' },
      { kind: 'vector', id: 'logo', pathData: 'M0 0 L1 1', accessibilityLabel: 'Logo' },
      { kind: 'divider', id: 'rule' },
      { kind: 'text', id: 'chip', text: 'Chip', gestures: { draggable: { payload: 'chip', excludeTargetId: 'bin', previewTintHex: '#112233' } } },
      { kind: 'box', id: 'bin', disabled: true, gestures: { dropTarget: { action: 'tap', banner: 'Bin', highlightTintHex: '#445566' } } },
    ],
  };
  const fixture = await connected(async (cmd, fx) => {
    if (cmd.kind === 'refresh-view') {
      return { changed: true, viewRevision: 2, viewPatch: { baseRevision: 1, ops: [{ op: 'replace', path: [], node: nextView }] } };
    }
    return actionResponder(actions)(cmd, fx);
  }, {
    config: { route: '/build', routes: [{ path: '/build', actions: ['tap'] }] },
    openScreen: { view: { kind: 'vstack', id: 'root', children: [{ kind: 'button', id: 'go', label: 'Go', action: 'tap' }] } },
    openReply: { viewRevision: 1 },
  });
  const doc = fixture.document;
  const viewRoot = el(doc, 'div', { 'data-gfw-view': '' });
  const stack = el(doc, 'div', { 'data-gfw-vkind': 'vstack', 'data-gfw-vid': 'root' });
  const go = el(doc, 'button', { type: 'button', 'data-gfw-vkind': 'button', 'data-gfw-vid': 'go', 'data-gfw-view-action': 'tap' }, 'Go');
  stack.append(go);
  viewRoot.append(stack);
  fixture.root.append(viewRoot);
  go.click();
  await flush();
  await flush();

  const byId = (id) => viewRoot.querySelector(`[data-gfw-vid="${id}"]`);
  const card = byId('card');
  assert.equal(card.getAttribute('role'), 'group', 'a tap node with a nested button is a group host');
  assert.ok(card.hasAttribute('data-gfw-a11y-host'));
  assert.equal(card.hasAttribute('tabindex'), false);
  assert.equal(card.getAttribute('data-gfw-vhint'), 'Counts one point');
  assert.deepEqual(barLabels(card), ['Seven']);
  assert.equal(barButton(card, 'Seven').getAttribute('aria-pressed'), 'true');

  const simple = byId('simple');
  assert.equal(simple.getAttribute('role'), 'button');
  assert.equal(simple.getAttribute('tabindex'), '0');
  assert.equal(simple.getAttribute('aria-pressed'), 'true');
  assert.equal(simple.getAttribute('aria-description'), 'Opens the seat');
  assert.equal(byId('off').getAttribute('aria-disabled'), 'true');
  assert.ok(byId('off').hasAttribute('data-gfw-vdisabled'));
  assert.equal(byId('note').getAttribute('aria-description'), 'Read only');
  assert.equal(byId('note').hasAttribute('role'), false);

  for (const [id, name, hint] of [['mute', 'Mute sound', 'Silences alerts'], ['bare', 'Vibrate', null]]) {
    const wrapper = byId(id);
    const [span, input] = wrapper.children;
    assert.equal(wrapper.hasAttribute('aria-label'), false);
    assert.equal(span.getAttribute('aria-hidden'), 'true');
    assert.equal(input.getAttribute('role'), 'switch');
    assert.equal(input.getAttribute('aria-label'), name);
    assert.equal(input.getAttribute('aria-description'), hint);
  }
  assert.equal(byId('deco').getAttribute('aria-hidden'), 'true');
  assert.equal(byId('logo').getAttribute('role'), 'img');
  assert.equal(byId('logo').getAttribute('aria-label'), 'Logo');
  assert.equal(byId('rule').getAttribute('aria-hidden'), 'true');

  const chip = byId('chip');
  assert.equal(chip.getAttribute('role'), 'group', 'a drag source is a group host');
  assert.equal(chip.getAttribute('data-gfw-exclude-target'), 'bin');
  assert.equal(chip.getAttribute('data-gfw-preview-tint'), '#112233');
  assert.deepEqual(barLabels(chip), [], 'the excluded, disabled bin is not offered');
  assert.equal(byId('bin').getAttribute('data-gfw-drop-banner'), 'Bin');
  assert.equal(byId('bin').getAttribute('data-gfw-drop-tint'), '#445566');
  assert.equal(byId('bin').hasAttribute('aria-disabled'), false, 'aria-disabled needs a role');
  assert.ok(byId('bin').hasAttribute('data-gfw-vdisabled'));
  fixture.depart();
});

test('reconciling a group host keeps its actions bar and updates its own text', async () => {
  const fixture = await connected(async (cmd) => {
    if (cmd.kind === 'refresh-view') {
      return { changed: true, viewRevision: 2, viewPatch: { baseRevision: 1, ops: [{ op: 'set-text', path: [0], text: 'Eight' }] } };
    }
    if (cmd.kind === 'action' || cmd.kind === 'complete') {
      return { version: 1, revision: cmd.revision, response: { version: 1, announcement: 'Updated' } };
    }
    return {};
  }, {
    config: { route: '/count', routes: [{ path: '/count', actions: ['tap', 'hold'] }] },
    openScreen: { view: { kind: 'vstack', id: 'root', children: [
      { kind: 'text', id: 'count', text: 'Seven', gestures: { onTap: { action: 'tap' }, onHold: { action: 'hold' } } },
    ] } },
    openReply: { viewRevision: 1 },
  });
  const doc = fixture.document;
  const viewRoot = el(doc, 'div', { 'data-gfw-view': '' });
  const stack = el(doc, 'div', { 'data-gfw-vkind': 'vstack', 'data-gfw-vid': 'root' });
  const count = el(doc, 'div', {
    'data-gfw-vkind': 'text', 'data-gfw-vid': 'count', class: 'gfw-v gfw-v-text', role: 'group', 'data-gfw-a11y-host': '',
    'data-gfw-view-action': 'tap', 'data-gfw-hold-action': 'hold', 'data-gfw-hold-delay': '380', 'data-gfw-hold-cancel': '20.00',
    'data-gfw-vstyle': 'cursor:pointer;cursor:pointer',
  });
  count.append('Seven');
  stack.append(count);
  viewRoot.append(stack);
  fixture.root.append(viewRoot);
  fixture.mutate();
  await flush();
  assert.deepEqual(barLabels(count), ['Seven', 'Hold']);
  const bar = count.children[0];
  const primary = bar.children[0];
  primary.focus();
  primary.click();
  await flush();
  await flush();
  assert.strictEqual(stack.children[0], count, 'keyed host should be reused');
  assert.ok(count.children[0] === bar, 'the actions bar should stay in place');
  assert.strictEqual(bar.children[0], primary, 'the focused primary button should be reused');
  assert.deepEqual(barLabels(count), ['Eight', 'Hold']);
  assert.equal(count.childNodes.filter((node) => node.nodeType === 3).map((node) => node.textContent).join(''), 'Eight');
  assert.strictEqual(fixture.document.activeElement, primary);
  fixture.depart();
});

test('reconciling a group host keeps its actions bar ahead of keyed children', async () => {
  const fixture = await connected(async (cmd) => {
    if (cmd.kind === 'refresh-view') {
      return { changed: true, viewRevision: 2, viewPatch: { baseRevision: 1, ops: [
        { op: 'set-text', path: [0, 0], text: 'Eight' },
      ] } };
    }
    if (cmd.kind === 'action' || cmd.kind === 'complete') {
      return { version: 1, revision: cmd.revision, response: { version: 1, announcement: 'Updated' } };
    }
    return {};
  }, {
    config: { route: '/count', routes: [{ path: '/count', actions: ['tap', 'hold'] }] },
    openScreen: { view: { kind: 'vstack', id: 'root', children: [
      { kind: 'box', id: 'count', gestures: { onTap: { action: 'tap' }, onHold: { action: 'hold' } },
        children: [{ kind: 'text', id: 'label', text: 'Seven' }] },
    ] } },
    openReply: { viewRevision: 1 },
  });
  const doc = fixture.document;
  const viewRoot = el(doc, 'div', { 'data-gfw-view': '' });
  const stack = el(doc, 'div', { 'data-gfw-vkind': 'vstack', 'data-gfw-vid': 'root' });
  const count = el(doc, 'div', {
    'data-gfw-vkind': 'box', 'data-gfw-vid': 'count', class: 'gfw-v gfw-v-box', role: 'group', 'data-gfw-a11y-host': '',
    'data-gfw-view-action': 'tap', 'data-gfw-hold-action': 'hold', 'data-gfw-hold-delay': '380', 'data-gfw-hold-cancel': '20.00',
    'data-gfw-vstyle': 'cursor:pointer;cursor:pointer',
  });
  const label = el(doc, 'div', { 'data-gfw-vkind': 'text', 'data-gfw-vid': 'label' }, 'Seven');
  count.append(label);
  stack.append(count);
  viewRoot.append(stack);
  fixture.root.append(viewRoot);
  fixture.mutate();
  await flush();
  assert.deepEqual(barLabels(count), ['Seven', 'Hold']);
  const bar = count.children[0];
  const primary = bar.children[0];
  let displacedBar = false;
  const insertBefore = count.insertBefore.bind(count);
  count.insertBefore = (child, reference) => {
    if (reference === bar && child !== bar) displacedBar = true;
    return insertBefore(child, reference);
  };
  primary.focus();
  primary.click();
  await flush();
  await flush();
  assert.strictEqual(stack.children[0], count, 'keyed host should be reused');
  assert.strictEqual(count.children[0], bar, 'the actions bar should stay in place');
  assert.equal(displacedBar, false, 'reconciliation must not move children ahead of the focused actions bar');
  assert.strictEqual(bar.children[0], primary, 'the focused primary button should be reused');
  assert.deepEqual(barLabels(count), ['Eight', 'Hold']);
  assert.strictEqual(count.children[1], label, 'the keyed text child should also be reused');
  assert.equal(label.textContent, 'Eight');
  assert.strictEqual(fixture.document.activeElement, primary);
  fixture.depart();
});

test('same-route navigation restores an actions bar button by its host and action keys', async () => {
  const actions = [];
  const fixture = await connected(actionResponder(actions), {
    config: { route: '/cards', routes: [{ path: '/cards', actions: ['tap', 'hold'] }] },
  });
  const doc = fixture.document;
  const makeView = (order) => {
    const viewRoot = el(doc, 'div', { 'data-gfw-view': '' });
    for (const id of order) {
      const host = el(doc, 'div', {
        'data-gfw-vid': id, role: 'group', 'data-gfw-a11y-host': '',
        'data-gfw-view-action': 'tap', 'data-gfw-hold-action': 'hold',
      }, id);
      viewRoot.append(host);
    }
    fixture.root.append(viewRoot);
    return viewRoot;
  };
  const first = makeView(['target', 'other']);
  fixture.mutate();
  await flush();
  const hold = barButton(first.children[0], 'Hold');
  hold.focus();
  hold.click();
  await flush();
  assert.deepEqual(actions, [{ action: 'hold', values: {} }]);
  assert.ok(fixture.navigations.some(([route]) => route === '/cards'));

  first.remove();
  const second = makeView(['other', 'target']);
  const main = el(doc, 'main');
  doc.body.append(main);
  main.focus();
  fixture.window.dispatchEvent({ type: 'gofastr:navigate', detail: { prevPath: '/cards' } });
  await flush();
  assert.ok(doc.activeElement === barButton(second.children[1], 'Hold'), 'focus should return to Hold on the target host, even after it moves');
  fixture.depart();
});

test('view/v1 text inputs, sliders, pickers, images and overlays build, dispatch values and patch in place', async () => {
  const png = 'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNkYAAAAAYAAjCB0C8AAAAASUVORK5CYII=';
  const sizes = [{ value: 's', label: 'Small' }, { value: 'l', label: 'Large' }];
  const view = {
    kind: 'vstack', id: 'root', children: [
      { kind: 'text-input', id: 'name', label: 'Name', value: 'Ada', placeholder: 'Your name', maxLength: 40,
        action: 'save', changeAction: 'draft', values: { form: 'profile' } },
      { kind: 'slider', id: 'vol', label: 'Volume', sliderValue: 0.5, min: 0, max: 1, step: 0.25, action: 'vol', tintHex: '#00AA00' },
      { kind: 'picker', id: 'range', label: 'Range', selected: 'week', action: 'pick',
        options: [{ value: 'day', label: 'Day' }, { value: 'week', label: 'Week' }, { value: 'month', label: 'Month' }] },
      { kind: 'picker', id: 'size', label: 'Size', pickerStyle: 'menu', options: sizes, action: 'size' },
      { kind: 'image', id: 'pic', imageSource: png, contentMode: 'cover', accessibilityLabel: 'Photo' },
      { kind: 'overlay', id: 'sheet', open: true, overlayStyle: 'center', dismissAction: 'close', backdropHex: '#00000080',
        accessibilityLabel: 'Details', style: { background: { solidHex: '#FFFFFF' } },
        children: [{ kind: 'button', id: 'ok', label: 'OK', action: 'close' }] },
      { kind: 'grid', id: 'tiles', columns: 2, spacing: 6, children: [{ kind: 'text', id: 't1', text: 'A' }] },
    ],
  };
  const actions = [];
  const patches = [{ op: 'replace', path: [], node: view }];
  let revision = 1;
  const fixture = await connected(async (cmd, fx) => {
    if (cmd.kind === 'refresh-view') {
      const op = patches.shift();
      if (!op) return { changed: false, viewRevision: revision };
      revision++;
      return { changed: true, viewRevision: revision, viewPatch: { baseRevision: revision - 1, ops: Array.isArray(op) ? op : [op] } };
    }
    return actionResponder(actions)(cmd, fx);
  }, {
    config: { route: '/form', routes: [{ path: '/form', actions: ['go', 'save', 'draft', 'vol', 'pick', 'size', 'close'] }] },
    openScreen: { view: { kind: 'vstack', id: 'root', children: [{ kind: 'button', id: 'go', label: 'Go', action: 'go' }] } },
    openReply: { viewRevision: 1 },
  });
  const doc = fixture.document;
  const viewRoot = el(doc, 'div', { 'data-gfw-view': '' });
  const stack = el(doc, 'div', { 'data-gfw-vkind': 'vstack', 'data-gfw-vid': 'root' });
  const go = el(doc, 'button', { type: 'button', 'data-gfw-vkind': 'button', 'data-gfw-vid': 'go', 'data-gfw-view-action': 'go' }, 'Go');
  stack.append(go);
  viewRoot.append(stack);
  fixture.root.append(viewRoot);
  const opener = doc.activeElement;
  go.click();
  await flush();
  await flush();
  const settle = async () => { await flush(); await flush(); };

  // The builder emits the attributes the Go markup does.
  const byId = (id) => viewRoot.querySelector(`[data-gfw-vid="${id}"]`);
  const input = byId('name');
  assert.equal(input.tagName, 'INPUT');
  for (const [name, value] of [['type', 'text'], ['aria-label', 'Name'], ['placeholder', 'Your name'], ['maxlength', '40'],
    ['data-gfw-view-input', 'save'], ['data-gfw-view-change', 'draft'], ['value', 'Ada'], ['autocomplete', 'off']]) {
    assert.equal(input.getAttribute(name), value, `text input ${name}`);
  }
  assert.equal(input.hasAttribute('role'), false);
  const slider = byId('vol');
  for (const [name, value] of [['type', 'range'], ['min', '0'], ['max', '1'], ['value', '0.5'], ['step', '0.25'], ['data-gfw-view-slider', 'vol']]) {
    assert.equal(slider.getAttribute(name), value, `slider ${name}`);
  }
  assert.match(slider.getAttribute('data-gfw-vstyle'), /accent-color:#00AA00/);
  const group = byId('range');
  assert.equal(group.getAttribute('role'), 'radiogroup');
  assert.equal(group.getAttribute('aria-label'), 'Range');
  const segments = group.children;
  assert.deepEqual(segments.map((b) => b.getAttribute('aria-checked')), ['false', 'true', 'false']);
  assert.deepEqual(segments.map((b) => b.getAttribute('tabindex')), ['-1', '0', '-1']);
  const select = byId('size');
  assert.equal(select.tagName, 'SELECT');
  assert.deepEqual(select.children.map((o) => o.textContent), ['Choose…', 'Small', 'Large']);
  const pic = byId('pic');
  assert.equal(pic.getAttribute('role'), 'img');
  assert.equal(pic.getAttribute('data-gfw-image-fit'), 'cover');
  assert.equal(pic.children[0].getAttribute('src'), png);
  assert.equal(pic.children[0].hasAttribute('loading'), false, 'a data image loads at once');
  const overlay = byId('sheet');
  const [scrim, panel] = overlay.children;
  assert.ok(overlay.hasAttribute('data-gfw-open'));
  assert.equal(overlay.hasAttribute('aria-label'), false);
  assert.equal(overlay.getAttribute('data-gfw-vstyle'), '--gfw-overlay-backdrop:#00000080');
  assert.ok(scrim.hasAttribute('data-gfw-overlay-scrim'));
  assert.equal(panel.getAttribute('role'), 'dialog');
  assert.equal(panel.getAttribute('aria-modal'), 'true');
  assert.equal(panel.getAttribute('aria-label'), 'Details');
  assert.match(panel.getAttribute('data-gfw-vstyle'), /background/);
  assert.equal(doc.activeElement, panel, 'an overlay that opens takes focus');
  assert.match(byId('tiles').getAttribute('data-gfw-vstyle'), /grid-template-columns:repeat\(2,minmax\(0,1fr\)\)/);

  // Typing sends the change action once the person pauses; Return submits.
  input.focus();
  input.value = 'Ada L';
  doc.dispatchEvent({ type: 'input', target: input });
  assert.equal(actions.length, 1, 'the change waits for a pause');
  assert.ok(fixture.tick(200));
  await settle();
  assert.deepEqual(actions.at(-1), { action: 'draft', values: { form: 'profile', value: 'Ada L' } });
  doc.dispatchEvent({ type: 'keydown', key: 'Enter', target: input });
  await settle();
  assert.deepEqual(actions.at(-1), { action: 'save', values: { form: 'profile', value: 'Ada L' } });

  slider.value = '0.75';
  doc.dispatchEvent({ type: 'input', target: slider });
  doc.dispatchEvent({ type: 'change', target: slider });
  await settle();
  assert.deepEqual(actions.at(-1), { action: 'vol', values: { value: '0.75' } });

  segments[2].click();
  await settle();
  assert.deepEqual(actions.at(-1), { action: 'pick', values: { value: 'month' } });
  assert.deepEqual(segments.map((b) => b.getAttribute('aria-checked')), ['false', 'false', 'true']);
  doc.dispatchEvent({ type: 'keydown', key: 'ArrowRight', target: segments[2] });
  await settle();
  assert.deepEqual(actions.at(-1), { action: 'pick', values: { value: 'day' } }, 'arrows wrap to the first option');
  assert.equal(doc.activeElement, segments[0]);

  select.value = 'l';
  doc.dispatchEvent({ type: 'change', target: select });
  await settle();
  assert.deepEqual(actions.at(-1), { action: 'size', values: { value: 'l' } });

  doc.dispatchEvent({ type: 'keydown', key: 'Escape', target: doc.activeElement });
  await settle();
  assert.deepEqual(actions.at(-1), { action: 'close', values: {} }, 'Escape dismisses the open overlay');
  scrim.click();
  await settle();
  assert.deepEqual(actions.at(-1), { action: 'close', values: {} }, 'a scrim click dismisses the overlay');

  // set-value leaves text the person is still typing alone.
  input.focus();
  input.value = 'Ada Lovel';
  doc.dispatchEvent({ type: 'input', target: input });
  patches.push({ op: 'set-value', path: [0], value: 'Server', placeholder: 'Your name', maxLength: 40, changeAction: 'draft' });
  segments[1].click();
  await settle();
  assert.strictEqual(byId('name'), input, 'set-value patches the field in place');
  assert.equal(input.value, 'Ada Lovel', 'a focused field keeps unsent text');

  // Once submitted, the next value from Go shows; the other controls patch in place.
  doc.dispatchEvent({ type: 'keydown', key: 'Enter', target: input });
  await settle();
  patches.push([
    { op: 'set-value', path: [0], value: 'Grace', placeholder: 'Your name', maxLength: 40, changeAction: 'draft' },
    { op: 'set-slider', path: [1], sliderValue: 0.25, min: 0, max: 1, step: 0.25 },
    { op: 'set-picker', path: [2], options: view.children[2].options, selected: 'day' },
    { op: 'set-picker', path: [3], options: sizes, selected: 's' },
    { op: 'set-image', path: [4], imageSource: 'asset:avatar.png', contentMode: 'fill' },
  ]);
  for (const timer of [...fixture.timers.keys()]) fixture.timers.delete(timer);
  segments[0].click();
  await settle();
  assert.equal(input.value, 'Grace');
  assert.strictEqual(byId('vol'), slider);
  assert.equal(slider.value, '0.25');
  assert.strictEqual(byId('range'), group);
  assert.deepEqual(group.children.map((b) => b.getAttribute('aria-checked')), ['true', 'false', 'false']);
  assert.strictEqual(byId('size'), select);
  assert.equal(select.value, 's');
  assert.deepEqual(select.children.map((o) => o.textContent), ['Small', 'Large']);
  assert.strictEqual(byId('pic'), pic);
  assert.equal(pic.getAttribute('data-gfw-image-fit'), 'fill');
  assert.equal(pic.children[0].getAttribute('src'), 'assets/avatar.png');

  // set-open closes the overlay in place and returns focus to what opened it.
  const ok = byId('ok');
  ok.focus();
  patches.push({ op: 'set-open', path: [5], open: false, backdropHex: '#00000080', dismissAction: 'close' });
  ok.click();
  await settle();
  assert.strictEqual(byId('sheet'), overlay, 'set-open keeps the overlay element');
  assert.equal(overlay.hasAttribute('data-gfw-open'), false);
  assert.ok(overlay.hasAttribute('inert'));
  assert.equal(overlay.getAttribute('aria-hidden'), 'true');
  assert.equal(doc.activeElement, opener, 'closing returns focus to the opener');
  const sent = actions.length;
  doc.dispatchEvent({ type: 'keydown', key: 'Escape', target: doc.activeElement });
  await settle();
  assert.equal(actions.length, sent, 'Escape does nothing once the overlay is closed');
  fixture.depart();
});
