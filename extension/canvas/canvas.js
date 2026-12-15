(() => {
  'use strict';
  const name = 'gofastr.canvas/v1';
  const hex = /^#[0-9a-fA-F]{6}([0-9a-fA-F]{2})?$/;
  const finite = value => value === undefined || Number.isFinite(value);
  const num = (value, fallback = 0) => (value === undefined ? fallback : value);
  const rgba = value => {
    if (typeof value !== 'string' || !hex.test(value)) throw new Error('Invalid canvas colour.');
    const n = parseInt(value.slice(1, 7), 16), a = value.length === 9 ? parseInt(value.slice(7), 16) / 255 : 1;
    return `rgba(${n >> 16 & 255},${n >> 8 & 255},${n & 255},${a})`;
  };
  const checkFill = fill => {
    if (!fill) return;
    if (fill.gradient) {
      const stops = fill.gradient.stops;
      if (!Array.isArray(stops) || stops.length < 2 || stops.length > 8) throw new Error('Invalid canvas gradient.');
      stops.forEach(stop => rgba(stop.color));
    } else rgba(fill.color);
  };
  const parse = snapshot => {
    const scene = JSON.parse(snapshot.payload);
    if (!scene || typeof scene !== 'object' || !(scene.width > 0 && scene.width <= 10000) || !(scene.height > 0 && scene.height <= 10000) ||
        !Array.isArray(scene.layers) || scene.layers.length < 1 || scene.layers.length > 64 ||
        (scene.hitRegions != null && (!Array.isArray(scene.hitRegions) || scene.hitRegions.length > 64))) {
      throw new Error('Invalid canvas scene.');
    }
    const ids = new Set();
    let shapes = 0;
    checkFill(scene.background);
    for (const layer of scene.layers) {
      if (typeof layer.id !== 'string' || ids.has(layer.id) || !Array.isArray(layer.shapes)) throw new Error('Invalid canvas layer.');
      ids.add(layer.id);
      shapes += layer.shapes.length;
      if (shapes > 512) throw new Error('Too many canvas shapes.');
      for (const shape of layer.shapes) {
        checkFill(shape.fill);
        if (shape.stroke) rgba(shape.stroke);
        if (shape.shadow) rgba(shape.shadow.color);
        if ((shape.points || []).length > 256 || (shape.commands || []).length > 256) throw new Error('Invalid canvas shape.');
        for (const key of ['x', 'y', 'w', 'h', 'radius', 'cx', 'cy', 'r', 'rx', 'ry', 'x1', 'y1', 'x2', 'y2', 'startDeg', 'endDeg', 'fontSize', 'strokeWidth']) {
          if (!finite(shape[key])) throw new Error('Invalid canvas number.');
        }
      }
    }
    return scene;
  };

  // Signed sweep in degrees from start to end in the requested direction.
  const sweep = (start, end, clockwise) => {
    const delta = end - start;
    if (clockwise) return delta >= 360 ? 360 : ((delta % 360) + 360) % 360;
    return delta <= -360 ? -360 : -((((-delta) % 360) + 360) % 360);
  };
  const radians = degrees => degrees * Math.PI / 180;

  // Flattened subpaths, for trimming strokes by length.
  const flatten = shape => {
    const out = [];
    let current = null;
    const move = (x, y) => { current = [[x, y]]; out.push(current); };
    const line = (x, y) => { if (!current) move(x, y); else current.push([x, y]); };
    const close = () => { if (current && current.length) { line(current[0][0], current[0][1]); current = null; } };
    const ellipse = (cx, cy, rx, ry, start, sweepDeg) => {
      const steps = Math.max(8, Math.ceil(Math.abs(sweepDeg) / 5));
      for (let i = 0; i <= steps; i++) {
        const angle = radians(start + sweepDeg * i / steps);
        const x = cx + rx * Math.cos(angle), y = cy + ry * Math.sin(angle);
        if (i === 0) move(x, y); else line(x, y);
      }
    };
    switch (shape.kind) {
      case 'rect': case 'roundrect': {
        const x = num(shape.x), y = num(shape.y), w = num(shape.w), h = num(shape.h);
        const r = Math.min(num(shape.radius), w / 2, h / 2);
        if (r <= 0) { move(x, y); line(x + w, y); line(x + w, y + h); line(x, y + h); close(); break; }
        move(x + r, y);
        const corner = (cx, cy, start) => { for (let i = 0; i <= 6; i++) { const a = radians(start + 15 * i); line(cx + r * Math.cos(a), cy + r * Math.sin(a)); } };
        line(x + w - r, y); corner(x + w - r, y + r, -90);
        line(x + w, y + h - r); corner(x + w - r, y + h - r, 0);
        line(x + r, y + h); corner(x + r, y + h - r, 90);
        line(x, y + r); corner(x + r, y + r, 180);
        close();
        break;
      }
      case 'circle': ellipse(num(shape.cx), num(shape.cy), num(shape.r), num(shape.r), 0, 360); break;
      case 'ellipse': ellipse(num(shape.cx), num(shape.cy), num(shape.rx), num(shape.ry), 0, 360); break;
      case 'arc': {
        const start = num(shape.startDeg);
        ellipse(num(shape.cx), num(shape.cy), num(shape.r), num(shape.r), start, sweep(start, num(shape.endDeg), !!shape.clockwise));
        break;
      }
      case 'line': move(num(shape.x1), num(shape.y1)); line(num(shape.x2), num(shape.y2)); break;
      case 'polygon': case 'polyline':
        (shape.points || []).forEach((point, i) => (i === 0 ? move(point.x, point.y) : line(point.x, point.y)));
        if (shape.kind === 'polygon') close();
        break;
      case 'path': {
        let px = 0, py = 0, sx = 0, sy = 0;
        for (const c of shape.commands || []) {
          const x = num(c.x), y = num(c.y), x1 = num(c.x1), y1 = num(c.y1), x2 = num(c.x2), y2 = num(c.y2);
          if (c.op === 'M') { move(x, y); sx = x; sy = y; }
          else if (c.op === 'L') line(x, y);
          else if (c.op === 'Q' || c.op === 'C') {
            for (let i = 1; i <= 16; i++) {
              const t = i / 16, u = 1 - t;
              if (c.op === 'Q') line(u * u * px + 2 * u * t * x1 + t * t * x, u * u * py + 2 * u * t * y1 + t * t * y);
              else line(u * u * u * px + 3 * u * u * t * x1 + 3 * u * t * t * x2 + t * t * t * x, u * u * u * py + 3 * u * u * t * y1 + 3 * u * t * t * y2 + t * t * t * y);
            }
          } else if (c.op === 'Z') { close(); px = sx; py = sy; continue; }
          px = x; py = y;
        }
        break;
      }
    }
    return out;
  };

  const outline = shape => {
    const path = new Path2D();
    switch (shape.kind) {
      case 'rect': case 'roundrect': {
        const x = num(shape.x), y = num(shape.y), w = num(shape.w), h = num(shape.h);
        const r = Math.min(num(shape.radius), w / 2, h / 2);
        if (r <= 0) { path.rect(x, y, w, h); break; }
        path.moveTo(x + r, y);
        path.arcTo(x + w, y, x + w, y + h, r);
        path.arcTo(x + w, y + h, x, y + h, r);
        path.arcTo(x, y + h, x, y, r);
        path.arcTo(x, y, x + w, y, r);
        path.closePath();
        break;
      }
      case 'circle': path.arc(num(shape.cx), num(shape.cy), num(shape.r), 0, Math.PI * 2); break;
      case 'ellipse': path.ellipse(num(shape.cx), num(shape.cy), num(shape.rx), num(shape.ry), 0, 0, Math.PI * 2); break;
      case 'arc': {
        const start = num(shape.startDeg), delta = sweep(start, num(shape.endDeg), !!shape.clockwise);
        path.arc(num(shape.cx), num(shape.cy), num(shape.r), radians(start), radians(start + delta), delta < 0);
        break;
      }
      case 'line': path.moveTo(num(shape.x1), num(shape.y1)); path.lineTo(num(shape.x2), num(shape.y2)); break;
      case 'polygon': case 'polyline':
        (shape.points || []).forEach((point, i) => (i === 0 ? path.moveTo(point.x, point.y) : path.lineTo(point.x, point.y)));
        if (shape.kind === 'polygon') path.closePath();
        break;
      case 'path':
        for (const c of shape.commands || []) {
          if (c.op === 'M') path.moveTo(num(c.x), num(c.y));
          else if (c.op === 'L') path.lineTo(num(c.x), num(c.y));
          else if (c.op === 'Q') path.quadraticCurveTo(num(c.x1), num(c.y1), num(c.x), num(c.y));
          else if (c.op === 'C') path.bezierCurveTo(num(c.x1), num(c.y1), num(c.x2), num(c.y2), num(c.x), num(c.y));
          else if (c.op === 'Z') path.closePath();
        }
        break;
    }
    return path;
  };

  // The stroke between two fractions of the shape's flattened length.
  const trimmed = (shape, start, end) => {
    shape.flat ||= flatten(shape);
    if (shape.length === undefined) {
      shape.length = 0;
      for (const sub of shape.flat) for (let i = 1; i < sub.length; i++) shape.length += Math.hypot(sub[i][0] - sub[i - 1][0], sub[i][1] - sub[i - 1][1]);
    }
    const path = new Path2D(), from = start * shape.length, to = end * shape.length;
    let walked = 0;
    for (const sub of shape.flat) {
      let open = false;
      for (let i = 1; i < sub.length; i++) {
        const [ax, ay] = sub[i - 1], [bx, by] = sub[i], d = Math.hypot(bx - ax, by - ay);
        const a = Math.max(from, walked), b = Math.min(to, walked + d);
        if (b > a && d > 0) {
          const p = (a - walked) / d, q = (b - walked) / d;
          if (!open) { path.moveTo(ax + (bx - ax) * p, ay + (by - ay) * p); open = true; }
          path.lineTo(ax + (bx - ax) * q, ay + (by - ay) * q);
        } else if (d > 0) open = false;
        walked += d;
      }
    }
    return path;
  };

  const defaults = animation => {
    let from = num(animation.from), to = num(animation.to);
    if (from === 0 && to === 0) {
      if (animation.kind === 'spin') to = 360;
      else if (animation.kind === 'flip-y') to = 180;
      else if (animation.kind === 'pulse') { from = 1; to = animation.property === 'opacity' ? 0.5 : 1.06; }
      else if (animation.kind === 'stroke') to = 1;
    }
    const fallback = { spin: 1000, pulse: 1200, stroke: 800 }[animation.kind] || 600;
    const ratio = num(animation.damping);
    const frames = Array.isArray(animation.frames) ? animation.frames : null;
    let frameTimes = null, cycleTotalMs = 0;
    if (frames && frames.length > 0) {
      const baseStep = Math.max(16, num(animation.stepMs, 72));
      frameTimes = [];
      let acc = 0;
      for (let i = 0; i < frames.length; i++) {
        frameTimes.push(acc);
        const p = frames.length > 1 ? i / (frames.length - 1) : 1;
        acc += animation.decelerate ? baseStep * (0.72 + p * p * 1.95) : baseStep;
      }
      cycleTotalMs = acc;
    }
    const opacityFrames = Array.isArray(animation.opacityFrames) ? animation.opacityFrames : null;
    let opacityTimes = null, opacityTotalMs = 0;
    if (opacityFrames && opacityFrames.length > 0) {
      const baseStep = Math.max(16, num(animation.stepMs, 72));
      opacityTimes = [];
      let acc = 0;
      for (let i = 0; i < opacityFrames.length; i++) {
        opacityTimes.push(acc);
        const p = opacityFrames.length > 1 ? i / (opacityFrames.length - 1) : 1;
        acc += animation.decelerate ? baseStep * (0.72 + p * p * 1.95) : baseStep;
      }
      opacityTotalMs = acc;
    }
    return { ...animation, from, to, duration: animation.durationMs > 0 ? animation.durationMs : fallback,
      delayMs: Math.max(0, num(animation.delayMs)), scalePeak: num(animation.scalePeak),
      idleDurationMs: num(animation.idleDurationMs),
      repeat: num(animation.repeatCount), reverse: !!animation.autoReverse, damping: ratio > 0 && ratio <= 1 ? ratio : 0.6,
      frames, frameTimes, cycleTotalMs, opacityFrames, opacityTimes, opacityTotalMs };
  };
  const ease = (f, a) => {
    if (a.easing === 'linear') return f;
    if (a.easing === 'decelerate' || a.easing === 'ease-out') { const inv = 1 - f; return 1 - inv * inv * inv; }
    if (a.easing === 'ease-in-out') return 0.5 - 0.5 * Math.cos(Math.PI * f);
    return a.kind === 'spin' ? f : 0.5 - 0.5 * Math.cos(Math.PI * f);
  };
  const valueAt = (a, elapsed, state) => {
    const t = elapsed - a.delayMs;
    if (t < 0) { state.live = true; return a.from; }
    const cycle = a.reverse ? 2 * a.duration : a.duration;
    const total = a.repeat < 0 ? Infinity : cycle * (a.repeat + 1);
    if (t >= total) {
      if (a.kind === 'spin' && a.idleDurationMs > 0) {
        state.live = true;
        return a.to + 360 * (((t - total) % a.idleDurationMs) / a.idleDurationMs);
      }
      return a.reverse ? a.from : a.to;
    }
    state.live = true;
    const local = Math.max(0, t) % cycle;
    const f = local < a.duration ? local / a.duration : 2 - local / a.duration;
    return a.from + (a.to - a.from) * ease(f, a);
  };
  const swellScale = (a, elapsed) => {
    if (!a.scalePeak) return 1;
    const t = elapsed - a.delayMs;
    if (t <= 0 || t >= a.duration) return 1;
    const f = t / a.duration;
    return f < 0.4 ? 0.88 + (a.scalePeak - 0.88) * (f / 0.4) : a.scalePeak + (1 - a.scalePeak) * ((f - 0.4) / 0.6);
  };
  const cycleAt = (a, elapsed, state) => {
    if (!a.frames || !a.frames.length) return { text: null, scale: 1 };
    const t = elapsed - a.delayMs;
    if (t < 0) { state.live = true; return { text: a.frames[0], scale: 1 }; }
    let idx = a.frames.length - 1;
    for (let i = 0; i < a.frameTimes.length; i++) if (t >= a.frameTimes[i]) idx = i;
    if (t < a.cycleTotalMs + (a.endSpring ? 260 : 0)) state.live = true;
    let sc = 1;
    if (a.endSpring) {
      const dt = t - a.frameTimes[a.frameTimes.length - 1];
      if (dt > 0 && dt < 260) {
        const p = dt / 260;
        sc = 1 + 0.24 * Math.exp(-5 * p) * Math.cos(Math.PI * 2 * p);
      }
    }
    return { text: a.frames[idx], scale: sc };
  };
  const opacityFrameAt = (a, elapsed, state, still) => {
    if (!a.opacityFrames || !a.opacityFrames.length) return 1;
    if (still) return a.opacityFrames[a.opacityFrames.length - 1];
    const t = elapsed - a.delayMs;
    if (t < 0) { state.live = true; return a.opacityFrames[0]; }
    let idx = a.opacityFrames.length - 1;
    for (let i = 0; i < a.opacityTimes.length; i++) if (t >= a.opacityTimes[i]) idx = i;
    if (t < a.opacityTotalMs) state.live = true;
    return a.opacityFrames[idx];
  };
  const stillValue = a => (a.repeat < 0 || a.reverse ? a.from : a.to);
  const springRemaining = (a, elapsed, state) => {
    if (elapsed >= a.duration) return 0;
    state.live = true;
    const omega = Math.min(6.9 / (a.damping * a.duration / 1000), 200), t = Math.max(0, elapsed) / 1000;
    if (a.damping >= 1) return (1 + omega * t) * Math.exp(-omega * t);
    const damped = omega * Math.sqrt(1 - a.damping * a.damping);
    return Math.exp(-a.damping * omega * t) * (Math.cos(damped * t) + a.damping * omega / damped * Math.sin(damped * t));
  };
  const restOf = layer => ({ rotation: num(layer.rotationDeg), scaleX: num(layer.scaleX, 1), scaleY: num(layer.scaleY, 1),
    offsetX: num(layer.offsetX), offsetY: num(layer.offsetY) });
  const sameRest = (a, b) => a.rotation === b.rotation && a.scaleX === b.scaleX && a.scaleY === b.scaleY && a.offsetX === b.offsetX && a.offsetY === b.offsetY;
  const toward = (from, to, remaining) => Object.fromEntries(Object.keys(to).map(key => [key, to[key] + (from[key] - to[key]) * remaining]));
  const weights = { regular: 400, medium: 500, semibold: 600, bold: 700, heavy: 800 };

  const mount = (container, snapshot, { open }) => {
    let scene = parse(snapshot), destinations = snapshot.destinations || {};
    let disposed = false, suspended = false, frame = 0, width = 0, height = 0, ink = '#000';
    const states = new Map(), presented = new Map();
    const stage = document.createElement('section');
    stage.setAttribute('data-gfw-canvas', '');
    stage.style.position = 'relative';
    stage.style.width = '100%';
    stage.style.overflow = 'hidden';
    const surface = document.createElement('canvas');
    surface.style.position = 'absolute';
    surface.style.inset = '0';
    surface.style.width = '100%';
    surface.style.height = '100%';
    stage.append(surface);
    const context = surface.getContext('2d');
    let buttons = [];
    const reduced = window.matchMedia('(prefers-reduced-motion: reduce)');
    const scheme = window.matchMedia('(prefers-color-scheme: dark)');

    const fit = () => {
      const sx = width / scene.width, sy = height / scene.height;
      const k = scene.fit === 'stretch' ? [sx, sy] : scene.fit === 'cover' ? [Math.max(sx, sy), Math.max(sx, sy)] : [Math.min(sx, sy), Math.min(sx, sy)];
      return { kx: k[0], ky: k[1], tx: (width - scene.width * k[0]) / 2, ty: (height - scene.height * k[1]) / 2 };
    };
    const paint = fill => {
      if (!fill) return null;
      if (!fill.gradient) return rgba(fill.color);
      const g = fill.gradient;
      const gradient = g.kind === 'radial'
        ? context.createRadialGradient(num(g.cx), num(g.cy), 0, num(g.cx), num(g.cy), num(g.r))
        : context.createLinearGradient(num(g.x1), num(g.y1), num(g.x2), num(g.y2));
      for (const stop of g.stops) gradient.addColorStop(Math.min(1, Math.max(0, stop.offset)), rgba(stop.color));
      return gradient;
    };

    const layoutRegions = () => {
      const f = fit();
      (scene.hitRegions || []).forEach((region, i) => {
        const button = buttons[i];
        const x1 = region.x * f.kx + f.tx, x2 = (region.x + region.w) * f.kx + f.tx;
        const y1 = region.y * f.ky + f.ty, y2 = (region.y + region.h) * f.ky + f.ty;
        Object.assign(button.style, { left: Math.min(x1, x2) + 'px', top: Math.min(y1, y2) + 'px', width: Math.abs(x2 - x1) + 'px', height: Math.abs(y2 - y1) + 'px' });
      });
    };
    // One native <button> per hit region, so Tab, Enter and Space work and
    // screen readers announce a labeled button. Buttons are kept by key across
    // updates: replacing the one that has focus would drop keyboard focus.
    const buildRegions = () => {
      // Multiple regions can open the same destination. Reuse their buttons
      // in occurrence order so each region consumes exactly one button.
      const previous = new Map();
      for (const button of buttons) {
        const key = button.getAttribute('data-gfw-canvas-region');
        if (!previous.has(key)) previous.set(key, []);
        previous.get(key).push(button);
      }
      const focused = buttons.find(button => button === document.activeElement);
      buttons = (scene.hitRegions || []).map(region => {
        let button = previous.get(region.key)?.shift();
        if (!button) {
          button = document.createElement('button');
          button.type = 'button';
          button.setAttribute('data-gfw-canvas-region', region.key);
          // Draw the focus ring inside the button: the stage clips its edges.
          Object.assign(button.style, { position: 'absolute', background: 'transparent', border: '0', padding: '0', margin: '0', cursor: 'pointer', outlineOffset: '-3px' });
          const key = region.key;
          button.addEventListener('click', () => {
            if (!disposed && Object.hasOwn(destinations, key)) open(key);
          });
        }
        button.setAttribute('aria-label', region.label);
        return button;
      });
      for (const unused of previous.values()) {
        for (const button of unused) button.remove();
      }
      // Append in declaration order (tab order); appending a connected node moves it.
      const ordered = buttons.every((button, i) => button.parentNode === stage && stage.children[i + 1] === button);
      if (!ordered) buttons.forEach(button => stage.append(button));
      if (focused && buttons.includes(focused) && document.activeElement !== focused) focused.focus({ preventScroll: true });
      const label = scene.accessibilityLabel || '';
      if (label) { surface.setAttribute('role', 'img'); surface.setAttribute('aria-label', label); surface.removeAttribute('aria-hidden'); }
      else { surface.removeAttribute('role'); surface.removeAttribute('aria-label'); surface.setAttribute('aria-hidden', 'true'); }
      stage.style.aspectRatio = `${scene.width} / ${scene.height}`;
      stage.style.minHeight = num(scene.minHeight) + 'px';
    };

    const adopt = next => {
      const now = performance.now();
      const previous = new Map(scene === next ? [] : states);
      states.clear();
      for (const layer of next.layers) {
        layer.motion = layer.animation ? defaults(layer.animation) : null;
        const source = layer.animation ? JSON.stringify(layer.animation) : '';
        const old = previous.get(layer.id);
        const state = { source, start: old && old.source === source ? old.start : now, springFrom: null, mountSpring: false };
        if (layer.motion?.kind === 'spring') {
          const current = presented.get(layer.id), rest = restOf(layer);
          if (!old) { state.mountSpring = !!layer.motion.property; state.start = now; }
          else if (current && !sameRest(current, rest)) { state.springFrom = current; state.start = now; }
          else if (old.source === source) { state.mountSpring = old.mountSpring; state.springFrom = old.springFrom; }
        }
        states.set(layer.id, state);
      }
      presented.clear();
      scene = next;
    };

    const drawShape = (shape, strokeEnd, alpha, scale, textOverride) => {
      context.globalAlpha = alpha * num(shape.opacity, 1);
      const shadow = shape.shadow;
      const shade = () => {
        if (!shadow) return;
        const base = rgba(shadow.color), opacity = num(shadow.opacity, 1);
        context.shadowColor = base.replace(/,([\d.]+)\)$/, (_, a) => ',' + (Number(a) * opacity) + ')');
        context.shadowBlur = num(shadow.blur) * scale;
        context.shadowOffsetX = num(shadow.dx) * scale;
        context.shadowOffsetY = num(shadow.dy) * scale;
      };
      const plain = () => { context.shadowColor = 'transparent'; context.shadowBlur = 0; context.shadowOffsetX = 0; context.shadowOffsetY = 0; };
      if (shape.kind === 'text') {
        context.font = `${weights[shape.weight] || 400} ${num(shape.fontSize, 12)}px system-ui, -apple-system, 'Segoe UI', Roboto, sans-serif`;
        context.textAlign = shape.align === 'center' ? 'center' : shape.align === 'right' ? 'right' : 'left';
        context.textBaseline = 'middle';
        context.fillStyle = shape.fill ? rgba(shape.fill.color) : ink;
        shade();
        context.fillText(textOverride != null ? textOverride : (shape.text || ''), num(shape.x), num(shape.y));
        plain();
        return;
      }
      shape.path ||= outline(shape);
      if (shape.fill) {
        shade();
        context.fillStyle = paint(shape.fill);
        context.fill(shape.path);
        plain();
      }
      if (shape.stroke && num(shape.strokeWidth) > 0) {
        if (!shape.fill) shade();
        context.strokeStyle = rgba(shape.stroke);
        context.lineWidth = shape.strokeWidth;
        context.lineCap = shape.lineCap || 'butt';
        context.lineJoin = shape.lineJoin || 'miter';
        context.setLineDash(Array.isArray(shape.lineDash) ? shape.lineDash : []);
        const start = num(shape.strokeStart), end = strokeEnd ?? num(shape.strokeEnd, 1);
        if (end > start) context.stroke(start === 0 && end >= 1 ? shape.path : trimmed(shape, start, end));
        context.setLineDash([]);
        plain();
      }
    };

    const draw = () => {
      frame = 0;
      if (disposed || !width || !height) return;
      const ratio = window.devicePixelRatio || 1;
      const still = reduced.matches, state = { live: false }, now = performance.now();
      const f = fit(), scale = Math.sqrt(f.kx * f.ky) * ratio;
      context.setTransform(1, 0, 0, 1, 0, 0);
      context.clearRect(0, 0, surface.width, surface.height);
      context.globalAlpha = 1;
      context.setTransform(ratio * f.kx, 0, 0, ratio * f.ky, ratio * f.tx, ratio * f.ty);
      if (scene.background) {
        context.fillStyle = paint(scene.background);
        context.fillRect(-f.tx / f.kx, -f.ty / f.ky, width / f.kx, height / f.ky);
      }
      for (const layer of scene.layers) {
        const motion = layer.motion, layerState = states.get(layer.id) || { start: now };
        const elapsed = now - layerState.start;
        const spring = motion?.kind === 'spring';
        const cycle = motion?.kind === 'cycle';
        const value = motion && !spring && !cycle ? (still ? stillValue(motion) : valueAt(motion, elapsed, state)) : 0;
        const cyc = !cycle ? { text: null, scale: 1 }
          : still ? { text: motion.frames?.[motion.frames.length - 1] ?? null, scale: 1 } : cycleAt(motion, elapsed, state);
        const remaining = spring && !still ? springRemaining(motion, elapsed, state) : 0;
        let rest = restOf(layer);
        if (spring && layerState.springFrom) rest = toward(layerState.springFrom, rest, remaining);
        presented.set(layer.id, rest);
        const px = num(layer.pivotX, scene.width / 2), py = num(layer.pivotY, scene.height / 2);
        let alpha = num(layer.opacity, 1);
        if (motion?.opacityFrames) alpha *= opacityFrameAt(motion, elapsed, state, still);
        context.save();
        context.translate(px, py);
        if (motion?.kind === 'spin') {
          if (!still && motion.scalePeak) { const sw = swellScale(motion, elapsed); context.scale(sw, sw); }
          context.rotate(radians(value));
        } else if (motion?.kind === 'flip-y') {
          if (!still && motion.scalePeak) { const sw = swellScale(motion, elapsed); context.scale(sw, sw); }
          context.scale(Math.cos(radians(value)), 1);
        } else if (cycle && !still) {
          context.scale(cyc.scale, cyc.scale);
        } else if (motion?.kind === 'pulse') {
          if (motion.property === 'opacity') alpha *= value; else context.scale(value, value);
        } else if (spring && layerState.mountSpring && !still) {
          const from = motion.from;
          if (motion.property === 'scale') { const s = 1 + (from - 1) * remaining; context.scale(s, s); }
          else if (motion.property === 'rotation') context.rotate(radians(from * remaining));
          else if (motion.property === 'offset-x') context.translate(from * remaining, 0);
          else if (motion.property === 'offset-y') context.translate(0, from * remaining);
        }
        context.translate(rest.offsetX, rest.offsetY);
        context.rotate(radians(rest.rotation));
        context.scale(rest.scaleX, rest.scaleY);
        context.translate(-px, -py);
        if (layer.clip) {
          context.beginPath();
          context.rect(layer.clip.x, layer.clip.y, layer.clip.w, layer.clip.h);
          context.clip();
        }
        const strokeEnd = motion?.kind === 'stroke' ? value : undefined;
        for (const shape of layer.shapes) drawShape(shape, strokeEnd, Math.max(0, alpha), scale, cyc.text);
        context.restore();
      }
      if (state.live && !still && !suspended) schedule();
    };
    const schedule = () => { if (!frame && !disposed && !suspended) frame = requestAnimationFrame(draw); };

    const resize = () => {
      if (disposed) return;
      const rect = stage.getBoundingClientRect(), ratio = window.devicePixelRatio || 1;
      width = rect.width;
      height = rect.height;
      surface.width = Math.max(1, Math.round(width * ratio));
      surface.height = Math.max(1, Math.round(height * ratio));
      ink = getComputedStyle(container).color || '#000';
      layoutRegions();
      if (frame) cancelAnimationFrame(frame);
      frame = 0;
      draw();
    };
    const appearance = () => { if (!disposed) { ink = getComputedStyle(container).color || '#000'; schedule(); } };
    const pause = () => { suspended = true; if (frame) cancelAnimationFrame(frame); frame = 0; };
    const resume = () => { suspended = false; schedule(); };
    const visibility = () => (document.hidden ? pause() : resume());
    const observer = new ResizeObserver(resize);

    adopt(scene);
    buildRegions();
    container.replaceChildren(stage);
    observer.observe(stage);
    window.addEventListener('pagehide', pause);
    window.addEventListener('pageshow', resume);
    document.addEventListener('visibilitychange', visibility);
    scheme.addEventListener('change', appearance);
    reduced.addEventListener('change', appearance);
    return {
      update(next) {
        const parsed = parse(next);
        destinations = next.destinations || {};
        adopt(parsed);
        buildRegions();
        layoutRegions();
        schedule();
      },
      dispose() {
        disposed = true;
        if (frame) cancelAnimationFrame(frame);
        frame = 0;
        observer.disconnect();
        window.removeEventListener('pagehide', pause);
        window.removeEventListener('pageshow', resume);
        document.removeEventListener('visibilitychange', visibility);
        scheme.removeEventListener('change', appearance);
        reduced.removeEventListener('change', appearance);
        buttons.forEach(button => button.remove());
        buttons = [];
        states.clear();
        presented.clear();
        stage.remove();
      },
    };
  };

  (window.__gofastr_component_extension_definitions ||= []).push({
    name,
    capabilities: () => ({ [name]: typeof ResizeObserver === 'function' && typeof Path2D === 'function' ? 'available' : 'unavailable' }),
    mount,
  });
})();
