const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const { runInNewContext } = require('node:vm');
const { test } = require('node:test');
const { connected, flush, Target } = require('./test-dom.cjs');

const loadModule = () => {
  const window = new Target();
  window.__gofastr = { loadedModules: {} };
  runInNewContext(readFileSync(join(__dirname, 'viewport.js'), 'utf8'), { window, setTimeout, clearTimeout, Math, Number });
  return { module: window.__gofastr_viewport, window };
};

const fakeWindow = (width, height, ratio = 2, coarse = true) => {
  const win = new Target();
  Object.assign(win, { innerWidth: width, innerHeight: height, devicePixelRatio: ratio,
    matchMedia: query => ({ matches: query === '(pointer: coarse)' && coarse }) });
  return win;
};

const fakeTimers = () => {
  const pending = new Map();
  let next = 0;
  return {
    schedule: (callback, delay) => { pending.set(++next, { callback, delay }); return next; },
    cancel: id => pending.delete(id),
    get size() { return pending.size; },
    run() { const entries = [...pending.values()]; pending.clear(); for (const entry of entries) entry.callback(); },
    delays() { return [...pending.values()].map(entry => entry.delay); },
  };
};

test('viewport reads logical size, classes and a clamped scale', () => {
  const { module, window } = loadModule();
  assert.equal(window.__gofastr.loadedModules['gfm-webview-viewport'], true);
  assert.deepEqual({ ...module.read(fakeWindow(390.4, 844.2, 3)) },
    { width: 390, height: 844, orientation: 'portrait', sizeClass: 'compact', deviceClass: 'phone', scale: 3 });
  assert.deepEqual({ ...module.read(fakeWindow(1180, 820, 2)) },
    { width: 1180, height: 820, orientation: 'landscape', sizeClass: 'expanded', deviceClass: 'tablet', scale: 2 });
  assert.equal(module.read(fakeWindow(700, 900, 1.25, false)).deviceClass, 'desktop');
  assert.equal(module.read(fakeWindow(700, 900, 1.25, false)).sizeClass, 'medium');
  assert.equal(module.read(fakeWindow(700, 900, 0.5)).scale, 1, 'a ratio below one is reported as one');
  assert.equal(module.read(fakeWindow(700, 900, 9)).scale, 6, 'a ratio above six is reported as six');
  assert.equal(module.read(fakeWindow(700, 900, NaN)).scale, 1);
  assert.equal(module.read(fakeWindow(0, 900)), null);
  assert.equal(module.read(fakeWindow(20000, 900)), null);
  assert.equal(module.read(fakeWindow(Infinity, 900)), null);
});

test('viewport watch debounces resizes, drops repeats and remembers the size in a cookie', () => {
  const { module } = loadModule();
  const win = fakeWindow(390, 844, 3);
  const doc = {};
  const timers = fakeTimers();
  const changes = [];
  const watcher = module.watch({ win, doc, delay: 150, schedule: timers.schedule, cancel: timers.cancel,
    onChange: (next, previous) => changes.push([next, previous]) });
  assert.equal(watcher.current.width, 390);
  assert.match(doc.cookie, /^gfw_viewport=390x844x3xphone; path=\/; SameSite=Strict/);

  // Sub-pixel jitter rounds to the same size.
  win.innerWidth = 390.3;
  win.dispatchEvent({ type: 'resize' });
  timers.run();
  assert.equal(changes.length, 0);

  // A rotation fires several events; one report follows when they stop.
  win.innerWidth = 600; win.innerHeight = 700;
  win.dispatchEvent({ type: 'resize' });
  win.innerWidth = 844; win.innerHeight = 390;
  win.dispatchEvent({ type: 'orientationchange' });
  win.dispatchEvent({ type: 'resize' });
  assert.equal(timers.size, 1);
  assert.deepEqual(timers.delays(), [150]);
  timers.run();
  assert.equal(changes.length, 1);
  const [next, previous] = changes[0];
  assert.equal(next.width, 844);
  assert.equal(next.orientation, 'landscape');
  assert.equal(previous.width, 390);
  assert.notEqual(module.classKey(next), module.classKey(previous));
  assert.match(doc.cookie, /^gfw_viewport=844x390x3xphone;/);
  assert.equal(watcher.current.width, 844);

  // Resizing back and forth before the timer fires reports nothing.
  win.innerWidth = 900;
  win.dispatchEvent({ type: 'resize' });
  win.innerWidth = 844;
  win.dispatchEvent({ type: 'resize' });
  timers.run();
  assert.equal(changes.length, 1);

  watcher.close();
  win.innerWidth = 1000;
  win.dispatchEvent({ type: 'resize' });
  assert.equal(timers.size, 0, 'a closed watcher ignores resizes');
});

