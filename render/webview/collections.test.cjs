const assert = require('node:assert/strict');
const { test } = require('node:test');
const components = require('./components.js');
const { harness, connected, flush, plain } = require('./test-dom.cjs');

const sampleTable = () => ({
  columns: [
    { id: 'name', label: 'Name', sort: 'text' },
    { id: 'count', label: 'Count', sort: 'integer' },
    { id: 'unit', label: 'Unit' },
  ],
  rows: [
    { id: 'first', cells: ['box', '10', 'pieces'], destination: '/items/first' },
    { id: 'second', cells: ['Tape', '-1', 'rolls'], destination: '/items/second' },
    { id: 'third', cells: ['box', '02', 'pieces'], destination: '/items/third' },
    { id: 'fourth', cells: ['tape', '2', 'rolls'], destination: '/items/fourth', disabled: true },
  ],
  empty: 'No stock items.',
  selection: { key: 'stock' },
});

test('webview hello advertises table/v1, grid/v1, sectioned-list/v1, and list-reorder/v1 as available', async () => {
  const fixture = await connected(async () => ({}));
  const hello = fixture.commands.find(command => command.kind === 'hello');
  assert.equal(hello.hello.capabilities['table/v1'], 'available');
  assert.equal(hello.hello.capabilities['grid/v1'], 'available');
  assert.equal(hello.hello.capabilities['sectioned-list/v1'], 'available');
  assert.equal(hello.hello.capabilities['list-reorder/v1'], 'available');
  fixture.depart();
});

test('a pre-collections peer opens ordinary screens while retaining its capability checks', async () => {
  const collectionNames = ['table/v1', 'grid/v1', 'sectioned-list/v1', 'list-reorder/v1'];
  let negotiated;
  const fixture = await connected(async command => {
    if (command.kind === 'open' && command.route === '/requires-grid' && !negotiated['grid/v1']) {
      return { error: { code: 'unsupported', message: 'This screen requires grid/v1.' } };
    }
    return {};
  }, {
    beforeRuntime({ window }) {
      const transport = window.__gofastr_transport;
      window.__gofastr_transport = async (path, options) => {
        const command = JSON.parse(options.body);
        const result = await transport(path, options);
        if (command.kind !== 'hello') return result;
        const unsupported = collectionNames.find(name => command.hello.capabilities[name]);
        if (unsupported) {
          return { ok: true, json: async () => ({ version: 1, error: {
            code: 'protocol', message: 'nativeui: invalid capability "' + unsupported + '"',
          } }) };
        }
        negotiated = command.hello.capabilities;
        return result;
      };
    },
  });
  const attempts = fixture.commands.filter(command => command.kind === 'hello');
  assert.equal(attempts.length, 2);
  const legacyCapabilities = { ...attempts[0].hello.capabilities };
  for (const name of collectionNames) delete legacyCapabilities[name];
  assert.deepEqual(negotiated, legacyCapabilities);
  assert.equal(fixture.root.dataset.gfwInstance, 'instance-1');

  fixture.root.dataset.gfwConfig = JSON.stringify({ route: '/requires-grid' });
  fixture.mutate();
  await flush();
  assert.equal(fixture.root.dataset.gfwInstance, undefined);
  assert.match(fixture.status.textContent, /requires grid\/v1/);
  assert.equal(fixture.commands.filter(command => command.kind === 'hello').length, 2);
  fixture.depart();
});

