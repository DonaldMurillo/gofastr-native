const { readFileSync } = require('node:fs');
const { randomUUID } = require('node:crypto');
const { join } = require('node:path');
const { runInNewContext } = require('node:vm');

class Target {
  listeners = new Map();
  addEventListener(type, listener) {
    if (!this.listeners.has(type)) this.listeners.set(type, new Set());
    this.listeners.get(type).add(listener);
  }
  removeEventListener(type, listener) { this.listeners.get(type)?.delete(listener); }
  dispatchEvent(event) {
    event.target ||= this;
    event.preventDefault ||= () => { event.defaultPrevented = true; };
    event.stopPropagation ||= () => {};
    event.stopImmediatePropagation ||= () => { event.stopped = true; };
    for (const listener of this.listeners.get(event.type) || []) {
      listener(event);
      if (event.stopped) break;
    }
    return !event.defaultPrevented;
  }
}
class TextNode {
  nodeType = 3;
  parent = null;
  constructor(data) { this.data = String(data ?? ''); }
  get textContent() { return this.data; }
  set textContent(value) { this.data = String(value ?? ''); }
  remove() {
    if (this.parent) this.parent.childNodes = this.parent.childNodes.filter(child => child !== this);
    this.parent = null;
  }
  contains(node) { return node === this; }
  matches() { return false; }
  querySelectorAll() { return []; }
}
class Element extends Target {
  nodeType = 1;
  attributes = new Map();
  children = [];
  childNodes = [];
  dataset = {};
  disabled = false;
  readOnly = false;
  hidden = false;
  open = false;
  checked = false;
  _text = '';
  pauses = 0;
  constructor(document, tag) { super(); this.document = document; this.tagName = tag.toUpperCase(); }
  get isConnected() { return this === this.document.body || !!this.parent?.isConnected; }
  get parentElement() { return this.parent; }
  get id() { return this.getAttribute('id'); }
  get type() { return this.getAttribute('type') || ''; }
  get value() { return this.currentValue ?? this.getAttribute('value') ?? ''; }
  set value(value) { this.currentValue = value; }
  get textContent() {
    if (this.childNodes.length) return this.childNodes.map(child => child.textContent).join('');
    return this._text;
  }
  set textContent(value) {
    for (const child of [...this.childNodes]) child.remove();
    this._text = String(value ?? '');
  }
  set innerHTML(_) { throw new Error('Untrusted HTML is forbidden'); }
  setAttribute(name, value) {
    this.attributes.set(name, String(value));
    if (name.startsWith('data-')) this.dataset[name.slice(5).replace(/-([a-z])/g, (_, letter) => letter.toUpperCase())] = String(value);
    if (name === 'src') this.src = String(value);
    if (name === 'disabled') this.disabled = true;
    if (name === 'readonly') this.readOnly = true;
  }
  getAttribute(name) { return this.attributes.get(name) ?? null; }
  getAttributeNames() { return Array.from(this.attributes.keys()); }
  hasAttribute(name) { return this.attributes.has(name); }
  removeAttribute(name) {
    this.attributes.delete(name);
    if (name.startsWith('data-')) delete this.dataset[name.slice(5).replace(/-([a-z])/g, (_, letter) => letter.toUpperCase())];
    if (name === 'src') delete this.src;
    if (name === 'disabled') this.disabled = false;
    if (name === 'readonly') this.readOnly = false;
  }
  append(...children) {
    for (const child of children) {
      const node = typeof child === 'string' ? new TextNode(child) : child;
      node.remove();
      node.parent = this;
      this.childNodes.push(node);
      if (node.nodeType === 1) this.children.push(node);
    }
  }
  insertBefore(child, reference) {
    if (child === reference) return child;
    const node = typeof child === 'string' ? new TextNode(child) : child;
    node.remove();
    node.parent = this;
    const nodeIndex = reference ? this.childNodes.indexOf(reference) : this.childNodes.length;
    this.childNodes.splice(nodeIndex < 0 ? this.childNodes.length : nodeIndex, 0, node);
    if (node.nodeType === 1) {
      const elemRef = reference && reference.nodeType === 1 ? reference : this.childNodes.slice((nodeIndex < 0 ? this.childNodes.length : nodeIndex) + 1).find(item => item.nodeType === 1);
      const elemIndex = elemRef ? this.children.indexOf(elemRef) : this.children.length;
      this.children.splice(elemIndex < 0 ? this.children.length : elemIndex, 0, node);
    }
    return node;
  }
  replaceChildren(...children) {
    this._text = '';
    for (const child of [...this.childNodes]) child.remove();
    this.append(...children);
  }
  replaceWith(...nodes) {
    if (!this.parent) return;
    const parent = this.parent;
    for (const node of nodes) parent.insertBefore(node, this);
    this.remove();
  }
  remove() {
    if (this.parent) {
      this.parent.childNodes = this.parent.childNodes.filter(child => child !== this);
      this.parent.children = this.parent.children.filter(child => child !== this);
    }
    this.parent = null;
    // A browser moves focus to the body when the focused element leaves the document.
    const active = this.document.activeElement;
    if (active && active !== this.document.body && !active.isConnected) this.document.activeElement = this.document.body;
  }
  contains(node) { return node === this || this.childNodes.some(child => child.contains(node)); }
  matches(selector) {
    return selector.split(',').some(part => {
      const trimmed = part.trim();
      const match = trimmed.match(/^([a-z][a-z0-9]*)?(\.[a-z0-9_-]+)?((?:\[[^=\]]+(?:="[^"]*")?\])*)$/i);
      if (!match || (!match[1] && !match[2] && !match[3])) return false;
      if (match[1] && this.tagName !== match[1].toUpperCase()) return false;
      if (match[2]) {
        const cls = match[2].slice(1);
        if (!(this.className || '').split(/\s+/).includes(cls)) return false;
      }
      if (match[3]) {
        for (const attr of match[3].matchAll(/\[([^=\]]+)(?:="([^"]*)")?\]/g)) {
          if (!this.hasAttribute(attr[1])) return false;
          if (attr[2] !== undefined && this.getAttribute(attr[1]) !== attr[2]) return false;
        }
      }
      return true;
    });
  }
  closest(selector) { return this.matches(selector) ? this : this.parent?.closest(selector) || null; }
  querySelectorAll(selector) { return this.children.flatMap(child => [...(child.matches(selector) ? [child] : []), ...child.querySelectorAll(selector)]); }
  querySelector(selector) { return this.querySelectorAll(selector)[0] || null; }
  showModal() { this.open = true; }
  close() { this.open = false; }
  focus() { this.document.activeElement = this; this.document.dispatchEvent({ type: 'focusin', target: this }); }
  click() {
    if (this.disabled) return;
    const event = { type: 'click', target: this, button: 0 };
    this.document.dispatchEvent(event);
    if (!event.stopped) this.dispatchEvent(event);
    if (this.tagName === 'A' && this.hasAttribute('download')) this.document.downloads.push({ name: this.getAttribute('download'), url: this.getAttribute('href') });
  }
  pause() { this.pauses++; }
  load() {}
  getBoundingClientRect() { return { width: 300, left: 0, right: 300, top: 0, bottom: 300 }; }
}
class Form extends Element {}
const flush = async () => { for (let turn = 0; turn < 8; turn++) await new Promise(resolve => setImmediate(resolve)); };
const plain = value => JSON.parse(JSON.stringify(value));
const harness = (options = {}) => {
  const document = new Target();
  document.createElement = tag => new (tag === 'form' ? Form : Element)(document, tag);
  document.createElementNS = (_, tag) => document.createElement(tag);
  document.createTextNode = text => new TextNode(text);
  document.body = document.createElement('body');
  document.documentElement = document.body;
  document.activeElement = document.body;
  document.hidden = false;
  document.downloads = [];
  document.querySelectorAll = selector => document.body.querySelectorAll(selector);
  document.querySelector = selector => document.body.querySelector(selector);
  const window = new Target();
  const timers = new Map();
  const objects = new Map();
  const revoked = [];
  const observers = [];
  let sequence = 0;
  class LocalURL extends URL {}
  LocalURL.createObjectURL = blob => { const url = 'blob:test/' + ++sequence; objects.set(url, blob); return url; };
  LocalURL.revokeObjectURL = url => { revoked.push(url); objects.delete(url); };
  window.isSecureContext = true;
  window.__gofastr = { loadedModules: {}, invalidate() {}, navigate: (...args) => navigations.push(args), _pushURL: (...args) => urls.push(args) };
  window.scrollY = 345;
  window.scrollTo = point => scrolls.push(point);
  const navigations = [], urls = [], scrolls = [];
  const context = { window, document, navigator: {}, HTMLFormElement: Form, Blob, File, TextEncoder, Uint8Array, URL: LocalURL, URLSearchParams,
    AbortController, atob, btoa, crypto: { randomUUID }, Date,
    history: { state: { gfwAnnotated: true }, replaceState() {}, back() {} },
    location: { href: 'https://app.test/items', protocol: 'https:', host: 'app.test' },
    MutationObserver: class { constructor(callback) { observers.push(callback); } observe() {} },
    setTimeout(callback, delay) { const key = {}; timers.set(key, { callback, delay }); return key; }, clearTimeout(key) { timers.delete(key); },
    CustomEvent: class { constructor(type, details) { this.type = type; Object.assign(this, details); } },
    localStorage: { getItem() { return null; }, setItem() {} }, sessionStorage: { getItem() { return null; }, setItem() {}, removeItem() {} } };
  const load = name => runInNewContext(readFileSync(join(__dirname, name), 'utf8'), context, { filename: name });
  const root = document.createElement('div'); root.setAttribute('data-gfw-screen', '');
  const screen = document.createElement('section'); screen.setAttribute('data-gfm-platform', 'ios');
  const opener = document.createElement('button'); opener.setAttribute('form', 'gfw-form'); opener.value = 'show';
  screen.append(opener); root.append(screen); document.body.append(root); opener.focus();
  const fixture = { context, window, document, root, screen, opener, timers, objects, revoked, load, navigations, urls, scrolls,
    mutate: () => observers.forEach(callback => callback()),
    tick(delay) { const entry = [...timers].find(([, timer]) => delay == null || timer.delay === delay); if (!entry) return false; timers.delete(entry[0]); entry[1].callback(); return true; } };
  options.setup?.(fixture);
  for (const name of ['foreground.js', 'services.js', 'presentation.js', 'files.js', 'components.js', 'rendering.js', 'live.js']) load(name);
  fixture.adapter = window.__gofastr_services;
  fixture.open = (request = { id: 'go-key', clipboard: { text: 'Private <text>' } }, respond = async () => {}, serviceId = 'opaque-service') => {
    fixture.adapter.open({ root, request, respond, serviceId, opener });
    return document.querySelector('[data-gfw-service]');
  };
  return fixture;
};
const connected = async (handle, options = {}) => {
  const fixture = harness(options);
  const { root, document, opener, context, window } = fixture;
  const form = document.createElement('form'); form.setAttribute('data-gfw-form', '');
  const field = document.createElement('input'); field.setAttribute('data-gfw-field', 'title'); field.setAttribute('type', 'text');
  field.value = field.defaultValue = 'Saved title';
  if (!options.list && !options.table) form.append(field);
  const status = document.createElement('p'); status.setAttribute('data-gfw-status', '');
  root.append(form, status);
  const config = { root: '/items', route: '/items', routes: [{ path: '/items', actions: ['show'] }], ...options.config };
  if (options.list) {
    config.list = options.list;
    const list = document.createElement('div'); list.setAttribute('data-gfw-list', '');
    const body = document.createElement('div'); body.setAttribute('data-gfw-collection-content', ''); list.append(body); root.append(list);
  }
  if (options.table) {
    config.table = options.table;
    const section = document.createElement('section'); section.setAttribute('data-gfw-table-section', '');
    const content = document.createElement('div'); content.setAttribute('data-gfw-table-content', ''); section.append(content); root.append(section);
  }
  root.dataset.gfwConfig = JSON.stringify(config);
  const commands = [], signals = [];
  let opens = 0;
  window.__gofastr_transport = async (_, transport) => {
    const command = JSON.parse(transport.body); commands.push(command); signals.push(transport.signal);
    let reply;
    if (command.kind === 'hello') reply = { connection: 'connection', contract: { capabilities: command.hello.capabilities } };
    else if (command.kind === 'open' && ++opens === 1) reply = { instance: 'instance-1', screen: { ...(options.list ? { list: options.list } : {}), ...(options.table ? { table: options.table } : {}), ...options.openScreen }, ...options.openReply };
    else reply = await handle(command, fixture, transport.signal);
    return { ok: true, json: async () => ({ version: 1, revision: command.revision || 0, ...reply }) };
  };
  fixture.field = field; fixture.form = form; fixture.status = status; fixture.commands = commands; fixture.signals = signals;
  options.beforeRuntime?.(fixture);
  fixture.load('webview.js');
  await flush();
  fixture.launch = async () => { document.dispatchEvent({ type: 'submit', target: form, submitter: opener }); await flush(); return document.querySelector('[data-gfw-service]'); };
  fixture.depart = () => { root.remove(); fixture.mutate(); window.dispatchEvent({ type: 'gofastr:navigate' }); };
  return fixture;
};
module.exports = { Target, TextNode, Element, Form, harness, connected, flush, plain };
