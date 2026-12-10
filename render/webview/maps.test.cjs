const assert = require('node:assert/strict');
const { test } = require('node:test');
const { harness, connected, flush, plain } = require('./test-dom.cjs');

const name = 'gofastr.maps/v1';
const config = { maxZoom: 18, attribution: '© Fixture tile authors <credits>' };
const region = { latitude: 37.78, longitude: -122.42, latitudeDelta: 0.08, longitudeDelta: 0.08 };
const hall = { id: 'hall', title: 'City <Hall>', subtitle: 'San Francisco', latitude: 37.7793, longitude: -122.4193,
  destination: 'javascript:untrusted' };
const park = { ...hall, id: 'park', title: 'Park', subtitle: '', longitude: -122.402 };
const snapshot = (content = { region, pins: [hall, park] }, destinations = { 'pin.hall': '/items/hall' }) =>
  ({ id: 'places', name, payload: JSON.stringify(content), destinations });

const loadMaps = fixture => {
  fixture.resizeMaps = () => { for (const callback of observers.values()) callback(); };
  const observers = new Map();
  fixture.context.ResizeObserver = class {
    constructor(callback) { this.callback = callback; }
    observe() { observers.set(this, this.callback); }
    disconnect() { observers.delete(this); }
  };
  fixture.mapObservers = observers;
  const create = fixture.document.createElement;
  fixture.document.createElement = tag => {
    const node = create(tag);
    node.style = {};
    node.getBoundingClientRect = () => ({ width: 768, height: 360 });
    return node;
  };
  fixture.load('../../extension/maps/maps.js');
};

const mountMap = (initial = snapshot()) => {
  const fixture = harness();
  loadMaps(fixture);
  const host = fixture.window.__gofastr_rendering.create(fixture.root);
  const opened = [], events = [];
  const update = snapshots => {
    host.reconcile(snapshots, { names: [name], config: { [name]: config }, open: (component, key, current) => {
      opened.push([component.destinations[key], key]); events.push(current);
    } });
    fixture.resizeMaps();
  };
  update([initial]);
  const find = selector => fixture.root.querySelector(selector);
  const images = () => fixture.root.querySelectorAll('img');
  return { ...fixture, host, opened, events, update, find, images };
};

test('a selected map advertises only the base capability and requires provider configuration to mount', () => {
  const fixture = harness();
  loadMaps(fixture);
  const rendering = fixture.window.__gofastr_rendering;
  assert.deepEqual(plain(rendering.capabilities([])), {});
  assert.deepEqual(plain(rendering.capabilities([name])), { [name]: 'available' });
  const host = rendering.create(fixture.root);
  assert.throws(() => host.reconcile([snapshot()], { names: [name] }), /configured provider/);
  delete fixture.context.ResizeObserver;
  assert.deepEqual(plain(rendering.capabilities([name])), { [name]: 'unavailable' });
  assert.throws(() => host.reconcile([snapshot()], { names: [name] }), /unavailable/);
  assert.equal(fixture.root.querySelector('img'), null);
  host.dispose();
});

test('tiles and pins share the projection, requests stay bounded, and failures leave pins usable', () => {
  const map = mountMap();
  const tiles = map.images();
  assert.ok(tiles.length > 4 && tiles.length <= 12);
  assert.equal(tiles.filter(tile => tile.src).length, 4);
  const first = tiles[0];
  assert.match(first.src, /^\/_mobile\/map-tiles\/\d+\/\d+\/\d+$/);
  assert.ok(first.hidden);
  first.onload();
  assert.equal(first.hidden, false);
  assert.equal(tiles.filter(tile => tile.onload).length, 4);
  for (const tile of tiles.slice(1, -1)) tile.onerror();
  assert.equal(map.tick(8000), true);
  assert.equal(map.find('[data-gfw-map-status]').textContent, 'Some map tiles could not load.');
  assert.equal(map.find('[data-gfw-map-attribution]').textContent, config.attribution);

  const marker = map.find('[data-gfw-map-pin="hall"]');
  assert.equal(marker.hidden, false);
  assert.equal(marker.getAttribute('aria-label'), hall.title);
  assert.ok(parseInt(marker.style.left) > 380);
  marker.click();
  assert.equal(map.find('[data-gfw-map-callout]').querySelector('strong').textContent, hall.title);
  assert.equal(marker.getAttribute('aria-pressed'), 'true');
  map.find('[data-gfw-map-open]').click();
  assert.deepEqual(map.opened, [['/items/hall', 'pin.hall']]);
  map.find('[data-gfw-map-pin="park"]').click();
  assert.ok(map.find('[data-gfw-map-open]').hidden);
  map.find('[data-gfw-map-open]').click();
  assert.equal(map.opened.length, 1);
  assert.equal(map.find('a'), null);
  map.host.dispose();
});