test('table sorting matches Go UTF-8 text and signed int64 numeric rules with stable source-order tie-breaks in both directions', () => {
  const table = sampleTable();
  const ids = order => components.sortTableRows(table, order).map(row => row.id);
  assert.deepEqual(ids({ column: '', descending: false }), ['first', 'second', 'third', 'fourth']);
  assert.deepEqual(ids({ column: 'count', descending: false }), ['second', 'third', 'fourth', 'first']);
  assert.deepEqual(ids({ column: 'count', descending: true }), ['first', 'third', 'fourth', 'second']);
  assert.deepEqual(ids({ column: 'name', descending: false }), ['second', 'first', 'third', 'fourth']);
  assert.deepEqual(ids({ column: 'name', descending: true }), ['fourth', 'first', 'third', 'second']);
  assert.equal(components.nextTableOrder(table, { column: '', descending: false }, 'unit'), null);
  assert.equal(components.nextTableOrder(table, { column: '', descending: false }, 'missing'), null);
  assert.deepEqual(components.nextTableOrder(table, { column: '', descending: false }, 'count'), { column: 'count', descending: false });
  assert.deepEqual(components.nextTableOrder(table, { column: 'count', descending: false }, 'count'), { column: 'count', descending: true });
  assert.deepEqual(components.nextTableOrder(table, { column: 'count', descending: true }, 'count'), { column: 'count', descending: false });

  // Full 64-bit signed integer precision beyond JS Number.MAX_SAFE_INTEGER.
  const int64Table = {
    columns: [{ id: 'n', label: 'N', sort: 'integer' }],
    rows: [
      { id: 'max', cells: ['9223372036854775807'] },
      { id: 'min', cells: ['-9223372036854775808'] },
      { id: 'maxMinus1', cells: ['9223372036854775806'] },
      { id: 'minPlus1', cells: ['-9223372036854775807'] },
    ],
  };
  assert.deepEqual(components.sortTableRows(int64Table, { column: 'n', descending: false }).map(r => r.id), ['min', 'minPlus1', 'maxMinus1', 'max']);
  assert.deepEqual(components.sortTableRows(int64Table, { column: 'n', descending: true }).map(r => r.id), ['max', 'maxMinus1', 'minPlus1', 'min']);

  // UTF-8 byte order differs from UTF-16 code unit order for U+E000 vs U+1F600 (emoji).
  // In UTF-8: U+E000 is EE 80 80, U+1F600 is F0 9F 98 80 => U+E000 < U+1F600.
  // In UTF-16: U+1F600 starts with D83D < E000 (wrong if using JS string <).
  const utf8Table = {
    columns: [{ id: 's', label: 'S', sort: 'text' }],
    rows: [{ id: 'emoji', cells: ['😀'] }, { id: 'pua', cells: ['\uE000'] }],
  };
  assert.deepEqual(components.sortTableRows(utf8Table, { column: 's', descending: false }).map(r => r.id), ['pua', 'emoji']);
});

