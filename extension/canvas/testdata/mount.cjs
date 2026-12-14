'use strict';
// Mounts canvas.js in Node with a recording 2D context, plays frames, taps a
// hit region, applies an update and disposes. Prints a JSON summary.
const fs = require('node:fs');
const vm = require('node:vm');
const [script, fixture] = process.argv.slice(2);
const { first, second, reduced } = JSON.parse(fs.readFileSync(fixture, 'utf8'));

const calls = {};
const reducedText = [];
let reducedMotion = false;
const record = name => { calls[name] = (calls[name] || 0) + 1; };
const context2d = new Proxy({}, {
  get(target, key) {
    if (key in target) return target[key];
    if (key === 'createLinearGradient' || key === 'createRadialGradient') return () => { record(key); return { addColorStop() {} }; };
    return (...args) => {
      record(key);
      if (reducedMotion && key === 'fillText') reducedText.push(args[0]);
      for (const value of args) if (typeof value === 'number' && !Number.isFinite(value)) throw new Error('non-finite argument to ' + String(key));
    };
  },
  set(target, key, value) {
    if (typeof value === 'number' && !Number.isFinite(value)) throw new Error('non-finite ' + String(key));
    target[key] = value;
    return true;
  },
});
class Path2D {
  constructor() { record('Path2D'); }
  moveTo() {} lineTo() {} arc() {} arcTo() {} ellipse() {} rect() {} closePath() {} quadraticCurveTo() {} bezierCurveTo() {}
}
const element = tag => {
  const node = {
    tag, style: {}, attributes: {}, children: [], listeners: {}, parent: null, width: 0, height: 0,
    setAttribute(key, value) { this.attributes[key] = String(value); },
    removeAttribute(key) { delete this.attributes[key]; },
    append(...children) { for (const child of children) { child.parent = this; this.children.push(child); } },
    replaceChildren(...children) { this.children = []; this.append(...children); },
    remove() { if (this.parent) this.parent.children = this.parent.children.filter(child => child !== this); this.parent = null; },
    addEventListener(type, listener) { (this.listeners[type] ||= []).push(listener); },
    removeEventListener(type, listener) { this.listeners[type] = (this.listeners[type] || []).filter(l => l !== listener); },
    getBoundingClientRect() { return { width: 320, height: 240 }; },
    getContext() { return context2d; },
  };
  return node;
};
let clock = 0, frames = [];
const listeners = { addEventListener() {}, removeEventListener() {} };
const window = {
  ...listeners, devicePixelRatio: 3,
  matchMedia: () => ({ matches: reducedMotion, ...listeners }),
  requestAnimationFrame: callback => { frames.push(callback); return frames.length; },
  cancelAnimationFrame() {},
};
const sandbox = {
  window, Path2D, JSON, Math, Number, Object, Array, Map, Set, Error, String,
  document: { createElement: element, hidden: false, ...listeners },
  performance: { now: () => clock },
  ResizeObserver: class { constructor(callback) { this.callback = callback; } observe() { this.callback(); } disconnect() {} },
  getComputedStyle: () => ({ color: 'rgb(20, 20, 20)' }),
  requestAnimationFrame: window.requestAnimationFrame,
  cancelAnimationFrame: window.cancelAnimationFrame,
};
window.window = window;
vm.createContext(sandbox);
vm.runInContext(fs.readFileSync(script, 'utf8'), sandbox, { filename: 'canvas.js' });
const definition = window.__gofastr_component_extension_definitions.find(entry => entry.name === 'gofastr.canvas/v1');
const capability = definition.capabilities()['gofastr.canvas/v1'];
const opened = [];
const container = element('div');
const run = count => {
  let ran = 0;
  for (let i = 0; i < count && frames.length; i++) {
    clock += 1000 / 120;
    const pending = frames;
    frames = [];
    pending.forEach(callback => callback(clock));
    ran++;
  }
  return ran;
};
const instance = definition.mount(container, first, { open: key => opened.push(key) });
const stage = container.children[0];
const buttons = stage.children.filter(child => child.tag === 'button');
const ranFirst = run(240);
buttons[0].listeners.click.forEach(listener => listener());
instance.update(second);
const ranSecond = run(240);
const stillAnimating = frames.length > 0;
instance.dispose();
frames = [];
reducedMotion = true;
const still = definition.mount(element('div'), reduced, { open() {} });
const reducedFrames = run(10);
still.dispose();
console.log(JSON.stringify({
  capability, calls, opened, ranFirst, ranSecond, stillAnimating, reducedText, reducedFrames,
  buttons: buttons.map(button => button.attributes['aria-label']),
  aspect: stage.style.aspectRatio, detached: container.children.length === 0,
  backing: [stage.children[0]?.width, stage.children[0]?.height],
}));