test('keyed pin updates retain existing imagery, changed regions retire it, and pagehide cancels tiles and clicks', () => {
  const map = mountMap();
  const hallMarker = map.find('[data-gfw-map-pin="hall"]'), oldPark = map.find('[data-gfw-map-pin="park"]');
  const original = map.images()[0], lateLoad = original.onload;
  hallMarker.click();
  const changedHall = { ...hall, title: 'New title' };
  map.update([snapshot({ region, pins: [changedHall] }, { 'pin.hall': '/items/new' })]);
  assert.equal(map.find('[data-gfw-map-pin="hall"]'), hallMarker);
  assert.equal(map.images()[0], original);
  assert.equal(hallMarker.getAttribute('aria-label'), changedHall.title);
  oldPark.click();
  const open = map.find('[data-gfw-map-open]');
  open.click();
  assert.deepEqual(map.opened, [['/items/new', 'pin.hall']]);
  assert.equal(map.events[0](), true);
  map.update([snapshot({ region: { ...region, longitude: 0 }, pins: [changedHall, park] })]);
  assert.equal(map.events[0](), false);
  lateLoad();
  assert.equal(original.src, undefined);
  assert.equal(original.hidden, true);
  assert.equal(hallMarker.hidden, true);
  const picker = map.find('[data-gfw-map-pin-picker]');
  picker.value = 'park'; picker.dispatchEvent({ type: 'change' });
  assert.equal(map.find('[data-gfw-map-callout]').querySelector('strong').textContent, 'Park');
  picker.value = 'hall'; picker.dispatchEvent({ type: 'change' });

  const pending = map.images()[0], lateError = pending.onerror;
  map.window.dispatchEvent({ type: 'pagehide' });
  lateError(); open.click();
  assert.equal(pending.src, undefined);
  assert.equal(map.images().length, 0);
  assert.equal(map.opened.length, 1);
  assert.equal(map.timers.size, 0);
  map.window.dispatchEvent({ type: 'pageshow' });
  assert.ok(map.images()[0].src);
  map.update([]);
  open.click();
  assert.equal(map.opened.length, 1);
  assert.equal(map.timers.size, 0);
  assert.equal(map.mapObservers.size, 0);
  assert.equal(map.window.listeners.get('pagehide').size, 1);
  map.host.dispose();
});

test('pin-only maps fit the short span across the dateline and clamp the poles', () => {
  const map = mountMap(snapshot({ pins: [
    { ...hall, latitude: 90, longitude: 179.9 }, { ...park, latitude: 85.1, longitude: -179.9 },
  ] }));
  const positions = ['hall', 'park'].map(id => {
    const marker = map.find('[data-gfw-map-pin="' + id + '"]');
    assert.equal(marker.hidden, false);
    return Number.parseInt(marker.style.left);
  });
  assert.ok(positions[0] < positions[1]);
  assert.ok(Number(map.images()[0].src.split('/')[3]) >= 8);
  map.host.dispose();
});

test('Go navigation rejects a remote destination and fences a pending leave after document or component replacement', async () => {
  for (const replacement of ['remote', 'document', 'component']) {
    let finishLeave;
    const initial = snapshot(undefined, { 'pin.hall': replacement === 'remote' ? 'https://untrusted.invalid' : '/items/hall' });
    const fixture = await connected(async command => {
      if (command.kind === 'leave') return new Promise(resolve => { finishLeave = resolve; });
      if (command.kind === 'open') return { instance: 'instance-2', screen: { route: '/items',
        form: {}, components: [{ ...initial, destinations: { 'pin.hall': '/items/replacement' } }] } };
      return {};
    }, {
      config: { routes: [{ path: '/items' }, { path: '/items/{id}' }], componentExtensions: [name], componentOptions: { [name]: config } },
      openScreen: { form: {}, components: [initial] }, beforeRuntime: loadMaps,
    });
    fixture.resizeMaps();
    fixture.root.querySelector('[data-gfw-map-pin="hall"]').click();
    fixture.root.querySelector('[data-gfw-map-open]').click();
    await flush();
    assert.equal(typeof finishLeave, 'function');
    if (replacement === 'document') fixture.window.dispatchEvent({ type: 'pagehide' });
    if (replacement === 'component') {
      fixture.window.dispatchEvent({ type: 'gofastr:navigate' }); await flush();
      assert.equal(fixture.root.dataset.gfwInstance, 'instance-2');
    }
    finishLeave({ editor: { canLeave: true } });
    await flush();
    assert.equal(fixture.navigations.length, 0);
    if (replacement === 'remote') assert.match(fixture.status.textContent, /not an app screen/);
    fixture.depart();
  }
});