test('table DOM cycles aria-sort, refuses non-sortable columns and disabled rows, submits selection, activates via Enter, and preserves state on same-route refresh while resetting on route change', async () => {
  let refreshes = 0;
  const routes = [{ path: '/items', actions: ['show'] }, { path: '/items/{id}', actions: [] }, { path: '/other', actions: [] }];
  const fixture = await connected(async command => {
    if (command.kind === 'leave') return { editor: { canLeave: true } };
    if (command.kind === 'action') return { response: {} };
    if (command.kind === 'complete') return { response: { announcement: 'Refreshed' } };
    if (command.kind === 'open') {
      refreshes++;
      const updated = sampleTable();
      updated.rows[0].cells[1] = '20';
      return { instance: 'table-refreshed-' + refreshes, screen: { route: '/items', table: updated } };
    }
    return {};
  }, { table: sampleTable(), config: { route: '/items', routes }, openScreen: { route: '/items' } });

  const rowIds = () => fixture.root.querySelectorAll('[data-gfw-table-row]').map(tr => tr.dataset.gfwTableRow);
  const colHeader = id => fixture.root.querySelector(`[data-gfw-table-col="${id}"]`);

  assert.deepEqual(rowIds(), ['first', 'second', 'third', 'fourth']);
  assert.equal(colHeader('name').getAttribute('aria-sort'), 'none');
  assert.equal(colHeader('count').getAttribute('aria-sort'), 'none');
  assert.equal(colHeader('unit').getAttribute('aria-sort'), null);
  assert.equal(fixture.root.querySelector('[data-gfw-table-sort="unit"]'), null);

  // Cycle count sort: none -> ascending -> descending -> ascending.
  fixture.root.querySelector('[data-gfw-table-sort="count"]').click();
  assert.equal(colHeader('count').getAttribute('aria-sort'), 'ascending');
  assert.equal(colHeader('name').getAttribute('aria-sort'), 'none');
  assert.deepEqual(rowIds(), ['second', 'third', 'fourth', 'first']);

  fixture.root.querySelector('[data-gfw-table-sort="count"]').click();
  assert.equal(colHeader('count').getAttribute('aria-sort'), 'descending');
  assert.deepEqual(rowIds(), ['first', 'third', 'fourth', 'second']);

  // Select enabled row "third", verify form input and aria-selected.
  fixture.root.querySelector('[data-gfw-table-row="third"]').click();
  assert.equal(fixture.root.querySelector('[data-gfw-table-row="third"]').getAttribute('aria-selected'), 'true');
  assert.equal(fixture.form.querySelector('[data-gfw-field="stock"]').value, '["third"]');

  // Disabled row "fourth" refuses selection and Enter activation.
  const disabledRow = fixture.root.querySelector('[data-gfw-table-row="fourth"]');
  assert.equal(disabledRow.getAttribute('aria-disabled'), 'true');
  assert.equal(disabledRow.querySelector('a'), null);
  disabledRow.click();
  fixture.document.dispatchEvent({ type: 'keydown', target: disabledRow, key: 'Enter' });
  await flush();
  assert.equal(fixture.form.querySelector('[data-gfw-field="stock"]').value, '["third"]');
  assert.equal(fixture.navigations.length, 0);

  // Action submission sends single-row selection under Selection.Key and refreshes same route preserving sort + selection.
  await fixture.launch();
  await flush();
  const actionCmd = fixture.commands.find(command => command.kind === 'action');
  assert.equal(actionCmd.values.stock, '["third"]');
  assert.equal(colHeader('count').getAttribute('aria-sort'), 'descending');
  assert.deepEqual(rowIds(), ['first', 'third', 'fourth', 'second']);
  assert.equal(fixture.root.querySelector('[data-gfw-table-row="third"]').getAttribute('aria-selected'), 'true');

  // Press Enter on navigable non-disabled row "third" navigates to its destination.
  const thirdRow = fixture.root.querySelector('[data-gfw-table-row="third"]');
  fixture.document.dispatchEvent({ type: 'keydown', target: thirdRow, key: 'Enter' });
  await flush();
  assert.deepEqual(plain(fixture.navigations.at(-1)), ['/items/third', {}]);

  // Route change resets local table sort and selection when returning to /items.
  fixture.root.dataset.gfwConfig = JSON.stringify({ root: '/items', route: '/other', routes });
  fixture.mutate();
  await flush();
  fixture.root.dataset.gfwConfig = JSON.stringify({ root: '/items', route: '/items', routes, table: sampleTable() });
  fixture.mutate();
  await flush();
  assert.equal(colHeader('count').getAttribute('aria-sort'), 'none');
  assert.deepEqual(rowIds(), ['first', 'second', 'third', 'fourth']);
  assert.equal(fixture.form.querySelector('[data-gfw-field="stock"]').value, '[]');
  fixture.depart();
});

