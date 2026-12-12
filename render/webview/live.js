(() => {
  'use strict';
  if (window.__gofastr_live) return;
  const components = window.__gofastr_components;
  const element = components.element;
  const renderListRow = (screen, list, row) => {
    const item = element('li', '', { class: 'gfw-row', 'data-gfw-row': row.id });
    if (row.disabled) item.dataset.gfwDisabled = 'true';
    const content = element('div', '', { class: 'gfw-row-content' });
    if (list.selection) {
      const input = element('input', '', { type: 'checkbox', 'data-gfw-select': row.id, 'aria-label': 'Select ' + row.title,
        form: 'gfw-form', name: '_gfw_selection', value: row.id });
      input.disabled = !!row.disabled;
      content.append(input);
    }
    const link = element(row.disabled || !row.destination ? 'div' : 'a', '', { class: 'gfm-row' });
    if (!row.disabled && row.destination) link.setAttribute('href', row.destination);
    if (row.disabled) link.setAttribute('aria-disabled', 'true');
    const copy = element('div', '', { class: 'gfm-row-copy' });
    for (const [tag, text, matches] of [['h2', row.title, row.titleMatches], ['p', row.subtitle, row.subtitleMatches]]) {
      const line = element(tag);
      for (const part of components.matchedParts(text, matches || [])) line.append(element(part.matched ? 'mark' : 'span', part.text));
      copy.append(line);
    }
    if (row.metadata) copy.append(element('span', row.metadata, { class: 'gfw-row-metadata' }));
    if (row.icon) link.append(components.fileIcon(document, row.icon));
    link.append(copy); content.append(link);
    if (list.reorderAction && !row.disabled) {
      const group = element('div', '', { class: 'gfw-reorder-controls', role: 'group', 'aria-label': 'Reorder ' + row.title });
      for (const [direction, label, param, offset] of [['up', 'Move up', 'moveBefore', -1], ['down', 'Move down', 'moveAfter', 1]]) {
        const neighbor = components.moveNeighbor(list, row.id, offset);
        const attrs = { type: 'submit', form: 'gfw-form', name: 'action', value: list.reorderAction,
          class: 'gfw-reorder-button', 'data-gfw-reorder': direction, 'data-gfw-row-id': row.id,
          'aria-label': 'Move ' + row.title + ' ' + direction };
        if (neighbor) {
          attrs[direction === 'up' ? 'data-gfw-move-before' : 'data-gfw-move-after'] = neighbor;
          attrs.formaction = components.actionTarget(screen.route, list.reorderAction, row.id, { [param]: neighbor });
        }
        const button = element('button', label, attrs);
        if (!neighbor) button.disabled = true;
        group.append(button);
      }
      content.append(group);
    }
    const actions = [...(row.leadingActions || []), ...(row.trailingActions || [])];
    if (actions.length) {
      const menu = element('details', '', { 'data-gfw-row-menu': row.id, class: 'gfw-row-menu' });
      menu.append(element('summary', '•••', { 'aria-label': 'Actions for ' + row.title }));
      const buttons = element('div');
      for (const side of ['leading', 'trailing']) for (const action of row[side + 'Actions'] || []) {
        const control = element('button', action.label, { type: 'submit', form: 'gfw-form', name: 'action', value: action.id,
          'data-gfw-row-action': action.id, 'data-gfw-row-id': row.id, 'data-gfw-side': side, 'data-gfw-role': action.role || '',
          formaction: components.actionTarget(screen.route, action.id, row.id) });
        if (action.fullSwipe && action.role !== 'destructive') control.dataset.gfwFullSwipe = 'true';
        control.disabled = !!row.disabled;
        buttons.append(control);
      }
      menu.append(buttons); content.append(menu);
    }
    item.append(content);
    return item;
  };
  const renderGrid = (screen, list) => {
    const items = Array.isArray(list.rows) ? list.rows : [];
    if (!items.length) {
      const empty = element('div', '', { class: 'gfm-empty', role: 'status' });
      empty.append(element('h2'), element('p', list.empty || 'No items.'));
      return empty;
    }
    const columns = components.gridColumns(list.grid);
    const label = list.header || screen.title || 'Grid';
    const section = element('section', '', { class: 'gfm-list-section gfw-grid-section', 'aria-label': label });
    if (list.header) section.append(element('h2', list.header, { class: 'gfm-section-heading' }));
    const grid = element('div', '', { class: 'gfw-grid', role: 'grid', 'data-gfw-grid': '',
      'data-gfw-grid-columns': String(columns), style: '--gfw-grid-columns: ' + columns, 'aria-label': label });
    const rowGroup = element('div', '', { class: 'gfw-grid-row', role: 'row' });
    const selectedSet = new Set(list.selection?.selected || []);
    for (const row of items) {
      const tileAttrs = { class: 'gfw-grid-tile gfw-row', role: 'gridcell', 'data-gfw-row': row.id, 'data-gfw-grid-tile': row.id };
      if (row.disabled) {
        tileAttrs['data-gfw-disabled'] = 'true';
        tileAttrs['aria-disabled'] = 'true';
      }
      if (list.selection) tileAttrs['aria-selected'] = String(!row.disabled && selectedSet.has(row.id));
      const tile = element('div', '', tileAttrs);
      if (list.selection) {
        const input = element('input', '', { type: 'checkbox', 'data-gfw-select': row.id, 'aria-label': 'Select ' + row.title,
          form: 'gfw-form', name: '_gfw_selection', value: row.id });
        input.disabled = !!row.disabled;
        input.checked = !row.disabled && selectedSet.has(row.id);
        tile.append(input);
      }
      const navigable = !row.disabled && !!row.destination;
      const cardAttrs = { class: 'gfw-grid-card' };
      if (navigable) { cardAttrs.href = row.destination; cardAttrs['data-gfw-grid-link'] = row.id; }
      else if (row.disabled) cardAttrs['aria-disabled'] = 'true';
      else cardAttrs.tabindex = '0';
      const card = element(navigable ? 'a' : 'div', '', cardAttrs);
      if (row.icon) {
        const media = element('div', '', { class: 'gfw-grid-media' });
        media.append(components.fileIcon(document, row.icon));
        card.append(media);
      }
      const copy = element('div', '', { class: 'gfw-grid-copy' });
      const titleLine = element('h3', '', { class: 'gfw-grid-title' });
      for (const part of components.matchedParts(row.title, row.titleMatches || [])) titleLine.append(element(part.matched ? 'mark' : 'span', part.text));
      copy.append(titleLine);
      if (row.subtitle) {
        const subtitleLine = element('p', '', { class: 'gfw-grid-subtitle' });
        for (const part of components.matchedParts(row.subtitle, row.subtitleMatches || [])) subtitleLine.append(element(part.matched ? 'mark' : 'span', part.text));
        copy.append(subtitleLine);
      }
      if (row.metadata) copy.append(element('span', row.metadata, { class: 'gfw-grid-badge gfw-row-metadata' }));
      card.append(copy);
      tile.append(card);
      rowGroup.append(tile);
    }
    grid.append(rowGroup);
    section.append(grid);
    return section;
  };
  const rows = screen => {
    const list = screen.list;
    const body = element('div', '', { 'data-gfw-collection-content': '' });
    if (list.grid) {
      body.append(renderGrid(screen, list));
    } else if (Array.isArray(list.sections) && list.sections.length) {
      const nonEmpty = list.sections.filter(section => Array.isArray(section?.rows) && section.rows.length > 0);
      if (!nonEmpty.length) {
        const empty = element('div', '', { class: 'gfm-empty', role: 'status' });
        empty.append(element('h2'), element('p', list.empty || 'No items.'));
        body.append(empty);
      } else {
        if (list.header) body.append(element('h2', list.header, { class: 'gfm-section-heading gfw-list-title' }));
        for (const section of nonEmpty) {
          const group = element('section', '', { class: 'gfm-list-section gfw-list-section', 'data-gfw-section': section.id, 'aria-label': section.header });
          group.append(element('h3', section.header, { class: 'gfm-section-heading gfw-section-heading', role: 'heading', 'aria-level': '3' }));
          const items = element('ul', '', { class: 'gfm-list' });
          for (const row of section.rows) items.append(renderListRow(screen, list, row));
          group.append(items);
          body.append(group);
        }
      }
    } else if (!list.rows?.length) {
      const empty = element('div', '', { class: 'gfm-empty', role: 'status' });
      empty.append(element('h2'), element('p', list.empty || 'No items.'));
      body.append(empty);
    } else {
      const section = element('section', '', { class: 'gfm-list-section', 'aria-label': list.header || 'Items' });
      section.append(element('h2', list.header || '', { class: 'gfm-section-heading' }));
      const items = element('ul', '', { class: 'gfm-list' });
      for (const row of list.rows) items.append(renderListRow(screen, list, row));
      section.append(items); body.append(section);
    }
    if (list.paging?.next) {
      const destination = new URL(screen.route, location.href);
      destination.searchParams.set(list.paging.key, list.paging.next);
      body.append(element('a', list.paging.label || 'Load more', { class: 'gfw-load-more', 'data-gfw-load-more': '', href: destination.pathname + destination.search }));
    }
    if (list.footer) body.append(element('p', list.footer, { class: 'gfm-footer' }));
    return body;
  };
  const table = (screen, order, selected) => {
    const def = screen.table;
    const container = element('div', '', { class: 'gfw-table-scroll', 'data-gfw-table-content': '' });
    if (!def) return container;
    const activeOrder = components.reconcileTableOrder(def, order);
    const activeSelected = new Set(components.reconcileTableSelection(def, selected));
    const orderedRows = components.sortTableRows(def, activeOrder);
    const tbl = element('table', '', { class: 'gfw-table', 'data-gfw-table': '' });
    const thead = element('thead');
    const headerRow = element('tr');
    if (def.selection) {
      const th = element('th', '', { scope: 'col', class: 'gfw-table-select-col' });
      th.append(element('span', 'Select', { class: 'gfm-sr' }));
      headerRow.append(th);
    }
    for (const column of def.columns || []) {
      const thAttrs = { scope: 'col', 'data-gfw-table-col': column.id };
      if (column.sort === 'text' || column.sort === 'integer') {
        let ariaSort = 'none';
        let sortLabel = column.label;
        let indicator = '';
        if (activeOrder.column === column.id) {
          ariaSort = activeOrder.descending ? 'descending' : 'ascending';
          sortLabel = column.label + (activeOrder.descending ? ', sorted descending' : ', sorted ascending');
          indicator = activeOrder.descending ? ' ↓' : ' ↑';
        }
        thAttrs['aria-sort'] = ariaSort;
        const th = element('th', '', thAttrs);
        const button = element('button', column.label, { type: 'button', class: 'gfw-table-sort', 'data-gfw-table-sort': column.id, 'aria-label': sortLabel });
        if (indicator) button.append(element('span', indicator, { class: 'gfw-table-sort-indicator', 'aria-hidden': 'true' }));
        th.append(button);
        headerRow.append(th);
      } else {
        headerRow.append(element('th', column.label, thAttrs));
      }
    }
    thead.append(headerRow);
    const tbody = element('tbody');
    for (const row of orderedRows) {
      const isSelected = !row.disabled && activeSelected.has(row.id);
      const rowAttrs = { class: 'gfw-table-row', 'data-gfw-table-row': row.id };
      if (row.disabled) {
        rowAttrs['data-gfw-disabled'] = 'true';
        rowAttrs['aria-disabled'] = 'true';
      } else {
        rowAttrs.tabindex = '0';
        rowAttrs['aria-selected'] = String(isSelected);
      }
      const tr = element('tr', '', rowAttrs);
      if (def.selection) {
        const td = element('td', '', { class: 'gfw-table-select-cell' });
        const rowLabel = (Array.isArray(row.cells) && row.cells[0]) ? row.cells[0] : row.id;
        const radio = element('input', '', { type: 'radio', class: 'gfw-table-radio', 'data-gfw-table-select': row.id,
          form: 'gfw-form', name: '_gfw_selection', value: row.id, 'aria-label': 'Select ' + rowLabel });
        radio.disabled = !!row.disabled;
        radio.checked = isSelected;
        td.append(radio);
        tr.append(td);
      }
      const cells = Array.isArray(row.cells) ? row.cells : [];
      for (let i = 0; i < cells.length; i++) {
        const td = element('td');
        if (i === 0 && !row.disabled && row.destination) {
          td.append(element('a', cells[i], { class: 'gfw-table-link', href: row.destination, 'data-gfw-table-open': row.id }));
        } else {
          td.textContent = cells[i];
        }
        tr.append(td);
      }
      tbody.append(tr);
    }
    tbl.append(thead, tbody);
    container.append(tbl);
    if (!orderedRows.length) {
      const empty = element('div', '', { class: 'gfm-empty gfw-table-empty', 'data-gfw-table-empty': '', role: 'status' });
      empty.append(element('p', def.empty || 'No rows.'));
      container.append(empty);
    }
    return container;
  };
  const create = ({ root, version, ready, allowed, identity, watch, refresh }) => {
    let generation = 0;
    let controller;
    let timer;
    let retired = false;
    let cancelled = false;
    let failure = false;
    let loading = false;
    let recoveryAttempted = false;
    let transientAttempts = 0;
    let token = version || '';
    const panel = root.querySelector('[data-gfw-live-controls]') || element('div', '', { 'data-gfw-live-controls': '', role: 'group', 'aria-label': 'Collection loading' });
    let message = panel.querySelector('[data-gfw-live-status]');
    let retry = panel.querySelector('[data-gfw-live-retry]');
    let cancel = panel.querySelector('[data-gfw-live-cancel]');
    if (!message) {
      message = element('p', '', { 'data-gfw-live-status': '', role: 'status', 'aria-live': 'polite' });
      retry = element('button', 'Retry read', { type: 'button', 'data-gfw-live-retry': '' });
      cancel = element('button', 'Cancel read', { type: 'button', 'data-gfw-live-cancel': '' });
      panel.append(message, retry, cancel);
      root.querySelector('[data-gfw-list]')?.append(panel);
    }
    const show = (state, text = '') => {
      root.dataset.gfwLiveState = state;
      message.textContent = text;
      message.setAttribute('aria-live', state === 'error' ? 'assertive' : 'polite');
      retry.hidden = !['error', 'cancelled'].includes(state);
      cancel.hidden = !['watching', 'loading'].includes(state);
      cancel.textContent = state === 'watching' ? 'Pause' : 'Cancel';
      panel.hidden = state === 'idle';
      root.querySelector('[data-gfw-list]')?.setAttribute('aria-busy', String(state === 'loading'));
    };
    const abort = () => {
      generation++;
      clearTimeout(timer);
      controller?.abort();
      controller = null;
    };
    const visible = () => {
      if (retired || document.hidden || !root.isConnected || root.hidden || root.closest('[hidden], [inert], [aria-hidden="true"]') || !allowed()) return false;
      if (typeof root.getClientRects === 'function' && !root.getClientRects().length) return false;
      const style = window.getComputedStyle?.(root);
      return !style || style.display !== 'none' && !['hidden', 'collapse'].includes(style.visibility);
    };
    const schedule = (delay = 50) => {
      clearTimeout(timer);
      if (retired || cancelled || failure || document.hidden || !root.isConnected || !token) return;
      timer = setTimeout(() => void poll(), delay);
    };
    const read = async (options = {}) => {
      if (!visible()) return false;
      if (!options.recover) { recoveryAttempted = false; transientAttempts = 0; }
      abort();
      cancelled = failure = false;
      loading = true;
      const epoch = generation;
      const before = identity();
      const active = controller = new AbortController();
      show('loading', 'Loading the current collection…');
      let next;
      try {
        next = await refresh(active.signal, options);
        if (retired || epoch !== generation || active.signal.aborted || !visible() || before !== identity()) {
          next?.dispose?.();
          return false;
        }
        if (typeof next === 'function') token = next() || token;
        else token = next || token;
        show('idle');
        return true;
      } catch (error) {
        next?.dispose?.();
        if (epoch === generation && !retired && !active.signal.aborted) {
          failure = true;
          show('error', error.message || 'Collection read failed. Retry reads only; no action will be repeated.');
        }
        return false;
      } finally {
        if (epoch === generation) {
          loading = false; controller = null;
          if (!failure && !cancelled && !retired && root.dataset.gfwLiveState === 'loading') show('idle');
          schedule();
        }
      }
    };
    const poll = async () => {
      if (!visible()) { schedule(250); return; }
      if (controller || loading) return;
      let delay = 50;
      const epoch = generation;
      const before = identity();
      const active = controller = new AbortController();
      const timeout = setTimeout(() => active.abort(), 11000);
      show('watching', 'Live updates');
      try {
        const reply = await watch(token, active.signal);
        if (retired || epoch !== generation || active.signal.aborted || !visible() || before !== identity()) return;
        if (reply.error) {
          if (['pending', 'cancelled'].includes(reply.error.code) && transientAttempts++ < 3) {
            delay = 150;
            show('idle');
            return;
          }
          if (['stale', 'expired'].includes(reply.error.code) && !recoveryAttempted) {
            recoveryAttempted = true;
            clearTimeout(timeout); controller = null;
            await read({ recover: true });
            return;
          }
          throw new Error(reply.error.message);
        }
        recoveryAttempted = false;
        transientAttempts = 0;
        if (reply.changed) { clearTimeout(timeout); controller = null; await read({ live: true }); }
        else { token = reply.dataVersion || token; show('idle'); }
      } catch (error) {
        if (!retired && epoch === generation && visible()) {
          failure = true;
          show('error', error.message || 'Live updates are unavailable. Retry the read; no action will be repeated.');
        }
      } finally {
        clearTimeout(timeout);
        if (epoch === generation) { controller = null; schedule(delay); }
      }
    };
    const cancelRead = () => {
      abort(); loading = false; cancelled = true;
      show('cancelled', 'Collection read cancelled. The current items are unchanged.');
    };
    const visibility = () => {
      abort(); loading = false;
      if (!cancelled && !failure) { recoveryAttempted = false; transientAttempts = 0; show('idle'); if (!document.hidden) schedule(); }
    };
    const retryRead = () => void read({ retry: true });
    retry.addEventListener('click', retryRead);
    cancel.addEventListener('click', cancelRead);
    document.addEventListener('visibilitychange', visibility);
    const observer = new MutationObserver(() => {
      if (retired) return;
      if (!visible()) {
        if (controller) { abort(); loading = false; if (!cancelled && !failure) show('idle'); }
        schedule(250);
      } else if (!controller) schedule();
    });
    observer.observe(document.documentElement, { attributes: true, subtree: true, attributeFilter: ['hidden', 'inert', 'aria-hidden'] });
    show('idle');
    void Promise.resolve(ready).then(() => schedule()).catch(() => {});
    return {
      refresh: read,
      suspend() { abort(); loading = false; if (!cancelled && !failure) { recoveryAttempted = false; show('idle'); } },
      resume() { if (!cancelled && !failure) { recoveryAttempted = false; transientAttempts = 0; } schedule(); },
      close() {
        retired = true; abort();
        observer.disconnect?.();
        retry.removeEventListener?.('click', retryRead); cancel.removeEventListener?.('click', cancelRead);
        document.removeEventListener?.('visibilitychange', visibility);
      },
      get loading() { return loading; },
    };
  };
  window.__gofastr_live = { create, rows, table };
  if (window.__gofastr) (window.__gofastr.loadedModules ||= {})['gfm-webview-live'] = true;
})();
