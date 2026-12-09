// gofastr-native desktop web hosts: EventSource for the app's own origin,
// for a web view that cannot stream an answer. The WebView2 host uses it.
//
// WebView2 reads a WebResourceRequested response body whole before the
// page sees any of it, so a Server-Sent Events stream served that way
// never delivers an event. The host runs this script in every document
// first: an EventSource for a URL on the app's origin opens the stream
// through the host window (chrome.webview), which calls the app's Open
// and posts each chunk back. Any other URL gets the browser's own
// EventSource.
//
// Messages, as JSON strings:
//   page -> host  {"stream":"open","sid":"<uuid>","url":"...","lastEventId":"..."}
//                 {"stream":"close","sid":"<uuid>"}
//   host -> page  {"stream":"open","sid":"<uuid>","status":200,"type":"text/event-stream"}
//                 {"stream":"data","sid":"<uuid>","data":"<base64>"}
//                 {"stream":"end","sid":"<uuid>","error":"..."}
//
// As a browser's EventSource does, a source whose stream ends or cannot be
// opened reconnects after the retry delay (3 seconds, or the stream's
// retry field), sending the last event ID. A stream answered with another
// status or Content-Type than 200 text/event-stream closes the source for
// good, as does close().
(() => {
  'use strict';
  const channel = window.chrome && window.chrome.webview;
  if (!channel || location.origin !== __ORIGIN__ || window.__gofastr_eventsource) return;
  const Native = window.EventSource;
  const sources = new Map();

  const send = (msg) => channel.postMessage(JSON.stringify(msg));

  class HostEventSource extends EventTarget {
    constructor(url, init) {
      super();
      this.url = new URL(url, document.baseURI).href;
      this.withCredentials = !!(init && init.withCredentials);
      this.readyState = HostEventSource.CONNECTING;
      this.onopen = null;
      this.onmessage = null;
      this.onerror = null;
      this._lastEventId = '';
      this._retry = 3000;
      this._timer = 0;
      this._connect();
    }

    _connect() {
      // Unique across documents and connections: the host ends the old
      // document's streams on navigation, and a late message for an old
      // stream must not reach a new one.
      this._sid = crypto.randomUUID();
      this._decoder = new TextDecoder();
      this._buffer = '';
      this._cr = false;
      this._event = '';
      this._data = [];
      sources.set(this._sid, this);
      const msg = { stream: 'open', sid: this._sid, url: this.url };
      if (this._lastEventId) msg.lastEventId = this._lastEventId;
      send(msg);
    }

    close() {
      clearTimeout(this._timer);
      this._timer = 0;
      if (this.readyState === HostEventSource.CLOSED) return;
      this.readyState = HostEventSource.CLOSED;
      if (sources.get(this._sid) === this) {
        sources.delete(this._sid);
        send({ stream: 'close', sid: this._sid });
      }
    }

    _fire(type, event) {
      const handler = this['on' + type];
      if (typeof handler === 'function') handler.call(this, event);
      this.dispatchEvent(event);
    }

    _opened(msg) {
      if (msg.status !== 200 || !/^text\/event-stream/i.test(msg.type || '')) {
        this._failed();
        return;
      }
      this.readyState = HostEventSource.OPEN;
      this._fire('open', new Event('open'));
    }

    // _failed fails the connection: a bad answer, never retried.
    _failed() {
      this.readyState = HostEventSource.CLOSED;
      if (sources.get(this._sid) === this) {
        sources.delete(this._sid);
        send({ stream: 'close', sid: this._sid });
      }
      this._fire('error', new Event('error'));
    }

    // _ended reconnects after the stream ended or could not be opened,
    // unless an error handler closes the source.
    _ended() {
      sources.delete(this._sid);
      this.readyState = HostEventSource.CONNECTING;
      this._fire('error', new Event('error'));
      if (this.readyState !== HostEventSource.CONNECTING) return;
      this._timer = setTimeout(() => {
        this._timer = 0;
        if (this.readyState === HostEventSource.CONNECTING) this._connect();
      }, this._retry);
    }

    _chunk(base64) {
      const bin = atob(base64 || '');
      const bytes = new Uint8Array(bin.length);
      for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
      let text = this._decoder.decode(bytes, { stream: true });
      if (text) {
        // A CRLF split between chunks is one line ending, not two.
        if (this._cr && text[0] === '\n') text = text.slice(1);
        this._cr = text.endsWith('\r');
      }
      this._buffer += text;
      // Lines end in CRLF, LF or CR (the SSE grammar).
      const lines = this._buffer.split(/\r\n|\n|\r/);
      this._buffer = lines.pop();
      for (const line of lines) this._line(line);
    }

    _line(line) {
      if (line === '') {
        this._dispatch();
        return;
      }
      if (line.startsWith(':')) return;
      const colon = line.indexOf(':');
      const field = colon < 0 ? line : line.slice(0, colon);
      let value = colon < 0 ? '' : line.slice(colon + 1);
      if (value.startsWith(' ')) value = value.slice(1);
      if (field === 'event') this._event = value;
      else if (field === 'data') this._data.push(value);
      else if (field === 'id' && !value.includes('\0')) this._lastEventId = value;
      else if (field === 'retry' && /^[0-9]+$/.test(value)) this._retry = Number(value);
    }

    _dispatch() {
      if (this._data.length === 0) {
        this._event = '';
        return;
      }
      const event = new MessageEvent(this._event || 'message', {
        data: this._data.join('\n'),
        lastEventId: this._lastEventId,
        origin: location.origin,
      });
      this._event = '';
      this._data = [];
      if (this.readyState !== HostEventSource.CLOSED) this._fire(event.type, event);
    }
  }
  HostEventSource.CONNECTING = 0;
  HostEventSource.OPEN = 1;
  HostEventSource.CLOSED = 2;

  channel.addEventListener('message', (e) => {
    let msg;
    try { msg = JSON.parse(e.data); } catch (_) { return; }
    const source = msg && msg.stream && sources.get(msg.sid);
    if (!source) return;
    if (msg.stream === 'open') source._opened(msg);
    else if (msg.stream === 'data') source._chunk(msg.data);
    else if (msg.stream === 'end') source._ended();
  });

  window.__gofastr_eventsource = true;
  window.EventSource = function EventSource(url, init) {
    const target = new URL(url, document.baseURI);
    if (target.origin !== location.origin && Native) return new Native(url, init);
    return new HostEventSource(url, init);
  };
  window.EventSource.CONNECTING = 0;
  window.EventSource.OPEN = 1;
  window.EventSource.CLOSED = 2;
})();