test('only the latest action can replace a table with an asynchronous refresh', async () => {
  const opens = [];
  const fixture = await connected(async command => {
    if (command.kind === 'action' || command.kind === 'complete') return { response: {} };
    if (command.kind === 'open') return new Promise(resolve => opens.push(resolve));
    return {};
  }, { table: sampleTable(), openScreen: { route: '/items' } });
  const tableReply = (generation, count) => {
    const table = sampleTable();
    table.rows[0].cells[1] = count;
    return { instance: 'table-' + generation, screen: { route: '/items', table } };
  };

  await fixture.launch();
  await fixture.launch();
  assert.equal(opens.length, 2);
  opens[1](tableReply(2, '20'));
  await flush();
  opens[0](tableReply(1, '11'));
  await flush();
  assert.equal(fixture.root.dataset.gfwInstance, 'table-2');
  assert.equal(JSON.parse(fixture.root.dataset.gfwConfig).table.rows[0].cells[1], '20');
  assert.deepEqual(fixture.commands.filter(command => command.kind === 'close').map(command => command.instance), ['instance-1', 'table-1']);

  await fixture.launch();
  await fixture.launch();
  assert.equal(opens.length, 4);
  opens[2](tableReply(3, '30'));
  await flush();
  assert.equal(fixture.root.dataset.gfwInstance, 'table-2');
  opens[3](tableReply(4, '40'));
  await flush();
  assert.equal(fixture.root.dataset.gfwInstance, 'table-4');
  fixture.depart();
});

test('table refresh replaces the page when the screen structure changes', async t => {
  const actions = [{ id: 'show', label: 'Show' }];
  for (const [change, screen] of [
    ['content type', { title: 'Stock', text: 'Complete.', actions }],
    ['title', { title: 'Updated stock', table: sampleTable(), actions }],
    ['actions', { title: 'Stock', table: sampleTable(), actions: [] }],
    ['selection field', { title: 'Stock', table: { ...sampleTable(), selection: { key: 'item' } }, actions }],
  ]) {
    await t.test(change, async () => {
      const fixture = await connected(async command => {
        if (command.kind === 'action' || command.kind === 'complete') return { response: {} };
        if (command.kind === 'open') return { instance: 'changed', screen: { route: '/items', ...screen } };
        return {};
      }, { table: sampleTable(), openScreen: { route: '/items', title: 'Stock', actions } });

      await fixture.launch();
      assert.deepEqual(plain(fixture.navigations), [['/items', { replace: true, force: true }]]);
      assert.equal(fixture.root.dataset.gfwInstance, 'instance-1');
      assert.deepEqual(fixture.commands.filter(command => command.kind === 'close').map(command => command.instance), ['changed']);
      fixture.depart();
    });
  }
});