const viewportHarness = async (handle, options = {}) => connected(handle, {
  ...options,
  beforeRuntime: fixture => {
    Object.assign(fixture.window, { innerWidth: 390, innerHeight: 844, devicePixelRatio: 3,
      matchMedia: query => ({ matches: query === '(pointer: coarse)' }) });
    fixture.load('viewport.js');
    options.beforeRuntime?.(fixture);
  },
});

const resize = async (fixture, width, height) => {
  fixture.window.innerWidth = width;
  fixture.window.innerHeight = height;
  fixture.window.dispatchEvent({ type: 'resize' });
  assert.ok(fixture.tick(150), 'a resize schedules one settled report');
  await flush();
  await flush();
};

test('WebView negotiates viewport/v1 in hello and sends the viewport with open', async () => {
  const fixture = await viewportHarness(async () => ({}));
  const [hello, open] = fixture.commands;
  assert.equal(hello.kind, 'hello');
  assert.equal(hello.hello.capabilities['viewport/v1'], 'available');
  assert.equal(hello.hello.viewport, undefined, 'hello negotiates viewport/v1 before sending a viewport payload');
  assert.equal(open.kind, 'open');
  assert.deepEqual(open.viewport, { width: 390, height: 844, orientation: 'portrait', sizeClass: 'compact', deviceClass: 'phone', scale: 3 });
  assert.match(fixture.document.cookie, /^gfw_viewport=390x844x3xphone;/);
  fixture.depart();
});

test('first-visit viewport-aware open reconciles the initial view DOM', async () => {
  const fixture = await viewportHarness(async () => ({}), {
    beforeRuntime: inner => {
      const viewRoot = inner.document.createElement('div');
      viewRoot.style = {};
      viewRoot.setAttribute('data-gfw-view', '');
      const initial = inner.document.createElement('span');
      initial.textContent = 'Default';
      viewRoot.append(initial);
      inner.root.append(viewRoot);
    },
    openScreen: { route: '/items', view: { kind: 'vstack', children: [{ kind: 'text', text: 'Measured Phone' }] } },
    openReply: { viewRevision: 1 },
  });
  const text = fixture.root.querySelector('[data-gfw-view]').textContent;
  assert.match(text, /Measured Phone/);
  assert.doesNotMatch(text, /Default/);
  fixture.depart();
});

test('WebView without the viewport module sends no viewport', async () => {
  const fixture = await connected(async () => ({}));
  const [hello, open] = fixture.commands;
  assert.equal(hello.hello.capabilities['viewport/v1'], undefined);
  assert.equal(hello.hello.viewport, undefined);
  assert.equal(open.viewport, undefined);
  fixture.depart();
});

test('a resize patches a view screen in place through refresh-view', async () => {
  const fixture = await viewportHarness(async command => {
    if (command.kind === 'viewport') return {};
    if (command.kind === 'refresh-view') return { changed: false, viewRevision: command.viewRevision };
    return {};
  }, {
    openScreen: { route: '/items', view: { kind: 'vstack', children: [{ kind: 'text', text: 'Phone' }] } },
    openReply: { viewRevision: 1 },
  });
  const viewRoot = fixture.document.createElement('div');
  viewRoot.style = {};
  viewRoot.setAttribute('data-gfw-view', '');
  fixture.root.append(viewRoot);

  await resize(fixture, 1180, 820);
  const kinds = fixture.commands.map(command => command.kind);
  assert.deepEqual(kinds.slice(2), ['viewport', 'refresh-view']);
  const report = fixture.commands[2];
  assert.equal(report.connection, 'connection');
  assert.equal(report.instance, undefined, 'the size is reported for the connection');
  assert.deepEqual(report.viewport, { width: 1180, height: 820, orientation: 'landscape', sizeClass: 'expanded', deviceClass: 'tablet', scale: 3 });
  assert.equal(fixture.commands[3].viewRevision, 1);
  assert.equal(fixture.navigations.length, 0, 'a patched view is not read again');

  // The same size again is not reported.
  fixture.window.dispatchEvent({ type: 'resize' });
  fixture.tick(150);
  await flush();
  assert.equal(fixture.commands.length, 4);
  fixture.depart();
});

test('a screen without a view is read again only when its layout class changes', async () => {
  const fixture = await viewportHarness(async () => ({}), { openScreen: { route: '/items', text: 'Plain' } });
  await resize(fixture, 400, 844);
  assert.deepEqual(fixture.commands.map(command => command.kind).slice(2), ['viewport']);
  assert.equal(fixture.navigations.length, 0, 'a width change inside a size class keeps the page');

  await resize(fixture, 844, 400);
  assert.deepEqual(fixture.commands.map(command => command.kind).slice(2), ['viewport', 'viewport']);
  assert.equal(fixture.navigations.length, 1, 'a rotation reads the screen again');
  assert.equal(fixture.navigations[0][0], '/items');
  fixture.depart();
});

