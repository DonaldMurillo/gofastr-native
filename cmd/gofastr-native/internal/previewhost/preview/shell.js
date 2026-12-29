// gofastr-native preview shell: a device frame around the app, which loads
// in a same-origin iframe. It relays the page's bridge messages to the
// preview server, applies the chosen appearance, and reloads the app when
// a rebuild finishes. Build errors are shown with textContent only.
(() => {
  'use strict';
  const config = JSON.parse(document.getElementById('gofastr-preview-config').textContent);
  const frame = document.getElementById('app');
  const device = document.getElementById('device');
  const frameSelect = document.getElementById('frame');
  const appearanceSelect = document.getElementById('appearance');
  const safeTop = document.getElementById('safe-top');
  const safeBottom = document.getElementById('safe-bottom');
  const status = document.getElementById('status');
  const errorBox = document.getElementById('error');
  const errorText = document.getElementById('error-text');
  const HELLO = 'gofastr-mobile-bridge';
  let loadedBuild = config.build;

  const frames = new Map(config.frames.map((f) => [f.id, f]));
  const store = (key, value) => { try { sessionStorage.setItem('gofastr-preview-' + key, value); } catch (_) {} };
  const stored = (key) => { try { return sessionStorage.getItem('gofastr-preview-' + key); } catch (_) { return null; } };

  // ---- device frame ------------------------------------------------------
  const applyFrame = (keepInsets) => {
    const f = frames.get(frameSelect.value) || frames.get(config.frame);
    device.dataset.frame = f.id;
    device.classList.toggle('responsive', !f.width);
    device.style.width = f.width ? (f.width + 24) + 'px' : '';
    device.style.height = f.height ? (f.height + 24) + 'px' : '';
    if (!keepInsets) {
      safeTop.value = f.safeTop;
      safeBottom.value = f.safeBottom;
    }
    applyInsets();
    store('frame', f.id);
    fitDevice();
  };
  // A phone frame taller or wider than the window is drawn smaller, so the
  // bottom of the app (tab bar, composer, menus) is on screen. The page
  // inside keeps the frame's real size in CSS pixels.
  const stage = device.parentElement;
  const fitDevice = () => {
    const f = frames.get(device.dataset.frame);
    if (!f || !f.width || !f.height) {
      device.style.transform = '';
      device.style.marginBottom = '';
      delete device.dataset.scale;
      return;
    }
    const width = f.width + 24;
    const height = f.height + 24;
    const room = 48;
    const scale = Math.max(0.4, Math.min(1, (stage.clientHeight - room) / height, (stage.clientWidth - room) / width));
    device.dataset.scale = scale.toFixed(3);
    device.style.transform = scale < 1 ? 'scale(' + scale.toFixed(4) + ')' : '';
    // The frame keeps its full layout box; take the unused part back.
    device.style.marginBottom = scale < 1 ? (-(1 - scale) * height).toFixed(1) + 'px' : '';
  };
  window.addEventListener('resize', fitDevice);
  const clamp = (input) => Math.max(0, Math.min(200, Number(input.value) || 0));
  const applyInsets = () => {
    device.style.setProperty('--safe-top', clamp(safeTop) + 'px');
    device.style.setProperty('--safe-bottom', clamp(safeBottom) + 'px');
  };

  // ---- appearance --------------------------------------------------------
  // The app's theme follows :root[data-color-scheme], and its media queries
  // follow the iframe's color-scheme where the browser supports that.
  const applyAppearance = () => {
    const value = appearanceSelect.value;
    frame.style.colorScheme = value === 'system' ? '' : value;
    const doc = frame.contentDocument;
    if (doc && doc.documentElement) {
      if (value === 'system') delete doc.documentElement.dataset.colorScheme;
      else doc.documentElement.dataset.colorScheme = value;
    }
    store('appearance', value);
  };

  // ---- bridge relay --------------------------------------------------------
  // The page's bridge.js waits for a MessagePort, as in the Android shell.
  // Each document gets a new channel; replies keep the request's id.
  // Navigating replies from native POST forms are staged on the preview
  // server and loaded into the iframe so the new document replaces the page
  // and reconnects the bridge on load.
  const navigateApp = (path) => {
    const next = new URL(path, location.origin);
    if (next.origin !== location.origin || next.pathname === '/__gofastr' || next.pathname.startsWith('/__gofastr/')) return;
    try {
      if (frame.contentWindow && frame.contentWindow.location.href === next.href) {
        frame.contentWindow.location.reload();
        return;
      }
    } catch (_) {}
    frame.src = next.pathname + next.search + next.hash;
  };
  const connectBridge = () => {
    const target = frame.contentWindow;
    if (!target) return;
    const channel = new MessageChannel();
    channel.port1.onmessage = async (event) => {
      let id = '';
      try { id = JSON.parse(event.data).id || ''; } catch (_) {}
      try {
        const response = await fetch(config.bridge, {
          method: 'POST', body: event.data, headers: { 'Content-Type': 'application/json' },
        });
        if (!response.ok) throw new Error('preview bridge answered ' + response.status);
        const text = await response.text();
        let reply = null;
        try { reply = JSON.parse(text); } catch (_) {}
        if (reply && reply.navigate && !reply.error && typeof reply.url === 'string' && reply.url.startsWith('/')) {
          channel.port1.postMessage(JSON.stringify({ id: reply.id || id, navigate: true }));
          navigateApp(reply.url);
          return;
        }
        channel.port1.postMessage(text);
      } catch (err) {
        channel.port1.postMessage(JSON.stringify({ id, error: String(err && err.message || err) }));
      }
    };
    target.postMessage(HELLO, location.origin, [channel.port2]);
  };

  frame.addEventListener('load', () => {
    applyAppearance();
    connectBridge();
  });

  // ---- build status ------------------------------------------------------
  const showStatus = (s) => {
    status.dataset.state = s.state;
    if (s.state === 'building') status.textContent = 'Building…';
    else if (s.state === 'failed') status.textContent = 'Build failed';
    else if (s.state === 'ready') status.textContent = 'Build ' + s.build;
    else status.textContent = 'Starting…';
    if (s.state === 'failed') {
      errorText.textContent = s.error || '';
      errorBox.hidden = false;
    } else if (s.state === 'ready') {
      errorBox.hidden = true;
      errorText.textContent = '';
    }
    if (s.state === 'ready' && s.build !== loadedBuild) {
      loadedBuild = s.build;
      reloadApp();
    }
  };
  const reloadApp = () => {
    // Keep the route the app is on; a rebuilt app starts with fresh state.
    let path = config.start;
    try {
      const l = frame.contentWindow.location;
      if (l.origin === location.origin && !l.pathname.startsWith('/__gofastr/')) path = l.pathname + l.search + l.hash;
    } catch (_) {}
    frame.src = path;
  };

  const events = new EventSource(config.events);
  events.addEventListener('status', (e) => {
    try { showStatus(JSON.parse(e.data)); } catch (_) {}
  });
  events.addEventListener('error', () => {
    status.dataset.state = 'failed';
    status.textContent = 'Preview server unreachable';
  });

  // ---- controls ------------------------------------------------------------
  const savedFrame = stored('frame');
  if (savedFrame && frames.has(savedFrame) && !config.frameFixed) frameSelect.value = savedFrame;
  const savedAppearance = stored('appearance');
  if (savedAppearance && !config.appearanceFixed) appearanceSelect.value = savedAppearance;
  frameSelect.addEventListener('change', () => applyFrame(false));
  appearanceSelect.addEventListener('change', applyAppearance);
  safeTop.addEventListener('input', applyInsets);
  safeBottom.addEventListener('input', applyInsets);
  document.getElementById('reload').addEventListener('click', reloadApp);
  applyFrame(frameSelect.value === config.frame);
  applyAppearance();
  showStatus(config.status);
})();