test('grid respects responsive column bounds, SelectionMax, disabled tile refusal, keyboard/click activation, and busy/modal gating', async () => {
  assert.equal(components.gridColumns({ columns: 0 }), 1);
  assert.equal(components.gridColumns({ columns: 4 }), 4);
  assert.equal(components.gridColumns({ columns: 99 }), 6);

  const gridList = {
    header: 'Fruits',
    grid: { columns: 4 },
    selection: { key: 'picked', maximum: 2 },
    rows: [
      { id: 'pears', title: 'Pears <safe>', subtitle: 'Four ripe', metadata: 'Fresh', icon: 'photo', destination: '/items/pears' },
      { id: 'plums', title: 'Plums', subtitle: 'Out of stock', disabled: true, destination: '/items/plums' },
      { id: 'apples', title: 'Apples', subtitle: 'Six left', destination: '/items/apples' },
      { id: 'oranges', title: 'Oranges', subtitle: 'Three left', destination: '/items/oranges' },
    ],
  };
  const routes = [{ path: '/items', actions: ['show'] }, { path: '/items/{id}', actions: [] }];
  const fixture = await connected(async command => {
    if (command.kind === 'leave') return { editor: { canLeave: true } };
    return {};
  }, { list: gridList, config: { route: '/items', routes } });

  const grid = fixture.root.querySelector('[data-gfw-grid]');
  assert.equal(grid.getAttribute('role'), 'grid');
  assert.equal(grid.dataset.gfwGridColumns, '4');
  assert.equal(grid.getAttribute('style'), '--gfw-grid-columns: 4');
  assert.equal(fixture.root.querySelector('[data-gfw-grid-tile="pears"]').getAttribute('role'), 'gridcell');
  assert.equal(fixture.root.querySelector('[data-gfw-grid-tile="pears"]').querySelector('h3').querySelector('span').textContent, 'Pears <safe>');

  // Disabled tile refuses selection and link activation.
  const plumsTile = fixture.root.querySelector('[data-gfw-grid-tile="plums"]');
  assert.equal(plumsTile.getAttribute('aria-disabled'), 'true');
  assert.equal(plumsTile.querySelector('a'), null);
  assert.equal(plumsTile.querySelector('[data-gfw-select]').disabled, true);
  plumsTile.click();
  assert.equal(plumsTile.getAttribute('aria-selected'), 'false');

  // Tile activation when not in selection mode navigates to destination.
  fixture.root.querySelector('[data-gfw-grid-link="pears"]').click();
  await flush();
  assert.deepEqual(plain(fixture.navigations.at(-1)), ['/items/pears', {}]);

  // Multi-select respects SelectionMax=2: selecting pears and apples disables oranges checkbox and blocks third selection.
  const pearsBox = fixture.root.querySelector('[data-gfw-select="pears"]');
  pearsBox.checked = true;
  fixture.document.dispatchEvent({ type: 'change', target: pearsBox });
  const applesBox = fixture.root.querySelector('[data-gfw-select="apples"]');
  applesBox.checked = true;
  fixture.document.dispatchEvent({ type: 'change', target: applesBox });
  assert.equal(fixture.root.querySelector('[data-gfw-grid-tile="pears"]').getAttribute('aria-selected'), 'true');
  assert.equal(fixture.root.querySelector('[data-gfw-grid-tile="apples"]').getAttribute('aria-selected'), 'true');
  assert.equal(fixture.root.querySelector('[data-gfw-select="oranges"]').disabled, true);
  const tiles = grid.querySelectorAll('[data-gfw-grid-tile]');
  tiles.forEach((tile, index) => { tile.getBoundingClientRect = () => ({ top: Math.floor(index / 2) * 100 }); });
  const key = (target, key) => {
    target.focus();
    fixture.document.dispatchEvent({ type: 'keydown', target, key });
  };
  key(pearsBox, 'ArrowRight');
  assert.equal(fixture.document.activeElement, applesBox);
  key(pearsBox, 'ArrowDown');
  assert.equal(fixture.document.activeElement?.dataset.gfwSelect, 'apples');
  key(applesBox, 'ArrowRight');
  assert.equal(fixture.document.activeElement, fixture.root.querySelector('[data-gfw-grid-link="oranges"]'));
  fixture.root.querySelector('[data-gfw-grid-tile="oranges"]').click();
  assert.equal(fixture.root.querySelector('[data-gfw-grid-tile="oranges"]').getAttribute('aria-selected'), 'false');

  // Modal open gates grid selection changes.
  fixture.open();
  fixture.root.querySelector('[data-gfw-grid-tile="pears"]').click();
  assert.equal(fixture.root.querySelector('[data-gfw-grid-tile="pears"]').getAttribute('aria-selected'), 'true');
  fixture.depart();
});

