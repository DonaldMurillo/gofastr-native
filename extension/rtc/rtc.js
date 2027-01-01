(() => {
  'use strict';
  const name = 'gofastr.rtc/v1';
  const SIGNAL_PATH = '/_rtc/signal';
  const MAX_PARTICIPANTS = 32;
  const MAX_PEERS = 16;
  const MAX_ID_BYTES = 128;
  const MAX_ROOM_BYTES = 256;
  const MAX_TITLE_BYTES = 256;
  const MAX_NAME_BYTES = 128;
  const MAX_LABEL_BYTES = 128;
  const MAX_URL_BYTES = 4096;
  const MAX_SIGNAL_MSG_BYTES = 65536;
  const MAX_SDP_BYTES = 65536;
  const MAX_ICE_BYTES = 4096;
  const MAX_PENDING_ICE = 64;
  const MAX_SIGNAL_QUEUE = 64;
  const MAX_RECONNECT_ATTEMPTS = 5;
  // Screen sharing: the longest side and the frame rate asked of the browser.
  const MAX_SHARE_EDGE = 1280;
  const MAX_SHARE_FPS = 8;
  const MAX_ZOOM = 4;
  // Microphones listed, and the bytes kept of a name or an id.
  const MAX_MICS = 16;
  const MAX_MIC_BYTES = 512;
  // The microphone the person chose on this device, for the next call.
  const MIC_KEY = 'gofastr.rtc.microphone';
  const VALID_MODES = new Set(['', 'direct', 'huddle']);
  const VALID_KINDS = new Set(['', 'audio', 'video']);
  const VALID_STATES = new Set(['', 'ringing', 'active', 'connecting', 'ended']);
  const TERMINAL_WS_CODES = new Set([1000, 4003, 4401, 4403, 4404, 4409, 4410]);
  const closedNotice = code => ({
    1000: 'You are no longer in this call', 4404: 'This call has ended',
    4409: 'This call is full', 4410: 'This call has ended',
    4401: 'Sign in again to join this call',
    4003: 'You cannot join this call', 4403: 'You cannot join this call',
  })[code] || `Signaling refused (code ${code})`;
  // Join tokens this browser has seen, also before a reload or in another tab.
  const JOIN_TOKENS_KEY = 'gofastr.rtc.joinTokens';
  const MAX_JOIN_TOKENS = 64;
  // Polls without any answer before a relayed call is over, and the skipped polls between them, about a second.
  const MAX_LOST_POLLS = 10;
  const LOST_POLL_PAUSE = 12;
  const seenJoinTokens = new Set();
  // A slow answer to a tap may arrive after the person left the page and came
  // back. The call must not open the microphone then.
  // A new page counts as one the person came back to.
  let foregroundAction = '';
  document.addEventListener('visibilitychange', () => { if (document.visibilityState === 'hidden') foregroundAction = ''; });
  document.addEventListener('gofastr:action', event => {
    foregroundAction = document.visibilityState === 'hidden' ? '' : event.detail;
  });
  // A token that can't be stored could join again after a reload, so it doesn't count.
  const firstSight = token => {
    let stored = [];
    try {
      const list = JSON.parse(localStorage.getItem(JOIN_TOKENS_KEY));
      if (Array.isArray(list)) stored = list;
    } catch {}
    if (seenJoinTokens.has(token) || stored.includes(token)) return false;
    seenJoinTokens.add(token);
    try { localStorage.setItem(JOIN_TOKENS_KEY, JSON.stringify([...stored, token].slice(-MAX_JOIN_TOKENS))); } catch { return false; }
    return true;
  };
  const FORBIDDEN_CRED_KEYS = new Set([
    'token', 'access_token', 'auth_token', 'auth', 'key', 'apikey', 'api_key', 'secret', 'password', 'jwt', 'session', 'bearer',
  ]);

  const stylesheet = `
    [data-gfw-rtc] { display: grid; grid-template-rows: auto auto auto 1fr auto; gap: .75rem; min-height: 26rem; padding: 1rem; border-radius: 1.15rem; background: linear-gradient(180deg, #1b1f3a 0%, #0c0d13 38%); color: #f5f5fa; font-family: inherit; box-sizing: border-box; position: relative; }
    [data-gfw-rtc] [hidden] { display: none !important; }
    [data-gfw-rtc] .gfw-rtc-header { display: grid; gap: .45rem; }
    [data-gfw-rtc] .gfw-rtc-row { display: flex; align-items: center; gap: .5rem; min-width: 0; }
    [data-gfw-rtc] .gfw-rtc-title { margin: 0; flex: 1 1 auto; min-width: 0; font-size: 1.15rem; font-weight: 700; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
    [data-gfw-rtc] .gfw-rtc-badge { flex: 0 0 auto; font-size: .72rem; font-weight: 600; padding: .22rem .55rem; border-radius: .6rem; background: rgba(127,136,248,.18); color: #7f88f8; }
    [data-gfw-rtc] .gfw-rtc-endall { flex: 0 0 auto; border: 0; border-radius: 999px; padding: .28rem .65rem; font: 700 .72rem/1.2 inherit; cursor: pointer; background: rgba(224,64,75,.24); color: #ff8f94; }
    [data-gfw-rtc] .gfw-rtc-status { display: inline-flex; align-items: center; gap: .38rem; font-size: .75rem; font-weight: 600; padding: .22rem .58rem; border-radius: .6rem; background: rgba(81,195,157,.18); color: #51c39d; }
    [data-gfw-rtc] .gfw-rtc-status[data-tone="amber"] { background: rgba(237,193,92,.18); color: #edc15c; }
    [data-gfw-rtc] .gfw-rtc-status[data-tone="crimson"] { background: rgba(224,64,75,.22); color: #e0404b; }
    [data-gfw-rtc] .gfw-rtc-status[data-tone="indigo"] { background: rgba(127,136,248,.18); color: #7f88f8; }
    [data-gfw-rtc] .gfw-rtc-status[data-tone="muted"] { background: rgba(255,255,255,.1); color: #a8adc2; }
    [data-gfw-rtc] .gfw-rtc-dot { width: .4rem; height: .4rem; border-radius: 999px; background: currentColor; }
    [data-gfw-rtc] .gfw-rtc-timer { font: 600 .78rem/1.2 ui-monospace, monospace; color: #a8adc2; }
    [data-gfw-rtc] .gfw-rtc-notice { text-align: center; font-size: .78rem; color: #a8adc2; padding: .42rem .75rem; border-radius: .75rem; background: rgba(34,36,50,.92); border: 1px solid rgba(255,255,255,.1); }
    [data-gfw-rtc] .gfw-rtc-stage { position: relative; min-height: 14rem; display: grid; }
    [data-gfw-rtc] .gfw-rtc-grid { display: grid; gap: .65rem; grid-template-columns: 1fr; }
    [data-gfw-rtc] .gfw-rtc-grid[data-cols="2"] { grid-template-columns: repeat(2, minmax(0, 1fr)); }
    [data-gfw-rtc] .gfw-rtc-tile { position: relative; min-height: 9.5rem; border-radius: 1.15rem; background: #181924; border: 1px solid rgba(255,255,255,.1); display: flex; flex-direction: column; align-items: center; justify-content: center; overflow: hidden; padding: 1rem; }
    [data-gfw-rtc] .gfw-rtc-tile[data-speaking="true"] { border-color: #51c39d; box-shadow: 0 0 0 2px rgba(81,195,157,.32); }
    [data-gfw-rtc] .gfw-rtc-avatar { width: 4.5rem; height: 4.5rem; border-radius: 999px; display: flex; align-items: center; justify-content: center; font-size: 1.5rem; font-weight: 700; color: #fff; background: #404573; }
    [data-gfw-rtc] .gfw-rtc-tile[data-self="true"] .gfw-rtc-avatar { background: rgba(127,136,248,.34); }
    [data-gfw-rtc] .gfw-rtc-video { position: absolute; inset: 0; width: 100%; height: 100%; object-fit: cover; }
    [data-gfw-rtc] .gfw-rtc-caption { position: absolute; left: .65rem; bottom: .65rem; padding: .24rem .55rem; border-radius: .6rem; background: rgba(0,0,0,.52); color: #f5f5fa; font-size: .76rem; font-weight: 600; }
    [data-gfw-rtc] .gfw-rtc-pip { position: absolute; right: .65rem; bottom: .65rem; width: 6.25rem; height: 8.5rem; border-radius: .9rem; overflow: hidden; border: 1.5px solid rgba(127,136,248,.65); background: #1e2030; display: flex; flex-direction: column; align-items: center; justify-content: center; gap: .35rem; z-index: 4; }
    [data-gfw-rtc] .gfw-rtc-pip video { position: absolute; inset: 0; width: 100%; height: 100%; object-fit: cover; transform: scaleX(-1); }
    [data-gfw-rtc] .gfw-rtc-pip[data-facing="environment"] video { transform: none; }
    [data-gfw-rtc] .gfw-rtc-dock { display: flex; justify-content: center; align-items: center; gap: .55rem; flex-wrap: wrap; padding: .6rem .85rem; border-radius: 1.7rem; background: rgba(34,36,50,.88); border: 1px solid rgba(255,255,255,.14); justify-self: center; }
    [data-gfw-rtc] .gfw-rtc-btn { border: 0; border-radius: 999px; min-height: 2.65rem; padding: .45rem .95rem; font: 600 .8rem/1.2 inherit; cursor: pointer; background: rgba(255,255,255,.14); color: #f5f5fa; }
    [data-gfw-rtc] .gfw-rtc-btn[aria-pressed="true"] { background: rgba(255,255,255,.94); color: #0c0d13; }
    [data-gfw-rtc] .gfw-rtc-btn[data-primary="true"] { background: #51c39d; color: #0c0d13; }
    [data-gfw-rtc] .gfw-rtc-btn[data-danger="true"] { background: #e0404b; color: #fff; }
    [data-gfw-rtc] .gfw-rtc-btn:disabled { opacity: .5; cursor: default; }
    [data-gfw-rtc] .gfw-rtc-sharing { display: flex; align-items: center; justify-content: center; gap: .45rem; text-align: center; font-size: .78rem; font-weight: 700; color: #0c0d13; padding: .42rem .75rem; border-radius: .75rem; background: #edc15c; }
    [data-gfw-rtc] .gfw-rtc-tile[data-sharing="true"] { grid-column: 1 / -1; order: -1; padding: 0; min-height: min(70vh, 34rem); background: #000; touch-action: none; }
    [data-gfw-rtc] .gfw-rtc-tile[data-sharing="true"] .gfw-rtc-video { object-fit: contain; transform-origin: center; }
    [data-gfw-rtc] .gfw-rtc-tile[data-sharing="true"] .gfw-rtc-caption { z-index: 2; }
    [data-gfw-rtc] .gfw-rtc-zoom { position: absolute; right: .65rem; bottom: .65rem; display: flex; gap: .35rem; z-index: 2; }
    [data-gfw-rtc] .gfw-rtc-zoom button { border: 0; border-radius: 999px; min-width: 2.65rem; min-height: 2.65rem; font-family: inherit; font-size: 1.15rem; font-weight: 700; line-height: 1; cursor: pointer; background: rgba(60,62,80,.92); border: 1px solid rgba(255,255,255,.28); color: #f5f5fa; }
    [data-gfw-rtc] .gfw-rtc-mic { display: inline-flex; align-items: center; gap: .4rem; min-height: 2.65rem; padding: .2rem .5rem .2rem .85rem; border-radius: 999px; background: rgba(255,255,255,.14); font-family: inherit; font-size: .8rem; font-weight: 600; line-height: 1.2; max-width: 100%; box-sizing: border-box; }
    [data-gfw-rtc] .gfw-rtc-mic select { min-width: 0; max-width: 11rem; min-height: 2.2rem; border: 0; border-radius: 999px; padding: .2rem .5rem; font-family: inherit; font-size: .8rem; font-weight: 600; background: rgba(12,13,19,.75); color: #f5f5fa; text-overflow: ellipsis; }
  `;

  const el = (tag, text = '', attrs = {}) => {
    const node = document.createElement(tag);
    if (text) node.textContent = text;
    for (const [k, v] of Object.entries(attrs)) node.setAttribute(k, v);
    return node;
  };

  const byteLen = value => {
    if (typeof TextEncoder === 'function') return new TextEncoder().encode(value).length;
    return value.length;
  };

  const isSafeToken = token => {
    if (typeof token !== 'string' || !token || byteLen(token) > MAX_ID_BYTES || token === '.' || token === '..') {
      return false;
    }
    for (let i = 0; i < token.length; i++) {
      const c = token.charCodeAt(i);
      const ok = (c >= 97 && c <= 122) || (c >= 65 && c <= 90) || (c >= 48 && c <= 57)
        || c === 45 || c === 95 || c === 46 || c === 58;
      if (!ok) return false;
    }
    return true;
  };

  const isValidSignalingSession = session => (
    typeof session === 'string' && session.startsWith('rtc-') && session.length > 4 && isSafeToken(session)
  );

  const isPlainLine = (value, limit) => {
    if (typeof value !== 'string' || byteLen(value) > limit) return false;
    for (let i = 0; i < value.length; i++) {
      const c = value.charCodeAt(i);
      if (c <= 0x1F || (c >= 0x7F && c <= 0x9F)) return false;
    }
    return true;
  };

  const hasForbiddenURLChars = raw => {
    if (typeof raw !== 'string') return true;
    for (let i = 0; i < raw.length; i++) {
      const c = raw.charCodeAt(i);
      if (c === 92 || c <= 0x20 || c === 0x7F) return true;
    }
    return /\s/.test(raw);
  };

  const hasCredentialQueryParam = search => {
    if (!search) return false;
    const raw = search.startsWith('?') ? search.slice(1) : search;
    if (!raw) return false;
    if (raw.includes(';')) return true;
    for (const part of raw.split('&')) {
      const eq = part.indexOf('=');
      let key = eq >= 0 ? part.slice(0, eq) : part;
      try { key = decodeURIComponent(key.replace(/\+/g, ' ')); } catch { return true; }
      if (FORBIDDEN_CRED_KEYS.has(key.trim().toLowerCase())) return true;
    }
    return false;
  };

  const isLoopbackHost = host => {
    const lower = String(host || '').replace(/^\[|\]$/g, '').toLowerCase();
    return lower === 'localhost' || lower === '127.0.0.1' || lower === '::1';
  };

  const isValidAbsoluteURL = (raw, secureProto, plainProto, forbidFragment) => {
    if (typeof raw !== 'string' || !raw || byteLen(raw) > MAX_URL_BYTES || hasForbiddenURLChars(raw)) {
      return false;
    }
    const lowerRaw = raw.toLowerCase();
    if (!lowerRaw.startsWith(secureProto + '//') && !lowerRaw.startsWith(plainProto + '//')) {
      return false;
    }
    try {
      const u = new URL(raw);
      if (u.username || u.password || !u.hostname || u.host.includes('@')) return false;
      if (forbidFragment && u.hash) return false;
      if (hasCredentialQueryParam(u.search)) return false;
      if (u.port) {
        const p = Number(u.port);
        if (!Number.isInteger(p) || p < 1 || p > 65535) return false;
      }
      if (u.protocol === secureProto) return true;
      return u.protocol === plainProto && isLoopbackHost(u.hostname);
    } catch {
      return false;
    }
  };

  const isValidServerURL = raw => isValidAbsoluteURL(raw, 'https:', 'http:', false);
  const isValidWSURL = raw => isValidAbsoluteURL(raw, 'wss:', 'ws:', true);

  const initialsFor = rawName => {
    const trimmed = String(rawName || '').trim();
    if (!trimmed) return '?';
    const parts = trimmed.split(/\s+/);
    if (parts.length >= 2) {
      return (parts[0].slice(0, 1) + parts[parts.length - 1].slice(0, 1)).toUpperCase();
    }
    return trimmed.slice(0, 2).toUpperCase();
  };

  const formatDuration = totalSeconds => {
    const clamped = Math.max(0, Math.floor(totalSeconds));
    const h = Math.floor(clamped / 3600);
    const m = Math.floor((clamped % 3600) / 60);
    const s = clamped % 60;
    const pad = n => String(n).padStart(2, '0');
    return h > 0 ? `${h}:${pad(m)}:${pad(s)}` : `${pad(m)}:${pad(s)}`;
  };

  const parsePayload = component => {
    const raw = typeof component.payload === 'string' ? JSON.parse(component.payload) : component.payload;
    if (!raw || typeof raw !== 'object' || Array.isArray(raw)) {
      throw new Error('Invalid rtc payload');
    }
    if (!isSafeToken(raw.id)) {
      throw new Error('Invalid rtc session id');
    }
    const mode = typeof raw.mode === 'string' ? raw.mode : '';
    if (!VALID_MODES.has(mode)) throw new Error('Invalid rtc mode');
    const kind = typeof raw.kind === 'string' ? raw.kind : '';
    if (!VALID_KINDS.has(kind)) throw new Error('Invalid rtc kind');
    const state = typeof raw.state === 'string' ? raw.state : '';
    if (!VALID_STATES.has(state)) throw new Error('Invalid rtc state');

    const startedAt = raw.startedAt === undefined ? 0 : Number(raw.startedAt);
    const answeredAt = raw.answeredAt === undefined ? 0 : Number(raw.answeredAt);
    if (!Number.isFinite(startedAt) || startedAt < 0 || !Number.isFinite(answeredAt) || answeredAt < 0) {
      throw new Error('Invalid rtc timestamp');
    }

    const serverUrl = typeof raw.serverUrl === 'string' ? raw.serverUrl : '';
    if (serverUrl && !isValidServerURL(serverUrl)) throw new Error('Invalid rtc serverUrl');
    const wsUrl = typeof raw.wsUrl === 'string' ? raw.wsUrl : '';
    if (wsUrl && !isValidWSURL(wsUrl)) throw new Error('Invalid rtc wsUrl');
    const signalingSession = typeof raw.signalingSession === 'string' ? raw.signalingSession : '';
    if (signalingSession && !isValidSignalingSession(signalingSession)) {
      throw new Error('Invalid rtc signalingSession');
    }

    const leaveEvent = typeof raw.leaveEvent === 'string' ? raw.leaveEvent : '';
    if (leaveEvent && !isSafeToken(leaveEvent)) throw new Error('Invalid rtc leaveEvent');
    const endAllEvent = typeof raw.endAllEvent === 'string' ? raw.endAllEvent : '';
    if (endAllEvent && !isSafeToken(endAllEvent)) throw new Error('Invalid rtc endAllEvent');

    const joinToken = typeof raw.joinToken === 'string' ? raw.joinToken : '';
    if (joinToken && !isSafeToken(joinToken)) throw new Error('Invalid rtc joinToken');
    if (raw.screenShare !== undefined && typeof raw.screenShare !== 'boolean') throw new Error('Invalid rtc screenShare');
    if (raw.microphoneChoice !== undefined && typeof raw.microphoneChoice !== 'boolean') throw new Error('Invalid rtc microphoneChoice');

    const room = typeof raw.room === 'string' ? raw.room : '';
    if (!isPlainLine(room, MAX_ROOM_BYTES)) throw new Error('Invalid rtc room');
    const title = typeof raw.title === 'string' ? raw.title : '';
    if (!isPlainLine(title, MAX_TITLE_BYTES)) throw new Error('Invalid rtc title');
    const viewerId = typeof raw.viewerId === 'string' ? raw.viewerId : '';
    if (!isPlainLine(viewerId, MAX_ID_BYTES)) throw new Error('Invalid rtc viewerId');
    const viewerName = typeof raw.viewerName === 'string' ? raw.viewerName : '';
    if (!isPlainLine(viewerName, MAX_NAME_BYTES)) throw new Error('Invalid rtc viewerName');
    const connectionLabel = typeof raw.connectionLabel === 'string' ? raw.connectionLabel : '';
    if (!isPlainLine(connectionLabel, MAX_LABEL_BYTES)) throw new Error('Invalid rtc connectionLabel');

    const participants = [];
    if (raw.participants !== undefined) {
      if (!Array.isArray(raw.participants) || raw.participants.length > MAX_PARTICIPANTS) {
        throw new Error('Invalid rtc participants');
      }
      const seen = new Set();
      for (const item of raw.participants) {
        if (!item || typeof item !== 'object' || Array.isArray(item) || !isSafeToken(item.id) || seen.has(item.id)) {
          throw new Error('Invalid rtc participant');
        }
        seen.add(item.id);
        const pname = typeof item.name === 'string' ? item.name : '';
        if (!isPlainLine(pname, MAX_NAME_BYTES)) throw new Error('Invalid rtc participant name');
        const joinedAt = item.joinedAt === undefined ? 0 : Number(item.joinedAt);
        if (!Number.isFinite(joinedAt) || joinedAt < 0) throw new Error('Invalid rtc participant joinedAt');
        participants.push({
          id: item.id,
          name: pname,
          joinedAt,
        });
      }
    }

    return {
      id: raw.id,
      room,
      title,
      mode: mode || 'direct',
      kind: kind || 'audio',
      state,
      startedAt,
      answeredAt,
      viewerId,
      viewerName,
      canEndAll: Boolean(raw.canEndAll),
      offlineMode: Boolean(raw.offlineMode),
      connectionLabel,
      serverUrl,
      wsUrl,
      signalingSession,
      startVideo: Boolean(raw.startVideo),
      incoming: state === 'ringing' && !raw.outgoing,
      joinToken,
      screenShare: raw.screenShare === true,
      microphoneChoice: raw.microphoneChoice === true,
      leaveEvent,
      endAllEvent,
      participants,
    };
  };

  const savedMic = () => {
    try {
      const id = localStorage.getItem(MIC_KEY);
      return typeof id === 'string' && byteLen(id) <= MAX_MIC_BYTES ? id : '';
    } catch { return ''; }
  };
  const saveMic = id => {
    try {
      if (id) localStorage.setItem(MIC_KEY, id); else localStorage.removeItem(MIC_KEY);
    } catch {}
  };

  // Pinch, drag and double tap on a shared screen. The picture never leaves its tile.
  const attachZoom = (tile, target) => {
    const z = { scale: 1, x: 0, y: 0, on: false };
    const points = new Map();
    let pinch = null;
    let lastTap = 0;
    const apply = () => {
      const maxX = (tile.clientWidth || 0) * (z.scale - 1) / 2;
      const maxY = (tile.clientHeight || 0) * (z.scale - 1) / 2;
      z.x = Math.max(-maxX, Math.min(maxX, z.x));
      z.y = Math.max(-maxY, Math.min(maxY, z.y));
      target.style.transform = z.scale === 1 ? '' : `translate(${z.x}px, ${z.y}px) scale(${z.scale})`;
    };
    const setScale = scale => {
      z.scale = Math.max(1, Math.min(MAX_ZOOM, scale));
      if (z.scale === 1) z.x = z.y = 0;
      apply();
    };
    const spread = () => {
      const [a, b] = [...points.values()];
      return Math.hypot(a.x - b.x, a.y - b.y) || 1;
    };
    tile.addEventListener('pointerdown', ev => {
      if (!z.on || points.size >= 2) return;
      // The zoom buttons are not part of the picture: two quick taps on one
      // are two steps, not a double tap.
      if (ev.target && typeof ev.target.closest === 'function' && ev.target.closest('.gfw-rtc-zoom')) return;
      points.set(ev.pointerId, { x: ev.clientX, y: ev.clientY });
      if (points.size === 2) {
        pinch = { spread: spread(), scale: z.scale };
      } else {
        const now = Date.now();
        if (now - lastTap < 300) setScale(z.scale > 1 ? 1 : 2);
        lastTap = now;
      }
    });
    tile.addEventListener('pointermove', ev => {
      const point = points.get(ev.pointerId);
      if (!z.on || !point) return;
      const dx = ev.clientX - point.x;
      const dy = ev.clientY - point.y;
      point.x = ev.clientX;
      point.y = ev.clientY;
      if (points.size === 2 && pinch) {
        setScale(pinch.scale * spread() / pinch.spread);
      } else if (points.size === 1 && z.scale > 1) {
        z.x += dx;
        z.y += dy;
        apply();
      }
    });
    for (const type of ['pointerup', 'pointercancel', 'pointerleave']) {
      tile.addEventListener(type, ev => {
        points.delete(ev.pointerId);
        if (points.size < 2) pinch = null;
      });
    }
    return {
      enable(on) {
        if (z.on === on) return;
        z.on = on;
        points.clear();
        pinch = null;
        if (!on) setScale(1);
      },
      zoomBy(factor) { if (z.on) setScale(z.scale * factor); },
      scale: () => z.scale,
    };
  };

  const mount = (container, component, { open }) => {
    let session = parsePayload(component);
    let destinations = component.destinations || {};
    let actions = component.actions || {};
    let disposed = false;

    const root = el('section', '', { 'data-gfw-rtc': component.id, 'data-session-id': session.id });
    root.append(el('style', stylesheet));

    // Header
    const header = el('header', '', { class: 'gfw-rtc-header' });
    const row1 = el('div', '', { class: 'gfw-rtc-row' });
    const titleEl = el('h2', '', { class: 'gfw-rtc-title', 'data-gfw-rtc-title': '' });
    const modeBadgeEl = el('span', '', { class: 'gfw-rtc-badge', 'data-gfw-rtc-mode': '' });
    const endAllBtn = el('button', 'End All', {
      type: 'button',
      class: 'gfw-rtc-endall',
      'data-gfw-rtc-endall': '',
      'aria-label': 'End call for everyone',
    });
    row1.append(titleEl, modeBadgeEl, endAllBtn);

    const row2 = el('div', '', { class: 'gfw-rtc-row' });
    const statusPill = el('span', '', {
      class: 'gfw-rtc-status',
      'data-gfw-rtc-status': '',
      role: 'status',
      'aria-live': 'polite',
    });
    const statusDot = el('span', '', { class: 'gfw-rtc-dot', 'aria-hidden': 'true' });
    const statusTextEl = el('span', '', { 'data-gfw-rtc-status-text': '' });
    statusPill.append(statusDot, statusTextEl);
    const timerEl = el('span', '00:00', { class: 'gfw-rtc-timer', 'data-gfw-rtc-timer': '' });
    row2.append(statusPill, timerEl);
    header.append(row1, row2);

    const noticeEl = el('div', '', {
      class: 'gfw-rtc-notice',
      'data-gfw-rtc-notice': '',
      role: 'status',
      'aria-live': 'polite',
      hidden: '',
    });

    // Stage + Participant Grid + Self PiP
    // Shown for as long as the others see this person's screen.
    const sharingEl = el('div', 'You are sharing your screen. Others can see it.', {
      class: 'gfw-rtc-sharing',
      'data-gfw-rtc-sharing': '',
      role: 'status',
      'aria-live': 'polite',
      hidden: '',
    });
    const stageEl = el('div', '', { class: 'gfw-rtc-stage' });
    const gridEl = el('div', '', { class: 'gfw-rtc-grid', 'data-gfw-rtc-grid': '' });
    const pipEl = el('div', '', { class: 'gfw-rtc-pip', 'data-gfw-rtc-pip': '', hidden: '' });
    const selfVideoEl = el('video', '', { autoplay: '', playsinline: '', muted: '' });
    const pipLabelEl = el('span', 'You', { class: 'gfw-rtc-caption' });
    pipEl.append(selfVideoEl, pipLabelEl);
    stageEl.append(gridEl, pipEl);

    // Bottom Dock (no no-op Speaker button in WebView)
    const dockEl = el('div', '', { class: 'gfw-rtc-dock' });
    const joinBtn = el('button', 'Join Call', {
      type: 'button',
      class: 'gfw-rtc-btn',
      'data-gfw-rtc-join': '',
      'data-primary': 'true',
      'aria-label': 'Join call',
    });
    const joinVideoBtn = el('button', 'Answer Video', {
      type: 'button',
      class: 'gfw-rtc-btn',
      'data-gfw-rtc-join-video': '',
      'data-primary': 'true',
      'aria-label': 'Answer with video',
      hidden: '',
    });
    const muteBtn = el('button', 'Mute', {
      type: 'button',
      class: 'gfw-rtc-btn',
      'data-gfw-rtc-mute': '',
      'aria-pressed': 'false',
      'aria-label': 'Mute microphone',
    });
    const cameraBtn = el('button', 'Cam Off', {
      type: 'button',
      class: 'gfw-rtc-btn',
      'data-gfw-rtc-camera': '',
      'aria-pressed': 'false',
      'aria-label': 'Turn camera on',
    });
    const flipBtn = el('button', 'Flip', {
      type: 'button',
      class: 'gfw-rtc-btn',
      'data-gfw-rtc-flip': '',
      'aria-label': 'Flip camera',
      hidden: '',
    });
    const shareBtn = el('button', 'Share screen', {
      type: 'button',
      class: 'gfw-rtc-btn',
      'data-gfw-rtc-share': '',
      'aria-pressed': 'false',
      'aria-label': 'Share your screen',
      hidden: '',
    });
    const micWrap = el('label', '', { class: 'gfw-rtc-mic', 'data-gfw-rtc-mic-wrap': '', hidden: '' });
    const micSelect = el('select', '', { 'data-gfw-rtc-mic': '', 'aria-label': 'Microphone' });
    micWrap.append(el('span', 'Microphone'), micSelect);
    const leaveBtn = el('button', 'Leave', {
      type: 'button',
      class: 'gfw-rtc-btn',
      'data-gfw-rtc-hangup': '',
      'data-danger': 'true',
      'aria-label': 'Leave call',
    });
    dockEl.append(joinBtn, joinVideoBtn, muteBtn, micWrap, cameraBtn, flipBtn, shareBtn, leaveBtn);

    const audioSinkEl = el('div', '', {
      'data-gfw-rtc-audio-sink': '',
      style: 'position:fixed;width:1px;height:1px;opacity:0;pointer-events:none;overflow:hidden;',
    });

    root.append(header, noticeEl, sharingEl, stageEl, dockEl, audioSinkEl);

    const tileCache = new Map();

    // Runtime state
    const S = {
      generation: 0,
      camOpSeq: 0,
      joined: false,
      ws: null,
      relaySession: '',
      relayState: 'idle',
      pollTimer: 0,
      pollInFlight: false,
      lostPolls: 0,
      pollPause: 0,
      phaseBeforeLoss: '',
      reconnectAttempt: 0,
      reconnectTimer: 0,
      clockTimer: 0,
      levelTimer: 0,
      self: null,
      iceServers: [],
      peers: new Map(),
      seededPeers: [],
      hasLiveRoster: false,
      hasRemoteVideo: false,
      localStream: typeof MediaStream === 'function' ? new MediaStream() : null,
      micTrack: null,
      camTrack: null,
      muted: false,
      cameraOn: false,
      facingMode: 'user',
      isFlipping: false,
      isTogglingCamera: false,
      speaking: false,
      audioCtx: null,
      localLevel: null,
      phase: 'ready',
      notice: '',
      startedEpoch: 0,
      // The screen while sharing. It takes the camera's place on the wire.
      screenTrack: null,
      isSharingBusy: false,
      camBeforeShare: false,
      sharingPeer: '',
      // Microphones by name, the chosen one ('' is the system default), and
      // whether the chosen one was missing when the call opened it.
      mics: [],
      micId: session.microphoneChoice ? savedMic() : '',
      // The first microphone of a call is still being opened.
      acquiring: false,
      micOpSeq: 0,
      micMissing: false,
    };

    const mediaDevices = () => (typeof navigator !== 'undefined' && navigator.mediaDevices) || null;

    const canShareScreen = () => {
      const md = mediaDevices();
      return session.screenShare && Boolean(md) && typeof md.getDisplayMedia === 'function';
    };

    // Lists microphones without opening one. Before the person has allowed the
    // microphone a browser gives no names, and then there is nothing to choose.
    const refreshMics = async () => {
      const md = mediaDevices();
      let list = [];
      // Choosing the microphone is the app's decision.
      if (session.microphoneChoice && md && typeof md.enumerateDevices === 'function') {
        try { list = await md.enumerateDevices(); } catch {}
      }
      if (disposed) return;
      S.mics = (Array.isArray(list) ? list : [])
        .filter(d => d && d.kind === 'audioinput' && typeof d.deviceId === 'string' && d.deviceId
          && d.deviceId !== 'default' && d.deviceId !== 'communications'
          && typeof d.label === 'string' && d.label.trim() && byteLen(d.deviceId) <= MAX_MIC_BYTES)
        .slice(0, MAX_MICS)
        .map(d => ({ id: d.deviceId, label: isPlainLine(d.label, MAX_MIC_BYTES) ? d.label.trim() : 'Microphone' }));
      syncUI();
    };

    // Opens the chosen microphone, or the default one when it is gone.
    const openMicrophone = async (md, video) => {
      S.micMissing = false;
      if (S.micId) {
        try {
          return await md.getUserMedia({ audio: { deviceId: { exact: S.micId } }, video });
        } catch (err) {
          const name = err && err.name;
          if (name !== 'OverconstrainedError' && name !== 'NotFoundError') throw err;
          S.micMissing = true;
        }
      }
      return md.getUserMedia({ audio: true, video });
    };
    const MIC_GONE_NOTICE = 'The microphone you chose is not available. Using the default microphone.';

    const waitMs = ms => new Promise(resolve => setTimeout(resolve, ms));

    const openCameraStream = async (md, facing, preferExact) => {
      if (preferExact) {
        try {
          return await md.getUserMedia({ video: { facingMode: { exact: facing } }, audio: false });
        } catch {}
      }
      return await md.getUserMedia({ video: { facingMode: facing }, audio: false });
    };

    const stopStream = stream => {
      if (stream && typeof stream.getTracks === 'function') {
        for (const t of stream.getTracks()) {
          try { t.stop(); } catch {}
        }
      }
    };

    const resolveStartEpoch = s => {
      if (s.answeredAt > 0) return s.answeredAt;
      if (s.startedAt > 0) return s.startedAt;
      return Math.floor(Date.now() / 1000);
    };

    const hasSignalingTarget = s => (
      isValidSignalingSession(s.signalingSession) || isValidWSURL(s.wsUrl)
    );

    const ensureAudioContext = () => {
      try {
        const AC = window.AudioContext || window.webkitAudioContext;
        if (!AC) return;
        if (!S.audioCtx) S.audioCtx = new AC();
        if (S.audioCtx.state === 'suspended' && typeof S.audioCtx.resume === 'function') {
          S.audioCtx.resume().catch(() => {});
        }
      } catch {
        // AudioContext optional
      }
    };

    const attachAnalyser = track => {
      if (!S.audioCtx || !track || typeof MediaStream !== 'function') return null;
      try {
        const src = S.audioCtx.createMediaStreamSource(new MediaStream([track]));
        const analyser = S.audioCtx.createAnalyser();
        analyser.fftSize = 256;
        src.connect(analyser);
        return { src, analyser, data: new Uint8Array(analyser.fftSize) };
      } catch {
        return null;
      }
    };

    const isLoud = level => {
      if (!level) return false;
      level.analyser.getByteTimeDomainData(level.data);
      let sum = 0;
      for (let i = 0; i < level.data.length; i++) {
        const v = (level.data[i] - 128) / 128;
        sum += v * v;
      }
      return Math.sqrt(sum / level.data.length) > 0.04;
    };

    const postRelay = (body, keepalive = false) => {
      const send = window.__gofastr_transport || (typeof fetch === 'function' && fetch);
      if (!send) return Promise.resolve(null);
      return send(SIGNAL_PATH, {
        method: 'POST',
        credentials: 'same-origin',
        redirect: 'manual',
        keepalive,
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(body),
      }).then(resp => {
        if (!resp || resp.type === 'opaqueredirect' || !resp.ok) return null;
        return resp.json().catch(() => null);
      }).catch(() => null);
    };

    const isSignalingOpen = () => {
      if (S.relaySession) return S.relayState === 'open';
      const openState = typeof WebSocket !== 'undefined' && WebSocket.OPEN !== undefined ? WebSocket.OPEN : 1;
      return Boolean(S.ws && S.ws.readyState === openState);
    };

    const sendWS = obj => {
      let encoded;
      try { encoded = JSON.stringify(obj); } catch { return; }
      if (!encoded || byteLen(encoded) > MAX_SIGNAL_MSG_BYTES) return;
      if (S.relaySession) {
        if (S.relayState === 'open' || S.relayState === 'connecting') {
          void postRelay({ op: 'send', session: S.relaySession, message: encoded });
        }
        return;
      }
      const openState = typeof WebSocket !== 'undefined' && WebSocket.OPEN !== undefined ? WebSocket.OPEN : 1;
      if (S.ws && S.ws.readyState === openState) {
        try { S.ws.send(encoded); } catch {}
      }
    };

    const broadcastStatus = () => {
      if (!S.joined) return;
      sendWS({
        kind: 'status',
        data: {
          muted: S.muted || !S.micTrack,
          video: Boolean(S.camTrack),
          sharing: Boolean(S.screenTrack),
        },
      });
    };

    const seedInitialPeers = () => {
      const list = [];
      const viewerName = session.viewerName || 'You';
      if (session.participants.length > 0) {
        for (const p of session.participants) {
          if (session.viewerId && p.id === session.viewerId) continue;
          list.push({
            id: p.id,
            name: p.name || 'Participant',
            isSelf: false,
            muted: false,
            video: false,
            speaking: false,
            state: session.offlineMode ? 'offline' : (S.joined ? 'connecting' : (session.state === 'ringing' ? 'ringing' : 'ready')),
          });
        }
      } else if (session.mode !== 'huddle') {
        list.push({
          id: 'remote',
          name: session.title || 'Participant',
          isSelf: false,
          muted: false,
          video: false,
          speaking: false,
          state: session.offlineMode ? 'offline' : (session.state === 'ringing' ? 'ringing' : (S.joined ? 'connecting' : 'ready')),
        });
      }
      if (session.mode === 'huddle' || list.length === 0) {
        list.push({
          id: 'self',
          name: viewerName,
          isSelf: true,
          muted: S.muted,
          video: S.cameraOn,
          speaking: false,
          state: session.offlineMode ? 'offline' : (S.joined ? 'connected' : 'ready'),
        });
      }
      S.seededPeers = list;
    };

    const updateTimer = () => {
      if (S.phase === 'ended') {
        timerEl.textContent = 'Ended';
        return;
      }
      if (!S.joined) {
        if (session.offlineMode) {
          timerEl.textContent = 'Offline';
        } else if (session.incoming) {
          timerEl.textContent = 'Incoming';
        } else {
          timerEl.textContent = 'Not joined';
        }
        return;
      }
      if (!session.offlineMode && session.state === 'ringing' && S.phase !== 'connected') {
        timerEl.textContent = 'Ringing\u2026';
        return;
      }
      const elapsed = Math.floor(Date.now() / 1000) - S.startedEpoch;
      timerEl.textContent = formatDuration(elapsed);
    };

    const renderPeers = () => {
      const isHuddle = session.mode === 'huddle';
      const items = [];
      let anyConnected = false;
      let anyRemoteVideo = false;
      let sharingPeer = { id: '', name: '' };

      if (S.hasLiveRoster) {
        S.peers.forEach(peer => {
          const hasRemoteVideo = Boolean(
            peer.stream && typeof peer.stream.getVideoTracks === 'function'
            && peer.stream.getVideoTracks().some(t => t.readyState === 'live')
            // A stopped picture leaves its last frame behind, so the frame counts
            // only while the other side has not said whether it sends one.
            && (peer.status?.video || peer.status?.sharing || peer.status?.screen
              || (typeof peer.status?.video !== 'boolean' && peer.videoEl && peer.videoEl.readyState >= 2)),
          );
          if (peer.state === 'connected') anyConnected = true;
          if (hasRemoteVideo) anyRemoteVideo = true;
          items.push({
            id: peer.id,
            name: peer.name || 'Participant',
            isSelf: false,
            muted: Boolean(peer.status?.muted),
            video: hasRemoteVideo,
            sharing: hasRemoteVideo && Boolean(peer.status?.sharing || peer.status?.screen),
            speaking: Boolean(peer.speaking) && !peer.status?.muted,
            peerRef: peer,
          });
        });
        if (isHuddle || items.length === 0) {
          items.push({
            id: 'self',
            name: session.viewerName || 'You',
            isSelf: true,
            muted: S.muted || !S.micTrack,
            video: Boolean(S.camTrack),
            speaking: !S.muted && Boolean(S.micTrack) && S.speaking,
          });
        }
      } else {
        for (const p of S.seededPeers) {
          items.push({
            ...p,
            muted: p.isSelf ? S.muted : p.muted,
            video: p.isSelf ? S.cameraOn : p.video,
          });
        }
      }

      S.hasRemoteVideo = anyRemoteVideo;

      const sigOpen = isSignalingOpen();
      if (S.joined && S.phase !== 'ended' && S.phase !== 'offline' && S.phase !== 'disconnected' && S.phase !== 'reconnecting') {
        if (anyConnected || (isHuddle && sigOpen && S.peers.size === 0 && S.hasLiveRoster)) {
          S.phase = 'connected';
        } else if (S.phase === 'connected') {
          S.phase = (!isHuddle && session.state === 'ringing') ? 'ringing' : 'connecting';
        }
      }

      const activeIds = new Set();
      for (const item of items) {
        activeIds.add(item.id);
        let entry = tileCache.get(item.id);
        if (!entry) {
          const tile = el('div', '', {
            class: 'gfw-rtc-tile',
            'data-peer-id': item.id,
            'data-self': item.isSelf ? 'true' : 'false',
            'data-speaking': item.speaking ? 'true' : 'false',
          });
          const avatar = el('div', initialsFor(item.name), { class: 'gfw-rtc-avatar' });
          const caption = el('span', '', { class: 'gfw-rtc-caption' });
          tile.append(avatar, caption);
          entry = { tile, avatar, caption, videoEl: null, zoom: null, zoomEl: null };
          tileCache.set(item.id, entry);
          gridEl.append(tile);
        }

        entry.tile.setAttribute('data-self', item.isSelf ? 'true' : 'false');
        entry.tile.setAttribute('data-speaking', item.speaking ? 'true' : 'false');

        const wantVideoEl = (item.video && item.peerRef && item.peerRef.videoEl) ? item.peerRef.videoEl : null;
        if (wantVideoEl) {
          entry.avatar.hidden = true;
          if (entry.videoEl !== wantVideoEl) {
            if (entry.videoEl) entry.videoEl.remove();
            entry.tile.append(wantVideoEl, entry.caption);
            entry.videoEl = wantVideoEl;
          }
        } else {
          if (entry.videoEl) {
            entry.videoEl.remove();
            entry.videoEl = null;
          }
          entry.avatar.textContent = initialsFor(item.name);
          entry.avatar.hidden = false;
        }

        const prefix = item.muted ? '[Muted] ' : (item.speaking ? '[Speaking] ' : '');
        const label = item.isSelf ? `${item.name} (You)` : item.name;
        const sharing = Boolean(item.sharing && wantVideoEl);
        entry.caption.textContent = sharing ? `${prefix}${item.name} is sharing their screen` : prefix + label;
        // A shared screen is shown whole and large, and can be zoomed.
        entry.tile.setAttribute('data-sharing', sharing ? 'true' : 'false');
        if (sharing && (!entry.zoom || entry.zoomVideo !== wantVideoEl)) {
          if (entry.zoomEl) entry.zoomEl.remove();
          const zoom = attachZoom(entry.tile, wantVideoEl);
          const zoomOut = el('button', '\u2212', { type: 'button', 'aria-label': 'Zoom out', 'data-gfw-rtc-zoom-out': '' });
          const zoomIn = el('button', '+', { type: 'button', 'aria-label': 'Zoom in', 'data-gfw-rtc-zoom-in': '' });
          zoomOut.addEventListener('click', () => zoom.zoomBy(1 / 1.5));
          zoomIn.addEventListener('click', () => zoom.zoomBy(1.5));
          entry.zoomEl = el('div', '', { class: 'gfw-rtc-zoom' });
          entry.zoomEl.append(zoomOut, zoomIn);
          entry.zoom = zoom;
          entry.zoomVideo = wantVideoEl;
        }
        if (entry.zoom) {
          entry.zoom.enable(sharing);
          if (sharing) entry.tile.append(entry.zoomEl); else entry.zoomEl.remove();
        }
        if (sharing) sharingPeer = { id: item.id, name: item.name };
      }

      // Says once who started sharing, and takes the words back when they stop.
      const shareNotice = name => `${name} is sharing their screen. Pinch or use the zoom buttons to read it.`;
      if (sharingPeer.id !== S.sharingPeer) {
        if (S.sharingPeerNotice && S.notice === S.sharingPeerNotice) S.notice = '';
        S.sharingPeer = sharingPeer.id;
        S.sharingPeerNotice = sharingPeer.id ? shareNotice(sharingPeer.name) : '';
        if (sharingPeer.id) S.notice = S.sharingPeerNotice;
      }

      for (const [id, entry] of tileCache.entries()) {
        if (!activeIds.has(id)) {
          entry.tile.remove();
          tileCache.delete(id);
        }
      }

      const orderMismatch = gridEl.children.length !== items.length
        || items.some((it, i) => gridEl.children[i] !== tileCache.get(it.id)?.tile);
      if (orderMismatch) {
        for (const it of items) {
          const entry = tileCache.get(it.id);
          if (entry) gridEl.append(entry.tile);
        }
      }

      gridEl.setAttribute('data-cols', items.length <= 2 ? '1' : '2');
      return items.length;
    };

    const renderChrome = peerCount => {
      const isHuddle = session.mode === 'huddle';
      const isRinging = session.incoming;
      const canJoin = !S.joined && S.phase !== 'ended' && !session.offlineMode && hasSignalingTarget(session);
      const wantsVideoOption = session.startVideo || session.kind === 'video';

      titleEl.textContent = session.title || (isHuddle ? 'Huddle' : 'Voice Call');
      endAllBtn.hidden = !session.canEndAll;
      const leaveText = (!S.joined && isRinging) ? 'Decline' : (isHuddle ? 'Leave' : 'End');
      leaveBtn.textContent = leaveText;
      leaveBtn.setAttribute('aria-label', (!S.joined && isRinging) ? 'Decline call' : (isHuddle ? 'Leave huddle' : 'End call'));

      const hasVideo = S.cameraOn || Boolean(S.camTrack) || S.hasRemoteVideo;
      modeBadgeEl.textContent = hasVideo
        ? (isHuddle ? 'Huddle \u00b7 Video' : 'Video')
        : (isHuddle ? 'Huddle' : 'Voice');

      const conn = session.connectionLabel || (session.offlineMode ? 'Offline' : 'Live');
      const count = Math.max(peerCount, session.participants.length || 1);
      let statusText = isHuddle ? 'Joining Huddle\u2026' : session.state === 'ringing' ? 'Ringing\u2026' : 'Connecting\u2026';
      let tone = 'indigo';
      if (S.phase === 'connected') {
        statusText = isHuddle
          ? `Huddle \u00b7 ${count} ${count === 1 ? 'person' : 'people'}`
          : `Connected \u00b7 ${conn}`;
        tone = 'emerald';
      } else if (S.phase === 'ready') {
        statusText = isHuddle ? 'Ready to Join Huddle' : 'Ready to Join';
        tone = 'indigo';
      } else if (S.phase === 'offline') {
        statusText = 'Offline Mode \u00b7 Not Connected';
        tone = 'amber';
      } else if (S.phase === 'ended') {
        statusText = 'Ended';
        tone = 'muted';
      } else if (S.phase === 'disconnected') {
        statusText = 'Disconnected';
        tone = 'crimson';
      } else if (S.phase === 'ringing') {
        statusText = S.joined ? 'Ringing\u2026' : 'Incoming Call';
        tone = 'amber';
      } else if (S.phase === 'reconnecting') {
        statusText = 'Reconnecting\u2026';
        tone = 'amber';
      }
      const noRoute = S.joined && (S.phase === 'connecting' || S.phase === 'ringing')
        && S.peers.size > 0 && [...S.peers.values()].every(peer => peer.pc && peer.noCandidates);
      if (noRoute) {
        statusText = 'No media connection';
        tone = 'amber';
      }
      statusPill.setAttribute('data-tone', tone);
      statusTextEl.textContent = statusText;

      const notice = S.notice || (noRoute ? 'Check your network or browser settings, then rejoin the call.' : '');
      noticeEl.textContent = notice;
      noticeEl.hidden = !notice;

      joinBtn.hidden = !canJoin;
      const joinLabel = isRinging ? 'Answer' : (isHuddle ? 'Join Huddle' : 'Join Call');
      joinBtn.textContent = joinLabel;
      joinBtn.setAttribute('aria-label', isRinging ? 'Answer call' : (isHuddle ? 'Join huddle' : 'Join call'));
      joinVideoBtn.hidden = !(canJoin && isRinging && wantsVideoOption);

      muteBtn.hidden = S.phase === 'ended';
      muteBtn.textContent = S.muted ? 'Unmute' : 'Mute';
      muteBtn.setAttribute('aria-pressed', S.muted ? 'true' : 'false');
      muteBtn.setAttribute('aria-label', S.muted ? 'Unmute microphone' : 'Mute microphone');

      cameraBtn.hidden = !S.joined && !session.offlineMode;
      cameraBtn.textContent = S.cameraOn ? 'Cam On' : 'Cam Off';
      cameraBtn.setAttribute('aria-pressed', S.cameraOn ? 'true' : 'false');
      cameraBtn.setAttribute('aria-label', S.cameraOn ? 'Turn camera off' : 'Turn camera on');
      const sharing = Boolean(S.screenTrack);
      cameraBtn.disabled = S.isFlipping || sharing || S.isSharingBusy;
      if (sharing) cameraBtn.setAttribute('aria-label', 'Camera is off while you share your screen');
      shareBtn.hidden = !(S.joined && !S.over && canShareScreen());
      shareBtn.disabled = S.isSharingBusy || S.isFlipping || S.acquiring;
      shareBtn.textContent = sharing ? 'Stop sharing' : 'Share screen';
      shareBtn.setAttribute('aria-pressed', sharing ? 'true' : 'false');
      shareBtn.setAttribute('aria-label', sharing ? 'Stop sharing your screen' : 'Share your screen');
      sharingEl.hidden = !sharing;
      root.setAttribute('data-sharing', sharing ? 'true' : 'false');

      // One microphone leaves nothing to choose.
      const showMics = session.microphoneChoice && S.mics.length > 1 && S.phase !== 'ended' && !S.over && !session.offlineMode;
      micWrap.hidden = !showMics;
      const currentMic = S.mics.some(m => m.id === S.micId) ? S.micId : '';
      const micKey = currentMic + '\n' + S.mics.map(m => m.id + '\n' + m.label).join('\n');
      if (S.micListKey !== micKey) {
        S.micListKey = micKey;
        const option = (label, id) => el('option', label, id === currentMic ? { value: id, selected: '' } : { value: id });
        micSelect.replaceChildren(option('System default', ''), ...S.mics.map(m => option(m.label, m.id)));
      }
      micSelect.value = currentMic;
      micSelect.disabled = S.isSwitchingMic === true || S.acquiring;
      flipBtn.hidden = !S.cameraOn || (!S.joined && !session.offlineMode);
      flipBtn.disabled = !S.cameraOn || S.isFlipping || S.isTogglingCamera;

      pipEl.hidden = !S.cameraOn || !S.camTrack || S.isFlipping;
      pipEl.setAttribute('data-facing', S.facingMode);
      pipLabelEl.textContent = S.facingMode === 'environment' ? 'Back camera' : 'Front camera';
    };

    const syncUI = () => {
      if (disposed) return;
      const count = renderPeers();
      renderChrome(count);
      updateTimer();
    };

    // ---- WebRTC Peer & Signaling Engine ----

    const remotePolite = info => (
      Boolean(S.self) && (info.order > S.self.order || (info.order === S.self.order && info.id > S.self.id))
    );

    const closePeerPC = peer => {
      if (peer.fallbackTimer) {
        clearTimeout(peer.fallbackTimer);
        peer.fallbackTimer = 0;
      }
      if (peer.pc) {
        try { peer.pc.close(); } catch {}
        peer.pc = null;
      }
    };

    const createPeerPC = peer => {
      closePeerPC(peer);
      if (typeof RTCPeerConnection !== 'function') return;
      const pc = new RTCPeerConnection({ iceServers: S.iceServers || [] });
      peer.pc = pc;
      peer.makingOffer = false;
      peer.settingRemoteAnswer = false;
      peer.sawRemote = false;
      peer.restartedIce = false;
      peer.pendingIce = [];
      peer.state = pc.connectionState || 'new';

      const makeOffer = () => {
        if (disposed || peer.pc !== pc) return;
        peer.makingOffer = true;
        Promise.resolve(pc.setLocalDescription())
          .then(() => {
            if (!disposed && peer.pc === pc) {
              sendWS({ kind: 'signal', to: peer.id, type: 'offer', data: { sdp: pc.localDescription } });
            }
          })
          .catch(() => {})
          .finally(() => { peer.makingOffer = false; });
      };

      pc.onnegotiationneeded = () => {
        if (disposed || peer.pc !== pc) return;
        if (!peer.polite && !pc.remoteDescription) {
          if (!peer.fallbackTimer) {
            peer.fallbackTimer = setTimeout(() => {
              peer.fallbackTimer = 0;
              if (!disposed && peer.pc === pc && !peer.sawRemote && !pc.remoteDescription && pc.signalingState === 'stable') makeOffer();
            }, 1500);
          }
          return;
        }
        makeOffer();
      };

      // A browser with no usable network route can finish gathering and
      // stay in "new" indefinitely without a connection failure event.
      peer.noCandidates = false;
      pc.onicegatheringstatechange = () => {
        if (disposed || peer.pc !== pc) return;
        const sdp = pc.localDescription?.sdp;
        peer.noCandidates = pc.iceGatheringState === 'complete' && !!sdp && !/^a=candidate:/m.test(sdp);
        syncUI();
      };

      pc.onicecandidate = ev => {
        if (disposed || peer.pc !== pc) return;
        if (ev && ev.candidate) {
          const cand = typeof ev.candidate.toJSON === 'function' ? ev.candidate.toJSON() : ev.candidate;
          sendWS({ kind: 'signal', to: peer.id, type: 'ice', data: { candidate: cand } });
        }
      };

      pc.ontrack = ev => {
        if (disposed || peer.pc !== pc) return;
        const track = ev && ev.track;
        if (!track || !peer.stream) return;
        for (const old of peer.stream.getTracks()) {
          if (old.kind === track.kind && old !== track) peer.stream.removeTrack(old);
        }
        if (!peer.stream.getTracks().includes(track)) peer.stream.addTrack(track);
        peer.videoEl.srcObject = peer.stream;
        peer.audioEl.srcObject = peer.stream;
        if (typeof peer.videoEl.play === 'function') peer.videoEl.play().catch(() => {});
        if (typeof peer.audioEl.play === 'function') peer.audioEl.play().catch(() => {});
        if (track.kind === 'audio') {
          if (peer.level && peer.level.src && typeof peer.level.src.disconnect === 'function') {
            peer.level.src.disconnect();
          }
          peer.level = attachAnalyser(track);
        }
        if (typeof track.addEventListener === 'function') {
          track.addEventListener('ended', () => {
            peer.stream.removeTrack(track);
            syncUI();
          });
        }
        syncUI();
      };

      pc.onconnectionstatechange = () => {
        if (disposed || peer.pc !== pc) return;
        peer.state = pc.connectionState;
        if (pc.connectionState === 'connected') {
          peer.noCandidates = false;
          peer.restartedIce = false;
        } else if (pc.connectionState === 'failed' && !peer.restartedIce && typeof pc.restartIce === 'function') {
          peer.restartedIce = true;
          try { pc.restartIce(); } catch {}
        }
        syncUI();
      };

      if (S.localStream && typeof S.localStream.getTracks === 'function') {
        for (const track of S.localStream.getTracks()) {
          try { pc.addTrack(track, S.localStream); } catch {}
        }
      }
    };

    const addOrUpdatePeer = info => {
      if (!info || !info.id || (S.self && info.id === S.self.id)) return;
      let peer = S.peers.get(info.id);
      if (!peer) {
        if (S.peers.size >= MAX_PEERS) return;
        const videoEl = el('video', '', { class: 'gfw-rtc-video', autoplay: '', playsinline: '', muted: '' });
        const audioEl = el('audio', '', { autoplay: '' });
        audioSinkEl.append(audioEl);
        peer = {
          id: info.id,
          name: info.name || info.displayName || 'Participant',
          order: info.order || 0,
          status: info.status || {},
          polite: remotePolite(info),
          stream: typeof MediaStream === 'function' ? new MediaStream() : null,
          videoEl,
          audioEl,
          pc: null,
          pendingIce: [],
          signalChain: Promise.resolve(),
          signalDepth: 0,
          fallbackTimer: 0,
          level: null,
          speaking: false,
          state: 'connecting',
        };
        S.peers.set(info.id, peer);
        createPeerPC(peer);
      } else {
        peer.name = info.name || info.displayName || peer.name;
        peer.order = info.order || peer.order;
        peer.polite = remotePolite(info);
        if (info.status) peer.status = info.status;
        if (!peer.pc || peer.pc.connectionState === 'failed' || peer.pc.connectionState === 'closed') {
          createPeerPC(peer);
        }
      }
    };

    const removePeer = id => {
      const peer = S.peers.get(id);
      if (!peer) return;
      closePeerPC(peer);
      if (peer.level && peer.level.src && typeof peer.level.src.disconnect === 'function') {
        peer.level.src.disconnect();
      }
      if (peer.videoEl) {
        peer.videoEl.srcObject = null;
        peer.videoEl.remove();
      }
      if (peer.audioEl) {
        peer.audioEl.srcObject = null;
        peer.audioEl.remove();
      }
      S.peers.delete(id);
    };

    const enqueueSignal = (p, gen) => {
      const peer = S.peers.get(p.from);
      if (!peer || !p.data || peer.signalDepth >= MAX_SIGNAL_QUEUE) return;
      peer.signalDepth++;
      peer.signalChain = (peer.signalChain || Promise.resolve())
        .then(() => handleSignal(p, gen))
        .catch(() => {})
        .finally(() => { peer.signalDepth = Math.max(0, peer.signalDepth - 1); });
    };

    const handleSignal = async (p, gen) => {
      if (disposed || gen !== S.generation) return;
      const peer = S.peers.get(p.from);
      if (!peer || !peer.pc || !p.data) return;
      const pc = peer.pc;
      const localPolite = !peer.polite;

      if (p.type === 'offer' || p.type === 'answer') {
        const desc = p.data.sdp || p.data;
        if (!desc || !desc.type) return;
        if (typeof desc.sdp === 'string' && byteLen(desc.sdp) > MAX_SDP_BYTES) return;
        peer.sawRemote = true;
        const offerCollision = (p.type === 'offer') && (peer.makingOffer || pc.signalingState !== 'stable');
        if (!localPolite && offerCollision) return;

        peer.settingRemoteAnswer = (p.type === 'answer');
        try {
          if (offerCollision && pc.signalingState !== 'stable') {
            await pc.setLocalDescription({ type: 'rollback' });
          }
          if (disposed || gen !== S.generation || peer.pc !== pc) return;
          await pc.setRemoteDescription(desc);
          if (peer.fallbackTimer) {
            clearTimeout(peer.fallbackTimer);
            peer.fallbackTimer = 0;
          }
          while (peer.pendingIce.length > 0 && peer.pc === pc) {
            const cand = peer.pendingIce.shift();
            await Promise.resolve(pc.addIceCandidate(cand)).catch(() => {});
          }
          if (p.type === 'offer' && !disposed && gen === S.generation && peer.pc === pc) {
            await pc.setLocalDescription();
            sendWS({ kind: 'signal', to: peer.id, type: 'answer', data: { sdp: pc.localDescription } });
          }
        } catch {
          // Glare or closed peer connection
        } finally {
          peer.settingRemoteAnswer = false;
        }
        return;
      }

      if (p.type === 'ice') {
        const cand = p.data.candidate || p.data;
        if (!cand) return;
        let candSize = 0;
        try { candSize = byteLen(typeof cand === 'string' ? cand : JSON.stringify(cand)); } catch { return; }
        if (candSize > MAX_ICE_BYTES) return;
        if (!pc.remoteDescription) {
          if (peer.pendingIce.length < MAX_PENDING_ICE) {
            peer.pendingIce.push(cand);
          }
        } else {
          await Promise.resolve(pc.addIceCandidate(cand)).catch(() => {});
        }
      }
    };

    const applyIceServers = servers => {
      S.iceServers = Array.isArray(servers) ? servers : [];
      S.peers.forEach(peer => {
        if (peer.pc && typeof peer.pc.setConfiguration === 'function') {
          try { peer.pc.setConfiguration({ iceServers: S.iceServers }); } catch {}
        }
      });
    };

    const handleSignalingEnvelope = (rawData, gen) => {
      if (disposed || gen !== S.generation) return;
      if (typeof rawData !== 'string' || byteLen(rawData) > MAX_SIGNAL_MSG_BYTES) return;
      let env;
      try { env = JSON.parse(rawData); } catch { return; }
      if (!env || typeof env !== 'object') return;
      // Reset reconnect counter ONLY after receiving a valid server message.
      S.reconnectAttempt = 0;
      const p = env.payload || {};
      switch (env.type) {
        case 'snapshot': {
          S.self = p.self || null;
          S.hasLiveRoster = true;
          if (S.notice && S.notice.startsWith('Signaling')) S.notice = '';
          applyIceServers(p.iceServers || []);
          const keep = new Set();
          for (const info of (p.peers || [])) {
            keep.add(info.id);
            addOrUpdatePeer(info);
          }
          S.peers.forEach((_, id) => { if (!keep.has(id)) removePeer(id); });
          broadcastStatus();
          syncUI();
          break;
        }
        case 'roster': {
          S.hasLiveRoster = true;
          const keep = new Set();
          for (const info of (p.peers || [])) {
            if (S.self && info.id === S.self.id) continue;
            keep.add(info.id);
            addOrUpdatePeer(info);
          }
          S.peers.forEach((_, id) => { if (!keep.has(id)) removePeer(id); });
          syncUI();
          break;
        }
        case 'join':
          S.hasLiveRoster = true;
          addOrUpdatePeer(p);
          syncUI();
          break;
        case 'leave':
          removePeer(p.id);
          syncUI();
          break;
        case 'status': {
          const peer = S.peers.get(p.id);
          if (peer) {
            peer.status = p.status || {};
            syncUI();
          }
          break;
        }
        case 'iceServers':
          applyIceServers(p.iceServers || []);
          break;
        case 'signal':
          enqueueSignal(p, gen);
          break;
      }
    };

    const acquireMedia = async (wantVideo, gen) => {
      const md = typeof navigator !== 'undefined' ? navigator.mediaDevices : null;
      if (!md || typeof md.getUserMedia !== 'function') {
        if (disposed || gen !== S.generation) return;
        S.notice = 'Listen-only mode \u00b7 camera and microphone unavailable here';
        S.muted = true;
        S.cameraOn = false;
        syncUI();
        return;
      }
      ensureAudioContext();
      try {
        const stream = await openMicrophone(md, wantVideo ? { facingMode: S.facingMode } : false);
        if (disposed || gen !== S.generation) {
          stopStream(stream);
          return;
        }
        const a = stream.getAudioTracks()[0];
        if (a) {
          S.micTrack = a;
          S.micTrack.enabled = !S.muted;
          if (S.localStream) S.localStream.addTrack(a);
          S.localLevel = attachAnalyser(a);
          watchMicTrack(a);
        }
        const v = stream.getVideoTracks()[0];
        if (v) {
          S.camTrack = v;
          S.cameraOn = true;
          if (S.localStream) S.localStream.addTrack(v);
          if (typeof MediaStream === 'function') selfVideoEl.srcObject = new MediaStream([v]);
          if (typeof selfVideoEl.play === 'function') selfVideoEl.play().catch(() => {});
        } else {
          S.cameraOn = false;
        }
        S.notice = S.micMissing ? MIC_GONE_NOTICE : '';
      } catch {
        if (disposed || gen !== S.generation) return;
        if (wantVideo) {
          try {
            const audioOnly = await openMicrophone(md, false);
            if (disposed || gen !== S.generation) {
              stopStream(audioOnly);
              return;
            }
            const a = audioOnly.getAudioTracks()[0];
            if (a) {
              S.micTrack = a;
              S.micTrack.enabled = !S.muted;
              if (S.localStream) S.localStream.addTrack(a);
              S.localLevel = attachAnalyser(a);
              watchMicTrack(a);
            }
            S.cameraOn = false;
            S.notice = 'Camera unavailable \u00b7 audio only';
          } catch {
            if (disposed || gen !== S.generation) return;
            S.muted = true;
            S.cameraOn = false;
            S.notice = 'Listen-only mode \u00b7 microphone permission needed';
          }
        } else {
          S.muted = true;
          S.cameraOn = false;
          S.notice = 'Listen-only mode \u00b7 microphone permission needed';
        }
      }
      syncUI();
      // The browser gives the names once the microphone is allowed.
      void refreshMics();
    };

    const stopMedia = () => {
      S.camOpSeq++;
      S.peers.forEach((_, id) => removePeer(id));
      S.peers.clear();
      tileCache.clear();
      gridEl.replaceChildren();
      if (S.localStream && typeof S.localStream.getTracks === 'function') {
        for (const t of S.localStream.getTracks()) {
          try { t.stop(); } catch {}
          try { S.localStream.removeTrack(t); } catch {}
        }
      }
      S.micTrack = null;
      S.camTrack = null;
      S.screenTrack = null;
      S.isSharingBusy = false;
      S.camBeforeShare = false;
      S.sharingPeer = '';
      S.sharingPeerNotice = '';
      S.micOpSeq++;
      S.isSwitchingMic = false;
      S.acquiring = false;
      S.localLevel = null;
      S.speaking = false;
      S.hasRemoteVideo = false;
      S.isFlipping = false;
      S.isTogglingCamera = false;
      selfVideoEl.srcObject = null;
    };

    // The connection closed for good. The call is over, so nothing
    // may keep the microphone or camera until the person leaves the stage.
    const releaseMedia = () => {
      stopMedia();
      S.over = true;
      S.muted = true;
      S.cameraOn = false;
    };

    const connectRelay = gen => {
      const sigSession = session.signalingSession;
      if (disposed || gen !== S.generation || !isValidSignalingSession(sigSession)) return;
      S.relaySession = sigSession;
      S.relayState = 'connecting';
      S.phase = 'connecting';
      S.lostPolls = S.pollPause = 0;
      syncUI();

      void postRelay({ op: 'connect', session: sigSession }).then(res => {
        if (disposed || gen !== S.generation || S.relaySession !== sigSession) return;
        if (!res || !res.ok) {
          S.relayState = 'closed';
          S.phase = 'disconnected';
          S.notice = (res && res.error) ? res.error : 'Signaling unavailable';
          releaseMedia();
          syncUI();
          return;
        }
        S.relayState = res.state || 'connecting';
        const runPoll = () => {
          if (disposed || gen !== S.generation || S.relaySession !== sigSession || S.pollInFlight) return;
          if (S.pollPause > 0) { S.pollPause--; return; }
          S.pollInFlight = true;
          void postRelay({ op: 'poll', session: sigSession }).then(pRes => {
            S.pollInFlight = false;
            if (disposed || gen !== S.generation || S.relaySession !== sigSession) return;
            if (!pRes && S.lostPolls < MAX_LOST_POLLS) {
              S.pollPause = LOST_POLL_PAUSE;
              if (++S.lostPolls === 2) {
                S.phaseBeforeLoss = S.phase;
                S.phase = 'reconnecting';
                S.notice = 'Signaling disconnected \u00b7 retrying\u2026';
                syncUI();
              }
              return;
            }
            if (!pRes || !pRes.ok) {
              S.relayState = 'closed';
              S.phase = 'disconnected';
              S.notice = (pRes && pRes.error) ? pRes.error : 'Signaling disconnected';
              releaseMedia();
              if (S.pollTimer) { clearInterval(S.pollTimer); S.pollTimer = 0; }
              syncUI();
              return;
            }
            if (S.lostPolls > 1) {
              S.phase = S.phaseBeforeLoss;
              S.notice = '';
              syncUI();
            }
            S.lostPolls = 0;
            S.relayState = pRes.state || S.relayState;
            if (Array.isArray(pRes.messages)) {
              for (const rawMsg of pRes.messages) {
                handleSignalingEnvelope(rawMsg, gen);
              }
            }
            if (pRes.state === 'reconnecting') {
              S.phase = 'reconnecting';
              S.notice = pRes.error || 'Signaling disconnected \u00b7 retrying\u2026';
              syncUI();
            } else if (pRes.state === 'closed') {
              S.phase = 'disconnected';
              S.notice = pRes.error || (pRes.closeCode ? closedNotice(pRes.closeCode) : 'Signaling disconnected');
              releaseMedia();
              if (S.pollTimer) { clearInterval(S.pollTimer); S.pollTimer = 0; }
              syncUI();
            }
          });
        };
        runPoll();
        S.pollTimer = setInterval(runPoll, 80);
      });
    };

    const connectWS = gen => {
      if (disposed || gen !== S.generation) return;
      if (isValidSignalingSession(session.signalingSession)) {
        connectRelay(gen);
        return;
      }
      if (!session.wsUrl || !isValidWSURL(session.wsUrl)) return;
      if (typeof WebSocket !== 'function') {
        S.phase = 'disconnected';
        S.notice = 'WebSocket unavailable in this environment';
        syncUI();
        return;
      }
      S.phase = S.reconnectAttempt > 0 ? 'reconnecting' : 'connecting';
      syncUI();
      const ws = new WebSocket(session.wsUrl);
      S.ws = ws;

      ws.onopen = () => {
        if (disposed || gen !== S.generation || S.ws !== ws) return;
        // Reconnect attempt counter resets only after a valid server message.
      };

      ws.onmessage = ev => {
        if (disposed || gen !== S.generation || S.ws !== ws) return;
        handleSignalingEnvelope(ev ? ev.data : '', gen);
      };

      ws.onclose = ev => {
        if (disposed || gen !== S.generation || S.ws !== ws) return;
        const code = ev && typeof ev.code === 'number' ? ev.code : 1006;
        if (TERMINAL_WS_CODES.has(code)) {
          S.phase = 'disconnected';
          S.notice = closedNotice(code);
          releaseMedia();
          syncUI();
          return;
        }
        if (S.reconnectAttempt >= MAX_RECONNECT_ATTEMPTS) {
          S.phase = 'disconnected';
          S.notice = 'Signaling disconnected \u00b7 reconnect limit reached';
          releaseMedia();
          syncUI();
          return;
        }
        S.phase = 'reconnecting';
        S.notice = `Signaling disconnected (code ${code}) \u00b7 retrying\u2026`;
        syncUI();
        const delay = Math.min(8000, 600 * Math.pow(2, S.reconnectAttempt++));
        S.reconnectTimer = setTimeout(() => connectWS(gen), delay);
      };
    };

    const teardownEngine = () => {
      S.generation++;
      S.joined = false;
      if (S.reconnectTimer) { clearTimeout(S.reconnectTimer); S.reconnectTimer = 0; }
      if (S.pollTimer) { clearInterval(S.pollTimer); S.pollTimer = 0; }
      S.pollInFlight = false;
      if (S.clockTimer) { clearInterval(S.clockTimer); S.clockTimer = 0; }
      if (S.levelTimer) { clearInterval(S.levelTimer); S.levelTimer = 0; }
      if (S.relaySession) {
        const closingSession = S.relaySession;
        S.relaySession = '';
        S.relayState = 'closed';
        void postRelay({ op: 'close', session: closingSession }, true);
      }
      if (S.ws) {
        const ws = S.ws;
        S.ws = null;
        try { ws.close(1000, 'hangup'); } catch {}
      }
      stopMedia();
      S.over = false;
      if (S.audioCtx && typeof S.audioCtx.close === 'function') {
        try { S.audioCtx.close(); } catch {}
      }
      S.audioCtx = null;
    };

    const joinCall = wantVideo => {
      if (disposed || S.joined || S.phase === 'ended' || session.offlineMode) return;
      if (!hasSignalingTarget(session)) {
        S.phase = 'disconnected';
        S.notice = 'Signaling unavailable \u2014 reconnect to join this call';
        syncUI();
        return;
      }
      const gen = S.generation;
      S.joined = true;
      S.acquiring = true;
      S.cameraOn = Boolean(wantVideo);
      S.startedEpoch = resolveStartEpoch(session);
      S.reconnectAttempt = 0;
      S.phase = 'connecting';
      S.notice = '';
      seedInitialPeers();
      syncUI();

      S.clockTimer = setInterval(() => {
        if (!disposed && gen === S.generation) updateTimer();
      }, 1000);

      S.levelTimer = setInterval(() => {
        if (disposed || gen !== S.generation) return;
        let changed = false;
        const localNow = !S.muted && Boolean(S.micTrack) && isLoud(S.localLevel);
        if (localNow !== S.speaking) {
          S.speaking = localNow;
          changed = true;
        }
        S.peers.forEach(peer => {
          const loud = !peer.status?.muted && isLoud(peer.level);
          if (loud !== peer.speaking) {
            peer.speaking = loud;
            changed = true;
          }
        });
        if (changed) syncUI();
      }, 220);

      void acquireMedia(S.cameraOn, gen).finally(() => {
        if (disposed || gen !== S.generation) return;
        S.acquiring = false;
        syncUI();
        connectWS(gen);
      });
    };

    // The first sight of a token uses it up, also when the stage can't join
    // now. A later update, visit or reload must not open the microphone.
    const joinWithToken = () => {
      if (session.joinToken && firstSight(session.joinToken) && document.visibilityState !== 'hidden' && foregroundAction && session.joinToken.startsWith(foregroundAction + '.')
          && !S.joined && (S.phase === 'ready' || S.phase === 'ringing')) joinCall(session.startVideo);
    };
    const prepareSession = () => {
      S.joined = false;
      S.startedEpoch = resolveStartEpoch(session);
      S.muted = false;
      S.cameraOn = false;
      S.facingMode = 'user';
      S.hasLiveRoster = false;
      S.reconnectAttempt = 0;
      S.notice = '';
      seedInitialPeers();

      if (session.state === 'ended') {
        S.phase = 'ended';
        S.notice = 'Call ended';
        syncUI();
        return;
      }

      if (session.offlineMode) {
        S.phase = 'offline';
        S.notice = 'Offline mode \u2014 connect to a signaling server for live audio and video';
        syncUI();
        return;
      }

      if (!hasSignalingTarget(session)) {
        S.phase = 'disconnected';
        S.notice = 'Signaling unavailable \u2014 reconnect to join this call';
        syncUI();
        return;
      }

      // Media and signaling wait for Join or Answer, unless the session has a new joinToken.
      S.phase = session.incoming ? 'ringing' : 'ready';
      S.notice = session.incoming
        ? 'Tap Answer to connect your microphone and join this call'
        : (session.mode === 'huddle'
          ? 'Tap Join Huddle to connect your microphone'
          : 'Tap Join Call to connect your microphone');
      syncUI();
      joinWithToken();
    };

    // ---- Screen sharing ----

    // Puts one video track on the wire in place of another. A browser peer
    // sends the screen while sharing, else the camera, else nothing.
    const swapVideo = (from, to) => {
      if (S.localStream) {
        if (from) { try { S.localStream.removeTrack(from); } catch {} }
        if (to) S.localStream.addTrack(to);
      }
      S.peers.forEach(peer => {
        const pc = peer.pc;
        if (!pc || typeof pc.getSenders !== 'function') return;
        const add = () => { if (to && S.localStream) { try { pc.addTrack(to, S.localStream); } catch {} } };
        const sender = from ? pc.getSenders().find(x => x.track === from) : null;
        if (sender && to && typeof sender.replaceTrack === 'function') {
          Promise.resolve(sender.replaceTrack(to)).catch(() => {
            if (disposed || peer.pc !== pc) return;
            try { pc.removeTrack(sender); } catch {}
            add();
          });
        } else {
          if (sender) { try { pc.removeTrack(sender); } catch {} }
          add();
        }
      });
    };

    const stopShare = bySystem => {
      const track = S.screenTrack;
      if (!track) return;
      S.screenTrack = null;
      swapVideo(track, null);
      try { track.stop(); } catch {}
      const restoreCamera = S.camBeforeShare && S.joined && !S.over && !disposed;
      S.camBeforeShare = false;
      S.notice = bySystem ? 'Screen sharing stopped' : '';
      broadcastStatus();
      syncUI();
      if (!restoreCamera || S.cameraOn) return;
      const gen = S.generation;
      void toggleCamera().then(() => {
        // Opening the camera clears the notice. The person still has to hear why sharing ended.
        if (bySystem && !disposed && gen === S.generation && !S.notice) {
          S.notice = 'Screen sharing stopped';
          syncUI();
        }
      });
    };

    const startShare = async () => {
      // A camera that is being flipped settles first.
      if (disposed || !S.joined || S.over || S.screenTrack || S.isSharingBusy || S.isFlipping || S.acquiring || !canShareScreen()) return;
      const gen = S.generation;
      S.isSharingBusy = true;
      syncUI();
      try {
        const stream = await mediaDevices().getDisplayMedia({
          video: { frameRate: { max: MAX_SHARE_FPS }, width: { max: MAX_SHARE_EDGE }, height: { max: MAX_SHARE_EDGE } },
          audio: false,
        });
        // The app may have turned sharing off while the browser was asking.
        if (disposed || gen !== S.generation || !S.joined || S.over || !canShareScreen()) {
          stopStream(stream);
          return;
        }
        const track = stream.getVideoTracks()[0];
        if (!track) {
          stopStream(stream);
          throw new Error('no screen track');
        }
        // The camera rests while the screen is shared and comes back after.
        const cam = S.camTrack;
        S.camBeforeShare = Boolean(cam) || S.isTogglingCamera;
        S.camOpSeq++;
        S.isTogglingCamera = false;
        S.camTrack = null;
        S.cameraOn = false;
        S.screenTrack = track;
        swapVideo(cam, track);
        if (cam) {
          try { cam.stop(); } catch {}
          selfVideoEl.srcObject = null;
        }
        // The browser's own Stop control ends the track.
        if (typeof track.addEventListener === 'function') {
          track.addEventListener('ended', () => { if (S.screenTrack === track) stopShare(true); });
        }
        S.notice = '';
      } catch (err) {
        if (disposed || gen !== S.generation) return;
        S.notice = err && err.name === 'NotAllowedError'
          ? 'Screen sharing was not allowed'
          : 'Screen sharing is not available here';
      } finally {
        if (!disposed && gen === S.generation) {
          S.isSharingBusy = false;
          broadcastStatus();
          syncUI();
        }
      }
    };

    // ---- Microphone choice ----

    // A microphone that is unplugged ends its track. The call goes on with the
    // default one and says so.
    const watchMicTrack = track => {
      if (!track || typeof track.addEventListener !== 'function') return;
      track.addEventListener('ended', () => {
        if (disposed || S.micTrack !== track || !S.joined || S.over || !session.microphoneChoice) return;
        void switchMic('', true);
      });
    };

    // Opens another microphone and puts it on every connection. The call stays
    // up, and someone who is muted stays muted.
    const switchMic = async (id, afterLoss) => {
      const previous = S.micId;
      S.micId = id;
      if (!afterLoss) saveMic(id);
      const md = mediaDevices();
      if (disposed || !S.joined || S.over || !md || typeof md.getUserMedia !== 'function') {
        syncUI();
        return;
      }
      const gen = S.generation;
      const seq = ++S.micOpSeq;
      S.isSwitchingMic = true;
      syncUI();
      try {
        const stream = await md.getUserMedia({ audio: id ? { deviceId: { exact: id } } : true, video: false });
        if (disposed || gen !== S.generation || seq !== S.micOpSeq) {
          stopStream(stream);
          return;
        }
        const next = stream.getAudioTracks()[0];
        if (!next) {
          stopStream(stream);
          throw new Error('no audio track');
        }
        const old = S.micTrack;
        next.enabled = !S.muted;
        S.micTrack = next;
        if (S.localStream) {
          if (old) { try { S.localStream.removeTrack(old); } catch {} }
          S.localStream.addTrack(next);
        }
        S.peers.forEach(peer => {
          const pc = peer.pc;
          if (!pc || typeof pc.getSenders !== 'function') return;
          const sender = old ? pc.getSenders().find(x => x.track === old) : null;
          if (sender && typeof sender.replaceTrack === 'function') {
            Promise.resolve(sender.replaceTrack(next)).catch(() => {});
          } else if (S.localStream) {
            try { pc.addTrack(next, S.localStream); } catch {}
          }
        });
        if (old) { try { old.stop(); } catch {} }
        if (S.localLevel && S.localLevel.src && typeof S.localLevel.src.disconnect === 'function') S.localLevel.src.disconnect();
        S.localLevel = attachAnalyser(next);
        watchMicTrack(next);
        S.notice = afterLoss ? MIC_GONE_NOTICE : '';
        if (old === null) broadcastStatus();
      } catch {
        if (disposed || gen !== S.generation || seq !== S.micOpSeq) return;
        if (afterLoss) {
          S.notice = 'The microphone was disconnected';
        } else {
          S.micId = previous;
          saveMic(previous);
          S.notice = 'Could not switch the microphone';
        }
      } finally {
        if (!disposed && gen === S.generation && seq === S.micOpSeq) {
          S.isSwitchingMic = false;
          syncUI();
          void refreshMics();
        }
      }
    };

    const onDeviceChange = () => {
      if (disposed) return;
      void refreshMics().then(() => {
        if (disposed || !S.joined || S.over || !S.micId || S.isSwitchingMic || S.acquiring) return;
        if (S.mics.length > 0 && !S.mics.some(m => m.id === S.micId)) void switchMic('', true);
      });
    };
    {
      const md = mediaDevices();
      if (md && typeof md.addEventListener === 'function') md.addEventListener('devicechange', onDeviceChange);
    }

    micSelect.addEventListener('change', () => {
      if (disposed) return;
      const id = typeof micSelect.value === 'string' ? micSelect.value : '';
      // While the call opens its first microphone a second one would be
      // added beside it, and Mute would reach only one of them.
      if (!session.microphoneChoice || S.acquiring || (id !== '' && !S.mics.some(m => m.id === id))) {
        syncUI();
        return;
      }
      if (id !== S.micId) void switchMic(id, false);
    });

    shareBtn.addEventListener('click', () => {
      if (S.screenTrack) stopShare(false); else void startShare();
    });

    // Controls
    joinBtn.addEventListener('click', () => {
      const wantVideo = session.incoming
        ? false
        : (session.startVideo || session.kind === 'video');
      joinCall(wantVideo);
    });

    joinVideoBtn.addEventListener('click', () => {
      joinCall(true);
    });

    muteBtn.addEventListener('click', () => {
      if (disposed) return;
      S.muted = !S.muted;
      if (S.micTrack) S.micTrack.enabled = !S.muted;
      if (S.muted) S.speaking = false;
      broadcastStatus();
      syncUI();
    });

    const toggleCamera = async () => {
      if (disposed || S.isFlipping || S.screenTrack || S.isSharingBusy) return;
      if (S.over || !S.joined && !session.offlineMode) return;
      const gen = S.generation;
      const opSeq = ++S.camOpSeq;
      const nextOn = !S.cameraOn;
      if (!nextOn) {
        S.cameraOn = false;
        S.isTogglingCamera = false;
        if (S.camTrack) {
          const old = S.camTrack;
          S.camTrack = null;
          if (S.localStream) S.localStream.removeTrack(old);
          S.peers.forEach(peer => {
            if (!peer.pc || typeof peer.pc.getSenders !== 'function') return;
            for (const sender of peer.pc.getSenders()) {
              if (sender.track === old) peer.pc.removeTrack(sender);
            }
          });
          try { old.stop(); } catch {}
          selfVideoEl.srcObject = null;
        }
        broadcastStatus();
        syncUI();
        return;
      }
      if (session.offlineMode) {
        S.cameraOn = true;
        syncUI();
        return;
      }
      const md = typeof navigator !== 'undefined' ? navigator.mediaDevices : null;
      if (!md || typeof md.getUserMedia !== 'function') {
        S.cameraOn = false;
        S.notice = 'Camera unavailable in this context';
        broadcastStatus();
        syncUI();
        return;
      }
      S.cameraOn = true;
      S.isTogglingCamera = true;
      syncUI();
      try {
        const stream = await openCameraStream(md, S.facingMode, S.facingMode === 'environment');
        if (disposed || gen !== S.generation || opSeq !== S.camOpSeq) {
          stopStream(stream);
          return;
        }
        const track = stream.getVideoTracks()[0];
        if (!track) {
          stopStream(stream);
          S.cameraOn = false;
          S.notice = 'Camera unavailable in this context';
          return;
        }
        if (S.camTrack && S.camTrack !== track) {
          const prev = S.camTrack;
          if (S.localStream) S.localStream.removeTrack(prev);
          try { prev.stop(); } catch {}
        }
        S.camTrack = track;
        S.cameraOn = true;
        if (S.localStream) S.localStream.addTrack(track);
        if (typeof MediaStream === 'function') selfVideoEl.srcObject = new MediaStream([track]);
        if (typeof selfVideoEl.play === 'function') selfVideoEl.play().catch(() => {});
        S.peers.forEach(peer => {
          if (peer.pc && S.localStream) {
            try { peer.pc.addTrack(track, S.localStream); } catch {}
          }
        });
        S.notice = '';
      } catch {
        if (disposed || gen !== S.generation || opSeq !== S.camOpSeq) return;
        S.cameraOn = false;
        S.notice = 'Camera permission denied or unavailable';
      } finally {
        if (opSeq === S.camOpSeq) {
          S.isTogglingCamera = false;
          if (!disposed && gen === S.generation) {
            broadcastStatus();
            syncUI();
          }
        }
      }
    };
    cameraBtn.addEventListener('click', toggleCamera);

    flipBtn.addEventListener('click', async () => {
      if (disposed || !S.joined || !S.cameraOn || S.isFlipping || S.isTogglingCamera) return;
      const gen = S.generation;
      const opSeq = ++S.camOpSeq;
      const prevFacing = S.facingMode;
      const nextFacing = prevFacing === 'user' ? 'environment' : 'user';
      const md = typeof navigator !== 'undefined' ? navigator.mediaDevices : null;
      if (!S.camTrack || !md || typeof md.getUserMedia !== 'function') {
        S.facingMode = nextFacing;
        syncUI();
        return;
      }

      const old = S.camTrack;
      const senders = [];
      S.peers.forEach(peer => {
        if (!peer.pc || typeof peer.pc.getSenders !== 'function') return;
        for (const sender of peer.pc.getSenders()) {
          if (sender.track === old) senders.push({ pc: peer.pc, sender });
        }
      });

      S.camTrack = null;
      if (S.localStream) S.localStream.removeTrack(old);
      selfVideoEl.srcObject = null;
      try { old.stop(); } catch {}

      S.facingMode = nextFacing;
      S.isFlipping = true;
      syncUI();

      const attachSwitchedTrack = nextTrack => {
        S.camTrack = nextTrack;
        S.cameraOn = true;
        if (S.localStream) S.localStream.addTrack(nextTrack);
        for (const entry of senders) {
          if (typeof entry.sender.replaceTrack === 'function') {
            Promise.resolve(entry.sender.replaceTrack(nextTrack)).catch(() => {});
          }
        }
        if (typeof MediaStream === 'function') selfVideoEl.srcObject = new MediaStream([nextTrack]);
        if (typeof selfVideoEl.play === 'function') selfVideoEl.play().catch(() => {});
        // A status sent during the flip said the camera was off.
        broadcastStatus();
      };

      try {
        await waitMs(120);
        if (disposed || gen !== S.generation || opSeq !== S.camOpSeq) return;
        const stream = await openCameraStream(md, nextFacing, true);
        if (disposed || gen !== S.generation || opSeq !== S.camOpSeq) {
          stopStream(stream);
          return;
        }
        const nextTrack = stream.getVideoTracks()[0];
        if (!nextTrack) {
          stopStream(stream);
          throw new Error('no video track');
        }
        attachSwitchedTrack(nextTrack);
        S.notice = '';
      } catch {
        if (disposed || gen !== S.generation || opSeq !== S.camOpSeq) return;
        S.facingMode = prevFacing;
        try {
          await waitMs(120);
          if (disposed || gen !== S.generation || opSeq !== S.camOpSeq) return;
          const fallback = await openCameraStream(md, prevFacing, false);
          if (disposed || gen !== S.generation || opSeq !== S.camOpSeq) {
            stopStream(fallback);
            return;
          }
          const restored = fallback.getVideoTracks()[0];
          if (restored) {
            attachSwitchedTrack(restored);
            S.notice = 'Unable to switch camera';
          } else {
            stopStream(fallback);
            S.cameraOn = false;
            for (const entry of senders) {
              try { entry.pc.removeTrack(entry.sender); } catch {}
            }
            S.notice = 'Camera unavailable';
            broadcastStatus();
          }
        } catch {
          if (disposed || gen !== S.generation || opSeq !== S.camOpSeq) return;
          S.cameraOn = false;
          for (const entry of senders) {
            try { entry.pc.removeTrack(entry.sender); } catch {}
          }
          S.notice = 'Camera unavailable';
          broadcastStatus();
        }
      } finally {
        if (opSeq === S.camOpSeq) {
          S.isFlipping = false;
          if (!disposed && gen === S.generation) syncUI();
        }
      }
    });

    const handleHangup = endForAll => {
      if (disposed) return;
      const eventKey = endForAll ? session.endAllEvent : session.leaveEvent;
      S.phase = 'ended';
      teardownEngine();
      syncUI();
      const hasBinding = eventKey && (
        (Object.prototype.hasOwnProperty.call(actions, eventKey) && actions[eventKey]) ||
        (Object.prototype.hasOwnProperty.call(destinations, eventKey) && destinations[eventKey])
      );
      if (hasBinding && typeof open === 'function') {
        open(eventKey);
      }
    };

    leaveBtn.addEventListener('click', () => handleHangup(false));
    endAllBtn.addEventListener('click', () => handleHangup(true));

    container.replaceChildren(root);
    prepareSession();
    void refreshMics();

    return {
      update(next) {
        if (disposed) return;
        const parsed = parsePayload(next);
        destinations = next.destinations || {};
        actions = next.actions || {};
        const sameSession = parsed.id === session.id
          && parsed.wsUrl === session.wsUrl
          && parsed.signalingSession === session.signalingSession
          && parsed.offlineMode === session.offlineMode
          && !(S.phase === 'ended' && parsed.state !== 'ended');
        session = parsed;
        root.setAttribute('data-session-id', session.id);
        if (!session.microphoneChoice) {
          S.micId = '';
          S.mics = [];
        } else if (!S.micId && !S.joined) {
          S.micId = savedMic();
        }

        if (sameSession) {
          if (parsed.answeredAt > 0) S.startedEpoch = parsed.answeredAt;
          if (!parsed.screenShare && S.screenTrack) stopShare(false);
          if (parsed.state === 'ended') {
            S.phase = 'ended';
            S.notice = 'Call ended';
            teardownEngine();
          } else if (!S.joined && !parsed.offlineMode && hasSignalingTarget(parsed)) {
            S.phase = parsed.incoming ? 'ringing' : 'ready';
          }
          if (!S.hasLiveRoster) seedInitialPeers();
          syncUI();
          void refreshMics();
          joinWithToken();
          return;
        }

        teardownEngine();
        prepareSession();
      },
      dispose() {
        disposed = true;
        const md = mediaDevices();
        if (md && typeof md.removeEventListener === 'function') md.removeEventListener('devicechange', onDeviceChange);
        teardownEngine();
        root.remove();
      },
    };
  };

  (window.__gofastr_component_extension_definitions ||= []).push({
    name,
    capabilities: () => ({ [name]: 'available' }),
    mount,
  });
})();
