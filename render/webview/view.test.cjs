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
  // Enabled when its actions bar is built, disabled before its Hold button is pressed.
  const later = el(doc, 'div', { 'data-gfw-vid': 'later', 'data-gfw-vkind': 'box', role: 'group', 'data-gfw-a11y-host': '', 'data-gfw-view-action': 'tap', 'data-gfw-hold-action': 'hold' });
  later.append(el(doc, 'div', { 'data-gfw-vkind': 'text' }, 'Later'));
  later.style = {};
  viewRoot.append(host, outer, seat, later);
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
  const laterHold = barButton(later, 'Hold');
  assert.ok(laterHold, 'an enabled host offers Hold');
  later.setAttribute('data-gfw-vdisabled', '');
  laterHold.click();
  await flush();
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
  for (const [name, value] of [['type', 'text'], ['aria-label', 'Name'], ['placeholder', 'Your name'], ['data-gfw-max-length', '40'],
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
  // A value Go applied is what the next edit is measured against.
  input.value = 'G' + 'x'.repeat(50) + 'race';
  doc.dispatchEvent({ type: 'input', target: input });
  assert.equal(input.value, 'G' + 'x'.repeat(35) + 'race', 'only the inserted text is cut to maxLength');
  input.value = 'Grace';
  doc.dispatchEvent({ type: 'input', target: input });
  for (const timer of [...fixture.timers.keys()]) fixture.timers.delete(timer);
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

  // Go's tree is the authority: a pick it refused goes back, even when only another node changed.
  patches.push({ op: 'set-text', path: [6, 0], text: 'Not allowed' });
  segments[1].click();
  await settle();
  assert.equal(byId('t1').textContent, 'Not allowed');
  assert.deepEqual(group.children.map((b) => b.getAttribute('aria-checked')), ['true', 'false', 'false']);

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

test('a direct set-image patch on a tinted image hydrates its own mask', async () => {
  const button = { kind: 'button', id: 'go', label: 'Go', action: 'go' };
  const badgeNode = { kind: 'image', id: 'badge', imageSource: 'asset:old.png', tintHex: '#FF0000', contentMode: 'contain' };
  const patches = [{ op: 'replace', path: [], node: { kind: 'vstack', id: 'root', children: [button, badgeNode] } },
    { op: 'set-image', path: [1], imageSource: 'asset:new.png', contentMode: 'contain' }];
  let revision = 1;
  const fixture = await connected(async (cmd, fx) => {
    if (cmd.kind !== 'refresh-view') return actionResponder([])(cmd, fx);
    revision++;
    return { changed: true, viewRevision: revision, viewPatch: { baseRevision: revision - 1, ops: [patches.shift()] } };
  }, {
    config: { route: '/form', routes: [{ path: '/form', actions: ['go'] }] },
    openScreen: { view: { kind: 'vstack', id: 'root', children: [button] } },
    openReply: { viewRevision: 1 },
  });
  const doc = fixture.document;
  const viewRoot = el(doc, 'div', { 'data-gfw-view': '' });
  const stack = el(doc, 'div', { 'data-gfw-vkind': 'vstack', 'data-gfw-vid': 'root' });
  stack.append(el(doc, 'button', { type: 'button', 'data-gfw-vkind': 'button', 'data-gfw-vid': 'go', 'data-gfw-view-action': 'go' }, 'Go'));
  viewRoot.append(stack);
  fixture.root.append(viewRoot);
  const press = async () => { viewRoot.querySelector('[data-gfw-vid="go"]').click(); for (let i = 0; i < 4; i++) await flush(); };
  await press();
  const badge = viewRoot.querySelector('[data-gfw-vid="badge"]');
  assert.equal(badge.children[0].style['mask-image'], 'url("assets/old.png")');
  await press();
  assert.strictEqual(viewRoot.querySelector('[data-gfw-vid="badge"]'), badge);
  assert.equal(badge.getAttribute('data-gfw-image-mask'), 'assets/new.png');
  assert.equal(badge.children[0].style['mask-image'], 'url("assets/new.png")');
  fixture.depart();
});

test('a direct patch keeps what other nodes decide about the patched one', async () => {
  const box = (id, gestures) => ({ kind: 'box', id, style: { width: 20, height: 20 }, ...(gestures ? { gestures } : {}) });
  const button = { kind: 'button', id: 'go', label: 'Go', action: 'go' };
  const slide = box('slide', { motion: { axis: 'x', minX: 0, maxX: 100, initialSnapId: 'mid', snapPoints: [{ id: 'mid', x: 50 }],
    bindings: [{ targetId: 'faded', input: 'progress', property: 'opacity', inputMin: 0, inputMax: 1, outputMin: 0, outputMax: 1 }] } });
  const card = { kind: 'vstack', id: 'card', gestures: { onTap: { action: 'go' } }, children: [{ kind: 'text', id: 'leaf', text: 'Leaf' }] };
  const view = { kind: 'vstack', id: 'root', children: [button, slide, { kind: 'text', id: 'faded', text: 'Faded' }, card] };
  const patches = [{ op: 'replace', path: [], node: view },
    { op: 'set-style', path: [2], style: { opacity: 0.9 } },
    { op: 'set-gestures', path: [3, 0], gestures: { onTap: { action: 'go' } } }];
  let revision = 1;
  const fixture = await connected(async (cmd, fx) => {
    if (cmd.kind !== 'refresh-view') return actionResponder([])(cmd, fx);
    revision++;
    return { changed: true, viewRevision: revision, viewPatch: { baseRevision: revision - 1, ops: [patches.shift()] } };
  }, {
    config: { route: '/form', routes: [{ path: '/form', actions: ['go'] }] },
    openScreen: { view: { kind: 'vstack', id: 'root', children: [button] } },
    openReply: { viewRevision: 1 },
  });
  const doc = fixture.document;
  const viewRoot = el(doc, 'div', { 'data-gfw-view': '' });
  const stack = el(doc, 'div', { 'data-gfw-vkind': 'vstack', 'data-gfw-vid': 'root' });
  stack.append(el(doc, 'button', { type: 'button', 'data-gfw-vkind': 'button', 'data-gfw-vid': 'go', 'data-gfw-view-action': 'go' }, 'Go'));
  viewRoot.append(stack);
  fixture.root.append(viewRoot);
  const byId = (id) => viewRoot.querySelector(`[data-gfw-vid="${id}"]`);
  const press = async () => { byId('go').click(); for (let i = 0; i < 4; i++) await flush(); };
  await press();
  assert.equal(byId('faded').style.opacity, '0.500');
  await press();
  assert.equal(byId('faded').style.opacity, '0.500', 'the motion binding still decides the opacity');
  assert.equal(byId('card').getAttribute('role'), 'button');
  await press();
  assert.equal(byId('leaf').getAttribute('role'), 'button');
  assert.equal(byId('card').getAttribute('role'), 'group', 'a container with a control inside is a group');
  fixture.depart();
});

test('view/v1 secure text inputs build and patch as password fields', async () => {
  const go = { kind: 'button', id: 'go', label: 'Go', action: 'go' };
  const pin = (secure, keyboard) => ({ kind: 'text-input', id: 'pin', label: 'PIN', action: 'save', keyboard, ...(secure ? { secure: true } : {}) });
  const patches = [{ op: 'replace', path: [], node: { kind: 'vstack', id: 'root', children: [go, pin(true, 'number')] } }];
  let revision = 1;
  const fixture = await connected(async (cmd, fx) => {
    if (cmd.kind === 'refresh-view') {
      const op = patches.shift();
      if (!op) return { changed: false, viewRevision: revision };
      revision++;
      return { changed: true, viewRevision: revision, viewPatch: { baseRevision: revision - 1, ops: [op] } };
    }
    return actionResponder([])(cmd, fx);
  }, {
    config: { route: '/pin', routes: [{ path: '/pin', actions: ['go', 'save'] }] },
    openScreen: { view: { kind: 'vstack', id: 'root', children: [go] } },
    openReply: { viewRevision: 1 },
  });
  const doc = fixture.document;
  const viewRoot = el(doc, 'div', { 'data-gfw-view': '' });
  const stack = el(doc, 'div', { 'data-gfw-vkind': 'vstack', 'data-gfw-vid': 'root' });
  stack.append(el(doc, 'button', { type: 'button', 'data-gfw-vkind': 'button', 'data-gfw-vid': 'go', 'data-gfw-view-action': 'go' }, 'Go'));
  viewRoot.append(stack);
  fixture.root.append(viewRoot);
  const byId = (id) => viewRoot.querySelector(`[data-gfw-vid="${id}"]`);
  const step = async () => {
    byId('go').click();
    for (let i = 0; i < 4; i++) await flush();
  };

  // The builder makes a secure field a password field, whatever its keyboard.
  await step();
  const input = byId('pin');
  assert.equal(input.tagName, 'INPUT');
  assert.equal(input.getAttribute('type'), 'password', 'a secure field built in the page is a password field');
  assert.equal(input.getAttribute('autocomplete'), 'current-password');

  // set-value can turn a field plain and back to secure in place.
  patches.push({ op: 'set-value', path: [1], keyboard: 'number' });
  await step();
  assert.strictEqual(byId('pin'), input, 'set-value patches the field in place');
  assert.equal(input.getAttribute('type'), 'text', 'a field that turns plain shows its text');
  assert.equal(input.getAttribute('inputmode'), 'numeric');
  patches.push({ op: 'set-value', path: [1], keyboard: 'number', secure: true });
  await step();
  assert.strictEqual(byId('pin'), input, 'set-value patches the field in place');
  assert.equal(input.getAttribute('type'), 'password', 'a field that turns secure must stop showing its text');
  assert.equal(input.getAttribute('autocomplete'), 'current-password');
  fixture.depart();
});

// --- view/v1 client-side local state and animation sequences ---

const localView = () => ({
  kind: 'vstack', id: 'root',
  localState: {
    likes: { type: 'number', number: 5, reconcile: 'server', min: 0, max: 99 },
    wifi: { type: 'bool' },
    open: { type: 'bool' },
    tab: { type: 'string', string: 'a' },
    revealed: { type: 'bool' },
    rolls: { type: 'number' },
  },
  children: [
    { kind: 'button', id: 'plus', label: '+1', action: 'like', localMutation: { key: 'likes', op: 'increment' } },
    { kind: 'text', id: 'count', bindings: { textTemplate: '{{likes}} likes' } },
    { kind: 'switch', id: 'wifi', label: 'Wi-Fi', localMutation: { key: 'wifi', op: 'set' }, bindings: { checkedKey: 'wifi' } },
    { kind: 'text', id: 'details', text: 'Details', bindings: { visible: { key: 'wifi', op: 'truthy' } } },
    { kind: 'button', id: 'opener', label: 'Open', localMutation: { key: 'open', op: 'set', bool: true } },
    { kind: 'overlay', id: 'sheet', bindings: { openKey: 'open' }, dismissLocalMutation: { key: 'open', op: 'set' },
      children: [{ kind: 'text', id: 'sheet-body', text: 'Sheet' }] },
    { kind: 'picker', id: 'tabs', label: 'Tab', options: [{ value: 'a', label: 'A' }, { value: 'b', label: 'B' }], selected: 'a',
      localMutation: { key: 'tab', op: 'set' }, bindings: { selectedKey: 'tab' } },
    { kind: 'badge', id: 'chip', label: 'B', bindings: { activeWhen: { key: 'tab', op: 'eq', string: 'b' },
      activeStyle: { background: { solidHex: '#336699' } } } },
    { kind: 'box', id: 'die', animation: {
      sequence: [
        { kind: 'spin', durationMs: 100, rotationDeg: 720 },
        { kind: 'spring', durationMs: 100, scale: 1.2, onComplete: { key: 'revealed', op: 'set', bool: true } },
      ],
      onCompleteAction: 'rolled', onCompleteValues: { die: '1' }, triggerKey: 'rolls',
    }, children: [{ kind: 'text', id: 'face', text: '?', bindings: { visible: { key: 'revealed', op: 'falsy' } } }] },
    { kind: 'button', id: 'roll', label: 'Roll', localMutation: { key: 'rolls', op: 'increment' } },
    { kind: 'box', id: 'hold', gestures: { onHold: { delayMs: 50, repeatMs: 50, localMutation: { key: 'likes', op: 'decrement' } } },
      children: [{ kind: 'text', text: 'Hold' }] },
  ],
});

const localFixture = async (handle, extra = {}) => {
  const fixture = await connected(handle, {
    config: { route: '/local', routes: [{ path: '/local', actions: extra.actions || ['like', 'rolled'] }] },
    openScreen: { view: extra.view || localView() },
    openReply: { viewRevision: 1 },
    beforeRuntime: (f) => {
      const viewRoot = f.document.createElement('div');
      viewRoot.setAttribute('data-gfw-view', '');
      f.root.append(viewRoot);
      f.clock = 0;
      f.context.performance = { now: () => f.clock };
      if (extra.reduced) f.window.matchMedia = () => ({ matches: true });
    },
  });
  fixture.byID = (id) => fixture.root.querySelector(`[data-gfw-vid="${id}"]`);
  fixture.actions = () => fixture.commands.filter((c) => c.kind === 'action').map((c) => c.action);
  return fixture;
};

const okAction = (cmd) => ({ version: 1, revision: cmd.revision, response: { version: 1 } });

test('view/v1 local state toggles, opens overlays, selects tabs and styles chips without a Go round trip', async () => {
  const fixture = await localFixture(async (cmd) => (cmd.kind === 'action' || cmd.kind === 'complete') ? okAction(cmd) : {});
  assert.equal(fixture.byID('count')?.textContent, '5 likes', 'first render resolves the text template');
  assert.equal(fixture.byID('details'), null, 'a falsy visible binding leaves the node out');
  assert.equal(fixture.byID('face')?.textContent, '?');
  const sheet = fixture.byID('sheet');
  assert.ok(sheet && !sheet.hasAttribute('data-gfw-open'), 'openKey starts closed');

  // A local switch checks itself and shows the bound node at once.
  const input = fixture.byID('wifi').children.find((child) => child.tagName === 'INPUT');
  input.checked = true;
  fixture.document.dispatchEvent({ type: 'change', target: input });
  assert.ok(fixture.byID('details'), 'details appear in the same turn');
  assert.ok(fixture.byID('wifi').children.find((child) => child.tagName === 'INPUT').checked);

  // A local-only button opens the sheet, and Escape closes it through dismissLocalMutation.
  fixture.byID('opener').click();
  assert.ok(fixture.byID('sheet').hasAttribute('data-gfw-open'), 'openKey opens the overlay');
  fixture.document.dispatchEvent({ type: 'keydown', key: 'Escape', target: fixture.byID('sheet-body') });
  assert.ok(!fixture.byID('sheet').hasAttribute('data-gfw-open'), 'dismissLocalMutation closes it');

  // A segmented picker selects a tab, and the chip takes its active style.
  const segment = fixture.byID('tabs').children.find((child) => child.dataset.gfwPickValue === 'b');
  segment.click();
  assert.equal(fixture.byID('tabs').children.find((child) => child.getAttribute('aria-checked') === 'true')?.dataset.gfwPickValue, 'b');
  assert.match(fixture.byID('chip').getAttribute('data-gfw-vstyle') || '', /background:#336699/);
  await flush();
  assert.deepEqual(fixture.actions(), [], 'local-only controls send nothing to Go');
  fixture.depart();
});

test('view/v1 optimistic counter shows at once, sends the action and reconciles to the server value', async () => {
  let refreshes = 0;
  const fixture = await localFixture(async (cmd) => {
    if (cmd.kind === 'action' || cmd.kind === 'complete') return okAction(cmd);
    if (cmd.kind === 'refresh-view') {
      refreshes++;
      const declared = refreshes === 1 ? 6 : 10;
      return { changed: true, viewRevision: cmd.viewRevision + 1, viewPatch: { baseRevision: cmd.viewRevision, ops: [
        { op: 'set-local-state', path: [], localState: { ...localView().localState,
          likes: { type: 'number', number: declared, reconcile: 'server', min: 0, max: 99 } } },
      ] } };
    }
    return {};
  });
  const plus = fixture.byID('plus');
  // Turn the switch on first: a "preserve" key must survive the patches.
  const input = fixture.byID('wifi').children.find((child) => child.tagName === 'INPUT');
  input.checked = true;
  fixture.document.dispatchEvent({ type: 'change', target: input });

  plus.click();
  assert.equal(fixture.byID('count').textContent, '6 likes', 'the count moves before Go answers');
  await flush();
  await flush();
  assert.deepEqual(fixture.actions(), ['like']);
  assert.equal(refreshes, 1);
  assert.equal(fixture.byID('count').textContent, '6 likes', 'the server agreed');
  assert.strictEqual(fixture.byID('plus'), plus, 'the patch keeps the button element');
  assert.ok(fixture.byID('details'), 'a preserve key keeps its client value across the patch');

  plus.click();
  assert.equal(fixture.byID('count').textContent, '7 likes');
  await flush();
  await flush();
  assert.equal(refreshes, 2);
  assert.equal(fixture.byID('count').textContent, '10 likes', 'a changed server value wins');
  fixture.depart();
});

test('view/v1 holds repeat local mutations', async () => {
  const fixture = await localFixture(async () => ({}));
  const hold = fixture.byID('hold');
  fixture.document.dispatchEvent({ type: 'pointerdown', target: hold, pointerId: 1, clientX: 5, clientY: 5, button: 0 });
  assert.ok(fixture.tick(50), 'hold delay');
  assert.equal(fixture.byID('count').textContent, '4 likes');
  assert.ok(fixture.tick(50), 'hold repeat');
  assert.equal(fixture.byID('count').textContent, '3 likes');
  fixture.document.dispatchEvent({ type: 'pointerup', target: hold, pointerId: 1 });
  assert.equal(fixture.tick(50), false, 'release stops the repeat');
  fixture.depart();
});

test('view/v1 control changes reach Go when a local mutation hides the control', async (t) => {
  const options = [{ value: 'a', label: 'A' }, { value: 'b', label: 'B' }];
  for (const { name, control, selected, key } of [
    { name: 'segments', control: { kind: 'picker', options, selected: 'a' }, selected: 'b', key: 'tab' },
    { name: 'menu', control: { kind: 'picker', pickerStyle: 'menu', options, selected: 'a' }, selected: 'b', key: 'tab' },
    { name: 'slider', control: { kind: 'slider', min: 5, max: 99, sliderValue: 5 }, selected: '7', key: 'likes' },
  ]) {
    await t.test(name, async (subtest) => {
      const view = localView();
      const visible = key === 'tab' ? { key, op: 'eq', string: 'a' } : { key, op: 'eq', number: 5 };
      view.children = [{
        kind: 'box', id: 'container', bindings: { visible }, children: [{
          ...control, id: 'control', action: 'like', values: { source: name },
          localMutation: { key, op: 'set' },
        }],
      }];
      const fixture = await localFixture(async (cmd) => {
        if (cmd.kind === 'action' || cmd.kind === 'complete') return okAction(cmd);
        if (cmd.kind === 'refresh-view') return { changed: false, viewRevision: cmd.viewRevision };
        return {};
      }, { view });
      subtest.after(() => fixture.depart());
      const input = fixture.byID('control');
      assert.ok(input);
      if (name === 'segments') {
        input.children.find((child) => child.dataset.gfwPickValue === selected).click();
      } else {
        input.value = selected;
        fixture.document.dispatchEvent({ type: 'change', target: input });
      }
      assert.equal(fixture.byID('container'), null, 'the local update immediately hides the ancestor');
      await flush();
      assert.deepEqual(fixture.actions(), ['like']);
      const { source, value } = fixture.commands.find((cmd) => cmd.kind === 'action').values;
      assert.deepEqual({ source, value }, { source: name, value: selected });
    });
  }
});

// Two unkeyed siblings of one kind: the first hides itself through a local
// mutation, and the reconciler then hands its element to the second. Each
// handler must send the pressed control's action and values, not the
// sibling's.
test('view/v1 a control that hides itself sends its own action, not the next unkeyed sibling\'s', async (t) => {
  const hides = { key: 'tip', op: 'toggle' };
  const shown = { visible: { key: 'tip', op: 'truthy' } };
  const tipValues = { id: 'tip' };
  const acctValues = { id: 'acct' };
  const cases = [
    {
      name: 'click',
      children: [
        { kind: 'button', label: 'Hide tip', action: 'like', values: tipValues, localMutation: hides, bindings: shown },
        { kind: 'button', label: 'Delete account', action: 'delete', values: acctValues },
      ],
      press: (fixture) => fixture.root.querySelectorAll('[data-gfw-view-action]')
        .find((el) => el.textContent === 'Hide tip').click(),
      want: { id: 'tip' },
    },
    {
      name: 'keydown',
      children: [
        { kind: 'box', gestures: { onTap: { action: 'like', values: tipValues, localMutation: hides } }, bindings: shown,
          children: [{ kind: 'text', text: 'Hide tip' }] },
        { kind: 'box', gestures: { onTap: { action: 'delete', values: acctValues } },
          children: [{ kind: 'text', text: 'Delete account' }] },
      ],
      press: (fixture) => {
        const box = fixture.root.querySelectorAll('[data-gfw-view-action]')[0];
        assert.equal(box.getAttribute('data-gfw-view-action'), 'like');
        fixture.document.dispatchEvent({ type: 'keydown', key: 'Enter', target: box, preventDefault() {} });
      },
      want: { id: 'tip' },
    },
    {
      name: 'switch',
      children: [
        { kind: 'switch', label: 'Show tips', checked: true, action: 'like', values: tipValues,
          localMutation: { key: 'tip', op: 'set' }, bindings: { ...shown, checkedKey: 'tip' } },
        { kind: 'switch', label: 'Delete account', action: 'delete', values: acctValues },
      ],
      press: (fixture) => {
        const input = fixture.root.querySelectorAll('[data-gfw-view-switch]')[0];
        assert.equal(input.getAttribute('data-gfw-view-switch'), 'like');
        input.checked = false;
        fixture.document.dispatchEvent({ type: 'change', target: input });
      },
      want: { id: 'tip', checked: 'false' },
    },
    {
      name: 'accessibility hold',
      children: [
        { kind: 'box', bindings: shown, gestures: { onTap: { action: 'like', values: tipValues },
          onHold: { action: 'like', values: { id: 'tip', held: 'yes' }, localMutation: hides } },
          children: [{ kind: 'text', text: 'Tip' }] },
        { kind: 'box', gestures: { onTap: { action: 'delete', values: acctValues },
          onHold: { action: 'delete', values: acctValues } },
          children: [{ kind: 'text', text: 'Account' }] },
      ],
      press: (fixture) => {
        const host = fixture.root.querySelectorAll('[data-gfw-a11y-host]')[0];
        assert.equal(host.getAttribute('data-gfw-hold-action'), 'like');
        barButton(host, 'Hold').click();
      },
      want: { id: 'tip', held: 'yes' },
    },
    {
      name: 'overlay dismiss',
      children: [
        { kind: 'overlay', open: true, dismissAction: 'like', values: tipValues, dismissLocalMutation: hides, bindings: shown,
          children: [{ kind: 'text', text: 'Tip sheet' }] },
        { kind: 'overlay', open: true, dismissAction: 'delete', values: acctValues,
          children: [{ kind: 'text', text: 'Account sheet' }] },
      ],
      press: (fixture) => {
        const overlay = fixture.root.querySelectorAll('[data-gfw-overlay]')[0];
        assert.equal(overlay.getAttribute('data-gfw-overlay-dismiss'), 'like');
        overlay.querySelector('[data-gfw-overlay-scrim]').click();
      },
      want: { id: 'tip' },
    },
  ];
  for (const { name, children, press, want } of cases) {
    await t.test(name, async (subtest) => {
      const view = { kind: 'vstack', id: 'root', localState: { tip: { type: 'bool', bool: true } }, children };
      const fixture = await localFixture(async (cmd) => {
        if (cmd.kind === 'action' || cmd.kind === 'complete') return okAction(cmd);
        if (cmd.kind === 'refresh-view') return { changed: false, viewRevision: cmd.viewRevision };
        return {};
      }, { view, actions: ['like', 'delete'] });
      subtest.after(() => fixture.depart());
      const nodes = () => fixture.root.querySelectorAll('[data-gfw-vkind]').length;
      const before = nodes();
      press(fixture);
      assert.ok(nodes() < before, 'the local mutation hid the pressed control');
      await flush();
      assert.deepEqual(fixture.actions(), ['like'], 'the pressed control\'s action goes to Go');
      const { values } = fixture.commands.find((cmd) => cmd.kind === 'action');
      const got = Object.fromEntries(Object.keys(want).map((k) => [k, values[k]]));
      assert.deepEqual(got, want, 'with the pressed control\'s values');
    });
  }
});

test('view/v1 hiding the focused control leaves a second activation on the view root', async (t) => {
  const view = { kind: 'vstack', id: 'root', localState: { visible: { type: 'bool', bool: true } }, children: [
    { kind: 'button', label: 'Hide hint', localMutation: { key: 'visible', op: 'toggle' },
      bindings: { visible: { key: 'visible', op: 'truthy' } } },
    { kind: 'button', label: 'Confirm', action: 'confirm' },
  ] };
  const fixture = await localFixture(async (cmd) => okAction(cmd), { view, actions: ['confirm'] });
  t.after(() => fixture.depart());
  const [hide, confirm] = fixture.root.querySelectorAll('[data-gfw-view-action]');
  hide.focus();
  hide.click();

  assert.equal(hide.isConnected, false);
  assert.equal(fixture.root.querySelector('[data-gfw-view-action]'), confirm);
  assert.equal(fixture.document.activeElement, fixture.root.querySelector('[data-gfw-view]'));
  fixture.document.activeElement.click();
  fixture.document.dispatchEvent({ type: 'keydown', key: 'Enter', target: fixture.document.activeElement, preventDefault() {} });
  await flush();
  assert.deepEqual(fixture.actions(), []);
});

// Pressing a control again, or holding Enter past the key-repeat delay,
// activates whatever element has focus. A control that hides itself must not
// leave focus on an element that now stands for its sibling.
test('view/v1 a focused control that hides itself leaves no sibling under focus', async (t) => {
  const hides = { key: 'tip', op: 'toggle' };
  const shown = { visible: { key: 'tip', op: 'truthy' } };
  const cases = [
    { name: 'local-only button', tip: { kind: 'button', label: 'Hide tip', localMutation: hides, bindings: shown }, want: [] },
    { name: 'button with an action', tip: { kind: 'button', label: 'Hide tip', action: 'like', localMutation: hides, bindings: shown }, want: ['like'] },
    { name: 'tap gesture', tip: { kind: 'box', bindings: shown, gestures: { onTap: { localMutation: hides } },
      children: [{ kind: 'text', text: 'Hide tip' }] }, want: [] },
  ];
  for (const { name, tip, want } of cases) {
    await t.test(name, async (subtest) => {
      const view = { kind: 'vstack', id: 'root', localState: { tip: { type: 'bool', bool: true } }, children: [
        tip,
        { kind: tip.kind, label: tip.kind === 'button' ? 'Delete account' : undefined, action: tip.kind === 'button' ? 'delete' : undefined,
          gestures: tip.kind === 'box' ? { onTap: { action: 'delete' } } : undefined,
          children: tip.kind === 'box' ? [{ kind: 'text', text: 'Delete account' }] : undefined },
      ] };
      const fixture = await localFixture(async (cmd) => {
        if (cmd.kind === 'action' || cmd.kind === 'complete') return okAction(cmd);
        if (cmd.kind === 'refresh-view') return { changed: false, viewRevision: cmd.viewRevision };
        return {};
      }, { view, actions: ['like', 'delete'] });
      subtest.after(() => fixture.depart());
      const { document } = fixture;
      const controls = () => fixture.root.querySelectorAll('[data-gfw-vkind]').filter((el) => el.parentElement?.getAttribute('data-gfw-vid') === 'root');
      const [tipEl, deleteEl] = controls();
      assert.equal(tipEl.textContent, 'Hide tip');
      const enter = () => {
        const target = document.activeElement;
        if (target.tagName === 'BUTTON') target.click();
        else document.dispatchEvent({ type: 'keydown', key: 'Enter', target, preventDefault() {} });
      };
      tipEl.focus();
      enter();
      assert.equal(controls().length, 1, 'the control hid itself');
      assert.equal(controls()[0], deleteEl, 'the sibling keeps its own element');
      assert.equal(tipEl.isConnected, false, 'the hidden control\'s element is gone');
      const focused = document.activeElement;
      assert.notEqual(focused, deleteEl, 'focus is not on the sibling');
      assert.ok(focused.hasAttribute('data-gfw-view'), 'focus moves to the view container');
      await flush();
      // The repeated Enter lands on the focused element, which sends nothing.
      enter();
      enter();
      await flush();
      assert.deepEqual(fixture.actions(), want, 'a repeated Enter sends no sibling action');
      assert.equal(document.activeElement, focused, 'focus stays on the view container after the reply');
    });
  }
});

// A control that shows an earlier unkeyed sibling keeps its element and focus.
test('view/v1 a control that shows an earlier sibling keeps its element and focus', async () => {
  const view = { kind: 'vstack', id: 'root', localState: { more: { type: 'bool' } }, children: [
    { kind: 'button', label: 'Delete account', action: 'delete', bindings: { visible: { key: 'more', op: 'truthy' } } },
    { kind: 'button', label: 'More', localMutation: { key: 'more', op: 'toggle' } },
  ] };
  const fixture = await localFixture(async (cmd) => (cmd.kind === 'action' || cmd.kind === 'complete') ? okAction(cmd) : {},
    { view, actions: ['delete'] });
  const { document } = fixture;
  const buttons = () => fixture.root.querySelectorAll('button[data-gfw-vkind]');
  const [more] = buttons();
  assert.equal(more.textContent, 'More');
  more.focus();
  more.click();
  assert.deepEqual(buttons().map((b) => b.textContent), ['Delete account', 'More']);
  assert.equal(buttons()[1], more, 'the pressed control keeps its element');
  assert.equal(document.activeElement, more, 'and keeps focus');
  document.activeElement.click();
  await flush();
  assert.deepEqual(fixture.actions(), [], 'a second press toggles again and sends nothing');
  assert.deepEqual(buttons().map((b) => b.textContent), ['More']);
  fixture.depart();
});

const runFrames = (fixture, until) => {
  for (let i = 0; i < 200 && fixture.clock < until; i++) {
    fixture.clock += 16;
    if (!fixture.tick(16)) break;
  }
};

test('view/v1 local store clamps, reconciles, forgets and type-checks values', async () => {
  const decls = (over = {}) => ({
    big: { type: 'number', number: 9e8 },
    n: { type: 'number', number: 2, min: 1, max: 5 },
    flag: { type: 'bool' },
    tab: { type: 'string', string: 'a' },
    ...over,
  });
  const view = {
    kind: 'vstack', id: 'root', localState: decls(),
    children: [
      { kind: 'button', id: 'big-up', label: 'Big up', localMutation: { key: 'big', op: 'increment', number: 5e8 } },
      { kind: 'button', id: 'big-down', label: 'Big down', localMutation: { key: 'big', op: 'decrement', number: 7e8 } },
      { kind: 'button', id: 'n-up', label: 'N up', localMutation: { key: 'n', op: 'increment', number: 10 } },
      { kind: 'button', id: 'n-down', label: 'N down', localMutation: { key: 'n', op: 'decrement', number: 10 } },
      { kind: 'button', id: 'n-toggle', label: 'N toggle', localMutation: { key: 'n', op: 'toggle' } },
      { kind: 'button', id: 'flag', label: 'Flag', localMutation: { key: 'flag', op: 'toggle' } },
      // Go rejects these two; the runtime must not act on them either.
      { kind: 'switch', id: 'bad', label: 'Bad', localMutation: { key: 'tab', op: 'set' } },
      { kind: 'picker', id: 'odd', label: 'Odd', options: [{ value: 'a', label: 'A' }, { value: 'b', label: 'B' }], selected: 'b',
        bindings: { selectedKey: 'flag' } },
      { kind: 'text', id: 'show', bindings: { textTemplate: '{{big}}|{{n}}|{{flag}}|{{tab}}' } },
      { kind: 'button', id: 'sync', label: 'Sync', action: 'like' },
    ],
  };
  const patches = [
    // A narrower max clamps the kept value, and an undeclared key is forgotten.
    { localState: decls({ n: { type: 'number', number: 2, min: 1, max: 3 }, flag: undefined }) },
    { localState: decls({ n: { type: 'number', number: 2, min: 1, max: 3 } }) },
    // A scope with no declarations is forgotten.
    { localState: {} },
    { localState: decls() },
    // A key whose type changes starts from its new declared value.
    { localState: decls({ flag: { type: 'string', string: 'x' } }) },
  ];
  let refreshes = 0;
  const fixture = await localFixture(async (cmd) => {
    if (cmd.kind === 'action' || cmd.kind === 'complete') return okAction(cmd);
    if (cmd.kind === 'refresh-view') {
      const { localState } = patches[refreshes++];
      return { changed: true, viewRevision: cmd.viewRevision + 1, viewPatch: { baseRevision: cmd.viewRevision, ops: [
        { op: 'set-local-state', path: [], localState: JSON.parse(JSON.stringify(localState)) },
      ] } };
    }
    return {};
  }, { view });
  const show = () => fixture.byID('show').textContent;
  const sync = async () => {
    fixture.byID('sync').click();
    await flush();
    await flush();
  };

  fixture.byID('big-up').click();
  assert.equal(show(), '1000000000|2|false|a', 'an increment stops at 1e9');
  for (let i = 0; i < 3; i++) fixture.byID('big-down').click();
  assert.equal(show(), '-1000000000|2|false|a', 'a decrement stops at -1e9');
  fixture.byID('n-down').click();
  assert.equal(show(), '-1000000000|1|false|a', 'min clamps a decrement');
  fixture.byID('n-up').click();
  assert.equal(show(), '-1000000000|5|false|a', 'max clamps an increment');
  fixture.byID('n-toggle').click();
  assert.equal(show(), '-1000000000|5|false|a', 'a toggle on a number key is refused');
  fixture.byID('flag').click();
  assert.equal(show(), '-1000000000|5|true|a');

  const bad = fixture.byID('bad').children.find((child) => child.tagName === 'INPUT');
  bad.checked = true;
  fixture.document.dispatchEvent({ type: 'change', target: bad });
  assert.equal(show(), '-1000000000|5|true|a', 'a control value of the wrong type is refused');
  const picked = () => fixture.byID('odd').children.find((child) => child.getAttribute('aria-checked') === 'true')?.dataset.gfwPickValue;
  assert.equal(picked(), 'b', 'a bound key of the wrong type leaves Go\'s selection');

  await sync();
  assert.equal(refreshes, 1);
  assert.equal(show(), '-1000000000|3|{{flag}}|a', 'a sync clamps to the new max and drops the undeclared key');
  await sync();
  assert.equal(show(), '-1000000000|3|false|a', 'a key declared again starts from its declared value');
  fixture.byID('flag').click();
  await sync();
  await sync();
  assert.equal(show(), '900000000|2|false|a', 'a scope declared again starts from its declared values');
  fixture.byID('flag').click();
  await sync();
  assert.equal(refreshes, 5);
  assert.equal(show(), '900000000|2|x|a', 'a type change restarts the value');
  fixture.depart();
});

test('view/v1 sequences stop for a retrigger, a removed element, a changed spec and wait for a busy action', async (t) => {
  const dieView = (hideKey) => {
    const view = localView();
    view.localState.hidden = { type: 'bool' };
    const die = view.children.find((child) => child.id === 'die');
    if (hideKey) die.bindings = { visible: { key: 'hidden', op: 'falsy' } };
    view.children.push({ kind: 'button', id: 'hide', label: 'Hide', localMutation: { key: 'hidden', op: 'set', bool: true } });
    return view;
  };
  const responder = (extra = {}) => async (cmd) => {
    if (cmd.kind === 'action' && extra.like && cmd.action === 'like') return extra.like;
    if (cmd.kind === 'action' || cmd.kind === 'complete') return okAction(cmd);
    if (cmd.kind === 'refresh-view') return extra.refresh ? extra.refresh(cmd) : { changed: false, viewRevision: cmd.viewRevision };
    return {};
  };

  await t.test('retrigger', async (subtest) => {
    const fixture = await localFixture(responder(), { view: dieView(false) });
    subtest.after(() => fixture.depart());
    fixture.byID('roll').click();
    // Retrigger one frame before the first run ends: its frame already
    // queued must not finish it.
    runFrames(fixture, 190);
    assert.ok(fixture.byID('face'), 'the first run is in its last step');
    fixture.byID('roll').click();
    runFrames(fixture, 280);
    assert.ok(fixture.byID('face'), 'the replaced run did not complete its last step');
    runFrames(fixture, 400);
    assert.equal(fixture.byID('face'), null, 'the new run completes');
    await flush();
    await flush();
    assert.deepEqual(fixture.actions(), ['rolled'], 'one completion action, from the new run');
  });

  await t.test('removed element', async (subtest) => {
    const fixture = await localFixture(responder(), { view: dieView(true) });
    subtest.after(() => fixture.depart());
    fixture.byID('roll').click();
    runFrames(fixture, 50);
    fixture.byID('hide').click();
    assert.equal(fixture.byID('die'), null);
    runFrames(fixture, 400);
    await flush();
    assert.deepEqual(fixture.actions(), [], 'a detached run sends nothing');
    assert.equal(fixture.tick(16), false, 'and stops asking for frames');
  });

  await t.test('changed spec', async (subtest) => {
    let changed = false;
    const fixture = await localFixture(responder({
      refresh: (cmd) => {
        if (changed) return { changed: false, viewRevision: cmd.viewRevision };
        changed = true;
        const anim = JSON.parse(JSON.stringify(localView().children.find((child) => child.id === 'die').animation));
        anim.sequence[0].durationMs = 120;
        return { changed: true, viewRevision: cmd.viewRevision + 1, viewPatch: { baseRevision: cmd.viewRevision, ops: [
          { op: 'set-animation', path: [8], animation: anim },
        ] } };
      },
    }), { view: dieView(false) });
    subtest.after(() => fixture.depart());
    const die = fixture.byID('die');
    fixture.byID('roll').click();
    runFrames(fixture, 50);
    assert.match(die.style.rotate || '', /deg$/);
    fixture.byID('plus').click();
    await flush();
    await flush();
    assert.ok(fixture.byID('die') === die, 'the patch keeps the element');
    assert.equal(die.style.rotate || '', '', 'a changed spec puts a triggered sequence back at rest');
    runFrames(fixture, 400);
    await flush();
    assert.ok(fixture.byID('face'), 'the old run did not complete');
    assert.deepEqual(fixture.actions(), ['like'], 'the old run sent nothing');
  });

  await t.test('busy action', async (subtest) => {
    let replyToLike;
    const like = new Promise((resolve) => { replyToLike = resolve; });
    const fixture = await localFixture(responder({ like }), { view: dieView(false), reduced: true });
    subtest.after(() => fixture.depart());
    fixture.byID('plus').click();
    await flush();
    fixture.byID('roll').click();
    assert.ok(fixture.tick(0), 'the reduced run completes');
    const likeCmd = fixture.commands.find((cmd) => cmd.kind === 'action');
    replyToLike(okAction(likeCmd));
    await flush();
    await flush();
    assert.ok(fixture.tick(50), 'the completion action waited for the busy one');
    await flush();
    await flush();
    assert.deepEqual(fixture.actions(), ['like', 'rolled']);
  });
});

test('view/v1 a closed overlay ignores a scrim click', async () => {
  const view = {
    kind: 'vstack', id: 'root', localState: { n: { type: 'number' } },
    children: [
      { kind: 'overlay', id: 'sheet', open: false, dismissAction: 'like', dismissLocalMutation: { key: 'n', op: 'increment' },
        children: [{ kind: 'text', text: 'Sheet' }] },
      { kind: 'text', id: 'n', bindings: { textTemplate: '{{n}}' } },
    ],
  };
  const fixture = await localFixture(async (cmd) => (cmd.kind === 'action' || cmd.kind === 'complete') ? okAction(cmd) : {}, { view });
  fixture.byID('sheet').querySelector('[data-gfw-overlay-scrim]').click();
  await flush();
  assert.equal(fixture.byID('n').textContent, '0', 'no dismiss mutation');
  assert.deepEqual(fixture.actions(), [], 'no dismiss action');
  fixture.depart();
});


test('view/v1 clearing a retained sequence resets its pose and cancels its completions', async (t) => {
  for (const reduced of [false, true]) {
    await t.test(reduced ? 'reduced motion' : 'running frames', async (subtest) => {
      const fixture = await localFixture(async (cmd) => {
        if (cmd.kind === 'action' || cmd.kind === 'complete') return okAction(cmd);
        if (cmd.kind === 'refresh-view') return {
          changed: true, viewRevision: cmd.viewRevision + 1,
          viewPatch: { baseRevision: cmd.viewRevision, ops: [{ op: 'set-animation', path: [8], clearAnimation: true }] },
        };
        return {};
      }, { reduced });
      subtest.after(() => fixture.depart());
      const die = fixture.byID('die');
      fixture.byID('roll').click();
      if (!reduced) {
        fixture.clock = 50;
        assert.ok(fixture.tick(16));
        assert.match(die.style.rotate || '', /deg$/);
      }

      fixture.byID('plus').click();
      await flush();
      assert.ok(fixture.byID('die') === die, 'the patch retains the element');
      assert.equal(die.hasAttribute('data-gfw-seq'), false);
      assert.equal(die.style.rotate || '', '', 'removing the sequence immediately clears its pose');
      fixture.tick(0);
      runFrames(fixture, 300);
      await flush();
      assert.ok(fixture.byID('face'), 'the canceled step did not run its local completion');
      assert.equal(die.style.scale || '', '', 'no later frame reapplied the pose');
      assert.deepEqual(fixture.actions(), ['like'], 'the canceled sequence did not send a Go action');
    });
  }
});

test('view/v1 clearing a sequence drops its queued Go completion', async (t) => {
  let replyToAction;
  const actionReply = new Promise((resolve) => { replyToAction = resolve; });
  const fixture = await localFixture(async (cmd) => {
    if (cmd.kind === 'action' && cmd.action === 'like') return actionReply;
    if (cmd.kind === 'action' || cmd.kind === 'complete') return okAction(cmd);
    if (cmd.kind === 'refresh-view') return {
      changed: true, viewRevision: cmd.viewRevision + 1,
      viewPatch: { baseRevision: cmd.viewRevision, ops: [{ op: 'set-animation', path: [8], clearAnimation: true }] },
    };
    return {};
  });
  t.after(() => fixture.depart());
  fixture.byID('plus').click();
  await flush();
  const like = fixture.commands.find((cmd) => cmd.kind === 'action');
  assert.equal(like.action, 'like');
  fixture.byID('roll').click();
  runFrames(fixture, 260);
  assert.equal(fixture.byID('face'), null, 'the animation finished while Go was busy');

  replyToAction(okAction(like));
  await flush();
  assert.equal(fixture.byID('die').hasAttribute('data-gfw-seq'), false);
  fixture.tick(50);
  await flush();
  assert.deepEqual(fixture.actions(), ['like']);
});

test('view/v1 sequences wait for their trigger, run their steps and fire onComplete and onCompleteAction', async () => {
  const fixture = await localFixture(async (cmd) => (cmd.kind === 'action' || cmd.kind === 'complete') ? okAction(cmd) : {});
  const die = fixture.byID('die');
  assert.ok(die.hasAttribute('data-gfw-seq'), 'a sequence carries its spec');
  assert.ok(!/gfw-anim-/.test(die.getAttribute('class') || ''), 'a sequence adds no CSS animation class');
  assert.equal(fixture.tick(16), false, 'a triggered sequence waits for its trigger');

  fixture.byID('roll').click();
  fixture.clock = 50;
  assert.ok(fixture.tick(16));
  assert.match(die.style.rotate || '', /deg$/, 'the spin turns the die');
  assert.ok(fixture.byID('face'), 'the face stays until the last step ends');
  runFrames(fixture, 190);
  assert.ok(fixture.byID('face'), 'still spinning up');
  runFrames(fixture, 260);
  assert.equal(fixture.byID('face'), null, 'the step onComplete hides the face');
  await flush();
  await flush();
  assert.deepEqual(fixture.actions(), ['rolled']);
  assert.equal(fixture.commands.find((c) => c.kind === 'action').values?.die, '1', 'onCompleteValues reach Go');
  assert.equal(die.style.scale, '1.2000 1.2000', 'the final pose stays');
  assert.equal(fixture.tick(16), false, 'the runner stops when the sequence ends');

  // A re-render that keeps the trigger keeps the pose; a new trigger restarts it.
  fixture.byID('plus').click();
  assert.equal(die.style.scale, '1.2000 1.2000');
  fixture.byID('roll').click();
  assert.equal(die.style.scale || '', '', 'a retrigger starts from rest');
  fixture.depart();
});

test('view/v1 sequences complete at once under reduced motion and still fire their completions', async () => {
  const fixture = await localFixture(async (cmd) => (cmd.kind === 'action' || cmd.kind === 'complete') ? okAction(cmd) : {}, { reduced: true });
  const die = fixture.byID('die');
  fixture.byID('roll').click();
  assert.equal(die.style.rotate || '', '', 'reduced motion skips the spin');
  assert.ok(fixture.byID('face'), 'completions wait one turn');
  assert.ok(fixture.tick(0), 'completions are queued');
  assert.equal(fixture.byID('face'), null, 'the step onComplete still fires');
  await flush();
  await flush();
  assert.deepEqual(fixture.actions(), ['rolled'], 'the completion action still reaches Go');
  assert.equal(die.style.scale || '', '', 'no motion transform is left behind');
  fixture.depart();
});

test('view/v1 applies set-local-state, set-bindings and local mutation patch ops', async () => {
  const fixture = await localFixture(async (cmd) => {
    if (cmd.kind === 'action' || cmd.kind === 'complete') return okAction(cmd);
    if (cmd.kind === 'refresh-view') {
      return { changed: true, viewRevision: 2, viewPatch: { baseRevision: 1, ops: [
        { op: 'set-bindings', path: [1], bindings: { textTemplate: 'Likes: {{likes}}' } },
        { op: 'set-gestures', path: [0], action: 'like', localMutation: { key: 'likes', op: 'increment', number: 10 } },
        { op: 'set-open', path: [5], open: false },
        { op: 'set-local-state', path: [], localState: { ...localView().localState, extra: { type: 'string', string: 'x' } } },
      ] } };
    }
    return {};
  });
  fixture.byID('plus').click();
  await flush();
  await flush();
  assert.equal(fixture.byID('count').textContent, 'Likes: 6', 'set-bindings changes the template; the client value stays');
  fixture.byID('plus').click();
  assert.equal(fixture.byID('count').textContent, 'Likes: 16', 'set-gestures carries the new local mutation');
  fixture.byID('opener').click();
  assert.ok(!fixture.byID('sheet').hasAttribute('data-gfw-dismiss-local'), 'set-open without dismissLocalMutation removes it');
  fixture.depart();
});

test('view/v1 OnScrub pointer gauge, clamping, disconnect cleanup, deadzone TapHoldAction, and actions-bar accessibility', async () => {
  const actions = [];
  const fixture = await connected(async (cmd) => {
    if (cmd.kind === 'action') {
      actions.push({ action: cmd.action, values: { ...(cmd.values || {}) } });
      return { version: 1, revision: cmd.revision, response: { version: 1, announcement: 'Updated' } };
    }
    if (cmd.kind === 'complete') {
      return { version: 1, revision: cmd.revision, response: { version: 1, announcement: 'Updated' } };
    }
    return {};
  }, {
    config: {
      route: '/scrub',
      routes: [{ path: '/scrub', actions: ['set-life', 'open-keypad', 'tap'] }],
    },
  });

  const viewRoot = fixture.document.createElement('div');
  viewRoot.style = {};
  viewRoot.setAttribute('data-gfw-view', '');

  const scrubEl = fixture.document.createElement('div');
  scrubEl.style = {};
  scrubEl.setAttribute('data-gfw-vid', 'life');
  scrubEl.setAttribute('role', 'group');
  scrubEl.setAttribute('data-gfw-a11y-host', '');
  scrubEl.setAttribute('data-gfw-view-action', 'tap');
  scrubEl.setAttribute('data-gfw-scrub', JSON.stringify({
    action: 'set-life',
    values: { seat: '1', value: 'stale', delta: 'stale' },
    initialValue: 20,
    minValue: 18,
    maxValue: 22,
    step: 1,
    fastStep: 5,
    delayMs: 240,
    centerFraction: 0.4,
    label: 'Life',
    tapHoldAction: 'open-keypad',
    tapHoldValues: { seat: '1' },
  }));
  scrubEl.getBoundingClientRect = () => ({ left: 0, top: 0, right: 100, bottom: 200, width: 100, height: 200 });

  const disabledScrub = fixture.document.createElement('div');
  disabledScrub.style = {};
  disabledScrub.setAttribute('data-gfw-vid', 'locked');
  disabledScrub.setAttribute('role', 'group');
  disabledScrub.setAttribute('data-gfw-a11y-host', '');
  disabledScrub.setAttribute('data-gfw-vdisabled', '');
  disabledScrub.setAttribute('aria-disabled', 'true');
  disabledScrub.setAttribute('data-gfw-scrub', JSON.stringify({
    action: 'set-life', initialValue: 20, step: 1, fastStep: 5, delayMs: 240, label: 'Locked',
  }));
  disabledScrub.getBoundingClientRect = () => ({ left: 0, top: 220, right: 100, bottom: 320, width: 100, height: 100 });

  viewRoot.append(scrubEl, disabledScrub);
  fixture.root.append(viewRoot);
  fixture.mutate();
  await flush();

  // 1. Actions bar exposes step, fastStep, and exact actions; disabled host exposes none
  const labels = barLabels(scrubEl);
  assert.ok(labels.includes('Increase Life by 1'));
  assert.ok(labels.includes('Decrease Life by 1'));
  assert.ok(labels.includes('Increase Life by 5'));
  assert.ok(labels.includes('Decrease Life by 5'));
  assert.ok(labels.includes('Set exact Life'));
  assert.deepEqual(barLabels(disabledScrub), [], 'disabled scrub host should not expose actions');

  barButton(scrubEl, 'Increase Life by 5').click();
  await flush();
  await flush();
  assert.equal(actions.length, 1);
  assert.equal(actions[0].action, 'set-life');
  assert.equal(actions[0].values.seat, '1');
  assert.equal(actions[0].values.value, '22');
  assert.equal(actions[0].values.delta, '2');

  barButton(scrubEl, 'Decrease Life by 5').click();
  await flush();
  await flush();
  assert.equal(actions.length, 2);
  assert.equal(actions[1].values.seat, '1');
  assert.equal(actions[1].values.value, '18');
  assert.equal(actions[1].values.delta, '-2');

  barButton(scrubEl, 'Set exact Life').click();
  await flush();
  await flush();
  assert.equal(actions.length, 3);
  assert.equal(actions[2].action, 'open-keypad');
  assert.equal(actions[2].values.seat, '1');

  // 2. Pointer hold + move up mounts overlay on document.body (outside reconciled scrubEl) and commits once on pointerup
  actions.length = 0;
  fixture.document.dispatchEvent({ type: 'pointerdown', target: scrubEl, pointerId: 10, button: 0, clientX: 50, clientY: 100, preventDefault() {} });
  assert.ok(fixture.tick(240), 'scrub delay timer should fire');
  const overlay = fixture.document.body.children.find((child) => child.hasAttribute?.('data-gfw-scrub-overlay'));
  assert.ok(overlay, 'scrub overlay should mount on document.body');
  assert.equal(scrubEl.children.some((child) => child.hasAttribute?.('data-gfw-scrub-overlay')), false, 'overlay must not mount inside reconciled subtree');

  fixture.document.dispatchEvent({ type: 'pointermove', target: scrubEl, pointerId: 10, clientX: 50, clientY: 40, preventDefault() {} });
  fixture.document.dispatchEvent({ type: 'pointerup', target: scrubEl, pointerId: 10, clientX: 50, clientY: 40, preventDefault() {} });
  await flush();
  await flush();
  assert.equal(actions.length, 1);
  assert.equal(actions[0].action, 'set-life');
  assert.equal(actions[0].values.seat, '1');
  assert.equal(actions[0].values.value, '21');
  assert.equal(actions[0].values.delta, '1');
  assert.equal(fixture.document.body.children.some((child) => child.hasAttribute?.('data-gfw-scrub-overlay')), false, 'overlay removed after pointerup');
  assert.equal(fixture.tick(30), false, 'no scrub tick timer left after commit');

  // 3. pointercancel sends nothing and cleans up overlay + timers
  actions.length = 0;
  fixture.document.dispatchEvent({ type: 'pointerdown', target: scrubEl, pointerId: 11, button: 0, clientX: 50, clientY: 100, preventDefault() {} });
  assert.ok(fixture.tick(240));
  fixture.document.dispatchEvent({ type: 'pointermove', target: scrubEl, pointerId: 11, clientX: 50, clientY: 160, preventDefault() {} });
  fixture.document.dispatchEvent({ type: 'pointercancel', target: scrubEl, pointerId: 11, clientX: 50, clientY: 160, preventDefault() {} });
  await flush();
  assert.equal(actions.length, 0, 'pointercancel must not commit');
  assert.equal(fixture.tick(30), false, 'pointercancel must clear tick timer');

  // 4. Deadzone hold + release fires tapHoldAction; pushing out at maxValue does not
  actions.length = 0;
  fixture.document.dispatchEvent({ type: 'pointerdown', target: scrubEl, pointerId: 12, button: 0, clientX: 50, clientY: 100, preventDefault() {} });
  assert.ok(fixture.tick(240));
  fixture.document.dispatchEvent({ type: 'pointerup', target: scrubEl, pointerId: 12, clientX: 50, clientY: 100, preventDefault() {} });
  await flush();
  await flush();
  assert.equal(actions.length, 1);
  assert.equal(actions[0].action, 'open-keypad');

  actions.length = 0;
  scrubEl.setAttribute('data-gfw-scrub', JSON.stringify({
    action: 'set-life', initialValue: 22, maxValue: 22, step: 1, fastStep: 5, delayMs: 240, tapHoldAction: 'open-keypad',
  }));
  fixture.document.dispatchEvent({ type: 'pointerdown', target: scrubEl, pointerId: 13, button: 0, clientX: 50, clientY: 100, preventDefault() {} });
  assert.ok(fixture.tick(240));
  fixture.document.dispatchEvent({ type: 'pointermove', target: scrubEl, pointerId: 13, clientX: 50, clientY: 20, preventDefault() {} });
  fixture.document.dispatchEvent({ type: 'pointerup', target: scrubEl, pointerId: 13, clientX: 50, clientY: 20, preventDefault() {} });
  await flush();
  assert.equal(actions.length, 0, 'clamped scrub outside deadzone must not fire tapHoldAction');

  // 5. Disabled element refuses pointer scrub
  actions.length = 0;
  fixture.document.dispatchEvent({ type: 'pointerdown', target: disabledScrub, pointerId: 14, button: 0, clientX: 50, clientY: 260, preventDefault() {} });
  assert.equal(fixture.tick(240), false, 'disabled scrub should not arm timer');

  // 6. Disconnecting element mid-scrub stops ticking and commits nothing on pointerup
  actions.length = 0;
  fixture.document.dispatchEvent({ type: 'pointerdown', target: scrubEl, pointerId: 15, button: 0, clientX: 50, clientY: 100, preventDefault() {} });
  assert.ok(fixture.tick(240));
  scrubEl.remove();
  assert.ok(fixture.tick(30), 'next tick detects disconnected element and cancels');
  assert.equal(fixture.tick(30), false, 'no further tick scheduled after disconnect');
  fixture.document.dispatchEvent({ type: 'pointerup', target: scrubEl, pointerId: 15, clientX: 50, clientY: 40, preventDefault() {} });
  await flush();
  assert.equal(actions.length, 0, 'disconnected scrub must not commit');

  fixture.depart();
});

test('view/v1 text inputs fit typed and pasted text to the shared Go limits', async () => {
  const fixtureData = JSON.parse(require('node:fs').readFileSync(
    require('node:path').join(__dirname, '..', '..', 'nativeui', 'testdata', 'text_input_fit.json'), 'utf8'));
  assert.equal(fixtureData.maxBytes, 8192);
  const expand = (pieces) => pieces.map(([text, count]) => text.repeat(count)).join('');
  const actions = [];
  const fixture = await connected(actionResponder(actions), {
    config: { route: '/fit', routes: [{ path: '/fit', actions: ['save'] }] },
  });
  const doc = fixture.document;
  const viewRoot = el(doc, 'div', { 'data-gfw-view': '' });
  fixture.root.append(viewRoot);
  const field = (multiline, maxLength) => {
    const attrs = { 'data-gfw-view-input': 'save' };
    if (maxLength > 0) attrs['data-gfw-max-length'] = String(maxLength);
    const input = el(doc, multiline ? 'textarea' : 'input', attrs);
    viewRoot.append(input);
    return input;
  };
  const type = (input, value, composing = false) => {
    input.value = value;
    doc.dispatchEvent({ type: 'input', target: input, isComposing: composing });
  };
  for (const c of fixtureData.cases) {
    const existing = expand(c.existing);
    const want = expand(c.want);
    const input = field(c.multiline, c.maxLength);
    type(input, existing);
    assert.equal(input.value, existing, `${c.name}: existing text stays`);
    type(input, existing + expand(c.insert));
    assert.equal(input.value, want, `${c.name}`);
    // Pasting everything into an empty field fits the same way.
    const pasted = field(c.multiline, c.maxLength);
    type(pasted, existing + expand(c.insert));
    assert.equal(pasted.value, want, `${c.name} (one paste)`);
  }

  // An insertion in the middle is what gets cut, not the text after it.
  const middle = field(false, 5);
  type(middle, 'abcd');
  type(middle, 'axyzbcd');
  assert.equal(middle.value, 'axbcd');
  // A field's first edit keeps the value its markup came with.
  const seeded = el(doc, 'input', { 'data-gfw-view-input': 'save', 'data-gfw-max-length': '5', value: 'abcd' });
  viewRoot.append(seeded);
  type(seeded, 'axyzbcd');
  assert.equal(seeded.value, 'axbcd');
  // Replacing half of a surrogate pair replaces the whole character.
  const emoji = field(false, 0);
  type(emoji, 'x\ud83d\ude00');
  type(emoji, 'x\ud83d\ude01');
  assert.equal(emoji.value, 'x\ud83d\ude01');
  type(emoji, 'a\ud83d\ude00x');
  type(emoji, 'a\ud83e\ude00x');
  assert.equal(emoji.value, 'a\ud83e\ude00x');
  // Lone surrogates never reach Go, which would turn them into U+FFFD.
  const lone = field(false, 0);
  type(lone, 'a\ud800b\udc00c\ud83d\ude00');
  assert.equal(lone.value, 'abc\ud83d\ude00');
  // The text is left alone during composition and fitted when it ends.
  const ime = field(false, 2);
  type(ime, 'abc', true);
  assert.equal(ime.value, 'abc');
  doc.dispatchEvent({ type: 'compositionend', target: ime });
  assert.equal(ime.value, 'ab');
  // What the field submits is the fitted text.
  doc.dispatchEvent({ type: 'keydown', key: 'Enter', target: lone });
  await flush();
  await flush();
  assert.deepEqual(actions.at(-1), { action: 'save', values: { value: 'abc\ud83d\ude00' } });
  fixture.depart();
});

// An unkeyed control's reconcile key counts only its unkeyed siblings, so Go
// removing or adding a keyed sibling before a focused text input leaves the
// input's element, focus and unsent text alone. Runs on a tree with local
// state, on a plain tree the client built, and on a plain server-rendered
// DOM.
test('view/v1 a keyed sibling added or removed before an unkeyed input keeps the input, its focus and its text', async (t) => {
  const banner = (id, text) => ({ kind: 'text', id, text });
  const form = (local) => ({ kind: 'vstack', id: 'root', ...(local ? { localState: { n: { type: 'number' } } } : {}), children: [
    banner('banner', 'Saved'),
    { kind: 'text-input', label: 'Name', value: 'Ada', action: 'save' },
    { kind: 'button', label: 'Save', action: 'save' },
  ] });
  const saveButton = (doc) => el(doc, 'button', { type: 'button', 'data-gfw-vkind': 'button', 'data-gfw-view-action': 'save' }, 'Save');
  // The server-rendered DOM: the whole form, or only a Save button that a
  // first patch replaces with a form the client builds.
  const serverDOM = (doc, whole) => {
    const viewRoot = el(doc, 'div', { 'data-gfw-view': '' });
    const stack = el(doc, 'div', { 'data-gfw-vkind': 'vstack', 'data-gfw-vid': 'root' });
    if (whole) {
      const input = el(doc, 'input', { 'data-gfw-vkind': 'text-input', 'data-gfw-view-input': 'save', 'aria-label': 'Name', type: 'text', value: 'Ada' });
      input.value = 'Ada';
      stack.append(el(doc, 'div', { 'data-gfw-vkind': 'text', 'data-gfw-vid': 'banner' }, 'Saved'), input, saveButton(doc));
    } else {
      stack.append(saveButton(doc));
    }
    viewRoot.append(stack);
    return viewRoot;
  };
  const cases = [
    { name: 'tree with local state', local: true },
    { name: 'plain tree built by the client', server: 'button', firstPatch: [{ op: 'replace', path: [], node: form(false) }] },
    { name: 'plain server-rendered tree', server: 'form', firstPatch: [{ op: 'set-label', path: [2], label: 'Save' }] },
  ];
  for (const { name, local, server, firstPatch } of cases) {
    await t.test(name, async (subtest) => {
      const patches = [
        ...(firstPatch ? [firstPatch] : []),
        [{ op: 'remove', path: [], index: 0 }],
        [{ op: 'insert', path: [], index: 0, node: banner('error', 'Name is taken') }],
      ];
      const handle = async (cmd) => {
        if (cmd.kind === 'action' || cmd.kind === 'complete') return okAction(cmd);
        if (cmd.kind === 'refresh-view') {
          const ops = patches.shift();
          if (!ops) return { changed: false, viewRevision: cmd.viewRevision };
          return { changed: true, viewRevision: cmd.viewRevision + 1, viewPatch: { baseRevision: cmd.viewRevision, ops } };
        }
        return {};
      };
      const fixture = server
        ? await connected(handle, {
          config: { route: '/local', routes: [{ path: '/local', actions: ['save'] }] },
          openScreen: { view: server === 'form' ? form(false) : { kind: 'vstack', id: 'root', children: [{ kind: 'button', label: 'Save', action: 'save' }] } },
          openReply: { viewRevision: 1 },
        })
        : await localFixture(handle, { view: form(local), actions: ['save'] });
      subtest.after(() => fixture.depart());
      const { document } = fixture;
      if (server) {
        fixture.root.append(serverDOM(document, server === 'form'));
        fixture.mutate();
        await flush();
      }
      const stack = () => fixture.root.querySelector('[data-gfw-vid="root"]');
      const field = () => stack().querySelector('[data-gfw-vkind="text-input"]');
      const save = async () => {
        stack().querySelector('button[data-gfw-vkind="button"]').click();
        await flush();
        await flush();
      };
      if (server === 'button') await save();
      const input = field();
      assert.ok(input, 'the input is shown');
      input.focus();
      input.value = 'Ada Lovelace';
      document.dispatchEvent({ type: 'input', target: input });
      if (server === 'form') await save();
      for (const [step, first] of [['removed', null], ['inserted', 'error']]) {
        await save();
        assert.equal(stack().children[0]?.getAttribute('data-gfw-vid') || null, first, `the keyed banner was ${step}`);
        assert.strictEqual(field(), input, `the input keeps its element when a keyed sibling is ${step}`);
        assert.strictEqual(document.activeElement, input, `the input keeps focus when a keyed sibling is ${step}`);
        assert.equal(input.value, 'Ada Lovelace', `the input keeps unsent text when a keyed sibling is ${step}`);
      }
    });
  }
});

// The first patch on a server-rendered DOM, whose elements carry no client
// source keys, adopts unkeyed elements by position, so a focused input keeps
// its element and focus.
test('view/v1 the first patch adopts a focused server-rendered input', async () => {
  let patched = false;
  const fixture = await connected(async (cmd) => {
    if (cmd.kind === 'action' || cmd.kind === 'complete') return okAction(cmd);
    if (cmd.kind === 'refresh-view') {
      if (patched) return { changed: false, viewRevision: cmd.viewRevision };
      patched = true;
      return { changed: true, viewRevision: 2, viewPatch: { baseRevision: 1, ops: [{ op: 'set-text', path: [0], text: 'Saving' }] } };
    }
    return {};
  }, {
    config: { route: '/form', routes: [{ path: '/form', actions: ['save'] }] },
    openScreen: { view: { kind: 'vstack', id: 'root', children: [
      { kind: 'text', text: 'Edit' },
      { kind: 'text-input', label: 'Name', value: 'Ada', action: 'save' },
    ] } },
    openReply: { viewRevision: 1 },
  });
  const doc = fixture.document;
  const viewRoot = el(doc, 'div', { 'data-gfw-view': '' });
  const stack = el(doc, 'div', { 'data-gfw-vkind': 'vstack', 'data-gfw-vid': 'root' });
  const input = el(doc, 'input', { 'data-gfw-vkind': 'text-input', 'data-gfw-view-input': 'save', 'aria-label': 'Name', type: 'text', value: 'Ada' });
  input.value = 'Ada';
  stack.append(el(doc, 'div', { 'data-gfw-vkind': 'text' }, 'Edit'), input);
  viewRoot.append(stack);
  fixture.root.append(viewRoot);
  fixture.mutate();
  await flush();
  assert.equal(stack.querySelector('[data-gfw-local-source]'), null, 'the server DOM has no client source keys');
  input.focus();
  doc.dispatchEvent({ type: 'keydown', key: 'Enter', target: input, preventDefault() {} });
  await flush();
  await flush();
  assert.deepEqual(fixture.commands.filter((c) => c.kind === 'action').map((c) => c.action), ['save']);
  assert.equal(stack.children[0].textContent, 'Saving', 'the patch applied');
  assert.strictEqual(stack.children[1], input, 'the server-rendered input is adopted, not replaced');
  assert.ok(input.hasAttribute('data-gfw-local-source'), 'the adopted input takes its source key');
  assert.strictEqual(doc.activeElement, input, 'the input keeps focus');
  fixture.depart();
});

// A view/v1 screen with a text node and an action button, mounted the way the
// Go markup mounts it. The text node shows whether a patch reached the DOM.
// With live, the screen also starts its live watch and has the live controls.
const answered = (cmd) => {
  if (cmd.kind === 'action' || cmd.kind === 'complete') return { response: { version: 1, announcement: 'Updated' } };
  if (cmd.kind === 'open') return { instance: 'instance-2', screen: {} };
  return {};
};
const patchScreen = async (handle, options = {}) => {
  const fetched = [];
  const fixture = await connected(handle, {
    config: { route: '/p', routes: [{ path: '/p', actions: ['go'] }] },
    openScreen: {
      ...(options.live ? { live: { version: 'v1' } } : {}),
      view: { kind: 'vstack', id: 'root', children: [{ kind: 'text', id: 'a', text: 'A' }, { kind: 'button', id: 'b', label: 'Go', action: 'go' }] },
    },
    openReply: { viewRevision: options.viewRevision ?? 1 },
    setup(f) {
      if (!options.live) return;
      const panel = el(f.document, 'div', { 'data-gfw-live-controls': '' });
      f.liveCancel = el(f.document, 'button', { type: 'button', 'data-gfw-live-cancel': '' });
      panel.append(el(f.document, 'p', { 'data-gfw-live-status': '' }), el(f.document, 'button', { type: 'button', 'data-gfw-live-retry': '' }), f.liveCancel);
      f.root.append(panel);
    },
    beforeRuntime(inner) {
      options.beforeRuntime?.(inner);
      // A full live refresh reads the screen's HTML; record it instead.
      inner.context.fetch = async (url) => { fetched.push(url); return { ok: false }; };
      if (!options.viewport) return;
      Object.assign(inner.window, { innerWidth: 390, innerHeight: 844, devicePixelRatio: 3, matchMedia: () => ({ matches: false }) });
      inner.load('viewport.js');
    },
  });
  const doc = fixture.document;
  const stack = el(doc, 'div', { 'data-gfw-vkind': 'vstack', 'data-gfw-vid': 'root' });
  const text = el(doc, 'div', { 'data-gfw-vkind': 'text', 'data-gfw-vid': 'a' }, 'A');
  const button = el(doc, 'button', { type: 'button', 'data-gfw-vkind': 'button', 'data-gfw-vid': 'b', 'data-gfw-view-action': 'go' }, 'Go');
  const viewRoot = el(doc, 'div', { 'data-gfw-view': '' });
  stack.append(text, button);
  viewRoot.append(stack);
  fixture.root.append(viewRoot);
  const press = async () => { button.click(); await flush(); await flush(); };
  const settle = async () => { await flush(); await flush(); };
  const resize = async (width, height) => {
    Object.assign(fixture.window, { innerWidth: width, innerHeight: height });
    fixture.window.dispatchEvent({ type: 'resize' });
    assert.ok(fixture.tick(150), 'a resize schedules one settled report');
    await settle();
  };
  return { fixture, stack, text, button, viewRoot, press, settle, resize, fetched };
};
const patchReply = (cmd, ops) => ({ changed: true, viewRevision: cmd.viewRevision + 1, viewPatch: { baseRevision: cmd.viewRevision, ops } });
const changeText = { op: 'set-text', path: [0], text: 'Changed' };

test('view-patch/v1 refuses malformed patches and asks for the full screen', async () => {
  const node = { kind: 'text', text: 'New' };
  const badOps = {
    'null op': null,
    'path past end': { op: 'set-text', path: [2], text: 'Outside' },
    'replace missing node': { op: 'replace', path: [0] },
    'replace past end': { op: 'replace', path: [2], node },
    'replace negative': { op: 'replace', path: [-1], node },
    'insert missing index': { op: 'insert', path: [], node },
    'insert fractional index': { op: 'insert', path: [], index: 0.5, node },
    'insert past end': { op: 'insert', path: [], index: 3, node },
    'insert negative': { op: 'insert', path: [], index: -1, node },
    'remove missing index': { op: 'remove', path: [] },
    'remove past end': { op: 'remove', path: [], index: 2 },
    'remove negative': { op: 'remove', path: [], index: -1 },
    'reorder short': { op: 'reorder', path: [], order: [1] },
    'reorder duplicate': { op: 'reorder', path: [], order: [0, 0] },
    'reorder out of range': { op: 'reorder', path: [], order: [0, 2] },
    'reorder fractional': { op: 'reorder', path: [], order: [0, 0.5] },
    'unknown op': { op: 'set-everything', path: [0] },
    'checked not boolean': { op: 'set-checked', path: [0], checked: 'yes' },
    'disabled missing': { op: 'set-disabled', path: [0] },
    'open missing': { op: 'set-open', path: [0] },
    'slider not a number': { op: 'set-slider', path: [0], sliderValue: 'x' },
    'picker options not a list': { op: 'set-picker', path: [0], options: 'x' },
  };
  const badReplies = {
    'result revision not after its base': cmd => ({ changed: true, viewRevision: cmd.viewRevision, viewPatch: { baseRevision: cmd.viewRevision, ops: [changeText] } }),
    'unchanged at another revision': cmd => ({ changed: false, viewRevision: cmd.viewRevision + 1 }),
    'stale error': () => ({ error: { code: 'stale', message: 'Open the screen again to refresh it.' } }),
  };
  let reply;
  const { fixture, stack, text, press } = await patchScreen(async (cmd) => cmd.kind === 'refresh-view' ? reply(cmd) : answered(cmd));
  const cases = [
    ...Object.entries(badOps).map(([name, op]) => [name, cmd => patchReply(cmd, [changeText, op])]),
    ...Object.entries(badReplies),
  ];
  for (const [name, answer] of cases) {
    reply = answer;
    const navigations = fixture.navigations.length;
    await press();
    assert.equal(fixture.navigations.length, navigations + 1, `${name}: expected a full refresh`);
    assert.equal(text.textContent, 'A', `${name}: the mounted tree changed`);
    assert.equal(stack.children.length, 2, `${name}: the mounted children changed`);
  }
  reply = cmd => patchReply(cmd, [changeText]);
  const navigations = fixture.navigations.length;
  await press();
  assert.equal(fixture.navigations.length, navigations, 'a valid patch needs no full refresh');
  assert.equal(text.textContent, 'Changed');
  fixture.depart();
});

test('view-patch/v1 without a view revision refreshes the full screen and sends no refresh-view', async () => {
  const { fixture, press } = await patchScreen(async (cmd) => answered(cmd), { viewRevision: 0 });
  await press();
  assert.equal(fixture.commands.filter(c => c.kind === 'refresh-view').length, 0);
  assert.equal(fixture.navigations.length, 1);
  fixture.depart();
});

test('view-patch/v1 drops a reply whose baseline was replaced while it was in flight', async () => {
  const held = [];
  const { fixture, stack, press, settle, resize } = await patchScreen(async (cmd) => {
    if (cmd.kind === 'refresh-view') return new Promise(resolve => held.push({ cmd, resolve }));
    return answered(cmd);
  }, { viewport: true });
  await resize(1180, 820);
  await press();
  assert.equal(held.length, 2, 'a resize refresh and an action refresh should both be in flight');
  assert.deepEqual(held.map(h => h.cmd.viewRevision), [1, 1]);
  held[1].resolve(patchReply(held[1].cmd, [{ op: 'insert', path: [], index: 0, node: { kind: 'text', id: 'n1', text: 'First' } }]));
  await settle();
  assert.equal(stack.children.length, 3);
  held[0].resolve({ changed: true, viewRevision: 3, viewPatch: { baseRevision: 1, ops: [{ op: 'insert', path: [], index: 0, node: { kind: 'text', id: 'n2', text: 'Second' } }] } });
  await settle();
  assert.deepEqual(stack.children.map(c => c.textContent), ['First', 'A', 'Go'], 'the older reply must not patch the newer tree');
  fixture.depart();
});

test('view-patch/v1 ignores a reply that arrives after its screen moved on', async (t) => {
  const pending = async (setup, change, check) => {
    const held = [];
    const screen = await patchScreen(async (cmd) => {
      if (cmd.kind === 'watch') return { changed: true, dataVersion: 'v2' };
      if (cmd.kind === 'refresh-view') return new Promise(resolve => held.push({ cmd, resolve }));
      return answered(cmd);
    }, setup);
    if (setup.live) {
      screen.fixture.tick(50);
      await screen.settle();
    } else await screen.press();
    assert.equal(held.length, 1, 'a refresh-view should be in flight');
    await change(screen);
    held[0].resolve(patchReply(held[0].cmd, [changeText]));
    await screen.settle();
    assert.equal(screen.text.textContent, 'A', 'the late reply patched the view');
    check?.(screen);
  };
  await t.test('the screen left the document', () => pending({}, ({ fixture }) => fixture.root.remove()));
  await t.test('the screen was set up again', () => pending({}, async ({ fixture, settle }) => {
    fixture.root.dataset.gfwConfig = JSON.stringify({ ...JSON.parse(fixture.root.dataset.gfwConfig), title: 'again' });
    fixture.mutate();
    await settle();
  }));
  await t.test('the screen navigated', () => pending({}, async ({ fixture, viewRoot, settle }) => {
    const link = el(fixture.document, 'a', { 'data-gfw-view-dest': '/p' }, 'Again');
    viewRoot.append(link);
    link.click();
    await settle();
    assert.equal(fixture.navigations.length, 1);
  }));
  await t.test('the live read was cancelled', () => pending({ live: true }, async ({ fixture }) => {
    fixture.liveCancel.click();
  }));
});

test('a pending refresh-view during a live read keeps the view and reads no HTML', async () => {
  const { fixture, text, settle, fetched } = await patchScreen(async (cmd) => {
    if (cmd.kind === 'watch') return { changed: true, dataVersion: 'v2' };
    if (cmd.kind === 'refresh-view') return { error: { code: 'pending', message: 'Wait for the current action before refreshing the view.' } };
    return answered(cmd);
  }, { live: true });
  fixture.tick(50);
  await settle();
  assert.equal(fixture.commands.filter(c => c.kind === 'refresh-view').length, 1);
  assert.deepEqual(fetched, [], 'a pending reply must not fall back to a full HTML read');
  assert.equal(fixture.navigations.length, 0);
  assert.equal(text.textContent, 'A');
  fixture.depart();
});

// A ViewMotion drawer mounted in a view/v1 screen. With frames, animation
// frames are queued for the test to run, and Date.now() reads clock.now.
const motionScreen = async (motion, options = {}) => {
  const actions = [];
  const frames = [];
  const clock = { now: 1000 };
  const fixture = await connected(actionResponder(actions), {
    config: { route: '/motion', routes: [{ path: '/motion', actions: ['snap'] }] },
    beforeRuntime({ context }) {
      if (!options.frames) return;
      context.requestAnimationFrame = callback => frames.push(callback);
      context.Date = class extends Date { static now() { return clock.now; } };
    },
  });
  const doc = fixture.document;
  const viewRoot = el(doc, 'div', { 'data-gfw-view': '' });
  const drawer = el(doc, 'div', { 'data-gfw-vid': 'drawer', 'data-gfw-motion': JSON.stringify(motion) });
  drawer.style = {};
  viewRoot.append(drawer);
  fixture.root.append(viewRoot);
  fixture.mutate();
  await flush();
  const pointer = (type, clientX) => doc.dispatchEvent({ type, target: drawer, pointerId: 9, button: 0, clientX, clientY: 50, preventDefault() {} });
  return { fixture, viewRoot, drawer, actions, frames, clock, pointer };
};
const drawerMotion = { axis: 'x', minX: -120, maxX: 0, snapPoints: [{ id: 'closed', x: 0 }, { id: 'open', x: -120 }], onSnap: { action: 'snap' } };

test('ViewMotion without rubber band stops at its bounds and clamped bindings stop at their output range', async () => {
  const { fixture, drawer, pointer } = await motionScreen({
    axis: 'x', minX: -120, maxX: 0,
    bindings: [{ input: 'tx', property: 'rotationDeg', inputMin: -60, inputMax: 0, outputMin: -6, outputMax: 0, clamp: true }],
  });
  pointer('pointerdown', 200);
  pointer('pointermove', 0);
  assert.equal(drawer.style.transform, 'translate3d(-120.00px, 0.00px, 0) rotate(-6.0deg)');
  pointer('pointermove', 300);
  assert.equal(drawer.style.transform, 'translate3d(0.00px, 0.00px, 0) rotate(0.0deg)');
  pointer('pointerup', 300);
  fixture.depart();
});

test('a cancelled ViewMotion drag settles without sending onSnap', async () => {
  const { fixture, drawer, actions, pointer } = await motionScreen(drawerMotion);
  pointer('pointerdown', 200);
  pointer('pointermove', 110);
  pointer('pointercancel', 110);
  await flush();
  await flush();
  assert.equal(drawer.style.transform, 'translate3d(-120.00px, 0.00px, 0)');
  assert.deepEqual(actions, []);
  fixture.depart();
});

test('a ViewMotion spring lasts at least 50 ms and stops when its node leaves', async () => {
  const { fixture, drawer, actions, frames, clock, pointer } = await motionScreen({ ...drawerMotion, springDurationMs: 1 }, { frames: true });
  pointer('pointerdown', 200);
  pointer('pointermove', 110);
  pointer('pointerup', 110);
  assert.equal(frames.length, 1, 'the snap should start a spring');
  clock.now += 10;
  frames.shift()();
  assert.equal(frames.length, 1, 'the spring ended before its 50 ms floor');
  assert.deepEqual(actions, []);
  const shown = drawer.style.transform;
  drawer.remove();
  clock.now += 10;
  frames.shift()();
  assert.equal(frames.length, 0, 'the spring kept running for a removed node');
  assert.equal(drawer.style.transform, shown, 'the spring moved a removed node');
  await flush();
  assert.deepEqual(actions, []);
  fixture.depart();
});

test('a ViewMotion drag stops when its node or screen is no longer current', async (t) => {
  const drag = async (change) => {
    const screen = await motionScreen(drawerMotion);
    screen.pointer('pointerdown', 200);
    screen.pointer('pointermove', 150);
    const shown = screen.drawer.style.transform;
    assert.equal(shown, 'translate3d(-50.00px, 0.00px, 0)');
    await change(screen);
    screen.pointer('pointermove', 80);
    assert.equal(screen.drawer.style.transform, shown, 'the drag kept moving the node');
    screen.pointer('pointerup', 80);
    await flush();
    await flush();
    assert.equal(screen.drawer.style.transform, shown, 'the release settled the node');
    assert.deepEqual(screen.actions, [], 'the release sent onSnap');
  };
  await t.test('the node left the document', () => drag(({ drawer }) => drawer.remove()));
  await t.test('the screen left the document', () => drag(({ fixture }) => fixture.root.remove()));
  await t.test('the node moved to another screen', () => drag(({ fixture, drawer }) => {
    const other = el(fixture.document, 'div', { 'data-gfw-screen': '' });
    fixture.document.body.append(other);
    other.append(drawer);
  }));
  await t.test('the screen navigated', () => drag(async ({ fixture, viewRoot }) => {
    const link = el(fixture.document, 'a', { 'data-gfw-view-dest': '/motion' }, 'Again');
    viewRoot.append(link);
    link.click();
    await flush();
    assert.equal(fixture.navigations.length, 1);
  }));
  await t.test('the screen was set up again', () => drag(async ({ fixture }) => {
    fixture.root.dataset.gfwConfig = JSON.stringify({ ...JSON.parse(fixture.root.dataset.gfwConfig), title: 'again' });
    fixture.mutate();
    await flush();
  }));
});

// No pointermove runs between the change and the release, so only the checks
// on pointerup, on settle entry and in dispatchSnap stand between the release
// and an onSnap sent for a screen that is no longer current.
test('a ViewMotion release with no move after its node or screen changed sends no onSnap', async (t) => {
  const release = async (change) => {
    const screen = await motionScreen(drawerMotion);
    screen.pointer('pointerdown', 200);
    screen.pointer('pointermove', 150);
    const shown = screen.drawer.style.transform;
    assert.equal(shown, 'translate3d(-50.00px, 0.00px, 0)');
    await change(screen);
    screen.pointer('pointerup', 150);
    await flush();
    await flush();
    assert.deepEqual(screen.actions, [], 'the release sent onSnap');
    assert.equal(screen.drawer.style.transform, shown, 'the release settled the node');
  };
  await t.test('the node moved to another screen', () => release(({ fixture, drawer }) => {
    const other = el(fixture.document, 'div', { 'data-gfw-screen': '' });
    fixture.document.body.append(other);
    other.append(drawer);
  }));
  await t.test('the screen navigated', () => release(async ({ fixture, viewRoot }) => {
    const link = el(fixture.document, 'a', { 'data-gfw-view-dest': '/motion' }, 'Again');
    viewRoot.append(link);
    link.click();
    await flush();
    assert.equal(fixture.navigations.length, 1);
  }));
});

// A two-column board in the fake DOM: each column is a positional drop
// target whose items are the cards of its inner stack.
const boardFixture = async (respond, options = {}) => {
  const actions = [];
  const fixture = await connected(async (cmd) => {
    if (cmd.kind === 'action') {
      const { title: _title, ...values } = cmd.values || {};
      actions.push({ action: cmd.action, values });
      const failure = respond?.(cmd);
      if (failure) return failure;
    }
    if (cmd.kind === 'complete' && options.complete) return options.complete(cmd);
    if (['action', 'complete', 'respond'].includes(cmd.kind)) return { version: 1, revision: cmd.revision, response: { version: 1, announcement: 'Moved' } };
    if (cmd.kind === 'refresh-view' && options.refresh) return options.refresh(cmd);
    return {};
  }, { config: { route: '/board', routes: [{ path: '/board', actions: ['move', 'open'] }] }, ...options.connect });
  const doc = fixture.document;
  const viewRoot = el(doc, 'div', { 'data-gfw-view': '' });
  const columns = {};
  const cards = {};
  const layout = () => {
    for (const [index, name] of ['todo', 'done'].entries()) {
      const left = index * 120;
      columns[name].zone.getBoundingClientRect = () => ({ left, top: 0, right: left + 100, bottom: 400, width: 100, height: 400 });
      columns[name].stack.getBoundingClientRect = () => ({ left, top: 40, right: left + 100, bottom: 400, width: 100, height: 360 });
      columns[name].stack.children.filter((child) => child.hasAttribute('data-gfw-draggable')).forEach((card, place) => {
        const top = 40 + place * 50;
        card.getBoundingClientRect = () => ({ left, top, right: left + 100, bottom: top + 40, width: 100, height: 40 });
      });
    }
  };
  for (const [name, ids] of [['todo', ['a', 'b', 'c']], ['done', []]]) {
    const zone = el(doc, 'div', { 'data-gfw-vid': 'column-' + name, 'aria-label': name === 'todo' ? 'To do' : 'Done', 'data-gfw-droptarget': 'move', 'data-gfw-drop-id': 'column-' + name,
      'data-gfw-drop-values': JSON.stringify({ column: name }),
      'data-gfw-drop-positions': JSON.stringify({ containerId: 'cards-' + name, beforeLabel: 'Drop before this card' }) });
    const stack = el(doc, 'div', { 'data-gfw-vid': 'cards-' + name });
    zone.append(el(doc, 'div', { 'data-gfw-vkind': 'text' }, name), stack);
    for (const id of ids) {
      const card = el(doc, 'div', { 'data-gfw-vid': 'card-' + id, 'data-gfw-vkind': 'box', role: 'group', 'data-gfw-a11y-host': '', 'aria-label': 'Card ' + id,
        'data-gfw-view-action': 'open', 'data-gfw-draggable': id, 'data-gfw-drag-hold': '350', 'data-gfw-move-label': 'Move card', 'data-gfw-move-hint': 'Card picked up.' });
      stack.append(card);
      cards[id] = card;
    }
    columns[name] = { zone, stack };
    viewRoot.append(zone);
  }
  fixture.root.append(viewRoot);
  fixture.mutate();
  await flush();
  layout();
  const order = (name) => columns[name].stack.children.filter((child) => child.hasAttribute('data-gfw-draggable')).map((card) => card.dataset.gfwDraggable).join(' ');
  const pointer = (type, target, x, y, extra = {}) => doc.dispatchEvent({ type, target, pointerId: 1, button: 0, clientX: x, clientY: y, pointerType: 'mouse', preventDefault() {}, ...extra });
  const drag = async (id, x, y) => {
    const rect = cards[id].getBoundingClientRect();
    pointer('pointerdown', cards[id], rect.left + 50, rect.top + 20);
    pointer('pointermove', cards[id], x, y);
    pointer('pointerup', cards[id], x, y);
    layout();
    await flush();
    await flush();
    layout();
  };
  return { fixture, doc, actions, columns, cards, order, pointer, drag, layout, viewRoot };
};

test('a positional drop names its neighbors, moves the node at once and sends nothing for the same place', async () => {
  const board = await boardFixture();
  // Between b and c: before the midpoint of c.
  await board.drag('a', 50, 150);
  assert.equal(board.actions.length, 1);
  assert.deepEqual(board.actions[0], { action: 'move', values: { column: 'todo', dragPayload: 'a', dropTarget: 'column-todo', count: '1', remove: 'false', dropBefore: 'card-c', dropAfter: 'card-b' } });
  assert.equal(board.order('todo'), 'b a c', 'the card sits in its new place before Go answers');
  // Below the last card is the end.
  await board.drag('b', 50, 390);
  assert.deepEqual([board.actions[1].values.dropBefore, board.actions[1].values.dropAfter], ['', 'card-c']);
  assert.equal(board.order('todo'), 'a c b');
  // Its own place, from either side, sends nothing.
  await board.drag('c', 50, 95);
  await board.drag('c', 50, 125);
  await board.drag('b', 50, 399);
  assert.equal(board.actions.length, 2);
  assert.equal(board.order('todo'), 'a c b');
  // An empty column takes the card with no neighbors.
  await board.drag('a', 170, 20);
  assert.deepEqual(board.actions[2].values, { column: 'done', dragPayload: 'a', dropTarget: 'column-done', count: '1', remove: 'false', dropBefore: '', dropAfter: '' });
  assert.equal(board.order('done'), 'a');
  assert.equal(board.order('todo'), 'c b');
  assert.equal(board.doc.querySelector('[data-gfw-drop-line]'), null, 'the insertion line leaves with the drag');
  assert.equal(board.doc.querySelector('[data-gfw-drag-source]'), null);
  board.fixture.depart();
});

test('a positional drop that fails or cannot be sent moves the node back with a message', async () => {
  let refuse = true;
  const board = await boardFixture(() => (refuse ? { error: { code: 'conflict', message: 'That move was refused.' } } : null));
  await board.drag('a', 170, 20);
  assert.equal(board.actions.length, 1);
  assert.equal(board.order('todo'), 'a b c', 'a refused move returns to its place');
  assert.equal(board.order('done'), '');
  assert.match(board.fixture.root.querySelector('[data-gfw-status]').textContent, /That move was refused\./);
  refuse = false;
  await board.drag('a', 50, 399);
  assert.equal(board.order('todo'), 'b c a');
  board.fixture.depart();
});

test('a move that Go accepts without changing the board goes back to its place', async () => {
  const board = await boardFixture(null, {
    refresh: (cmd) => ({ changed: false, viewRevision: cmd.viewRevision }),
    connect: { openScreen: { view: { kind: 'hstack', id: 'board', children: [] } }, openReply: { viewRevision: 1 } },
  });
  await board.drag('a', 170, 20);
  await flush();
  assert.equal(board.actions.length, 1, 'the move reached Go');
  assert.equal(board.fixture.commands.filter((cmd) => cmd.kind === 'refresh-view').length, 1);
  assert.equal(board.order('todo'), 'a b c');
  assert.equal(board.order('done'), '');
  board.fixture.depart();
});

test('a move that Go answers with a question stays in place until the board says otherwise', async () => {
  let opened = null;
  const refreshes = [];
  let asks = true;
  const board = await boardFixture(null, {
    complete: (cmd) => ({ version: 1, revision: cmd.revision, ...(asks ? { presentationId: 'ask', response: { version: 1, presentation: { kind: 'alert', title: 'Move it?' } } } : { response: { version: 1, announcement: 'Left alone' } }) }),
    refresh: (cmd) => { refreshes.push(cmd); return { changed: false, viewRevision: cmd.viewRevision }; },
    connect: { openScreen: { view: { kind: 'hstack', id: 'board', children: [] } }, openReply: { viewRevision: 1 },
      beforeRuntime: (fx) => { Object.assign(fx.window.__gofastr_presentations ||= {}, { has: () => false, close() {}, open(request) { opened = request; } }); } },
  });
  await board.drag('a', 170, 20);
  await board.drag('b', 50, 399);
  assert.equal(board.order('done'), 'a', 'the card waits where it was dropped while the question is open');
  assert.equal(board.order('todo'), 'c b');
  assert.equal(refreshes.length, 0);
  // The person says no: Go leaves the board alone and says so.
  asks = false;
  await opened.respond('cancel', [], null);
  await flush();
  await flush();
  assert.equal(refreshes.length > 0, true, 'the answer reads the board again');
  assert.equal(board.order('done'), '');
  assert.equal(board.order('todo'), 'a b c', 'both cards are back where Go has them');
  board.fixture.depart();
});

test('the lifted copy of a card keeps its fixed position when styles are applied again', async () => {
  const board = await boardFixture();
  const { a } = board.cards;
  a.setAttribute('data-gfw-drag-snapshot', 'true');
  a.setAttribute('data-gfw-vstyle', 'position:relative;padding:4px');
  board.fixture.mutate();
  await flush();
  assert.equal(a.style.position, 'relative');
  a.cloneNode = () => {
    const copy = el(board.doc, 'div', { 'data-gfw-draggable': 'a' });
    for (const name of a.getAttributeNames()) copy.setAttribute(name, a.getAttribute(name));
    if (a.dataset.gfwVstyleApplied) copy.setAttribute('data-gfw-vstyle-applied', a.dataset.gfwVstyleApplied);
    copy.style = { ...a.style };
    return copy;
  };
  board.pointer('pointerdown', a, 50, 60);
  board.pointer('pointermove', a, 60, 90);
  const copy = board.doc.querySelector('[data-gfw-drag-ghost]');
  assert.ok(copy, 'the drag lifts a copy');
  board.fixture.mutate();
  await flush();
  assert.equal(copy.style.position, 'fixed');
  board.pointer('pointercancel', a, 60, 90);
  board.fixture.depart();
});

test('the reading place follows the rows that kept their order, not one that moved', async () => {
  const page = { scrollTop: 0, scrollHeight: 4000, clientHeight: 400 };
  const row = (id) => ({ kind: 'text', id, text: id });
  let ops = [];
  const { fixture, stack, press } = await patchScreen(async (cmd) => (cmd.kind === 'refresh-view' ? patchReply(cmd, ops) : answered(cmd)), {
    beforeRuntime: (fx) => { fx.document.scrollingElement = page; fx.window.innerHeight = 400; },
  });
  const rows = Array.from({ length: 30 }, (_, i) => 'r' + i);
  const proto = Object.getPrototypeOf(stack);
  const original = proto.getBoundingClientRect;
  proto.getBoundingClientRect = function rect() {
    const parent = this.parentElement;
    const place = parent === stack ? parent.children.indexOf(this) : -1;
    const top = (place < 0 ? 0 : place * 50) - page.scrollTop;
    const height = place < 0 ? stack.children.length * 50 : 50;
    return { left: 0, right: 300, width: 300, top, bottom: top + height, height };
  };
  try {
    const top = (id) => stack.children.find((child) => child.dataset.gfwVid === id).getBoundingClientRect().top;
    ops = rows.map((id, index) => ({ op: 'insert', path: [], index: index + 2, node: row(id) }));
    await press();
    assert.equal(stack.children.length, 32);
    page.scrollTop = 510;
    const order = Array.from({ length: 32 }, (_, i) => i);
    // The first row in view, r9 at place 11, moves to the end.
    let before = top('r10');
    ops = [{ op: 'reorder', path: [], order: [...order.filter((i) => i !== 11), 11] }];
    await press();
    assert.equal(top('r10'), before, 'a row that moved to the end does not take the reader along');
    assert.equal(page.scrollTop, 460);
    // The first row in view, now r10, moves to the top.
    before = top('r12');
    const first = stack.children.findIndex((child) => child.getBoundingClientRect().top >= 0);
    ops = [{ op: 'reorder', path: [], order: [first, ...order.filter((i) => i !== first)] }];
    await press();
    assert.equal(top('r12'), before, 'a row that moved to the top does not take the reader along');
    // Rows added above still keep the place, and so does removing the first row in view.
    before = top('r15');
    ops = [{ op: 'insert', path: [], index: 0, node: row('new') }];
    await press();
    assert.equal(top('r15'), before);
    ops = [{ op: 'remove', path: [], index: stack.children.findIndex((child) => child.getBoundingClientRect().top >= 0) }];
    await press();
    assert.equal(top('r15'), before, 'the next row keeps its place when the first one in view goes');
  } finally {
    proto.getBoundingClientRect = original;
    fixture.depart();
  }
});

test('with a hold delay a mouse drags after a short move, a touch only after a still press, and a tap stays a tap', async () => {
  const board = await boardFixture();
  const { cards, pointer, doc } = board;
  // Mouse: press and release without moving is a click, not a drop on the column under it.
  pointer('pointerdown', cards.a, 50, 60);
  pointer('pointerup', cards.a, 50, 60);
  doc.dispatchEvent({ type: 'click', target: cards.a, clientX: 50, clientY: 60, detail: 1, preventDefault() {} });
  await flush();
  await flush();
  assert.deepEqual(board.actions.map((a) => a.action), ['open']);
  // Touch: moving before the delay cancels the lift, so the browser scrolls.
  const touch = { pointerType: 'touch' };
  pointer('pointerdown', cards.a, 50, 60, touch);
  pointer('pointermove', cards.a, 50, 90, touch);
  assert.equal(board.fixture.tick(350), false, 'the hold timer is gone once the finger moved');
  pointer('pointerup', cards.a, 50, 150, touch);
  await flush();
  assert.equal(board.actions.length, 1);
  // Touch: a still press lifts; a small wobble inside the slop does not cancel.
  pointer('pointerdown', cards.a, 50, 60, touch);
  pointer('pointermove', cards.a, 52, 64, touch);
  assert.equal(cards.a.hasAttribute('data-gfw-drag-source'), false);
  assert.equal(board.fixture.tick(350), true);
  assert.equal(cards.a.hasAttribute('data-gfw-drag-source'), true, 'the source dims once lifted');
  pointer('pointermove', cards.a, 50, 150, touch);
  assert.equal(doc.querySelector('[data-gfw-drop-line]').getAttribute('data-gfw-drop-line'), 'card-c');
  assert.equal(board.columns.todo.zone.getAttribute('data-gfw-drop-hover'), 'drop');
  // A second finger cancels: no drop, nothing left behind.
  doc.dispatchEvent({ type: 'pointerdown', target: cards.c, pointerId: 2, button: 0, clientX: 50, clientY: 160, pointerType: 'touch', preventDefault() {} });
  pointer('pointerup', cards.a, 50, 150, touch);
  await flush();
  assert.equal(board.actions.length, 1);
  assert.equal(board.order('todo'), 'a b c');
  assert.equal(doc.querySelector('[data-gfw-drop-line]'), null);
  assert.equal(cards.a.hasAttribute('data-gfw-drag-source'), false);
  assert.equal(board.columns.todo.zone.hasAttribute('data-gfw-drop-hover'), false);
  // pointercancel, a hidden page and Escape cancel a lifted drag too.
  for (const cancel of [
    () => pointer('pointercancel', cards.a, 50, 150, touch),
    () => { doc.hidden = true; doc.dispatchEvent({ type: 'visibilitychange' }); doc.hidden = false; },
    () => doc.dispatchEvent({ type: 'keydown', key: 'Escape', target: doc.body }),
  ]) {
    pointer('pointerdown', cards.a, 50, 60, touch);
    assert.equal(board.fixture.tick(350), true);
    pointer('pointermove', cards.a, 50, 150, touch);
    cancel();
    pointer('pointerup', cards.a, 50, 150, touch);
    await flush();
    assert.equal(board.actions.length, 1);
    assert.equal(doc.querySelector('[data-gfw-drop-line]'), null);
  }
  board.fixture.depart();
});

test('a tree change under a held drag keeps the drag, re-reads the place and ends it when the source leaves', async () => {
  const board = await boardFixture();
  const { cards, pointer, doc, columns } = board;
  const touch = { pointerType: 'touch' };
  const lift = () => {
    pointer('pointerdown', cards.a, 50, 60, touch);
    board.fixture.tick(350);
    pointer('pointermove', cards.a, 50, 150, touch);
  };
  lift();
  assert.equal(doc.querySelector('[data-gfw-drop-line]').getAttribute('data-gfw-drop-line'), 'card-c');
  // Go removes card c while a is held over it: the line follows the new neighbors.
  cards.c.remove();
  board.layout();
  board.fixture.mutate();
  await flush();
  assert.equal(cards.a.hasAttribute('data-gfw-drag-source'), true, 'the drag survives the refresh');
  assert.equal(doc.querySelector('[data-gfw-drop-line]').getAttribute('data-gfw-drop-line'), '');
  pointer('pointerup', cards.a, 50, 150, touch);
  await flush();
  await flush();
  assert.deepEqual([board.actions[0].values.dropBefore, board.actions[0].values.dropAfter], ['', 'card-b'], 'the drop names neighbors that still exist');
  board.layout();
  // The target column disappears: the drop lands nowhere and sends nothing.
  lift();
  columns.todo.zone.removeAttribute('data-gfw-droptarget');
  board.fixture.mutate();
  await flush();
  assert.equal(doc.querySelector('[data-gfw-drop-line]'), null);
  pointer('pointerup', cards.a, 50, 150, touch);
  await flush();
  assert.equal(board.actions.length, 1);
  columns.todo.zone.setAttribute('data-gfw-droptarget', 'move');
  // The held card itself is removed: the drag ends without a drop.
  lift();
  cards.a.remove();
  board.fixture.mutate();
  await flush();
  assert.equal(doc.querySelector('[data-gfw-drop-line]'), null);
  pointer('pointerup', cards.a, 170, 20, touch);
  await flush();
  assert.equal(board.actions.length, 1);
  board.fixture.depart();
});

test('the actions bar moves a node to any column and place: pick up, then drop before or after an item', async () => {
  const board = await boardFixture();
  const { cards, doc } = board;
  const run = async (button) => {
    button.focus();
    button.click();
    await flush();
    await flush();
    board.layout();
  };
  assert.deepEqual(barLabels(cards.a), ['Card a', 'Drop on To do', 'Drop on Done', 'Move card']);
  // Drop on a positional column is a drop at its end; the same place sends nothing.
  await run(barButton(cards.c, 'Drop on To do'));
  assert.equal(board.actions.length, 0);
  await run(barButton(cards.a, 'Drop on Done'));
  assert.deepEqual(board.actions[0].values, { column: 'done', dragPayload: 'a', dropTarget: 'column-done', count: '1', remove: 'false', dropBefore: '', dropAfter: '' });
  assert.equal(board.order('done'), 'a');
  // Pick b up: the other cards offer both sides, b offers the way back.
  await run(barButton(cards.b, 'Move card'));
  assert.equal(cards.b.hasAttribute('data-gfw-move-picked'), true);
  assert.match(board.fixture.root.querySelector('[data-gfw-status]').textContent, /Card picked up\./);
  assert.deepEqual(barLabels(cards.b), ['Card b', 'Drop on To do', 'Drop on Done', 'Cancel move']);
  assert.deepEqual(barLabels(cards.a), ['Card a', 'Drop on To do', 'Drop on Done', 'Move card', 'Drop before this card', 'Drop after']);
  await run(barButton(cards.b, 'Cancel move'));
  assert.equal(cards.b.hasAttribute('data-gfw-move-picked'), false);
  assert.deepEqual(barLabels(cards.a), ['Card a', 'Drop on To do', 'Drop on Done', 'Move card']);
  // Pick b up again and drop it before a in the other column.
  await run(barButton(cards.b, 'Move card'));
  await run(barButton(cards.a, 'Drop before this card'));
  assert.deepEqual(board.actions[1].values, { column: 'done', dragPayload: 'b', dropTarget: 'column-done', count: '1', remove: 'false', dropBefore: 'card-a', dropAfter: '' });
  assert.equal(board.order('done'), 'b a');
  assert.equal(cards.b.hasAttribute('data-gfw-move-picked'), false);
  assert.ok(doc.activeElement === barButton(cards.b, 'Move card'), 'focus follows the moved card');
  // Dropping after its own neighbor is the same place: nothing is sent.
  await run(barButton(cards.b, 'Move card'));
  await run(barButton(cards.a, 'Drop before this card'));
  assert.equal(board.actions.length, 2);
  // Escape puts a picked-up card back.
  await run(barButton(cards.c, 'Move card'));
  doc.dispatchEvent({ type: 'keydown', key: 'Escape', target: doc.body });
  assert.equal(cards.c.hasAttribute('data-gfw-move-picked'), false);
  assert.deepEqual(barLabels(cards.a), ['Card a', 'Drop on To do', 'Drop on Done', 'Move card']);
  board.fixture.depart();
});

test('the JS view builder emits the board drag attributes the Go markup emits', async () => {
  const nextView = {
    kind: 'scroll', id: 'row', axis: 'horizontal', children: [
      { kind: 'vstack', id: 'col', gestures: { dropTarget: { action: 'tap', positions: { containerId: 'col', axis: 'horizontal', indicatorHex: '#3366FF', beforeLabel: 'Put before', afterLabel: 'Put after' } } },
        children: [{ kind: 'text', id: 'chip', text: 'Chip', gestures: { draggable: { payload: 'chip', holdDelayMs: 350, snapshotSource: true, edgeScroll: true, moveLabel: 'Move chip', cancelLabel: 'Put chip back', moveHint: 'Chip picked up.' } } }] },
      { kind: 'vstack', id: 'plain', gestures: { dropTarget: { action: 'tap' } }, children: [{ kind: 'text', id: 'old', text: 'Old', gestures: { draggable: { payload: 'old' } } }] },
    ],
  };
  const fixture = await connected(async (cmd, fx) => {
    if (cmd.kind === 'refresh-view') return { changed: true, viewRevision: 2, viewPatch: { baseRevision: 1, ops: [{ op: 'replace', path: [], node: nextView }] } };
    return actionResponder([])(cmd, fx);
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
  assert.equal(byId('row').getAttribute('data-gfw-scroll-axis'), 'horizontal');
  assert.deepEqual(JSON.parse(byId('col').getAttribute('data-gfw-drop-positions')),
    { containerId: 'col', axis: 'horizontal', indicatorHex: '#3366FF', beforeLabel: 'Put before', afterLabel: 'Put after' });
  const chip = byId('chip');
  for (const [name, value] of [['data-gfw-drag-hold', '350'], ['data-gfw-drag-snapshot', 'true'], ['data-gfw-drag-edge-scroll', 'true'],
    ['data-gfw-move-label', 'Move chip'], ['data-gfw-cancel-label', 'Put chip back'], ['data-gfw-move-hint', 'Chip picked up.']]) {
    assert.equal(chip.getAttribute(name), value, name);
  }
  assert.deepEqual(barLabels(chip), ['Drop on col', 'Drop on plain', 'Move chip']);
  // A source and a target without the new fields carry none of the new attributes.
  for (const name of ['data-gfw-drag-hold', 'data-gfw-drag-snapshot', 'data-gfw-drag-edge-scroll', 'data-gfw-move-label', 'data-gfw-cancel-label', 'data-gfw-move-hint']) {
    assert.equal(byId('old').hasAttribute(name), false, name);
  }
  assert.equal(byId('plain').hasAttribute('data-gfw-drop-positions'), false);
  fixture.depart();
});

test('LoadEarlier runs once for each page near the top, quietly, and tries again after a failed run', async () => {
  const actions = [];
  let fail = false;
  let clock = 1000;
  const page = { scrollTop: 900, scrollHeight: 4000, clientHeight: 800 };
  const fixture = await connected(async (cmd) => {
    if (cmd.kind === 'action') {
      actions.push({ action: cmd.action, values: { ...cmd.values } });
      if (fail) return { error: { code: 'internal', message: 'Could not load earlier rows.' } };
    }
    if (cmd.kind === 'action' || cmd.kind === 'complete') return { version: 1, revision: cmd.revision, response: { version: 1 } };
    return {};
  }, {
    config: { route: '/log', routes: [{ path: '/log', actions: ['earlier'] }], loadEarlier: { action: 'earlier', values: { thread: '7' }, page: 'p2' } },
    beforeRuntime: (fx) => {
      fx.document.scrollingElement = page;
      fx.context.Date = { now: () => clock };
    },
  });
  const scroll = async () => {
    fixture.document.dispatchEvent({ type: 'scroll', target: fixture.document });
    fixture.tick(16);
    await flush();
    await flush();
  };
  await scroll();
  assert.equal(actions.length, 0, 'nothing loads away from the top');
  page.scrollTop = 120;
  fixture.status.textContent = 'Ready';
  await scroll();
  assert.equal(actions.length, 1);
  assert.equal(actions[0].action, 'earlier');
  assert.equal(actions[0].values.earlierPage, 'p2');
  assert.equal(actions[0].values.thread, '7');
  assert.equal(fixture.status.textContent, 'Ready', 'a run the screen started itself reports nothing');
  await scroll();
  page.scrollTop = 0;
  await scroll();
  assert.equal(actions.length, 1, 'the same page is asked for once');
  // Another screen, then this one again: a new visit may load the same page.
  const config = fixture.root.dataset.gfwConfig;
  const show = async (next) => {
    fixture.root.dataset.gfwConfig = next;
    fixture.mutate();
    await flush();
    await scroll();
  };
  await show(JSON.stringify({ ...JSON.parse(config), title: 'Refreshed' }));
  assert.equal(actions.length, 1, 'a refresh of the same screen is the same visit');
  await show(JSON.stringify({ ...JSON.parse(config), route: '/log?topic=2' }));
  assert.equal(actions.length, 2, 'another query is another screen');
  await show(config);
  assert.equal(actions.length, 3, 'coming back is a new visit');
  // The same with a screen in between that loads nothing, so no other page replaces the remembered one.
  await show(JSON.stringify({ ...JSON.parse(config), route: '/about', loadEarlier: undefined }));
  assert.equal(actions.length, 3, 'a screen without earlier pages asks for nothing');
  await show(config);
  assert.equal(actions.length, 4, 'coming back from a screen without earlier pages is a new visit');
  fixture.depart();

  // A failed run shows its error and may run again after a pause, not on every scroll.
  fail = true;
  const failing = await connected(async (cmd) => {
    if (cmd.kind === 'action') {
      actions.push({ action: cmd.action, values: { ...cmd.values } });
      return { error: { code: 'internal', message: 'Could not load earlier rows.' } };
    }
    return {};
  }, {
    config: { route: '/other', routes: [{ path: '/other', actions: ['earlier'] }], loadEarlier: { action: 'earlier', page: 'p9' } },
    beforeRuntime: (fx) => {
      fx.document.scrollingElement = { scrollTop: 0, scrollHeight: 4000, clientHeight: 800 };
      fx.context.Date = { now: () => clock };
    },
  });
  const again = async () => {
    failing.document.dispatchEvent({ type: 'scroll', target: failing.document });
    failing.tick(16);
    await flush();
    await flush();
  };
  await again();
  const afterFirst = actions.length;
  assert.ok(afterFirst >= 2, 'the hook ran on the new screen');
  assert.match(failing.status.textContent, /Could not load earlier rows\./);
  await again();
  assert.equal(actions.length, afterFirst, 'no retry on the next scroll');
  clock += 2500;
  await again();
  assert.equal(actions.length, afterFirst + 1, 'one retry after the pause');
  failing.depart();
});
