(() => {
  'use strict';
  // Reports the window's logical size for viewport/v1. The runtime renders
  // screens for it, and the server reads the gfw_viewport cookie so a page
  // loaded or navigated to after a resize is laid out for the same size.
  const maxDimension = 16384;
  const cookieName = 'gfw_viewport';
  const sizeClass = width => width >= 840 ? 'expanded' : width >= 600 ? 'medium' : 'compact';
  const coarse = win => {
    try { return !!win.matchMedia?.('(pointer: coarse)')?.matches; } catch (_) { return false; }
  };
  const readTitlebar = win => {
    const raw = win.__gofastr_titlebar;
    if (!raw || typeof raw !== 'object') return null;
    const clamp = (v, max) => {
      const n = Math.round(Number(v));
      return Number.isFinite(n) && n > 0 ? Math.min(n, max) : 0;
    };
    const height = clamp(raw.height, 256);
    const leading = clamp(raw.leading, 512);
    const trailing = clamp(raw.trailing, 512);
    if (!height && !leading && !trailing) return null;
    const out = {};
    if (height) out.height = height;
    if (leading) out.leading = leading;
    if (trailing) out.trailing = trailing;
    return out;
  };
  const read = (win = window) => {
    const width = Math.round(Number(win.innerWidth));
    const height = Math.round(Number(win.innerHeight));
    if (!Number.isFinite(width) || !Number.isFinite(height) || width <= 0 || height <= 0 ||
        width > maxDimension || height > maxDimension) return null;
    const ratio = Number(win.devicePixelRatio);
    const scale = Math.round(Math.min(Math.max(Number.isFinite(ratio) && ratio > 0 ? ratio : 1, 1), 6) * 100) / 100;
    const deviceClass = coarse(win) ? (Math.min(width, height) >= 600 ? 'tablet' : 'phone') : 'desktop';
    const out = { width, height, orientation: width > height ? 'landscape' : 'portrait', sizeClass: sizeClass(width), deviceClass, scale };
    const titlebar = readTitlebar(win);
    if (titlebar) out.titlebar = titlebar;
    return out;
  };
  const tbKey = tb => tb ? [tb.height || 0, tb.leading || 0, tb.trailing || 0].join(',') : '';
  const key = viewport => viewport ? [viewport.width, viewport.height, viewport.scale, viewport.deviceClass, tbKey(viewport.titlebar)].join(':') : '';
  // classKey changes only when a layout class changes: rotation, a size
  // class breakpoint, the device class or the titlebar inset state.
  const classKey = viewport => viewport ? [viewport.orientation, viewport.sizeClass, viewport.deviceClass, tbKey(viewport.titlebar)].join(':') : '';
  const remember = (doc, viewport) => {
    if (!doc || !viewport) return;
    try {
      let value = `${viewport.width}x${viewport.height}x${viewport.scale}x${viewport.deviceClass}`;
      if (viewport.titlebar) {
        value += `x${viewport.titlebar.height || 0}x${viewport.titlebar.leading || 0}x${viewport.titlebar.trailing || 0}`;
      }
      doc.cookie = `${cookieName}=${value}; path=/; SameSite=Strict; max-age=31536000`;
    } catch (_) {}
  };
  // watch calls onChange with each new viewport once resizes have paused
  // for delay milliseconds. Repeats of the reported size are dropped.
  const watch = ({ win = window, doc = typeof document === 'undefined' ? undefined : document, delay = 150, onChange,
    schedule = (callback, wait) => setTimeout(callback, wait), cancel = timer => clearTimeout(timer) } = {}) => {
    let current = read(win);
    let timer;
    remember(doc, current);
    const settle = () => {
      timer = undefined;
      const next = read(win);
      if (!next || key(next) === key(current)) return;
      const previous = current;
      current = next;
      remember(doc, next);
      onChange?.(next, previous);
    };
    const changed = () => {
      if (timer !== undefined) cancel(timer);
      timer = schedule(settle, delay);
    };
    win.addEventListener?.('resize', changed);
    win.addEventListener?.('orientationchange', changed);
    win.addEventListener?.('gofastr:titlebar', changed);
    return {
      get current() { return current; },
      close() {
        if (timer !== undefined) cancel(timer);
        timer = undefined;
        win.removeEventListener?.('resize', changed);
        win.removeEventListener?.('orientationchange', changed);
        win.removeEventListener?.('gofastr:titlebar', changed);
      },
    };
  };
  window.__gofastr_viewport = { read, watch, key, classKey, cookieName };
  if (window.__gofastr) (window.__gofastr.loadedModules ||= {})['gfm-webview-viewport'] = true;
})();