test('sectioned list omits empty sections, preserves declared order, preserves selection across sections and section reorder, and keeps flat list unchanged', async () => {
  const fixture = harness();
  const sectioned = fixture.window.__gofastr_live.rows({
    route: '/lists/sections?q=work',
    list: {
      header: 'Board',
      selection: { key: 'selected', selected: ['b'], maximum: 2 },
      paging: { key: 'page', next: '2', label: 'More' },
      sections: [
        { id: 'todo', header: 'To do <1>', rows: [{ id: 'a', title: 'Task A', destination: '/items/a', trailingActions: [{ id: 'done', label: 'Mark done' }] }] },
        { id: 'empty', header: 'Empty section', rows: [] },
        { id: 'done', header: 'Done', rows: [{ id: 'b', title: 'Task B', destination: '/items/b' }, { id: 'c', title: 'Task C', disabled: true }] },
      ],
    },
  });
  const sections = sectioned.querySelectorAll('[data-gfw-section]');
  assert.deepEqual(sections.map(s => s.dataset.gfwSection), ['todo', 'done']);
  assert.equal(sections[0].querySelector('h3').getAttribute('role'), 'heading');
  assert.equal(sections[0].querySelector('h3').textContent, 'To do <1>');
  assert.equal(sectioned.querySelector('[data-gfw-section="empty"]'), null);
  assert.equal(sectioned.querySelector('[data-gfw-load-more]').getAttribute('href'), '/lists/sections?q=work&page=2');

  // Flat list still renders without data-gfw-section when sections are omitted.
  const flat = fixture.window.__gofastr_live.rows({
    route: '/items',
    list: { header: 'Flat', rows: [{ id: 'x', title: 'Flat item', destination: '/items/x' }] },
  });
  assert.equal(flat.querySelector('[data-gfw-section]'), null);
  assert.equal(flat.querySelector('h2').textContent, 'Flat');

  // Selection across sections is preserved in connected screen and serialized under Selection.Key.
  const liveFixture = await connected(async command => {
    if (command.kind === 'action') return { response: {} };
    if (command.kind === 'complete') return { response: { announcement: 'Applied' } };
    if (command.kind === 'open-collection') {
      return {
        instance: 'reordered-sections',
        screen: {
          route: '/items',
          list: {
            selection: { key: 'selected', maximum: 2 },
            sections: [
              { id: 'done', header: 'Done', rows: [{ id: 'b', title: 'Task B', destination: '/items/b' }, { id: 'c', title: 'Task C', disabled: true }] },
              { id: 'todo', header: 'To do', rows: [{ id: 'a', title: 'Task A', destination: '/items/a' }] },
            ],
          },
        },
      };
    }
    return {};
  }, {
    list: {
      selection: { key: 'selected', selected: ['a', 'b', 'c'], maximum: 2 },
      sections: [
        { id: 'todo', header: 'To do', rows: [{ id: 'a', title: 'Task A', destination: '/items/a' }] },
        { id: 'empty', header: 'Empty', rows: [] },
        { id: 'done', header: 'Done', rows: [{ id: 'b', title: 'Task B', destination: '/items/b' }, { id: 'c', title: 'Task C', disabled: true }] },
      ],
    },
    config: { route: '/items', routes: [{ path: '/items', actions: ['show'] }, { path: '/items/{id}', actions: [] }] },
  });
  await liveFixture.launch();
  await flush();
  const action = liveFixture.commands.find(command => command.kind === 'action');
  assert.equal(action.values.selected, '["a","b"]');
  assert.deepEqual(liveFixture.root.querySelectorAll('[data-gfw-section]').map(s => s.dataset.gfwSection), ['done', 'todo']);
  assert.equal(liveFixture.root.querySelector('[data-gfw-select="a"]').checked, true);
  assert.equal(liveFixture.root.querySelector('[data-gfw-select="b"]').checked, true);
  assert.equal(liveFixture.root.querySelector('[data-gfw-select="c"]').disabled, true);
  liveFixture.depart();
});

