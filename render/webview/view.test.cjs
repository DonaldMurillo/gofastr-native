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
