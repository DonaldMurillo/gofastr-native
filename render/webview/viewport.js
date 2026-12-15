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
  const read = (win = window) => {
    const width = Math.round(Number(win.innerWidth));
    const height = Math.round(Number(win.innerHeight));
    if (!Number.isFinite(width) || !Number.isFinite(height) || width <= 0 || height <= 0 ||
        width > maxDimension || height > maxDimension) return null;
    const ratio = Number(win.devicePixelRatio);
    const scale = Math.round(Math.min(Math.max(Number.isFinite(ratio) && ratio > 0 ? ratio : 1, 1), 6) * 100) / 100;
    const deviceClass = coarse(win) ? (Math.min(width, height) >= 600 ? 'tablet' : 'phone') : 'desktop';
    return { width, height, orientation: width > height ? 'landscape' : 'portrait', sizeClass: sizeClass(width), deviceClass, scale };
  };
  const key = viewport => viewport ? [viewport.width, viewport.height, viewport.scale, viewport.deviceClass].join(':') : '';
  // classKey changes only when a layout class changes: rotation, a size
  // class breakpoint or the device class.
  const classKey = viewport => viewport ? [viewport.orientation, viewport.sizeClass, viewport.deviceClass].join(':') : '';
  const remember = (doc, viewport) => {
    if (!doc || !viewport) return;
    try {
      doc.cookie = `${cookieName}=${viewport.width}x${viewport.height}x${viewport.scale}x${viewport.deviceClass}; path=/; SameSite=Strict; max-age=31536000`;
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
    return {
      get current() { return current; },
      close() {
        if (timer !== undefined) cancel(timer);
        timer = undefined;
        win.removeEventListener?.('resize', changed);
        win.removeEventListener?.('orientationchange', changed);
      },
    };
  };
  window.__gofastr_viewport = { read, watch, key, classKey, cookieName };
  if (window.__gofastr) (window.__gofastr.loadedModules ||= {})['gfm-webview-viewport'] = true;
})();
