(() => {
  'use strict';
  const name = 'gofastr.maps/v1', tileSize = 256, tilePrefix = '/_mobile/map-tiles/';
  const maxLatitude = 85.0511287798066;
  const clamp = (value, min, max) => Math.max(min, Math.min(value, max));
  const wrap = value => value - Math.floor(value);
  const xOf = longitude => (longitude + 180) / 360;
  const yOf = latitude => {
    const sin = Math.sin(clamp(latitude, -maxLatitude, maxLatitude) * Math.PI / 180);
    return clamp(0.5 - Math.log((1 + sin) / (1 - sin)) / (4 * Math.PI), 0, 1);
  };
  const between = (value, min, max) => Number.isFinite(value) && value >= min && value <= max;
  const coordinates = value => value && between(value.latitude, -90, 90) && between(value.longitude, -180, 180);
  const plain = (value, limit) => typeof value === 'string' && new TextEncoder().encode(value).length <= limit && !/\p{Cc}/u.test(value);
  const parse = snapshot => {
    const content = JSON.parse(snapshot.payload);
    const pins = content?.pins ?? [], region = content?.region;
    if (!content || Array.isArray(content) || typeof content !== 'object' || !Array.isArray(pins) || pins.length > 200 ||
        (!region && !pins.length) || (region != null && (!coordinates(region) ||
          !between(region.latitudeDelta, Number.MIN_VALUE, 180) || !between(region.longitudeDelta, Number.MIN_VALUE, 360)))) {
      throw new Error('Invalid map region or pin count.');
    }
    const seen = new Set();
    for (const pin of pins) {
      if (!coordinates(pin) || typeof pin.id !== 'string' || !/^[A-Za-z0-9_.:-]{1,64}$/.test(pin.id) ||
          pin.id === '.' || pin.id === '..' || seen.has(pin.id) || !plain(pin.title, 256) || !plain(pin.subtitle, 1024)) {
        throw new Error('Invalid map pin.');
      }
      seen.add(pin.id);
    }
    return { region, pins };
  };
  const frame = ({ region, pins }) => {
    if (region) {
      const y = yOf(region.latitude);
      const north = yOf(region.latitude + region.latitudeDelta / 2);
      const south = yOf(region.latitude - region.latitudeDelta / 2);
      return { x: xOf(region.longitude), y, spanX: region.longitudeDelta / 360, spanY: Math.min(1, 2 * Math.max(y - north, south - y)) };
    }
    // Cut the world at the largest empty longitude gap to fit dateline clusters.
    const xs = pins.map(pin => wrap(xOf(pin.longitude))).sort((a, b) => a - b);
    const ys = pins.map(pin => yOf(pin.latitude));
    let gap = -1, west = xs[0];
    for (let index = 0; index < xs.length; index++) {
      const east = xs[index + 1] ?? xs[0] + 1;
      if (east - xs[index] > gap) { gap = east - xs[index]; west = east; }
    }
    const north = Math.min(...ys), south = Math.max(...ys), minSpan = 0.005 / 360;
    return { x: wrap(west + (1 - gap) / 2), y: (north + south) / 2,
      spanX: Math.max(1 - gap, minSpan), spanY: Math.max(south - north, minSpan) };
  };
  const element = (tag, text, attrs = {}) => {
    const node = document.createElement(tag);
    node.textContent = text;
    for (const [key, value] of Object.entries(attrs)) node.setAttribute(key, value);
    return node;
  };
  const place = (node, x, y) => {
    node.style.left = Math.round(x) + 'px';
    node.style.top = Math.round(y) + 'px';
  };

  const mount = (container, snapshot, { open, config }) => {
    if (!config || !Number.isInteger(config.maxZoom) || !between(config.maxZoom, 1, 22) ||
        !plain(config.attribution, 256) || !config.attribution.trim()) throw new Error('Map tiles require a configured provider.');
    let content = parse(snapshot), camera = frame(content), destinations = snapshot.destinations || {};
    let disposed = false, suspended = false, selected = '', layoutKey = '', tiles = [];
    const pins = new Map();
    const map = element('section', '', { 'data-gfw-map': '', 'aria-label': 'Map' });
    const viewport = element('div', '', { 'data-gfw-map-viewport': '' });
    const tilesLayer = element('div', '', { 'aria-hidden': 'true' });
    const markers = element('div', '');
    viewport.append(tilesLayer, markers);
    const attribution = element('p', config.attribution, { 'data-gfw-map-attribution': '' });
    const status = element('p', '', { 'data-gfw-map-status': '', role: 'status' });
    const picker = element('select', '', { 'data-gfw-map-pin-picker': '' });
    const pickerLabel = element('label', 'Map pin');
    pickerLabel.append(picker);
    const title = element('strong', '');
    const subtitle = element('p', '');
    const details = element('button', 'Open pin details', { type: 'button', 'data-gfw-map-open': '' });
    const callout = element('div', '', { 'data-gfw-map-callout': '' });
    callout.append(title, subtitle, details);
    map.append(viewport, attribution, status, pickerLabel, callout);

    const active = () => !disposed && !suspended && container.isConnected;
    const select = id => {
      selected = pins.has(id) ? id : '';
      picker.value = selected;
      for (const [key, entry] of pins) entry.marker.setAttribute('aria-pressed', String(key === selected));
      const pin = pins.get(selected)?.pin;
      callout.hidden = !pin;
      title.textContent = pin ? pin.title || 'Map pin' : '';
      subtitle.textContent = pin?.subtitle || '';
      subtitle.hidden = !pin?.subtitle;
      details.hidden = !pin || !Object.hasOwn(destinations, 'pin.' + selected);
    };
    picker.addEventListener('change', () => { if (active()) select(picker.value); });
    details.addEventListener('click', () => {
      const key = 'pin.' + selected;
      if (active() && selected && Object.hasOwn(destinations, key)) open(key);
    });
    const updatePins = () => {
      const keep = new Set(content.pins.map(pin => pin.id));
      for (const [id, entry] of pins) {
        if (keep.has(id)) continue;
        entry.marker.remove();
        pins.delete(id);
      }
      const options = [element('option', 'Choose a pin', { value: '' })];
      for (const pin of content.pins) {
        let entry = pins.get(pin.id);
        if (!entry) {
          const marker = element('button', '', { type: 'button', 'data-gfw-map-pin': pin.id });
          marker.hidden = true;
          entry = { marker };
          marker.addEventListener('click', () => {
            if (active() && pins.get(pin.id) === entry && !marker.hidden) select(pin.id);
          });
          pins.set(pin.id, entry);
          markers.append(marker);
        }
        entry.pin = pin;
        const label = pin.title || 'Map pin';
        entry.marker.setAttribute('aria-label', label);
        options.push(element('option', label, { value: pin.id }));
      }
      picker.replaceChildren(...options);
      pickerLabel.hidden = !pins.size;
      select(selected);
    };

    const clearTiles = () => {
      const previous = tiles;
      tiles = [];
      for (const tile of previous) {
        clearTimeout(tile.timer);
        tile.image.onload = tile.image.onerror = null;
        tile.image.removeAttribute('src');
      }
      tilesLayer.replaceChildren();
      status.textContent = '';
      layoutKey = '';
    };
    const loadTiles = () => {
      if (!active()) return;
      const loading = tiles.filter(tile => tile.state === 'loading').length;
      for (const tile of tiles.filter(tile => tile.state === 'queued').slice(0, 4 - loading)) {
        tile.state = 'loading';
        const finish = success => {
          if (!active() || !tiles.includes(tile) || tile.state !== 'loading') return;
          clearTimeout(tile.timer);
          tile.image.onload = tile.image.onerror = null;
          tile.state = success ? 'loaded' : 'failed';
          if (success) tile.image.hidden = false;
          else tile.image.removeAttribute('src');
          loadTiles();
          if (tiles.every(slot => slot.state === 'loaded' || slot.state === 'failed')) {
            const failed = tiles.filter(slot => slot.state === 'failed').length;
            if (failed) status.textContent = failed === tiles.length ? 'Map tiles could not load.' : 'Some map tiles could not load.';
          }
        };
        tile.image.onload = () => finish(true);
        tile.image.onerror = () => finish(false);
        tile.timer = setTimeout(() => finish(false), 8000);
        tile.image.src = tile.path;
      }
    };
    const layout = () => {
      if (!active()) return;
      const rect = viewport.getBoundingClientRect();
      const width = Math.min(768, Math.round(rect.width));
      const height = Math.min(360, Math.round(rect.height));
      if (width <= 0 || height <= 0) { clearTiles(); return; }
      const fitX = Math.max(1, width - 48) / (camera.spanX * tileSize);
      const fitY = Math.max(1, height - 48) / (camera.spanY * tileSize);
      const zoom = clamp(Math.floor(Math.log2(Math.min(fitX, fitY))), 0, config.maxZoom);
      const across = 2 ** zoom, world = across * tileSize;
      const left = camera.x * world - width / 2, top = camera.y * world - height / 2;
      for (const { pin, marker } of pins.values()) {
        const x = (wrap(xOf(pin.longitude) - camera.x + 0.5) - 0.5) * world + width / 2;
        const y = yOf(pin.latitude) * world - top;
        marker.hidden = x < 0 || y < 0 || x > width || y > height;
        place(marker, clamp(x, 22, width - 22), clamp(y, 22, height - 22));
      }
      const key = [zoom, width, height, left, top].join('/');
      if (layoutKey === key) return;
      clearTiles();
      layoutKey = key;
      for (let row = Math.max(0, Math.floor(top / tileSize)); row < Math.min(across, (top + height) / tileSize); row++) {
        for (let column = Math.floor(left / tileSize); column < (left + width) / tileSize; column++) {
          const x = (column % across + across) % across;
          const image = element('img', '', { alt: '', width: tileSize, height: tileSize, decoding: 'async' });
          image.hidden = true;
          place(image, column * tileSize - left, row * tileSize - top);
          tiles.push({ image, state: 'queued', path: tilePrefix + zoom + '/' + x + '/' + row });
          tilesLayer.append(image);
        }
      }
      loadTiles();
    };
    const pause = () => { suspended = true; clearTiles(); };
    const resume = () => { suspended = false; layout(); };
    const observer = new ResizeObserver(layout);
    updatePins();
    container.replaceChildren(map);
    observer.observe(viewport);
    window.addEventListener('pagehide', pause);
    window.addEventListener('pageshow', resume);
    return {
      update(next) {
        content = parse(next);
        camera = frame(content);
        destinations = next.destinations || {};
        updatePins();
        layout();
      },
      dispose() {
        disposed = true;
        observer.disconnect();
        window.removeEventListener('pagehide', pause);
        window.removeEventListener('pageshow', resume);
        clearTiles();
        pins.clear();
        map.remove();
      },
    };
  };

  (window.__gofastr_component_extension_definitions ||= []).push({
    name, capabilities: () => ({ [name]: typeof ResizeObserver === 'function' ? 'available' : 'unavailable' }), mount,
  });
})();
