(() => {
  'use strict';
  const element = (tag, text, attributes = {}) => {
    const node = document.createElement(tag);
    if (text) node.textContent = text;
    for (const [name, value] of Object.entries(attributes)) node.setAttribute(name, value);
    return node;
  };
  const decodeBase64 = (data, maxBytes, label) => {
    if (typeof data !== 'string' || data.length > 4 * Math.ceil(maxBytes / 3) || data.length % 4 !== 0 ||
        !/^[A-Za-z0-9+/]*={0,2}$/.test(data)) throw new Error(label);
    return Uint8Array.from(atob(data), character => character.charCodeAt(0));
  };
  const encodeBase64 = (bytes) => {
    let binary = '';
    for (let offset = 0; offset < bytes.length; offset += 32768) binary += String.fromCharCode(...bytes.subarray(offset, offset + 32768));
    return btoa(binary);
  };
  const fileIcon = (document, kind) => {
    const paths = {
      file: 'M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8l-6-6Zm0 0v6h6M8 13h8M8 17h6',
      photo: 'M4 3h16v18H4zM4 16l5-5 4 4 3-3 4 4M16 7h.01',
      audio: 'M3 10v4m4-8v12m5-16v20m5-16v12m4-8v4',
    };
    const icon = document.createElement('span');
    icon.className = 'gfw-file-icon';
    icon.dataset.gfwFileIcon = Object.hasOwn(paths, kind) ? kind : 'file';
    icon.setAttribute('aria-hidden', 'true');
    const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
    for (const [name, value] of Object.entries({ viewBox: '0 0 24 24', fill: 'none', stroke: 'currentColor', 'stroke-width': '1.6', 'stroke-linecap': 'round', 'stroke-linejoin': 'round' })) svg.setAttribute(name, value);
    const path = document.createElementNS('http://www.w3.org/2000/svg', 'path');
    path.setAttribute('d', paths[icon.dataset.gfwFileIcon]);
    svg.append(path);
    icon.append(svg);
    return icon;
  };
  const isSecureField = field => field?.dataset?.gfwSecure === 'true' || field?.getAttribute?.('data-gfw-secure') === 'true';
  const isComboboxValueField = field => field?.dataset?.gfwComboboxValue === 'true' || field?.getAttribute?.('data-gfw-combobox-value') === 'true';
  const filterCombobox = (box, query = '') => {
    if (!box?.querySelectorAll) return [];
    const needle = String(query ?? '').trim().toLowerCase();
    const visible = [];
    for (const option of box.querySelectorAll('[data-gfw-combobox-option]')) {
      const label = (option.dataset?.gfwLabel ?? option.getAttribute?.('data-gfw-label') ?? option.textContent ?? '').toLowerCase();
      const val = (option.dataset?.gfwValue ?? option.getAttribute?.('data-gfw-value') ?? '').toLowerCase();
      const matched = !needle || label.includes(needle) || val.includes(needle);
      option.hidden = !matched;
      if (matched) option.removeAttribute?.('hidden');
      else option.setAttribute?.('hidden', '');
      if (matched && option.getAttribute?.('aria-disabled') !== 'true') visible.push(option);
    }
    const empty = box.querySelector?.('[data-gfw-combobox-empty]');
    const matchedCount = Array.from(box.querySelectorAll('[data-gfw-combobox-option]')).filter(option => !option.hidden).length;
    const anyMatch = matchedCount > 0;
    if (empty) {
      empty.hidden = anyMatch;
      if (anyMatch) empty.setAttribute?.('hidden', '');
      else empty.removeAttribute?.('hidden');
    }
    const statusNode = box.querySelector?.('[data-gfw-combobox-status]');
    if (statusNode) {
      statusNode.textContent = anyMatch
        ? (matchedCount === 1 ? '1 matching option' : `${matchedCount} matching options`)
        : 'No matches';
    }
    return visible;
  };
  const syncCombobox = (box, value) => {
    if (!box?.querySelector) return '';
    const next = String(value ?? '');
    const hiddenInput = box.querySelector('[data-gfw-combobox-value="true"]');
    const visibleInput = box.querySelector('[data-gfw-combobox-input]');
    const clearButton = box.querySelector('[data-gfw-combobox-clear]');
    if (hiddenInput && hiddenInput.value !== next) hiddenInput.value = next;
    let matchedLabel = '';
    for (const option of box.querySelectorAll('[data-gfw-combobox-option]')) {
      const optVal = option.dataset?.gfwValue ?? option.getAttribute?.('data-gfw-value') ?? '';
      const selected = optVal === next;
      option.setAttribute?.('aria-selected', String(selected));
      if (selected) matchedLabel = option.dataset?.gfwLabel ?? option.getAttribute?.('data-gfw-label') ?? option.textContent ?? '';
    }
    if (visibleInput) visibleInput.value = matchedLabel;
    if (clearButton) {
      const hide = !next || Boolean(hiddenInput?.disabled || visibleInput?.disabled);
      clearButton.hidden = hide;
      if (hide) clearButton.setAttribute?.('hidden', '');
      else clearButton.removeAttribute?.('hidden');
    }
    return next;
  };
  const numberInputMode = range => {
    if (!range || typeof range !== 'object') return 'decimal';
    const min = Number(range.min), max = Number(range.max);
    if (!Number.isFinite(min) || !Number.isFinite(max)) return 'decimal';
    if (min === max && Number.isInteger(min) && min >= 0) return 'numeric';
    const step = Number(range.step);
    if (Number.isInteger(step) && step >= 1 && Number.isInteger(min) && Number.isInteger(max) && min >= 0) return 'numeric';
    return 'decimal';
  };
  const snapSlider = (raw, min, max, step) => {
    const low = Number(min), high = Number(max), increment = Number(step);
    if (!Number.isInteger(low) || !Number.isInteger(high) || !Number.isInteger(increment) || increment < 1 || low >= high) {
      return String(raw ?? '');
    }
    let numeric = Number(raw);
    if (!Number.isFinite(numeric)) numeric = low;
    const clamped = Math.min(high, Math.max(low, numeric));
    let snapped = low + Math.round((clamped - low) / increment) * increment;
    if (snapped < low) snapped = low;
    if (snapped > high) snapped = low + Math.floor((high - low) / increment) * increment;
    return String(snapped);
  };
  const syncSlider = field => {
    if (!field || field.type !== 'range') return '';
    const snapped = snapSlider(field.value, field.getAttribute?.('min'), field.getAttribute?.('max'), field.getAttribute?.('step'));
    if (field.value !== snapped) field.value = snapped;
    field.setAttribute?.('aria-valuetext', snapped);
    const key = field.dataset?.gfwField;
    const container = field.closest?.('.gfw-field') || field.closest?.('[data-gfw-screen]') || field.parentElement;
    const output = key && container?.querySelector?.(`[data-gfw-slider-output="${key}"]`);
    if (output) {
      output.textContent = snapped;
      if ('value' in output) output.value = snapped;
    }
    return snapped;
  };
  const setSecureVisibility = (field, toggle, visible) => {
    if (!field) return false;
    const reveal = !!visible && !field.disabled;
    field.setAttribute?.('type', reveal ? 'text' : 'password');
    if (toggle) {
      const label = toggle.dataset?.gfwSecureLabel || 'text';
      toggle.setAttribute?.('aria-pressed', String(reveal));
      toggle.textContent = reveal ? 'Hide' : 'Show';
      toggle.setAttribute?.('aria-label', (reveal ? 'Hide ' : 'Show ') + label);
    }
    return reveal;
  };
  const remaskSecureFields = (root, clear = false) => {
    if (!root?.querySelectorAll) return;
    for (const field of root.querySelectorAll('[data-gfw-secure="true"]')) {
      const key = field.dataset?.gfwField;
      const toggle = key ? Array.from(root.querySelectorAll('[data-gfw-secure-toggle]')).find(item => item.dataset?.gfwSecureToggle === key) : null;
      setSecureVisibility(field, toggle, false);
      if (clear) {
        field.value = '';
        field.setAttribute?.('value', '');
      }
    }
  };
  const fieldValue = (field, defaults = false) => {
    if (field.type === 'checkbox') {
      if (defaults) return field.dataset.gfwInitial ?? String(!!field.defaultChecked);
      return field.checked ? 'true' : field.dataset.gfwOptionalEmpty === 'true' ? '' : 'false';
    }
    if (field.type === 'range') {
      const raw = defaults ? field.defaultValue : field.value;
      return snapSlider(raw, field.getAttribute?.('min'), field.getAttribute?.('max'), field.getAttribute?.('step'));
    }
    if (defaults && field.tagName === 'SELECT') {
      return Array.from(field.options).find(option => option.defaultSelected)?.value ?? field.options[0]?.value ?? '';
    }
    return defaults ? field.defaultValue : field.value;
  };
  const matchedParts = (text, matches) => {
    text = String(text ?? '');
    const runes = Array.from(text), parts = [];
    let last = 0;
    if (!Array.isArray(matches) || matches.length > 32) return [{ text, matched: false }];
    for (const match of matches) {
      if (!Number.isInteger(match.start) || !Number.isInteger(match.end) || match.start < last || match.end <= match.start || match.end > runes.length) return [{ text, matched: false }];
      if (match.start > last) parts.push({ text: runes.slice(last, match.start).join(''), matched: false });
      parts.push({ text: runes.slice(match.start, match.end).join(''), matched: true });
      last = match.end;
    }
    if (last < runes.length) parts.push({ text: runes.slice(last).join(''), matched: false });
    return parts;
  };
  const setField = (field, value) => {
    if (field.disabled) return;
    if (isSecureField(field)) {
      if (value === '') {
        field.value = '';
        field.setAttribute?.('value', '');
      }
      return;
    }
    if (isComboboxValueField(field)) {
      const box = field.closest?.('[data-gfw-combobox]');
      if (box) syncCombobox(box, value);
      else if (field.value !== value) field.value = value;
      return;
    }
    if (field.type === 'checkbox') {
      field.checked = value === 'true';
      field.dataset.gfwOptionalEmpty = String(value === '');
    } else if (field.type === 'range') {
      const snapped = snapSlider(value, field.getAttribute?.('min'), field.getAttribute?.('max'), field.getAttribute?.('step'));
      if (field.value !== snapped) field.value = snapped;
      syncSlider(field);
    } else if (field.value !== value) field.value = value;
  };
  const serialize = (fields, marker = 'gfwField', visibleOnly = false, defaults = false, includeSecure = false) => Object.fromEntries(
    Array.from(fields).filter(field => (!visibleOnly || field.type !== 'hidden' || isComboboxValueField(field)) && (includeSecure || !isSecureField(field)))
      .map(field => [field.dataset[marker], fieldValue(field, defaults)]));

  const matchRoutePath = (routePath, segments) => {
    const expected = routePath.split('/');
    return expected.length === segments.length && expected.every((segment, index) =>
      segment.startsWith('{') && segment.endsWith('}') ? segments[index] !== '' : segment === segments[index]);
  };
  const actionTarget = (route, actionId, rowId, extra) => '/_mobile/actions?' + new URLSearchParams({
    route, action: actionId, ...(rowId === undefined ? {} : { row: rowId }), ...(extra || {}),
  });
  const localRoute = (config, destination, base) => {
    if (typeof destination !== 'string' || destination.length > 4096 || !destination.startsWith('/') ||
        destination.startsWith('//') || /[\\#\u0000-\u0020\u007f]/.test(destination)) return null;
    const path = destination.split('?')[0];
    let segments;
    try { segments = path.split('/').map(segment => decodeURIComponent(segment)); } catch (_) { return null; }
    if (segments.some(segment => segment === '.' || segment === '..' || /[\\/\u0000-\u0020\u007f]/.test(segment)) || path.includes('//')) return null;
    const parsed = new URL(destination, base);
    const origin = new URL(base);
    if (parsed.origin !== origin.origin) return null;
    const matched = path === '/' || config.routes.some(route => matchRoutePath(route.path, segments));
    return matched ? parsed.pathname + parsed.search : null;
  };

  const listRows = list => {
    if (!list) return [];
    if (Array.isArray(list.sections) && list.sections.length) {
      return list.sections.flatMap(section => Array.isArray(section?.rows) ? section.rows : []);
    }
    return Array.isArray(list.rows) ? list.rows : [];
  };
  const gridColumns = grid => Math.max(1, Math.min(6, Math.trunc(Number(grid?.columns) || 1)));
  const moveNeighbor = (list, rowId, offset) => {
    if (!list?.reorderAction || !rowId || (offset !== -1 && offset !== 1) || list.grid || (Array.isArray(list.sections) && list.sections.length)) return '';
    const rows = Array.isArray(list.rows) ? list.rows : [];
    const index = rows.findIndex(row => row?.id === rowId && !row.disabled);
    if (index < 0) return '';
    const neighbor = rows[index + offset];
    return neighbor && !neighbor.disabled ? neighbor.id : '';
  };
  const utf8Encoder = typeof TextEncoder === 'function' ? new TextEncoder() : null;
  const compareUTF8 = (left, right) => {
    const aText = String(left ?? '');
    const bText = String(right ?? '');
    if (aText === bText) return 0;
    if (utf8Encoder) {
      const a = utf8Encoder.encode(aText);
      const b = utf8Encoder.encode(bText);
      const limit = Math.min(a.length, b.length);
      for (let i = 0; i < limit; i++) {
        if (a[i] !== b[i]) return a[i] < b[i] ? -1 : 1;
      }
      return a.length < b.length ? -1 : a.length > b.length ? 1 : 0;
    }
    return aText < bText ? -1 : 1;
  };
  const parseInt64 = value => {
    try { return BigInt(String(value ?? '').trim()); } catch (_) { return 0n; }
  };
  const canSortTable = (table, columnId) => {
    if (!table || !columnId || !Array.isArray(table.columns)) return false;
    return table.columns.some(column => column?.id === columnId && (column.sort === 'text' || column.sort === 'integer'));
  };
  const initialTableOrder = table => {
    const column = table?.order?.column || '';
    if (column && canSortTable(table, column)) return { column, descending: !!table.order.descending };
    return { column: '', descending: false };
  };
  const nextTableOrder = (table, currentOrder, columnId) => {
    if (!canSortTable(table, columnId)) return null;
    return { column: columnId, descending: currentOrder?.column === columnId && !currentOrder?.descending };
  };
  const reconcileTableOrder = (table, previousOrder) => {
    if (!previousOrder) return initialTableOrder(table);
    if (!previousOrder.column) return { column: '', descending: false };
    if (canSortTable(table, previousOrder.column)) return { column: previousOrder.column, descending: !!previousOrder.descending };
    return initialTableOrder(table);
  };
  const reconcileTableSelection = (table, selected) => reconcile(selected, Array.isArray(table?.rows) ? table.rows : [], 1);
  const sortTableRows = (table, order) => {
    const rows = Array.isArray(table?.rows) ? table.rows : [];
    const columns = Array.isArray(table?.columns) ? table.columns : [];
    const colIndex = order?.column ? columns.findIndex(col => col?.id === order.column && (col.sort === 'text' || col.sort === 'integer')) : -1;
    if (colIndex < 0) return rows.slice();
    const numeric = columns[colIndex].sort === 'integer';
    const indexed = rows.map((row, index) => ({ row, index }));
    indexed.sort((left, right) => {
      const a = order.descending ? right.row : left.row;
      const b = order.descending ? left.row : right.row;
      const av = Array.isArray(a.cells) ? a.cells[colIndex] ?? '' : '';
      const bv = Array.isArray(b.cells) ? b.cells[colIndex] ?? '' : '';
      let delta = 0;
      if (numeric) {
        const x = parseInt64(av);
        const y = parseInt64(bv);
        delta = x < y ? -1 : x > y ? 1 : 0;
      } else {
        delta = compareUTF8(av, bv);
      }
      return delta !== 0 ? delta : left.index - right.index;
    });
    return indexed.map(item => item.row);
  };
  const reconcile = (selected, rows, maximum = 0) => {
    const allowed = new Set((Array.isArray(rows) ? rows : []).filter(row => !row.disabled).map(row => row.id));
    const identifiers = Array.from(new Set((Array.isArray(selected) ? selected : []).filter(identifier => typeof identifier === 'string' && allowed.has(identifier))));
    return maximum > 0 ? identifiers.slice(0, maximum) : identifiers;
  };
  const queryRoute = (config, current, base, reset = true) => {
    const destination = new URL(config.route, base);
    const list = config.list;
    if (!list) return destination.pathname + destination.search;
    for (const [key, value] of Object.entries(current)) destination.searchParams.set(key, value);
    if (reset && list.paging) destination.searchParams.delete(list.paging.key);
    if (list.selection) destination.searchParams.delete(list.selection.key);
    return destination.pathname + destination.search;
  };
  const listValues = (config, original, filters, selected, tableSelected) => {
    const result = { ...original, ...filters };
    if (config.list?.selection) {
      const selection = config.list.selection;
      result[selection.key] = JSON.stringify(reconcile(selected, listRows(config.list), selection.maximum));
    }
    if (config.table?.selection) {
      result[config.table.selection.key] = JSON.stringify(reconcileTableSelection(config.table, tableSelected ?? selected));
    }
    return result;
  };
  const collectionIdentity = (config, base) => {
    if (!config.list) return null;
    const destination = new URL(config.route, base);
    if (config.list.paging) destination.searchParams.delete(config.list.paging.key);
    if (config.list.selection) destination.searchParams.delete(config.list.selection.key);
    destination.searchParams.sort();
    return { key: config.root + ':' + destination.pathname, query: destination.search };
  };

  const tabSignature = config => JSON.stringify([config.root, config.routes.map(route => route.path),
    (config.tabs || []).map(tab => [tab.id, tab.route])]);
  const emptyMetadata = config => ({ version: 1, signature: tabSignature(config), active: '', contexts: Object.create(null) });
  const restoreMetadata = (config, raw, base) => {
    const empty = emptyMetadata(config);
    if (typeof raw !== 'string' || raw.length > 32768 || !config.tabs?.length || config.tabs.length > 16) return empty;
    let saved;
    try { saved = JSON.parse(raw); } catch (_) { return empty; }
    if (saved?.version !== 1 || saved.signature !== empty.signature || typeof saved.contexts !== 'object' || !saved.contexts) return empty;
    const restored = empty;
    restored.active = config.tabs.some(tab => tab.id === saved.active) ? saved.active : '';
    for (const tab of config.tabs) {
      if (!localRoute(config, tab.route, base)) continue;
      const entry = Object.hasOwn(saved.contexts, tab.id) && saved.contexts[tab.id];
      const route = entry && localRoute(config, entry.route, base);
      if (!route) continue;
      restored.contexts[tab.id] = { route, scroll: Number.isFinite(entry.scroll) ? Math.max(0, Math.min(entry.scroll, 10000000)) : 0,
        focus: typeof entry.focus === 'string' && entry.focus.length <= 256 ? entry.focus : '' };
    }
    return restored;
  };
  const metadataKey = config => {
    let hash = 2166136261;
    for (const character of tabSignature(config)) hash = Math.imul(hash ^ character.charCodeAt(0), 16777619) >>> 0;
    return 'gofastr:webview:tabs:v1:' + hash.toString(16);
  };

  const gestureStart = ({ x, y, width, pointerId, primary = true, button = 0, blocked = false }) => {
    if (!primary || button !== 0 || blocked || x < 28 || width < 80) return null;
    return { x, y, width, pointerId, phase: 'tracking', dx: 0, side: '' };
  };
  const gestureMove = (gesture, { x, y, pointerId }, sides) => {
    if (!gesture || gesture.pointerId !== pointerId || gesture.phase === 'cancelled') return gesture;
    const dx = x - gesture.x;
    const vertical = Math.abs(y - gesture.y);
    const horizontal = Math.abs(dx);
    if (gesture.phase === 'horizontal' && vertical > Math.max(24, horizontal * 1.2)) return { ...gesture, phase: 'cancelled', dx: 0 };
    if (gesture.phase === 'tracking' && vertical > 10 && vertical >= horizontal / 1.3) return { ...gesture, phase: 'cancelled', dx: 0 };
    if (gesture.phase === 'tracking' && (horizontal < 12 || horizontal <= vertical * 1.3)) return gesture;
    const side = dx > 0 ? 'leading' : 'trailing';
    if (!sides[side]?.length) return { ...gesture, phase: 'cancelled', dx: 0 };
    return { ...gesture, phase: 'horizontal', side, dx: Math.sign(dx) * Math.min(horizontal, gesture.width * 0.9) };
  };
  const gestureEnd = (gesture, actions, cancelled = false) => {
    if (!gesture || cancelled || gesture.phase !== 'horizontal' || Math.abs(gesture.dx) < 56) return { kind: 'cancel' };
    const side = actions[gesture.side] || [];
    const action = side[0];
    if (action?.fullSwipe && action.role !== 'destructive' && Math.abs(gesture.dx) >= Math.max(168, gesture.width * 0.72)) {
      return { kind: 'action', id: action.id, side: gesture.side };
    }
    return side.length ? { kind: 'menu', side: gesture.side } : { kind: 'cancel' };
  };

  const api = { element, decodeBase64, encodeBase64, matchRoutePath, actionTarget, fileIcon, matchedParts,
    isSecureField, isComboboxValueField, filterCombobox, syncCombobox, numberInputMode, snapSlider, syncSlider, setSecureVisibility, remaskSecureFields,
    fieldValue, setField, serialize, localRoute,
    listRows, gridColumns, moveNeighbor, compareUTF8, canSortTable, initialTableOrder, nextTableOrder, reconcileTableOrder, reconcileTableSelection, sortTableRows,
    reconcile, queryRoute, listValues, collectionIdentity, tabSignature, emptyMetadata, restoreMetadata, metadataKey,
    gestureStart, gestureMove, gestureEnd };
  if (typeof module === 'object' && module.exports) module.exports = api;
  else {
    window.__gofastr_components = api;
    if (window.__gofastr) (window.__gofastr.loadedModules ||= {})['gfm-webview-components'] = true;
  }
})();