test('an editor keeps its page when the window resizes', async () => {
  const fixture = await viewportHarness(async () => ({}), { openScreen: { route: '/items', form: { fields: [{ key: 'title', label: 'Title' }] } } });
  await resize(fixture, 844, 390);
  assert.deepEqual(fixture.commands.map(command => command.kind).slice(2), ['viewport']);
  assert.equal(fixture.navigations.length, 0);
  fixture.depart();
});

test('a view screen falls back to a full reload on same-class resize when refresh-view returns no patch', async () => {
  const fixture = await viewportHarness(async command => {
    if (command.kind === 'viewport') return {};
    if (command.kind === 'refresh-view') {
      return { changed: true, viewRevision: 2, screen: { route: '/items', title: 'Width 410', view: { kind: 'vstack', children: [{ kind: 'text', text: '410' }] } } };
    }
    return {};
  }, {
    beforeRuntime: inner => {
      const viewRoot = inner.document.createElement('div');
      viewRoot.style = {};
      viewRoot.setAttribute('data-gfw-view', '');
      inner.root.append(viewRoot);
    },
    openScreen: { route: '/items', title: 'Width 390', view: { kind: 'vstack', children: [{ kind: 'text', text: '390' }] } },
    openReply: { viewRevision: 1 },
  });
  // 390 -> 410 stays portrait + compact + phone (reclassified is false).
  await resize(fixture, 410, 844);
  assert.equal(fixture.navigations.length, 1, 'a view screen without a patch reloads even within the same layout class');
  assert.equal(fixture.navigations[0][0], '/items');
  fixture.depart();
});

test('a runtime that refuses viewport/v1 downgrades hello and sends no viewport', async () => {
  const fixture = await viewportHarness(async () => ({}), {
    beforeRuntime: inner => {
      const transport = inner.window.__gofastr_transport;
      let refused = false;
      inner.window.__gofastr_transport = async (url, options) => {
        const command = JSON.parse(options.body);
        if (command.kind === 'hello' && !refused) {
          refused = true;
          inner.commands.push(command);
          return { ok: true, json: async () => ({ version: 1, error: { code: 'protocol', message: 'nativeui: invalid capability "viewport/v1"' } }) };
        }
        return transport(url, options);
      };
    },
  });
  const hellos = fixture.commands.filter(command => command.kind === 'hello');
  assert.equal(hellos.length, 2);
  assert.equal(hellos[0].hello.viewport, undefined);
  assert.equal(hellos[0].hello.capabilities['viewport/v1'], 'available');
  assert.equal(hellos[1].hello.capabilities['viewport/v1'], undefined);
  assert.equal(hellos[1].hello.viewport, undefined);
  const open = fixture.commands.find(command => command.kind === 'open');
  assert.equal(open.viewport, undefined);
  await resize(fixture, 844, 390);
  assert.ok(!fixture.commands.some(command => command.kind === 'viewport'), 'no viewport command without viewport/v1');
  fixture.depart();
});

test('viewport reads titlebar insets, encodes them in the cookie, and reacts to gofastr:titlebar', () => {
  const { module } = loadModule();
  const win = fakeWindow(1200, 800, 2, false);
  win.__gofastr_titlebar = { height: 28, leading: 78, trailing: 0 };
  assert.deepEqual(JSON.parse(JSON.stringify(module.read(win))),
    { width: 1200, height: 800, orientation: 'landscape', sizeClass: 'expanded', deviceClass: 'desktop', scale: 2, titlebar: { height: 28, leading: 78 } });
  const doc = {};
  const timers = fakeTimers();
  const changes = [];
  const watcher = module.watch({ win, doc, delay: 150, schedule: timers.schedule, cancel: timers.cancel,
    onChange: (next, previous) => changes.push([next, previous]) });
  assert.match(doc.cookie, /^gfw_viewport=1200x800x2xdesktopx28x78x0; path=\//);
  win.__gofastr_titlebar = { height: 0, leading: 0, trailing: 0 };
  win.dispatchEvent({ type: 'gofastr:titlebar' });
  timers.run();
  assert.equal(changes.length, 1);
  assert.equal(changes[0][0].titlebar, undefined);
  assert.match(doc.cookie, /^gfw_viewport=1200x800x2xdesktop; path=\//);
  watcher.close();
});