test('list reorder submits exact row + moveBefore/moveAfter payloads, disables boundary/disabled-neighbor buttons, gates busy/modal, and restores focus to the moved row', async () => {
  let rows = [
    { id: 'plan', title: 'Plan', destination: '/items/plan' },
    { id: 'pack', title: 'Pack', destination: '/items/pack' },
    { id: 'meet', title: 'Meet', destination: '/items/meet' },
    { id: 'archived', title: 'Archived', disabled: true },
  ];
  const makeList = () => ({ reorderAction: 'move', rows: rows.map(row => ({ ...row })) });
  let resolveAction;
  let blockAction = false;
  const fixture = await connected(async command => {
    if (command.kind === 'action') {
      if (blockAction) return new Promise(resolve => { resolveAction = () => resolve({ response: {} }); });
      const { row, moveBefore, moveAfter } = command.values;
      const from = rows.findIndex(item => item.id === row);
      const to = moveBefore ? from - 1 : from + 1;
      [rows[from], rows[to]] = [rows[to], rows[from]];
      return { response: {} };
    }
    if (command.kind === 'complete') return { response: { announcement: 'Moved' } };
    if (command.kind === 'open-collection') return { instance: 'reordered-' + Date.now(), screen: { route: '/items', list: makeList() } };
    return {};
  }, { list: makeList(), config: { route: '/items', routes: [{ path: '/items', actions: ['move'] }, { path: '/items/{id}', actions: [] }] } });

  const reorderBtn = (rowId, dir) => fixture.root.querySelectorAll('[data-gfw-reorder]').find(b => b.dataset.gfwRowId === rowId && b.dataset.gfwReorder === dir);

  // Boundary and disabled-neighbor checks.
  assert.equal(reorderBtn('plan', 'up').disabled, true);
  assert.equal(reorderBtn('plan', 'down').disabled, false);
  assert.equal(reorderBtn('pack', 'up').disabled, false);
  assert.equal(reorderBtn('pack', 'down').disabled, false);
  assert.equal(reorderBtn('meet', 'up').disabled, false);
  assert.equal(reorderBtn('meet', 'down').disabled, true);
  assert.equal(reorderBtn('archived', 'up'), undefined);
  assert.equal(reorderBtn('archived', 'down'), undefined);

  // Move "pack" up -> submits exact { row: "pack", moveBefore: "plan" } without moveAfter,
  // refreshes order to [pack, plan, meet, archived], and restores focus to "pack"'s enabled Move down button (since Move up is now at top boundary!).
  const packUp = reorderBtn('pack', 'up');
  fixture.document.dispatchEvent({ type: 'submit', target: fixture.form, submitter: packUp });
  await flush();
  const upAction = fixture.commands.filter(c => c.kind === 'action').at(-1);
  assert.equal(upAction.action, 'move');
  assert.deepEqual(upAction.values, { row: 'pack', moveBefore: 'plan' });
  assert.deepEqual(fixture.root.querySelectorAll('[data-gfw-row]').map(r => r.dataset.gfwRow), ['pack', 'plan', 'meet', 'archived']);
  assert.equal(fixture.document.activeElement.dataset.gfwRowId, 'pack');
  assert.equal(fixture.document.activeElement.dataset.gfwReorder, 'down');

  // Move "pack" down -> submits exact { row: "pack", moveAfter: "plan" } without moveBefore,
  // restores focus to "pack"'s Move down button (still enabled because "meet" is below it!).
  const packDown = reorderBtn('pack', 'down');
  fixture.document.dispatchEvent({ type: 'submit', target: fixture.form, submitter: packDown });
  await flush();
  const downAction = fixture.commands.filter(c => c.kind === 'action').at(-1);
  assert.deepEqual(downAction.values, { row: 'pack', moveAfter: 'plan' });
  assert.equal(fixture.document.activeElement.dataset.gfwRowId, 'pack');
  assert.equal(fixture.document.activeElement.dataset.gfwReorder, 'down');

  // Modal open refuses reorder submission.
  const countBefore = fixture.commands.filter(c => c.kind === 'action').length;
  fixture.open();
  fixture.document.dispatchEvent({ type: 'submit', target: fixture.form, submitter: reorderBtn('pack', 'up') });
  await flush();
  assert.equal(fixture.commands.filter(c => c.kind === 'action').length, countBefore);
  fixture.window.__gofastr_services.close(fixture.root, false);

  // Busy state disables reorder buttons and blocks concurrent submission.
  blockAction = true;
  fixture.document.dispatchEvent({ type: 'submit', target: fixture.form, submitter: reorderBtn('pack', 'up') });
  await flush();
  assert.equal(reorderBtn('pack', 'down').disabled, true);
  fixture.document.dispatchEvent({ type: 'submit', target: fixture.form, submitter: reorderBtn('plan', 'down') });
  await flush();
  assert.equal(fixture.commands.filter(c => c.kind === 'action').length, countBefore + 1);
  resolveAction();
  await flush();
  fixture.depart();
});
