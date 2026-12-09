// gofastr-native WebKitGTK host: the page's end of the bridge relay.
//
// WebKitGTK gives a script message handler every frame's messages and
// does not say which frame sent one, so the host registers its "gofastr"
// handler in an isolated script world instead of the page's. This script
// runs in the page's world of the top frame only and gives bridge.js the
// channel it uses on iOS and macOS, window.webkit.messageHandlers.gofastr,
// whose postMessage returns a Promise of the reply string. It carries each
// message to bridge-world.js, which runs in the isolated world of the same
// document, over DOM events on the document; a frame on another origin
// cannot reach this document, so it cannot reach the bridge.
//
// Events, both with a JSON string detail:
//   __gofastr_bridge_request  {"seq":1,"message":"..."}
//   __gofastr_bridge_reply    {"seq":1,"ok":true,"value":"..."}
(() => {
  'use strict';
  if (window.webkit && window.webkit.messageHandlers && window.webkit.messageHandlers.gofastr) return;

  const pending = new Map();
  let seq = 0;
  document.addEventListener('__gofastr_bridge_reply', (e) => {
    let reply;
    try { reply = JSON.parse(e.detail); } catch (_) { return; }
    const done = reply && pending.get(reply.seq);
    if (!done) return;
    pending.delete(reply.seq);
    if (reply.ok) done.resolve(String(reply.value));
    else done.reject(new Error(String(reply.value)));
  });

  const gofastr = Object.freeze({
    postMessage(message) {
      if (typeof message !== 'string') {
        return Promise.reject(new TypeError('the gofastr bridge takes a string'));
      }
      return new Promise((resolve, reject) => {
        const id = ++seq;
        pending.set(id, { resolve, reject });
        document.dispatchEvent(new CustomEvent('__gofastr_bridge_request', {
          detail: JSON.stringify({ seq: id, message }),
        }));
      });
    },
  });
  Object.defineProperty(window, 'webkit', {
    value: Object.freeze({ messageHandlers: Object.freeze({ gofastr }) }),
    enumerable: false,
    configurable: false,
    writable: false,
  });
})();
