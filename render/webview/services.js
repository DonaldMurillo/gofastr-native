(() => {
  'use strict';
  if (window.__gofastr_services) return;
  const maximum = 1048576;
  const statuses = ['completed', 'cancelled', 'denied', 'unsupported', 'failed'];
  const issued = new Set();
  const playback = new Map();
  const playbackSources = new Map();
  let current;
  let sequence = 0;
  let discovered;
  let discoveredValue;
  const element = (tag, text, attributes) => window.__gofastr_components.element(tag, text, attributes);
  const bridge = () => {
    const injected = window.__gofastrDeviceServices;
    if (typeof injected?.capabilities === 'function' && typeof injected?.perform === 'function') return injected;
    const handler = window.webkit?.messageHandlers?.gofastrServices;
    if (typeof handler?.postMessage === 'function') return {
      capabilities: () => handler.postMessage({ kind: 'capabilities' }),
      perform: (request, serviceId) => handler.postMessage({ kind: 'perform', serviceId, request }),
    };
    return null;
  };
  const snapshotChannel = window === window.top ? window.__gofastrAndroidSnapshots : null;
  const snapshotKinds = {
    network: { capability: 'network/v1', operations: { status: 'network-status' }, label: 'Network status' },
    deviceInfo: { capability: 'deviceinfo/v1', operations: { info: 'device-info', battery: 'battery', locale: 'locale', thermal: 'thermal' }, label: 'Device snapshot' },
  };
  const contactPicker = { capability: 'contacts/v1', operations: { 'single-phone': 'contact-phone' } };
  const reminders = { capability: 'notifications/v1', operations: {
    status: 'reminder-status', schedule: 'reminder-schedule', cancel: 'reminder-cancel',
  } };
  const androidClipboard = { capability: 'clipboard/v1', operations: { read: 'clipboard-read', write: 'clipboard-write' } };
  const androidSharing = { capability: 'sharing/v1', operations: { text: 'share-text' } };
  const androidOpenURL = { capability: 'open-url/v1', operations: { open: 'open-url' } };
  const androidBrowser = { capability: 'browser/v1', operations: { open: 'browser-open' } };
  const androidAppSettings = { capability: 'app-settings/v1', operations: { 'open-app': 'app-settings-open' } };
  const androidBridged = [
    ...Object.values(snapshotKinds),
    contactPicker,
    reminders,
    androidClipboard,
    androidSharing,
    androidOpenURL,
    androidBrowser,
    androidAppSettings,
  ];
  const reminderLabels = { status: 'Check reminder status', schedule: 'Schedule reminder', cancel: 'Cancel reminder' };
  const calendarLabels = {
    status: 'Check calendar access', add: 'Add calendar event', read: 'Read calendar events',
    edit: 'Open calendar editor', calendars: 'List calendars', update: 'Update calendar event', delete: 'Delete calendar event',
  };
  const locationLabels = {
    status: 'Check location status', authorize: 'Allow location access',
    current: 'Read current location', track: 'Track location',
  };
  const hostOperationCatalog = {
    'notifications/v1': ['status', 'schedule', 'cancel'],
    'sharing/v1': ['text', 'files'],
    'clipboard/v1': ['write'],
    'contacts/v1': ['single-phone', 'single-email', 'single-postal', 'session'],
    'browser/v1': ['open'],
    'calendar/v1': ['status', 'add', 'read', 'edit', 'calendars', 'update', 'delete'],
    'location/v1': ['status', 'authorize', 'current', 'track'],
    'network/v1': ['status'],
    'deviceinfo/v1': ['info', 'battery'],
  };
  const operationGatedCapabilities = ['browser/v1', 'calendar/v1', 'location/v1', 'network/v1', 'deviceinfo/v1'];
  const legacyCapabilities = ['notifications/v1', 'sharing/v1', 'clipboard/v1', 'audio/v1', 'contacts/v1'];
  let snapshotSequence = 0;
  let snapshotPending;
  let snapshotDiscovery;
  let snapshotCommitMissing = false;
  const snapshotRequest = (operation, serviceId) => {
    if (typeof snapshotChannel?.postMessage !== 'function' || document.hidden || snapshotPending) return Promise.resolve();
    return new Promise(resolve => {
      const id = ++snapshotSequence;
      const readyEvent = 'gofastr-android-snapshot-ready';
      const reminderPermission = operation === reminders.operations.schedule;
      const interactive = reminderPermission ||
        operation === contactPicker.operations['single-phone'] ||
        operation === androidSharing.operations.text ||
        operation === androidBrowser.operations.open;
      let acknowledged = false;
      const pending = { id, serviceId, interactive, started: () => {
        if (acknowledged) return;
        acknowledged = true;
        clearTimeout(timer);
        // Give the host time to return its cancellation after the permission deadline.
        if (reminderPermission) timer = setTimeout(() => pending.finish(), 65000);
      }, finish: result => {
        if (snapshotPending !== pending) return;
        snapshotPending = null;
        clearTimeout(timer);
        window.removeEventListener(readyEvent, send);
        resolve(result);
      } };
      const send = () => {
        const token = window.__gofastrAndroidSnapshotDocument;
        if (typeof token !== 'string') return;
        window.removeEventListener(readyEvent, send);
        clearTimeout(timer);
        if (document.hidden) { pending.finish({ status: 'cancelled' }); return; }
        pending.token = token;
        timer = setTimeout(() => pending.finish(), 2000);
        const message = serviceId ? [token, id, operation, serviceId] : [token, id, operation];
        try { snapshotChannel.postMessage(JSON.stringify(message)); }
        catch (_) { pending.finish(); }
      };
      // A loaded native channel can precede the committed document. Use the
      // host transport's startup budget before timing the actual request.
      let timer = setTimeout(() => pending.finish(), 10000);
      snapshotPending = pending;
      window.addEventListener(readyEvent, send);
      send();
    });
  };
  if (snapshotChannel) snapshotChannel.onmessage = event => {
    try {
      const reply = JSON.parse(event.data);
      const pending = snapshotPending;
      if (!pending || pending.id !== reply.id || pending.token !== window.__gofastrAndroidSnapshotDocument) return;
      if (reply.started === true) {
        if (pending.interactive) pending.started();
        return;
      }
      pending.finish(reply.result);
    } catch (_) {}
  };
  const snapshotDiscoveryInfo = () => {
    if (snapshotCommitMissing && typeof window.__gofastrAndroidSnapshotDocument === 'string') {
      snapshotDiscovery = undefined;
      snapshotCommitMissing = false;
    }
    return snapshotDiscovery ||= snapshotRequest('capabilities').then(facts => {
      snapshotCommitMissing = !!snapshotChannel && !facts && typeof window.__gofastrAndroidSnapshotDocument !== 'string';
      const operations = {};
      const known = new Set();
      for (const { capability, operations: catalog } of androidBridged) {
        if (!Array.isArray(facts?.[capability])) continue;
        known.add(capability);
        const supported = Object.keys(catalog).filter(operation => facts[capability].includes(operation));
        if (supported.length) operations[capability] = supported;
      }
      return { operations, known };
    });
  };
  const snapshotOperations = () => snapshotDiscoveryInfo().then(info => info.operations);
  const scannerCapability = 'scanner/v1';
  const barcodeFormats = new Map(Object.entries({
    qr_code: 'qr', ean_13: 'ean13', upc_a: 'ean13', ean_8: 'ean8', upc_e: 'upce',
    code_39: 'code39', code_93: 'code93', code_128: 'code128', itf: 'itf14',
    pdf417: 'pdf417', aztec: 'aztec', data_matrix: 'datamatrix',
  }));
  const maxScanBytes = 16 * 1024 * 1024;
  const maxScanHeaderBytes = 256 * 1024;
  const maxScanSide = 4096;
  const maxScanPixels = 16000000;
  const scanTimeout = 10000;
  const liveScanTimeout = 30000;
  const liveScanInterval = 100;
  let scannerDiscovery;
  const scanInput = () => element('input', '', {
    type: 'file', accept: 'image/png,image/jpeg', 'aria-label': 'Choose image', 'data-gfw-scan-input': '',
  });
  const canSelectImage = input => input.type === 'file' && typeof input.files?.item === 'function' && 'oncancel' in input;
  const canScanImage = input => typeof window.createImageBitmap === 'function' &&
    typeof window.ImageBitmap?.prototype?.close === 'function' && canSelectImage(input);
  const canScanLive = video => {
    const policy = document.permissionsPolicy || document.featurePolicy;
    return window.isSecureContext && typeof navigator.mediaDevices?.getUserMedia === 'function' && 'srcObject' in video &&
      typeof video.play === 'function' && typeof video.pause === 'function' && policy?.allowsFeature?.('camera') !== false;
  };
  const discoverScanner = () => scannerDiscovery ||= (async () => {
    let timer;
    try {
      const Detector = window.BarcodeDetector;
      if (!window.isSecureContext || typeof Detector !== 'function' ||
          typeof Detector.getSupportedFormats !== 'function' || typeof TextEncoder !== 'function') return;
      const modes = [];
      if (canScanImage(scanInput())) modes.push('image');
      if (canScanLive(document.createElement('video'))) modes.push('live');
      if (!modes.length) return;
      const reported = await Promise.race([
        Detector.getSupportedFormats(), new Promise(resolve => { timer = setTimeout(resolve, 2000); }),
      ]);
      if (!Array.isArray(reported)) return;
      const formats = [...new Set(reported.filter(format => barcodeFormats.has(format)))];
      if (formats.length && typeof new Detector({ formats }).detect === 'function') return { Detector, formats, modes };
    } catch (_) {}
    finally { clearTimeout(timer); }
  })();
  const operations = async () => {
    const [host, snapshots, scanner] = await Promise.all([discoverHost(), snapshotOperations(), discoverScanner()]);
    const merged = { ...host.operations, ...snapshots };
    if (scanner) merged[scannerCapability] = [...scanner.modes];
    return merged;
  };
  const audioType = () => {
    if (!window.isSecureContext || typeof navigator.mediaDevices?.getUserMedia !== 'function' ||
        typeof window.MediaRecorder !== 'function' || typeof Blob !== 'function' ||
        typeof Blob.prototype.arrayBuffer !== 'function' || typeof btoa !== 'function' ||
        typeof URL.createObjectURL !== 'function' || typeof URL.revokeObjectURL !== 'function') return '';
    return ['audio/webm;codecs=opus', 'audio/mp4', 'audio/ogg;codecs=opus', 'audio/wav']
      .find(type => window.MediaRecorder.isTypeSupported?.(type)) || '';
  };
  const fallbackCapabilities = () => ({
    'contacts/v1': 'unavailable',
    'notifications/v1': 'unavailable',
    'browser/v1': 'unavailable',
    'calendar/v1': 'unavailable',
    'sharing/v1': typeof navigator.share === 'function' || typeof Blob === 'function' && typeof atob === 'function' && typeof URL.createObjectURL === 'function' ? 'fallback' : 'unavailable',
    'clipboard/v1': window.isSecureContext && typeof navigator.clipboard?.writeText === 'function' ? 'fallback' : 'unavailable',
    'audio/v1': audioType() ? 'fallback' : 'unavailable',
    'iap/v1': 'unavailable',
    'live/v1': 'available',
  });
  const serviceDefinitions = () => window.__gofastr_service_extension_definitions || [];
  // One adapter's failure must not break discovery, and an adapter can never
  // override a core capability the renderer reports.
  const extensionCapabilities = () => {
    const facts = {};
    for (const adapter of Array.isArray(serviceDefinitions()) ? serviceDefinitions() : []) {
      try {
        const reported = adapter.capabilities();
        if (reported && typeof reported === 'object' && !Array.isArray(reported)) Object.assign(facts, reported);
      } catch (_) {}
    }
    return facts;
  };
  const negotiate = async () => {
    const [host, snapshots, scanner] = await Promise.all([discoverHost(), snapshotDiscoveryInfo(), discoverScanner()]);
    const discoveredOperations = { ...host.operations, ...snapshots.operations };
    if (scanner) discoveredOperations[scannerCapability] = [...scanner.modes];
    const result = { ...extensionCapabilities(), ...host.capabilities, [scannerCapability]: 'unavailable' };
    for (const { capability } of Object.values(snapshotKinds)) delete result[capability];
    if (snapshotChannel) {
      result[reminders.capability] = 'unavailable';
      for (const capability of snapshots.known) result[capability] = 'unavailable';
    }
    for (const capability of Object.keys(discoveredOperations)) {
      result[capability] = Object.hasOwn(snapshots.operations, capability) ? 'available' :
        (host.capabilities[capability] === 'fallback' ? 'fallback' : 'available');
    }
    return { capabilities: result, operations: discoveredOperations };
  };
  const capabilities = async () => (await negotiate()).capabilities;
  const discoverHost = () => discovered ||= (async () => {
    const host = bridge();
    if (!host) {
      discoveredValue = { capabilities: fallbackCapabilities(), operations: {} };
      return discoveredValue;
    }
    let facts;
    let hostOps;
    let timer;
    try {
      const queries = [host.capabilities()];
      if (typeof host.operations === 'function') queries.push(Promise.resolve().then(() => host.operations()).catch(() => undefined));
      const settled = await Promise.race([
        Promise.all(queries),
        new Promise(resolve => { timer = setTimeout(resolve, 2000); }),
      ]);
      if (Array.isArray(settled)) [facts, hostOps] = settled;
    } catch (_) {}
    finally { clearTimeout(timer); }
    const rawCaps = facts && typeof facts === 'object' && !Array.isArray(facts)
      ? (facts.capabilities && typeof facts.capabilities === 'object' && !Array.isArray(facts.capabilities) ? facts.capabilities : facts)
      : {};
    const rawOps = hostOps && typeof hostOps === 'object' && !Array.isArray(hostOps)
      ? hostOps
      : (facts?.operations && typeof facts.operations === 'object' && !Array.isArray(facts.operations) ? facts.operations : {});
    const caps = { 'live/v1': 'available', 'browser/v1': 'unavailable', 'iap/v1': 'unavailable', 'calendar/v1': 'unavailable', 'location/v1': 'unavailable' };
    for (const capability of legacyCapabilities) {
      caps[capability] = ['available', 'fallback', 'unavailable'].includes(rawCaps?.[capability]) ? rawCaps[capability] : 'unavailable';
    }
    const ops = {};
    for (const [capability, allowed] of Object.entries(hostOperationCatalog)) {
      const reported = rawOps?.[capability];
      if (!Array.isArray(reported)) continue;
      const support = ['available', 'fallback'].includes(rawCaps?.[capability]) ? rawCaps[capability] : '';
      if (!support) continue;
      const supported = allowed.filter(operation => reported.includes(operation));
      if (!supported.length) continue;
      ops[capability] = supported;
      if (operationGatedCapabilities.includes(capability)) caps[capability] = support;
    }
    discoveredValue = { capabilities: caps, operations: ops };
    return discoveredValue;
  })();
  const kindOf = request => {
    const kinds = ['browser', 'notification', 'share', 'clipboard', 'openURL', 'appSettings', 'audio', 'contacts', 'iap', 'calendar', 'location', 'deviceInfo', 'network', 'scan', 'extension'].filter(key => request?.[key] != null);
    if (kinds.includes('extension') && (typeof request.extension.name !== 'string' || typeof request.extension.payload !== 'string')) throw new Error('Invalid service extension request.');
    for (const kind of kinds) {
      if (Object.hasOwn(snapshotKinds, kind) && (!Object.hasOwn(snapshotKinds[kind].operations, request[kind].operation) ||
          Object.keys(request[kind]).length !== 1)) throw new Error('Invalid device snapshot request.');
    }
    return kinds.length === 1 ? kinds[0] : '';
  };
  const bytesOf = file => {
    if (!file || typeof file.name !== 'string' || !file.name || file.name.length > 200 || /[/\\:\u0000-\u001f\u007f]/.test(file.name) ||
        typeof file.mediaType !== 'string' || !/^[a-z0-9!#$&^_.+-]+\/[a-z0-9!#$&^_.+-]+(?:;[^\r\n]*)?$/i.test(file.mediaType) ||
        typeof file.data !== 'string' || !file.data) throw new Error('Invalid or oversized private file.');
    const bytes = window.__gofastr_components.decodeBase64(file.data, maximum, 'Invalid or oversized private file.');
    if (!bytes.length || bytes.length > maximum) throw new Error('Invalid or oversized private file.');
    return bytes;
  };
  const audioBytes = file => {
    const bytes = bytesOf(file);
    const text = (offset, length) => String.fromCharCode(...bytes.slice(offset, offset + length));
    const type = file.mediaType.split(';')[0].toLowerCase();
    const valid = type === 'audio/webm' ? bytes.length >= 16 && bytes[0] === 26 && bytes[1] === 69 && bytes[2] === 223 && bytes[3] === 163 :
      type === 'audio/ogg' ? bytes.length >= 32 && text(0, 4) === 'OggS' :
      ['audio/mp4', 'audio/m4a', 'audio/x-m4a'].includes(type) ? bytes.length >= 16 && text(4, 4) === 'ftyp' :
      type === 'audio/aac' ? bytes.length >= 7 && bytes[0] === 255 && (bytes[1] & 246) === 240 :
      ['audio/wav', 'audio/wave', 'audio/x-wav'].includes(type) ? bytes.length >= 44 && text(0, 4) === 'RIFF' && text(8, 4) === 'WAVE' : false;
    if (!valid) throw new Error('The recording does not contain supported audio.');
    return bytes;
  };
  const feedback = (view, message, error = false) => {
    if (current !== view) return;
    view.feedback.textContent = message;
    view.feedback.setAttribute('aria-live', error ? 'assertive' : 'polite');
  };
  const stopStream = stream => {
    for (const track of stream?.getTracks() || []) { track.onended = null; track.onmute = null; track.stop(); }
  };
  const stopTracks = view => {
    stopStream(view.stream);
    view.stream = null;
  };
  const detachPlayer = (player, url) => {
    if (player) { player.pause?.(); player.removeAttribute('src'); player.load?.(); }
    if (url) URL.revokeObjectURL(url);
  };
  const cleanupAudio = view => {
    clearTimeout(view.timer);
    if (view.recorder) {
      view.recorder.ondataavailable = null;
      view.recorder.onstop = null;
      view.recorder.onerror = null;
      if (view.recorder.state !== 'inactive') { try { view.recorder.stop(); } catch (_) {} }
      view.recorder = null;
    }
    stopTracks(view);
    detachPlayer(view.preview, view.url);
    view.url = null;
    view.chunks = [];
    view.blob = null;
  };
  const cleanupScan = view => {
    clearTimeout(view.scanTimer);
    clearTimeout(view.scanFrameTimer);
    stopStream(view.scanStream);
    view.scanStream = null;
    if (view.scanVideo) {
      view.scanVideo.pause();
      view.scanVideo.srcObject = null;
      view.scanVideo.remove();
      view.scanVideo = null;
    }
    view.scanInput?.remove();
    view.scanInput = null;
    view.scanBitmap?.close();
    view.scanBitmap = null;
  };
  const close = (root, restore = true) => {
    if (!current || current.root !== root) return;
    const view = current;
    current = null;
    if (snapshotPending?.serviceId === view.serviceId) snapshotPending.finish();
    cleanupAudio(view);
    cleanupScan(view);
    for (const url of view.downloadURLs) URL.revokeObjectURL(url);
    view.downloadURLs.clear();
    window.__gofastr_foreground?.release(view);
    if (view.dialog.open) view.dialog.close?.();
    view.dialog.remove();
    if (restore && view.opener?.isConnected && !view.opener.disabled) view.opener.focus({ preventScroll: true });
  };
  const lock = (view, busy) => {
    view.busy = busy;
    view.dialog.setAttribute('aria-busy', String(busy));
    for (const button of view.dialog.querySelectorAll('button')) button.disabled = busy || view.sent && !button.hasAttribute('data-gfw-service-complete');
  };
  const settle = async (view, outcome) => {
    if (current !== view || view.sent || !view.root.isConnected) return;
    view.sent = true;
    cleanupAudio(view);
    cleanupScan(view);
    lock(view, true);
    try { await view.respond(outcome, view.opener); if (current === view) close(view.root); }
    catch (error) {
      if (current !== view) return;
      view.resume = error.complete;
      view.completion.hidden = !view.resume;
      feedback(view, error.message || 'The result is uncertain. The device operation was not retried.', true);
    } finally { if (current === view) lock(view, false); }
  };
  const cancel = view => {
    if (current !== view || view.sent || view.hostPending || view.sharing) return;
    void settle(view, { status: 'cancelled', message: view.kind === 'scan' ? 'Scan cancelled.' : 'Service cancelled. Nothing was attached.' });
  };
  const hostResult = (view, result) => {
    if (!result || typeof result !== 'object' || !statuses.includes(result.status)) throw new Error('The device host returned an invalid result. It was not retried.');
    const outcome = { status: result.status };
    for (const key of ['message', 'permission', 'identifier']) if (typeof result[key] === 'string') outcome[key] = result[key];
    if (view.kind === 'audio' && result.status === 'completed') {
      if (!Number.isInteger(result.durationMillis) || result.durationMillis <= 0 || result.durationMillis > (view.request.audio.maxSeconds || 60) * 1000 ||
          audioBytes(result.file).length > (view.request.audio.maxBytes || maximum)) throw new Error('The device recording exceeded its admitted limits.');
      outcome.file = result.file;
      outcome.durationMillis = result.durationMillis;
    } else if (result.file) throw new Error('Only accepted audio can return private bytes.');
    if (result.contacts != null) {
      if (view.kind !== 'contacts' || result.status !== 'completed') throw new Error('Unexpected contact payload.');
      outcome.contacts = result.contacts;
    }
    if (result.calendar != null) {
      if (view.kind !== 'calendar' || result.status !== 'completed' || typeof result.calendar !== 'object' || Array.isArray(result.calendar)) {
        throw new Error('Unexpected calendar payload.');
      }
      outcome.calendar = result.calendar;
    }
    if (view.kind === 'calendar' && result.status === 'completed' && !outcome.calendar && view.request.calendar.operation !== 'edit') {
      throw new Error('The device host returned an invalid calendar result.');
    }
    if (result.location != null) {
      if (view.kind !== 'location' || result.status !== 'completed' || typeof result.location !== 'object' || Array.isArray(result.location)) {
        throw new Error('Unexpected location payload.');
      }
      outcome.location = result.location;
    }
    if (view.kind === 'location' && result.status === 'completed' && !outcome.location) {
      throw new Error('The device host returned an invalid location result.');
    }
    if (result.clipboard != null) {
      if (view.kind !== 'clipboard' || view.request.clipboard?.operation !== 'read' || result.status !== 'completed' ||
          typeof result.clipboard !== 'object' || Array.isArray(result.clipboard) || typeof result.clipboard.text !== 'string' ||
          result.clipboard.image != null) {
        throw new Error('Unexpected clipboard payload.');
      }
      outcome.clipboard = { text: result.clipboard.text };
    }
    if (view.kind === 'clipboard' && view.request.clipboard?.operation === 'read' && result.status === 'completed' && !outcome.clipboard) {
      throw new Error('The device host returned an invalid clipboard result.');
    }
    if (result.appSettings != null) {
      if (view.kind !== 'appSettings' || result.status !== 'completed' ||
          typeof result.appSettings !== 'object' || Array.isArray(result.appSettings) || result.appSettings.handedOff !== true) {
        throw new Error('Unexpected app settings payload.');
      }
      outcome.appSettings = { handedOff: true };
    }
    if (view.kind === 'appSettings') {
      if (outcome.permission) throw new Error('App settings cannot report a permission state.');
      if (result.status === 'completed' && !outcome.appSettings) throw new Error('The device host returned an invalid app settings result.');
    }
    for (const kind of Object.keys(snapshotKinds)) {
      if (result[kind] != null) {
        if (view.kind !== kind || result.status !== 'completed') throw new Error('Unexpected snapshot payload.');
        outcome[kind] = result[kind];
      }
    }
    if (Object.hasOwn(snapshotKinds, view.kind) && result.status === 'completed') {
      const payload = outcome[view.kind];
      if (!payload || typeof payload !== 'object' || Array.isArray(payload) ||
          (view.kind === 'deviceInfo' && (Object.keys(payload).length !== 1 || !payload[view.request.deviceInfo.operation]))) {
        throw new Error('The device host returned an invalid snapshot.');
      }
    }
    return outcome;
  };
  const performHost = async view => {
    if (current !== view || view.started || view.sent) return;
    view.started = true;
    view.hostPending = true;
    lock(view, true);
    try { await settle(view, hostResult(view, await view.host.perform(view.request, view.serviceId))); }
    catch (error) { await settle(view, { status: 'failed', message: 'The device outcome could not be confirmed. It was not retried. ' + (error.message || '') }); }
    finally { view.hostPending = false; if (current === view) lock(view, false); }
  };
  // performExtension runs a compiled service adapter once and settles its outcome.
  const performExtension = async view => {
    if (current !== view || view.started || view.sent) return;
    view.started = true;
    // Like a host service, a running adapter cannot be cancelled: its outcome is reported.
    view.hostPending = true;
    lock(view, true);
    const operation = view.request.extension;
    let outcome;
    try {
      const adapter = serviceDefinitions().find(item => item.name === operation.name);
      const support = adapter?.capabilities()[operation.name];
      if (support !== 'available' && support !== 'fallback') outcome = { status: 'unsupported', message: 'This service is not available in this renderer.' };
      else {
        const result = await adapter.perform(JSON.parse(operation.payload));
        if (!result || typeof result !== 'object' || !statuses.includes(result.status)) throw new Error('invalid outcome');
        outcome = { status: result.status };
        if (typeof result.message === 'string' && new TextEncoder().encode(result.message).length <= 512 && !/[\u0000-\u001f\u007f-\u009f]/.test(result.message)) outcome.message = result.message;
        if (result.status === 'completed') {
          if (!result.result || typeof result.result !== 'object' || Array.isArray(result.result)) throw new Error('the result must be a JSON object');
          const text = JSON.stringify(result.result);
          if (typeof text !== 'string' || new TextEncoder().encode(text).length > 65536) throw new Error('invalid result');
          outcome.extension = text;
        }
      }
    } catch (error) {
      outcome = { status: 'failed', message: 'The ' + operation.name + ' adapter failed (' + (error?.message || error) + '). It was not retried.' };
    }
    view.hostPending = false;
    await settle(view, outcome);
  };
  const button = (view, label, selector, handler) => {
    const control = element('button', label, { type: 'button', [selector]: '' });
    control.addEventListener('click', event => { if (!control.disabled && current === view && !view.sent) handler(event); });
    view.actions.append(control);
    return control;
  };
  const activeScan = view => current === view && !view.sent && view.root.isConnected && view.dialog.isConnected;
  const scanResult = (codes, formats) => {
    const encoder = new TextEncoder();
    for (const code of codes) {
      if (!formats.includes(code?.format) || typeof code.rawValue !== 'string') continue;
      const symbology = barcodeFormats.get(code.format);
      let value = code.rawValue;
      if (code.format === 'upc_a') {
        if (!/^\d{12}$/.test(value)) continue;
        value = '0' + value;
      }
      if (symbology === 'itf14' && !/^\d{14}$/.test(value)) continue;
      // In Unicode mode this range matches unpaired surrogates only.
      if (!value || value.length > 4096 || /[\uD800-\uDFFF]/u.test(value) || encoder.encode(value).length > 4096) continue;
      return { value, symbology };
    }
  };
  const scanDimensionsAllowed = (width, height) => Number.isInteger(width) && Number.isInteger(height) &&
    width > 0 && height > 0 && width <= maxScanSide && height <= maxScanSide && width * height <= maxScanPixels;
  const activeLiveScan = view => {
    if (current !== view || view.sent) return false;
    if (!view.root.isConnected) { close(view.root, false); return false; }
    if (document.hidden || !view.dialog.open || !view.root.contains(view.dialog) || !view.dialog.contains(view.scanVideo)) {
      cancel(view);
      return false;
    }
    return true;
  };
  const detectLiveScan = async view => {
    if (!activeLiveScan(view)) return;
    const video = view.scanVideo;
    try {
      if (video.readyState >= video.HAVE_CURRENT_DATA) {
        if (!scanDimensionsAllowed(video.videoWidth, video.videoHeight)) throw new Error('Invalid camera frame size.');
        const codes = await view.detector.detect(video);
        if (!activeLiveScan(view)) return;
        if (!Array.isArray(codes)) throw new Error('Invalid barcode detection result.');
        const scan = scanResult(codes, view.scanFormats);
        if (scan) { await settle(view, { status: 'completed', scan }); return; }
      }
      // Schedule only after detection settles, so frames never queue behind it.
      view.scanFrameTimer = setTimeout(() => void detectLiveScan(view), liveScanInterval);
    } catch (_) {
      if (activeLiveScan(view)) await settle(view, { status: 'failed', message: 'The camera preview could not be scanned.' });
    }
  };
  const startLiveScan = async (view, control) => {
    if (view.started || !activeLiveScan(view)) return;
    const video = view.scanVideo;
    const unavailable = { status: 'unsupported', message: 'Live scanning is unavailable in this WebView.' };
    if (!canScanLive(video)) { await settle(view, unavailable); return; }
    view.started = true;
    control.disabled = true;
    view.cancelButton.focus({ preventScroll: true });
    feedback(view, 'Requesting camera access…');
    view.scanTimer = setTimeout(() => {
      if (activeLiveScan(view)) void settle(view, { status: 'failed', message: 'Live scanning timed out.' });
    }, liveScanTimeout);
    let stream;
    try {
      stream = await navigator.mediaDevices.getUserMedia({
        audio: false, video: { facingMode: { ideal: 'environment' }, width: { ideal: 1280 }, height: { ideal: 720 } },
      });
    } catch (error) {
      if (!activeLiveScan(view)) return;
      if (error?.name === 'NotFoundError') await settle(view, unavailable);
      else if (error?.name === 'NotAllowedError' || error?.name === 'SecurityError') {
        await settle(view, { status: 'denied', permission: 'camera', message: 'Camera access was denied.' });
      } else await settle(view, { status: 'failed', message: 'The camera could not be opened.' });
      return;
    }
    if (!activeLiveScan(view)) { stopStream(stream); return; }
    view.scanStream = stream;
    try {
      const tracks = stream.getVideoTracks();
      if (!tracks.length || tracks.some(track => track.readyState === 'ended')) throw new Error('No active camera track.');
      for (const track of tracks) { track.onended = () => cancel(view); track.onmute = () => cancel(view); }
      video.srcObject = stream;
      video.hidden = false;
      await video.play();
      if (!activeLiveScan(view)) return;
      feedback(view, 'Point the camera at a barcode.');
      void detectLiveScan(view);
    } catch (_) {
      if (activeLiveScan(view)) await settle(view, { status: 'failed', message: 'The camera preview could not start.' });
    }
  };
  const scanImageSize = async file => {
    const length = Math.min(file.size, maxScanHeaderBytes);
    const data = new DataView(await file.slice(0, length).arrayBuffer());
    if (data.byteLength !== length || length < 4) throw new Error('Incomplete image header.');
    if (length >= 33 && data.getUint32(0) === 0x89504e47 && data.getUint32(4) === 0x0d0a1a0a &&
        data.getUint32(8) === 13 && data.getUint32(12) === 0x49484452) {
      return [data.getUint32(16), data.getUint32(20)];
    }
    if (data.getUint16(0) === 0xffd8) {
      let size;
      let offset = 2;
      while (offset + 4 <= length && data.getUint8(offset++) === 0xff) {
        while (offset < length && data.getUint8(offset) === 0xff) offset++;
        if (offset + 2 >= length) break;
        const marker = data.getUint8(offset++);
        if (marker === 0xda && size) return size;
        if (marker === 0xd8 || marker === 0xd9 || marker === 0x00 || (marker >= 0xd0 && marker <= 0xd7)) break;
        const segment = data.getUint16(offset);
        if (segment < 2 || segment > length - offset) break;
        if (marker === 0xc0 || marker === 0xc1 || marker === 0xc2) {
          if (segment < 8 || size) break;
          size = [data.getUint16(offset + 5), data.getUint16(offset + 3)];
        }
        offset += segment;
      }
    }
    throw new Error('Choose a JPEG or PNG image.');
  };
  const decodeScan = async view => {
    if (!activeScan(view) || view.started || document.hidden) return;
    const files = view.scanInput.files;
    if (files?.length === 0) { cancel(view); return; }
    const file = files?.length === 1 ? files.item(0) : null;
    if (!file || !Number.isSafeInteger(file.size) || file.size < 1 || file.size > maxScanBytes) {
      await settle(view, { status: 'failed', message: 'Choose one image up to 16 MiB.' });
      return;
    }
    view.started = true;
    view.scanInput.disabled = true;
    feedback(view, 'Scanning image…');
    const fail = message => settle(view, { status: 'failed', message });
    view.scanTimer = setTimeout(() => void fail('Image scanning timed out.'), scanTimeout);
    let outcome;
    try {
      const size = await scanImageSize(file);
      if (!activeScan(view)) return;
      if (document.hidden) { cancel(view); return; }
      if (!scanDimensionsAllowed(...size)) {
        await fail('Choose an image up to 4096 pixels per side and 16 megapixels.');
        return;
      }
      const bitmap = await window.createImageBitmap(file);
      if (!(bitmap instanceof window.ImageBitmap)) throw new Error('Invalid decoded image.');
      if (!activeScan(view)) { bitmap.close(); return; }
      view.scanBitmap = bitmap;
      if (document.hidden) { cancel(view); return; }
      const { width, height } = bitmap;
      if (!scanDimensionsAllowed(width, height)) {
        await fail('Choose an image up to 4096 pixels per side and 16 megapixels.');
        return;
      }
      const codes = await view.detector.detect(bitmap);
      if (!activeScan(view)) return;
      if (document.hidden) { cancel(view); return; }
      if (!Array.isArray(codes)) throw new Error('Invalid barcode detection result.');
      const scan = scanResult(codes, view.scanFormats);
      outcome = scan ? { status: 'completed', scan } : { status: 'failed', message: 'No supported code was found in the image.' };
    } catch (_) {
      if (document.hidden) { cancel(view); return; }
      outcome = { status: 'failed', message: 'The image could not be scanned.' };
    }
    await settle(view, outcome);
  };
  const openScan = async view => {
    const unsupported = message => {
      feedback(view, message);
      const proceed = button(view, 'Continue', 'data-gfw-service-perform', () => void settle(view, { status: 'unsupported', message }));
      if (view.cancelButton) view.actions.insertBefore(proceed, view.cancelButton);
    };
    const { mode: requested, symbologies = [] } = view.request.scan;
    if (requested && requested !== 'image' && requested !== 'live') { unsupported('This WebView cannot scan a still camera photo.'); return; }
    feedback(view, 'Checking scanning support…');
    const scanner = await discoverScanner();
    if (!activeScan(view)) return;
    const mode = requested || scanner?.modes[0] || 'image';
    const unavailable = (mode === 'live' ? 'Live' : 'Image') + ' scanning is unavailable in this WebView.';
    if (!scanner?.modes.includes(mode)) { unsupported(unavailable); return; }
    const formats = scanner.formats.filter(format => !symbologies.length || symbologies.includes(barcodeFormats.get(format)));
    if (!formats.length) { unsupported('This WebView cannot scan the requested barcode formats.'); return; }
    try {
      view.detector = new scanner.Detector({ formats });
      if (typeof view.detector.detect !== 'function') throw new Error('Missing barcode detector.');
    } catch (_) { unsupported(unavailable); return; }
    view.scanFormats = formats;
    if (mode === 'live') {
      const video = element('video', '', { muted: '', playsinline: '', 'data-gfw-scan-preview': '', 'aria-hidden': 'true' });
      if (!canScanLive(video)) { unsupported(unavailable); return; }
      video.muted = true;
      video.hidden = true;
      view.scanVideo = video;
      view.dialog.insertBefore(video, view.actions);
      view.dialog.addEventListener('close', () => cancel(view));
      const start = button(view, 'Start camera', 'data-gfw-scan-start', event => {
        if (event.isTrusted) void startLiveScan(view, start);
      });
      view.actions.insertBefore(start, view.cancelButton);
      feedback(view, 'Use the camera to scan a barcode on this device.');
      return;
    }
    const input = scanInput();
    if (!canScanImage(input)) { unsupported(unavailable); return; }
    view.scanInput = input;
    input.addEventListener('change', event => {
      if (!event.isTrusted || !activeScan(view)) return;
      view.scanSelected = true;
      void decodeScan(view);
    });
    input.addEventListener('cancel', event => { if (event.isTrusted) cancel(view); });
    view.dialog.insertBefore(input, view.actions);
    feedback(view, 'Choose one image to scan on this device.');
  };
  const shareFiles = request => {
    if (!Array.isArray(request.files || []) || (request.files || []).length > 4 ||
        new TextEncoder().encode(request.text || '').length > 65536) throw new Error('The share request exceeds its limits.');
    let total = 0;
    return (request.files || []).map(file => {
      const bytes = bytesOf(file);
      total += bytes.length;
      if (total > maximum) throw new Error('Shared files exceed 1 MiB.');
      return { file, bytes };
    });
  };
  const fallbackShare = view => {
    const request = view.request.share;
    const files = shareFiles(request);
    let data = { title: request.title || '', text: request.text || '' };
    if (files.length && typeof File === 'function') data.files = files.map(({ file, bytes }) => new File([bytes], file.name, { type: file.mediaType }));
    const canShare = typeof navigator.share === 'function' && (!files.length || data.files && typeof navigator.canShare === 'function' && navigator.canShare(data));
    if (canShare) button(view, 'Share…', 'data-gfw-service-perform', async () => {
      if (view.started) return;
      view.started = true;
      view.sharing = true;
      lock(view, true);
      try { await navigator.share(data); await settle(view, { status: 'completed', message: 'Shared using the system share sheet.' }); }
      catch (error) { await settle(view, { status: error.name === 'AbortError' ? 'cancelled' : 'failed', message: error.name === 'AbortError' ? 'Sharing cancelled.' : 'System sharing failed. It was not retried.' }); }
      finally { view.sharing = false; if (current === view) lock(view, false); }
    });
    else {
      feedback(view, 'System sharing is unavailable. Explicit downloads are not sharing, and an external disk save cannot be confirmed.');
      const downloads = [...files];
      if (request.text) downloads.unshift({ file: { name: 'shared-text.txt', mediaType: 'text/plain' }, bytes: new TextEncoder().encode(request.text) });
      const supported = typeof Blob === 'function' && typeof URL.createObjectURL === 'function' && typeof URL.revokeObjectURL === 'function';
      if (!supported) feedback(view, 'System sharing and explicit file downloads are unavailable in this browser.');
      for (const { file, bytes } of supported ? downloads : []) button(view, 'Download ' + file.name, 'data-gfw-service-download', () => {
        const url = URL.createObjectURL(new Blob([bytes], { type: file.mediaType }));
        view.downloadURLs.add(url);
        const link = element('a', '', { href: url, download: file.name, 'data-gfw-service-download-link': '' });
        link.addEventListener('click', event => event.stopPropagation());
        view.dialog.append(link);
        link.click();
        link.remove();
        setTimeout(() => { if (view.downloadURLs.delete(url)) URL.revokeObjectURL(url); }, 0);
        feedback(view, 'Download initiated. This is not sharing; an external disk save cannot be confirmed.');
      });
      button(view, supported ? 'Finish downloads' : 'Continue', 'data-gfw-service-perform', () => void settle(view, { status: 'unsupported', message: supported ? 'System sharing unavailable. Explicit browser downloads were offered, not actual sharing.' : 'System sharing and browser downloads are unavailable.' }));
    }
  };
  const record = async view => {
    if (view.started || current !== view) return;
    view.started = true;
    view.record.disabled = true;
    feedback(view, 'Requesting microphone access…');
    try {
      const stream = await navigator.mediaDevices.getUserMedia({ audio: true });
      if (current !== view || view.sent || !view.root.isConnected || document.hidden) { for (const track of stream.getTracks()) track.stop(); return; }
      view.stream = stream;
      for (const track of stream.getTracks()) { track.onended = () => cancel(view); track.onmute = () => cancel(view); }
      const recorder = new window.MediaRecorder(stream, { mimeType: audioType() });
      view.recorder = recorder;
      view.chunks = [];
      view.size = 0;
      view.startedAt = Date.now();
      view.pauseStarted = 0;
      view.pausedMillis = 0;
      recorder.ondataavailable = event => {
        if (current !== view || view.sent || !event.data?.size) return;
        view.size += event.data.size;
        if (view.size > view.maxBytes) { void settle(view, { status: 'failed', message: 'Recording exceeded its byte limit. No audio was attached.' }); return; }
        view.chunks.push(event.data);
      };
      recorder.onerror = () => void settle(view, { status: 'failed', message: 'Recording was interrupted. No audio was attached.' });
      recorder.onstop = () => {
        if (current !== view || view.sent) return;
        clearTimeout(view.timer);
        stopTracks(view);
        view.durationMillis = Math.min(view.maxSeconds * 1000, Math.max(1, (view.stoppedAt || Date.now()) - view.startedAt - view.pausedMillis - (view.pauseStarted ? (view.stoppedAt || Date.now()) - view.pauseStarted : 0)));
        view.blob = new Blob(view.chunks, { type: recorder.mimeType });
        view.chunks = [];
        if (!view.blob.size || view.blob.size > view.maxBytes) { void settle(view, { status: 'failed', message: 'The recording was empty or oversized. No audio was attached.' }); return; }
        view.url = URL.createObjectURL(view.blob);
        view.preview.src = view.url;
        view.preview.hidden = false;
        view.accept.hidden = false;
        view.pause.hidden = view.resumeButton.hidden = view.stop.hidden = true;
        feedback(view, 'Preview the recording, then accept it or cancel. It has not been attached.');
      };
      recorder.start(200);
      view.record.hidden = true;
      view.pause.hidden = view.stop.hidden = false;
      view.timer = setTimeout(() => stopRecording(view), view.maxSeconds * 1000);
      feedback(view, `Recording · maximum ${view.maxSeconds} seconds / ${view.maxBytes} bytes.`);
    } catch (error) { await settle(view, { status: ['NotAllowedError', 'SecurityError'].includes(error.name) ? 'denied' : 'failed', permission: 'microphone', message: 'Microphone access or recording is unavailable. No audio was attached.' }); }
  };
  const stopRecording = view => {
    if (current !== view || !view.recorder || view.recorder.state === 'inactive') return;
    view.stoppedAt = Date.now();
    view.stop.disabled = view.pause.disabled = view.resumeButton.disabled = true;
    view.recorder.stop();
    stopTracks(view);
    feedback(view, 'Preparing the recording preview…');
  };
  const fallbackAudio = view => {
    view.maxSeconds = view.request.audio.maxSeconds || 60;
    view.maxBytes = view.request.audio.maxBytes || maximum;
    if (!Number.isInteger(view.maxSeconds) || view.maxSeconds < 1 || view.maxSeconds > 60 || !Number.isInteger(view.maxBytes) || view.maxBytes < 1 || view.maxBytes > maximum) throw new Error('Invalid recording limits.');
    if (!audioType()) {
      feedback(view, 'Secure, supported MediaRecorder microphone recording is unavailable.');
      button(view, 'Continue', 'data-gfw-service-perform', () => void settle(view, { status: 'unsupported', message: 'Microphone recording is unavailable in this browser.' }));
      return;
    }
    feedback(view, 'Microphone permission is requested only when you press Record. Recording stops on interruption or departure.');
    view.preview = element('audio', '', { controls: '', preload: 'none', 'aria-label': 'Recording preview', 'data-gfw-audio-preview': '' });
    view.preview.hidden = true;
    view.dialog.append(view.preview);
    view.record = button(view, 'Record', 'data-gfw-audio-record', () => void record(view));
    view.pause = button(view, 'Pause', 'data-gfw-audio-pause', () => {
      if (view.recorder?.state !== 'recording') return;
      view.recorder.pause(); view.pauseStarted = Date.now();
      view.pause.hidden = true; view.resumeButton.hidden = false;
      feedback(view, 'Recording paused. The recording time limit remains active.');
    });
    view.resumeButton = button(view, 'Resume', 'data-gfw-audio-resume', () => {
      if (view.recorder?.state !== 'paused') return;
      view.recorder.resume(); view.pausedMillis += Date.now() - view.pauseStarted; view.pauseStarted = 0;
      view.pause.hidden = false; view.resumeButton.hidden = true;
      feedback(view, 'Recording resumed.');
    });
    view.stop = button(view, 'Stop', 'data-gfw-audio-stop', () => stopRecording(view));
    view.accept = button(view, 'Accept recording', 'data-gfw-audio-accept', async () => {
      if (view.accepting || !view.blob) return;
      view.accepting = true;
      lock(view, true);
      try {
        const bytes = new Uint8Array(await view.blob.arrayBuffer());
        if (current !== view || view.sent || !view.root.isConnected) return;
        const mediaType = view.blob.type.split(';')[0];
        const extension = { 'audio/webm': 'webm', 'audio/mp4': 'm4a', 'audio/ogg': 'ogg', 'audio/wav': 'wav' }[mediaType];
        const file = { name: 'recording.' + (extension || 'audio'), mediaType, data: window.__gofastr_components.encodeBase64(bytes) };
        audioBytes(file);
        await settle(view, { status: 'completed', file, durationMillis: view.durationMillis });
      } catch (error) { await settle(view, { status: 'failed', message: error.message || 'The recording could not be accepted.' }); }
      finally { if (current === view) lock(view, false); }
    });
    view.pause.hidden = view.resumeButton.hidden = view.stop.hidden = view.accept.hidden = true;
  };
  const open = ({ root, request, serviceId, opener = document.activeElement, respond }) => {
    if (!root.isConnected) return;
    if (current || window.__gofastr_presentations?.has() || window.__gofastr_files?.has()) throw new Error('Finish the open foreground task first.');
    const kind = kindOf(request);
    if (!kind || typeof serviceId !== 'string' || !serviceId || issued.has(serviceId)) throw new Error('The service has no new issued identity. It was not repeated.');
    const prefix = 'gfw-service-' + ++sequence;
    const dialog = element('dialog', '', { 'data-gfw-service': kind, 'data-gfw-service-id': serviceId, role: 'dialog', 'aria-modal': 'true', 'aria-labelledby': prefix + '-title', 'aria-describedby': prefix + '-status' });
    const snapshot = Object.hasOwn(snapshotKinds, kind) ? snapshotKinds[kind] : null;
    const clipboardHeading = request.clipboard?.operation === 'read' ? 'Read clipboard' : 'Copy text';
    const heading = element('h2', request[kind].title || snapshot?.label || { extension: 'Device service', browser: 'Browser', notification: 'Reminder', share: 'Share', clipboard: clipboardHeading, openURL: 'Open link', appSettings: 'App settings', contacts: 'Pick contact', audio: 'Record audio', iap: 'In-app purchases', calendar: 'Calendar', location: 'Location', scan: 'Scan barcode' }[kind], { id: prefix + '-title', tabindex: '-1' });
    const view = { root, request: JSON.parse(JSON.stringify(request)), kind, dialog, heading, opener, respond, serviceId, host: bridge(), downloadURLs: new Set(), chunks: [] };
    window.__gofastr_foreground?.claim(view);
    issued.add(serviceId);
    current = view;
    view.feedback = element('p', '', { role: 'status', 'aria-live': 'polite', id: prefix + '-status', 'data-gfw-service-status': '' });
    view.actions = element('div', '', { class: 'gfw-service-actions' });
    dialog.append(heading, view.feedback, view.actions);
    try {
      if (kind === 'extension') {
        // Adapters that need a user gesture (a browser permission prompt or
        // picker) set activation: true and get a Continue button.
        const adapter = serviceDefinitions().find(item => item.name === request.extension.name);
        if (adapter?.activation === true) {
          feedback(view, typeof adapter.prompt === 'string' ? adapter.prompt : 'Continue to use this device feature.');
          button(view, 'Continue', 'data-gfw-service-perform', () => { performExtension(view).catch(() => {}); });
        } else Promise.resolve().then(() => performExtension(view)).catch(() => {});
      } else if (kind === 'scan') {
        void openScan(view);
      } else if (snapshot) {
        const operation = request[kind].operation;
        const message = kind === 'deviceInfo' ? 'Device snapshots are unavailable on this renderer.' : 'Network status is unavailable on this renderer.';
        const nativeHost = view.host;
        view.host = { perform: async () => {
          if (!(await operations())[snapshot.capability]?.includes(operation)) return { status: 'unsupported', message };
          if (current !== view || document.hidden) return { status: 'cancelled' };
          if (nativeHost && (await discoverHost()).operations[snapshot.capability]?.includes(operation)) return nativeHost.perform(view.request, serviceId);
          return snapshotRequest(snapshot.operations[operation], serviceId);
        } };
        const control = button(view, 'Read snapshot', 'data-gfw-service-perform', () => void performHost(view));
        if (discoveredValue && !snapshotChannel && !discoveredValue.operations[snapshot.capability]?.includes(operation)) {
          feedback(view, message);
          control.textContent = 'Continue';
        } else {
          void operations().then(facts => {
            if (current === view && !facts[snapshot.capability]?.includes(operation)) {
              feedback(view, message);
              control.textContent = 'Continue';
            }
          });
        }
      } else if (kind === 'calendar') {
        const operation = request.calendar?.operation;
        const unavailable = 'Calendar events are unavailable in this renderer. No event was added or opened.';
        const unsupportedMessage = 'Calendar events require a supported native renderer. No event was added or opened.';
        const nativeHost = view.host;
        if (!nativeHost) {
          feedback(view, unavailable);
          button(view, 'Continue', 'data-gfw-service-perform', () => void settle(view, { status: 'unsupported', message: unsupportedMessage }));
        } else {
          const supported = async () => typeof operation === 'string' && (await discoverHost()).operations['calendar/v1']?.includes(operation) === true;
          view.host = { perform: async () => {
            if (!await supported()) return { status: 'unsupported', message: unsupportedMessage };
            if (current !== view || document.hidden) return { status: 'cancelled' };
            return nativeHost.perform(view.request, serviceId);
          } };
          const knownUnavailable = !!discoveredValue && !(typeof operation === 'string' && discoveredValue.operations['calendar/v1']?.includes(operation));
          if (knownUnavailable) feedback(view, unavailable);
          const control = button(view, knownUnavailable || !Object.hasOwn(calendarLabels, operation) ? 'Continue' : calendarLabels[operation], 'data-gfw-service-perform', () => void performHost(view));
          if (!knownUnavailable) {
            void supported().then(available => {
              if (!available && current === view) {
                feedback(view, unavailable);
                control.textContent = 'Continue';
              }
            });
          }
        }
      } else if (kind === 'location') {
        const operation = request.location?.operation;
        const unavailable = 'Location services are unavailable in this renderer.';
        const unsupportedMessage = 'Location services require a supported native renderer.';
        const nativeHost = view.host;
        if (!nativeHost) {
          feedback(view, unavailable);
          button(view, 'Continue', 'data-gfw-service-perform', () => void settle(view, { status: 'unsupported', message: unsupportedMessage }));
        } else {
          const supported = async () => typeof operation === 'string' && (await discoverHost()).operations['location/v1']?.includes(operation) === true;
          view.host = { perform: async () => {
            if (!await supported()) return { status: 'unsupported', message: unsupportedMessage };
            if (current !== view || document.hidden) return { status: 'cancelled' };
            return nativeHost.perform(view.request, serviceId);
          } };
          const knownUnavailable = !!discoveredValue && !(typeof operation === 'string' && discoveredValue.operations['location/v1']?.includes(operation));
          if (knownUnavailable) feedback(view, unavailable);
          const control = button(view, knownUnavailable || !Object.hasOwn(locationLabels, operation) ? 'Continue' : locationLabels[operation], 'data-gfw-service-perform', () => void performHost(view));
          if (!knownUnavailable) {
            void supported().then(available => {
              if (!available && current === view) {
                feedback(view, unavailable);
                control.textContent = 'Continue';
              }
            });
          }
        }
      } else if (kind === 'iap') {
        const message = 'In-app purchases require the native iOS renderer.';
        feedback(view, message);
        button(view, 'Continue', 'data-gfw-service-perform', () => void settle(view, { status: 'unsupported', message }));
      } else if (kind === 'browser') {
        const unavailable = 'The in-app browser is unavailable in this renderer. No page was opened.';
        const unsupportedMessage = 'The in-app browser requires a supported native renderer. No page was opened.';
        const nativeHost = view.host;
        if (!nativeHost && !snapshotChannel) {
          feedback(view, unavailable);
          button(view, 'Continue', 'data-gfw-service-perform', () => void settle(view, { status: 'unsupported', message: unsupportedMessage }));
        } else {
          const supported = async () => (await operations())['browser/v1']?.includes('open') === true;
          if (snapshotChannel && !nativeHost) view.androidService = true;
          view.host = { perform: async () => {
            if (!await supported()) return { status: 'unsupported', message: unsupportedMessage };
            if (current !== view || document.hidden) return { status: 'cancelled' };
            if (nativeHost && (await discoverHost()).operations['browser/v1']?.includes('open')) return nativeHost.perform(view.request, serviceId);
            return snapshotRequest(androidBrowser.operations.open, serviceId);
          } };
          const knownUnavailable = !!discoveredValue && !snapshotChannel && !discoveredValue.operations['browser/v1']?.includes('open');
          if (knownUnavailable) feedback(view, unavailable);
          const control = button(view, knownUnavailable ? 'Continue' : 'Open browser…', 'data-gfw-service-perform', () => void performHost(view));
          if (!knownUnavailable) {
            void supported().then(available => {
              if (!available && current === view) {
                feedback(view, unavailable);
                control.textContent = 'Continue';
              }
            });
          }
        }
      } else if (kind === 'openURL') {
        const unavailable = 'Opening external web links is unavailable in this renderer. No page was opened.';
        if (!snapshotChannel) {
          feedback(view, unavailable);
          button(view, 'Continue', 'data-gfw-service-perform', () => void settle(view, { status: 'unsupported', message: unavailable }));
        } else {
          const supported = async () => (await snapshotOperations())[androidOpenURL.capability]?.includes('open') === true;
          view.androidService = true;
          view.host = { perform: async () => {
            if (!await supported()) return { status: 'unsupported', message: unavailable };
            if (current !== view || document.hidden) return { status: 'cancelled' };
            return snapshotRequest(androidOpenURL.operations.open, serviceId);
          } };
          const control = button(view, 'Open link…', 'data-gfw-service-perform', () => void performHost(view));
          void supported().then(available => {
            if (!available && current === view) {
              feedback(view, unavailable);
              control.textContent = 'Continue';
            }
          });
        }
      } else if (kind === 'appSettings') {
        const operation = request.appSettings?.operation;
        const unavailable = 'App settings are unavailable in this renderer.';
        if (!snapshotChannel) {
          feedback(view, unavailable);
          button(view, 'Continue', 'data-gfw-service-perform', () => void settle(view, { status: 'unsupported', message: unavailable }));
        } else {
          const supported = async () => typeof operation === 'string' && Object.hasOwn(androidAppSettings.operations, operation) &&
            (await snapshotOperations())[androidAppSettings.capability]?.includes(operation) === true;
          view.androidService = true;
          view.host = { perform: async () => {
            if (!await supported()) return { status: 'unsupported', message: unavailable };
            if (current !== view || document.hidden) return { status: 'cancelled' };
            return snapshotRequest(androidAppSettings.operations[operation], serviceId);
          } };
          const control = button(view, 'Open app settings…', 'data-gfw-service-perform', () => void performHost(view));
          void supported().then(available => {
            if (!available && current === view) {
              feedback(view, unavailable);
              control.textContent = 'Continue';
            }
          });
        }
      } else if (kind === 'notification' && snapshotChannel) {
        const operation = request.notification.operation;
        const supported = async () => (await snapshotOperations())[reminders.capability]?.includes(operation);
        const message = 'This device cannot perform the requested reminder action.';
        view.androidService = true;
        view.host = { perform: async () => {
          if (!await supported()) return { status: 'unsupported', message };
          if (current !== view || document.hidden) return { status: 'cancelled' };
          return snapshotRequest(reminders.operations[operation], serviceId);
        } };
        const control = button(view, Object.hasOwn(reminderLabels, operation) ? reminderLabels[operation] : 'Continue',
          'data-gfw-service-perform', () => void performHost(view));
        void supported().then(available => {
          if (!available) {
            feedback(view, message);
            control.textContent = 'Continue';
          }
        });
      } else if (view.host) {
        const nativeHost = view.host;
        if (kind === 'notification') {
          const operation = request.notification?.operation;
          view.host = { perform: async () => {
            if (request.notification?.repeat) return { status: 'unsupported', message: 'Repeating reminders are unavailable on this renderer.' };
            const advertised = (await discoverHost()).operations['notifications/v1'];
            if (Array.isArray(advertised) && !advertised.includes(operation)) {
              return { status: 'unsupported', message: 'This device cannot perform the requested reminder action.' };
            }
            if (current !== view || document.hidden) return { status: 'cancelled' };
            return nativeHost.perform(view.request, serviceId);
          } };
        } else if (kind === 'clipboard') {
          view.host = { perform: async () => {
            if (request.clipboard?.operation && request.clipboard.operation !== 'write') {
              return { status: 'unsupported', message: 'This WebView supports explicit clipboard text writes only.' };
            }
            return nativeHost.perform(view.request, serviceId);
          } };
        }
        button(view, { notification: reminderLabels[request.notification?.operation] || reminderLabels.status, share: 'Share…', clipboard: 'Copy text', contacts: 'Pick contact…', audio: 'Record audio…' }[kind], 'data-gfw-service-perform', () => void performHost(view));
      }
      else if (kind === 'contacts' && snapshotChannel) {
        const { multiple, fields } = view.request.contacts;
        const singlePhone = multiple !== true && Array.isArray(fields) && fields.length === 1 && fields[0] === 'phone';
        const supported = async () => singlePhone && (await operations())[contactPicker.capability]?.includes('single-phone');
        const message = singlePhone ? 'No contact picker is available on this device.' : 'Android WebView supports picking one contact by phone number.';
        view.androidService = true;
        view.host = { perform: async () => {
          if (!await supported()) return { status: 'unsupported', message };
          if (current !== view || document.hidden) return { status: 'cancelled' };
          return snapshotRequest(contactPicker.operations['single-phone'], serviceId);
        } };
        const control = button(view, 'Pick contact…', 'data-gfw-service-perform', () => void performHost(view));
        void supported().then(available => {
          if (!available) {
            feedback(view, message);
            control.textContent = 'Continue';
          }
        });
      } else if (kind === 'contacts') {
        feedback(view, 'Contact picking requires a native device host.');
        button(view, 'Continue', 'data-gfw-service-perform', () => void settle(view, { status: 'unsupported' }));
      } else if (kind === 'notification') {
        feedback(view, 'Scheduled reminders are unavailable in a plain browser. No timer or notification was created.');
        button(view, 'Continue', 'data-gfw-service-perform', () => void settle(view, { status: 'unsupported', message: 'Scheduled reminders require a native device host. No reminder was scheduled.' }));
      } else if (kind === 'clipboard' && snapshotChannel && !view.host) {
        const rawOp = request.clipboard?.operation;
        const operation = !rawOp ? 'write' : rawOp;
        const wireOp = Object.hasOwn(androidClipboard.operations, operation) ? androidClipboard.operations[operation] : '';
        const unsupportedMessage = wireOp
          ? 'Clipboard access is unavailable on this device.'
          : 'Android WebView supports explicit clipboard text reads and writes only.';
        const supported = async () => !!wireOp && (await snapshotOperations())[androidClipboard.capability]?.includes(operation) === true;
        view.androidService = true;
        view.host = { perform: async () => {
          if (!await supported()) return { status: 'unsupported', message: unsupportedMessage };
          if (current !== view || document.hidden) return { status: 'cancelled' };
          return snapshotRequest(wireOp, serviceId);
        } };
        const label = operation === 'read' ? 'Read clipboard' : operation === 'write' ? 'Copy text' : 'Continue';
        const control = button(view, label, 'data-gfw-service-perform', () => void performHost(view));
        if (!wireOp) {
          feedback(view, unsupportedMessage);
        } else {
          void supported().then(available => {
            if (!available && current === view) {
              feedback(view, unsupportedMessage);
              control.textContent = 'Continue';
            }
          });
        }
      } else if (kind === 'share' && snapshotChannel && !view.host) {
        const hasFiles = Array.isArray(request.share?.files) && request.share.files.length > 0;
        const plainTextOnly = !hasFiles && typeof request.share?.text === 'string' && request.share.text.length > 0;
        const unsupportedMessage = hasFiles
          ? 'Android WebView supports sharing plain text only.'
          : 'Text sharing is unavailable on this device.';
        const supported = async () => plainTextOnly && (await snapshotOperations())[androidSharing.capability]?.includes('text') === true;
        view.androidService = true;
        view.host = { perform: async () => {
          if (!await supported()) return { status: 'unsupported', message: unsupportedMessage };
          if (current !== view || document.hidden) return { status: 'cancelled' };
          return snapshotRequest(androidSharing.operations.text, serviceId);
        } };
        const control = button(view, plainTextOnly ? 'Share…' : 'Continue', 'data-gfw-service-perform', () => void performHost(view));
        if (!plainTextOnly) {
          feedback(view, unsupportedMessage);
        } else {
          void supported().then(available => {
            if (!available && current === view) {
              feedback(view, unsupportedMessage);
              control.textContent = 'Continue';
            }
          });
        }
      } else if (kind === 'clipboard') {
        if (request.clipboard?.operation && request.clipboard.operation !== 'write') {
          const message = 'This WebView supports explicit clipboard text writes only.';
          feedback(view, message);
          button(view, 'Continue', 'data-gfw-service-perform', () => void settle(view, { status: 'unsupported', message }));
        } else {
          if (new TextEncoder().encode(request.clipboard.text || '').length > 65536) throw new Error('Clipboard text exceeds 64 KiB.');
          const text = element('textarea', '', { readonly: '', 'aria-label': 'Text to copy', 'data-gfw-service-text': '' });
          text.value = request.clipboard.text || '';
          dialog.append(text);
          const supported = window.isSecureContext && typeof navigator.clipboard?.writeText === 'function';
          feedback(view, supported ? 'Press Copy text to write to the clipboard.' : 'Clipboard access is unavailable. Select and copy the text manually.');
          button(view, supported ? 'Copy text' : 'Continue', 'data-gfw-service-perform', async () => {
            if (view.started) return;
            view.started = true;
            lock(view, true);
            try {
              if (supported) await navigator.clipboard.writeText(request.clipboard.text || '');
              await settle(view, { status: supported ? 'completed' : 'unsupported', message: supported ? 'Text copied.' : 'Automatic clipboard access is unavailable. Manual copying was offered.' });
            } catch (_) { await settle(view, { status: 'denied', permission: 'clipboard', message: 'Clipboard access was denied. Nothing was copied automatically.' }); }
          });
        }
      } else if (kind === 'share') fallbackShare(view);
      else fallbackAudio(view);
    } catch (error) {
      feedback(view, error.message || 'This service is unavailable.', true);
      button(view, 'Continue', 'data-gfw-service-perform', () => void settle(view, { status: 'failed', message: error.message || 'Invalid service request.' }));
    }
    view.cancelButton = button(view, 'Cancel', 'data-gfw-service-cancel', () => cancel(view));
    view.completion = element('button', 'Check completion', { type: 'button', 'data-gfw-service-complete': '' });
    view.completion.hidden = true;
    view.completion.addEventListener('click', async () => {
      if (current !== view || view.busy || !view.resume) return;
      lock(view, true);
      try { await view.resume(); if (current === view) close(root); }
      catch (error) { feedback(view, error.message || 'Completion is still unavailable. The service was not repeated.', true); }
      finally { if (current === view) lock(view, false); }
    });
    view.actions.append(view.completion);
    dialog.addEventListener('cancel', event => { event.preventDefault(); cancel(view); });
    dialog.addEventListener('keydown', event => {
      if (event.key === 'Escape') { event.preventDefault(); cancel(view); }
      if (event.key !== 'Tab') return;
      const controls = Array.from(dialog.querySelectorAll('button, textarea, audio, input[type="file"]')).filter(control => !control.disabled && !control.hidden);
      const first = controls[0] || heading;
      const last = controls.at(-1) || heading;
      if (event.shiftKey && (document.activeElement === first || document.activeElement === heading)) { event.preventDefault(); last.focus(); }
      else if (!event.shiftKey && document.activeElement === last) { event.preventDefault(); first.focus(); }
    });
    dialog.addEventListener('click', event => { if (event.target === dialog && !view.busy) cancel(view); });
    (root.querySelector('[data-gfm-platform]') || root).append(dialog);
    try {
      if (typeof dialog.showModal === 'function') dialog.showModal(); else dialog.setAttribute('open', '');
      heading.focus({ preventScroll: true });
    } catch (error) { close(root, false); throw error; }
  };
  const releasePlayback = (root, disconnectedOnly = false, retain = false) => {
    for (const player of playbackSources.keys()) {
      if (disconnectedOnly && player.isConnected) continue;
      if (root && !root.contains(player) && player.isConnected) continue;
      detachPlayer(player, playback.get(player));
      playback.delete(player);
      if (!retain) playbackSources.delete(player);
    }
  };
  const attachPlayback = (container, attachment) => {
    const audio = attachment?.audio;
    if (!audio || !Number.isInteger(audio.durationMillis) || audio.durationMillis < 1 || audio.durationMillis > 60000) return;
    try {
      const bytes = audioBytes(audio.file);
      const url = URL.createObjectURL(new Blob([bytes], { type: audio.file.mediaType }));
      const player = element('audio', '', { controls: '', preload: 'none', 'data-gfw-audio-playback': attachment.id, 'aria-label': 'Play ' + attachment.name });
      player.src = url;
      player.addEventListener('play', () => {
        for (const other of playback.keys()) if (other !== player) other.pause?.();
      });
      playback.set(player, url);
      playbackSources.set(player, { bytes, mediaType: audio.file.mediaType });
      container.append(player);
    } catch (_) {}
  };
  const interrupt = (leaving = false) => {
    releasePlayback(null, false, true);
    if (snapshotPending?.serviceId && !snapshotPending.interactive) snapshotPending.finish({ status: 'cancelled' });
    if (current?.kind === 'audio' && !current.host && !current.sent) cancel(current);
    if (current?.kind === 'scan' && (leaving || current.started)) cancel(current);
  };
  const resumePlayback = () => {
    for (const [player, source] of playbackSources) {
      if (!player.isConnected || playback.has(player)) continue;
      const url = URL.createObjectURL(new Blob([source.bytes], { type: source.mediaType }));
      playback.set(player, url); player.src = url;
    }
  };
  document.addEventListener('visibilitychange', () => {
    if (document.hidden) interrupt();
    else {
      resumePlayback();
      // A platform picker can hide the document and deliver change before it becomes visible again.
      if (current?.scanSelected) void decodeScan(current);
    }
  });
  window.addEventListener('pagehide', () => {
    if (current?.androidService || current?.host) close(current.root, false);
    interrupt(true);
  });
  window.addEventListener('pageshow', resumePlayback);
  new MutationObserver(() => {
    releasePlayback(null, true);
    if (current && !current.root.isConnected) close(current.root, false);
    else if (current?.scanVideo && current.started) activeLiveScan(current);
  }).observe(document.documentElement, { childList: true, subtree: true });
  document.addEventListener('focusin', event => {
    if (current && !current.dialog.contains(event.target)) current.heading.focus({ preventScroll: true });
  });
  window.addEventListener('beforeunload', event => {
    if (!current) return;
    event.preventDefault(); event.returnValue = '';
  });
  window.navigation?.addEventListener('navigate', event => {
    if (current && event.cancelable && !current.downloadURLs.has(event.destination?.url)) event.preventDefault();
  });
  window.__gofastr_services = { open, close, capabilities, operations, negotiate, attachPlayback, releasePlayback, has: root => !!current && (!root || current.root === root) };
  if (window.__gofastr) (window.__gofastr.loadedModules ||= {})['gfm-webview-services'] = true;
})();
