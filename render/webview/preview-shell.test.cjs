// The preview shell (cmd/gofastr-native/internal/previewhost/preview/shell.js) runs here against
// a small stand-in for its page: a phone frame taller or wider than the
// window is drawn smaller, so the bottom of the app is on screen.
const assert = require('node:assert/strict');
const { test } = require('node:test');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const { runInNewContext } = require('node:vm');

const shell = readFileSync(join(__dirname, '..', '..', 'cmd', 'gofastr-native', 'internal', 'previewhost', 'preview', 'shell.js'), 'utf8');

const open = (stageWidth, stageHeight, frame = 'iphone') => {
  const listeners = {};
  const element = (extra = {}) => ({
    dataset: {}, style: { setProperty() {} }, classList: { toggle() {} }, hidden: false, textContent: '', value: '',
    addEventListener() {}, ...extra,
  });
  const stage = element({ clientWidth: stageWidth, clientHeight: stageHeight });
  const config = {
    build: 1, frame, start: '/', events: '/__gofastr/events', bridge: '/__gofastr/bridge', status: { state: 'ready', build: 1 },
    frames: [
      { id: 'iphone', label: 'iPhone', width: 393, height: 852, safeTop: 59, safeBottom: 34 },
      { id: 'pixel', label: 'Pixel', width: 412, height: 915, safeTop: 24, safeBottom: 24 },
      { id: 'responsive', label: 'Responsive' },
    ],
  };
  const elements = {
    'gofastr-preview-config': element({ textContent: JSON.stringify(config) }),
    app: element({ contentDocument: null, contentWindow: null }),
    device: element({ parentElement: stage }),
    frame: element({ value: frame }),
    appearance: element({ value: 'system' }),
    'safe-top': element({ value: '59' }),
    'safe-bottom': element({ value: '34' }),
    status: element(), error: element(), 'error-text': element(), reload: element(),
  };
  const window = { addEventListener: (type, listener) => { (listeners[type] ||= []).push(listener); } };
  runInNewContext(shell, {
    window, document: { getElementById: (id) => elements[id] }, location: { origin: 'http://127.0.0.1:1' },
    sessionStorage: { getItem: () => null, setItem() {} }, EventSource: class { addEventListener() {} },
    MessageChannel: class {}, URL, fetch: async () => ({}),
  });
  return { device: elements.device, stage, select: elements.frame, resize: () => (listeners.resize || []).forEach((listener) => listener()) };
};

test('the preview draws a phone frame smaller when the window is shorter or narrower than it', () => {
  // 852 + 24 px of bezel in a 640 px stage with 48 px of room around it.
  const short = open(1280, 640);
  const scale = (640 - 48) / 876;
  assert.equal(short.device.dataset.scale, scale.toFixed(3));
  assert.equal(short.device.style.transform, `scale(${scale.toFixed(4)})`);
  assert.equal(short.device.style.width, '417px', 'the page inside keeps the frame\'s width');
  assert.equal(short.device.style.height, '876px');
  // The frame keeps its layout box; the unused part below it is taken back.
  assert.equal(short.device.style.marginBottom, `${(-(1 - scale) * 876).toFixed(1)}px`);
  assert.ok(876 * scale + 48 <= 640, 'the scaled frame fits the window');

  // A taller window shows it at full size again.
  short.stage.clientHeight = 1200;
  short.resize();
  assert.equal(short.device.dataset.scale, '1.000');
  assert.equal(short.device.style.transform, '');
  assert.equal(short.device.style.marginBottom, '');

  // A narrow window limits the scale too, and a very small one stops at 40%.
  const narrow = open(300, 2000);
  assert.equal(narrow.device.dataset.scale, ((300 - 48) / 417).toFixed(3));
  assert.equal(open(100, 100).device.dataset.scale, '0.400');
});

test('the full-window preview frame is never scaled', () => {
  const responsive = open(800, 300, 'responsive');
  assert.equal(responsive.device.dataset.scale, undefined);
  assert.equal(responsive.device.style.transform, '');
  assert.equal(responsive.device.style.marginBottom, '');
});
