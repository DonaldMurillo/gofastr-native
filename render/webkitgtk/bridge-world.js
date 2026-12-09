// gofastr-native WebKitGTK host: the isolated world's end of the bridge
// relay (see bridge-page.js). It runs in the host's isolated script world
// of the top frame only, where the "gofastr" script message handler is
// registered, and passes each request from the page's world to it.
(() => {
  'use strict';
  const handler = window.webkit && window.webkit.messageHandlers && window.webkit.messageHandlers.gofastr;
  if (!handler) return;
  document.addEventListener('__gofastr_bridge_request', (e) => {
    let request;
    try { request = JSON.parse(e.detail); } catch (_) { return; }
    if (!request || typeof request.message !== 'string') return;
    const answer = (ok, value) => document.dispatchEvent(new CustomEvent('__gofastr_bridge_reply', {
      detail: JSON.stringify({ seq: request.seq, ok, value: String(value) }),
    }));
    handler.postMessage(request.message).then(
      (value) => answer(true, value),
      (err) => answer(false, (err && err.message) || err),
    );
  });
})();
