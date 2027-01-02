(() => {
  'use strict';
  const runtime = window.__gofastr;
  const presentations = window.__gofastr_presentations;
  const files = window.__gofastr_files;
  const services = window.__gofastr_services;
  const live = window.__gofastr_live;
  const components = window.__gofastr_components;
  const rendering = window.__gofastr_rendering;
  const viewports = window.__gofastr_viewport;
  const modalOpen = () => presentations.has() || !!files?.has() || !!services?.has();
  if (document.__gfwBound) return;
  document.__gfwBound = true;
  const initialized = new WeakMap();
  const activeScreens = new Set();
  const current = state => initialized.get(state.root) === state && !state.retired;
  const observedEffects = new Set();
  const collectionSelections = new Map();
  let tableState = null;
  let pendingReorderFocus = null;
  let pendingViewFocus = null;
  let connection;
  let pendingNavigation;
  let pendingAnnouncement = '';
  let tabsMetadata;
  let tabsScope = '';
  let pendingTab;
  let restoredTabs = false;
  if (!history.state?.gfwAnnotated) {
    try { history.replaceState({ ...history.state, gfwAnnotated: true }, ''); } catch (_) {}
  }

  const values = (form, visibleOnly = false, defaults = false, includeSecure = false) => components.serialize(
    form.querySelectorAll('[data-gfw-field]'), 'gfwField', visibleOnly, defaults, includeSecure);
  const queryValues = state => ({
    ...components.serialize(state.root.querySelectorAll('[data-gfw-filter]'), 'gfwFilter'),
    ...components.serialize(state.root.querySelectorAll('[data-gfw-query]'), 'gfwQuery'),
  });
  const currentValues = (state, includeSecure = false) => {
    const current = components.listValues(state.config, values(state.form, false, false, includeSecure), queryValues(state), state.selected, state.tableSelected);
    if (state.actionRow) current.row = state.actionRow;
    if (state.actionMove) Object.assign(current, state.actionMove);
    if (state.actionExtra) Object.assign(current, state.actionExtra);
    return current;
  };
  const equal = (first, second) => Object.keys(first).length === Object.keys(second).length &&
    Object.keys(first).every(key => Object.hasOwn(second, key) && first[key] === second[key]);
  const status = (root, message, error = false) => {
    const live = root.querySelector('[data-gfw-status]');
    if (!live) return;
    live.textContent = message;
    live.setAttribute('aria-live', error ? 'assertive' : 'polite');
    root.querySelector('[data-gfw-form]').dataset.gfwError = String(error);
  };
  const storageKey = (state) => state.config.draft ? 'gofastr:webview:draft:' + state.config.draft.key : '';
  const dirty = (state) => !equal(values(state.form, true), state.baseline);
  const formResult = (state, ok) => state.form.dispatchEvent(new CustomEvent('gofastr:formresult', { bubbles: true, detail: { ok } }));
  // The runtime's leave guard compares a field with its rendered value or its
  // value at the last formresult it saw. Ours is the baseline Go keeps, so a
  // form that differs from it must not count as clean. While a save's outcome
  // is unknown the baseline is too, and no form does.
  const holdGuard = state => {
    if (state.uncertain || dirty(state)) formResult(state, false);
  };
  // Components and secure fields hold input the baseline leaves out, so a form
  // that equals it is clean only without them.
  const releaseGuard = state => {
    if (state.uncertain || state.root.querySelector?.('[data-gfw-component]') ||
        Array.from(state.form.querySelectorAll('[data-gfw-field]')).some(field => components.isSecureField(field) && field.value)) return;
    formResult(state, true);
  };
  const removeDraft = (state) => {
    if (!storageKey(state)) return true;
    try {
      sessionStorage.removeItem(storageKey(state));
      return true;
    } catch (_) {
      return false;
    }
  };

  const remember = (root, state) => {
    const changed = dirty(state);
    if (!changed) {
      const removed = removeDraft(state);
      releaseGuard(state);
      status(root, removed ? state.initialStatus : 'Fields restored, but the old local draft could not be removed.');
      return;
    }
    holdGuard(state);
    if (!storageKey(state)) {
      status(root, 'Unsaved changes · save before leaving this screen');
      return;
    }
    try {
      sessionStorage.setItem(storageKey(state), JSON.stringify({ values: values(state.form, true) }));
      status(root, state.config.draft.changed || 'Unsaved changes · draft kept for this session');
      state.form.dataset.huiLeaveGuardMessage = state.config.draft.message + ' Leave this screen and keep the local draft?';
    } catch (_) {
      status(root, 'Draft storage is unavailable. Save before leaving this screen.', true);
      state.form.dataset.huiLeaveGuardMessage = 'The draft could not be stored. Your changes will be lost if you leave. Leave this screen?';
    }
  };

  const local = (config, destination) => components.localRoute(config, destination, location.href);

  const navigate = (root, state, destination, options = {}) => {
    if (!current(state)) return;
    if (modalOpen()) {
      status(root, 'Finish or cancel the open modal task before leaving.', true);
      return;
    }
    const path = local(state.config, destination);
    if (!path || typeof runtime?.navigate !== 'function') {
      status(root, 'Navigation is unavailable. Your text is still here.', true);
      return;
    }
    const proceed = () => {
      if (!root.isConnected || !current(state)) return;
      if (options.replace) {
        captureViewScrolls(root, state.config.route);
        pendingReadingPlace = captureReadingPlace(root, state);
      }
      state.navigationEpoch = (state.navigationEpoch || 0) + 1;
      state.live?.suspend();
      services?.releasePlayback(root);
      components.remaskSecureFields(root, false);
      saveTab(state);
      runtime.navigate(path, options);
    };
    if (!dirty(state) || !runtime._leaveGuard || runtime._leaveGuard.ok(document, proceed)) proceed();
  };

  const back = (root, state, fallback) => {
    const previous = history.state?.gfwPrevious;
    if (previous === '/' && state.config.root !== '/') {
      navigate(root, state, state.config.root, { replace: true, force: true });
      return;
    }
    if (previous && local(state.config, previous)) {
      state.navigationEpoch = (state.navigationEpoch || 0) + 1;
      const revision = state.revision;
      if (historyBarrier) historyBarrier.traverse(-1, () => current(state) && root.isConnected && state.revision === revision &&
        !state.uncertain && !state.composing.size && !state.editor?.pending && !state.editor?.unknown && !modalOpen());
      else history.back();
      return;
    }
    status(root, 'No earlier app screen is available. Returning to the start.');
    navigate(root, state, local(state.config, fallback) || state.config.root, { replace: true, force: true });
  };

  const confirmLeave = async state => {
    if (typeof runtime?.loadModule === 'function' && document.querySelector('template[data-cui-confirm-dialog]')) {
      await runtime.loadModule('confirm');
      if (typeof runtime.askWords !== 'function') throw new Error('Draft confirmation is unavailable. Stay here and try again.');
      return runtime.askWords({ message: state.form.dataset.huiLeaveGuardMessage || state.config.draft?.message || 'Keep this draft and leave?',
        title: state.form.dataset.huiLeaveGuardTitle, accept: state.form.dataset.huiLeaveGuardAccept, danger: true });
    }
    return typeof window.confirm === 'function' && window.confirm(state.config.draft?.message || 'Keep this draft and leave?');
  };

  const leaveOnce = async (root, state) => {
    if (modalOpen()) {
      status(root, 'Finish or cancel the open modal task before leaving.', true);
      return false;
    }
    if (state.busy) {
      status(root, 'Wait for the pending action. You can keep editing.', true);
      return false;
    }
    state.live?.suspend();
    try { await state.ready; }
    catch (error) { if (current(state)) status(root, error.message || 'This screen is not connected. Stay here and try again.', true); return false; }
    if (!current(state) || !root.isConnected) return false;
    if (state.composing.size || state.uncertain || state.editor?.unknown || state.editor?.pending) {
      status(root, 'Finish composing, or resolve the pending or uncertain action before leaving.', true);
      return false;
    }
    const revision = state.revision;
    let reply;
    try { reply = await command(root, state, 'leave'); }
    catch (error) { if (current(state)) status(root, error.message || 'Could not verify that it is safe to leave.', true); return false; }
    if (!current(state) || !root.isConnected) return false;
    observe(root, state, reply);
    if (reply.error) { status(root, reply.error.message, true); return false; }
    if (revision !== state.revision || state.composing.size || state.busy) {
      status(root, 'You kept editing. Your text is still here; finish the edit before leaving.');
      return false;
    }
    if (reply.editor?.canLeave !== false) { formResult(state, true); return true; }
    if (reply.editor.pending) { status(root, 'Wait for the pending save before leaving.', true); return false; }
    let confirmed;
    try { confirmed = await confirmLeave(state); }
    catch (error) { status(root, error.message, true); return false; }
    if (!confirmed || !current(state) || !root.isConnected || state.busy || state.composing.size) return false;
    const keptRevision = state.revision;
    let kept;
    try { kept = await command(root, state, 'leave', { choice: 'keep' }); }
    catch (error) { if (current(state)) status(root, error.message || 'The draft could not be checkpointed. Stay here and try again.', true); return false; }
    if (!current(state) || !root.isConnected) return false;
    observe(root, state, kept);
    if (kept.error || !kept.editor?.canLeave || keptRevision !== state.revision || state.composing.size || state.busy) {
      formResult(state, false);
      status(root, kept.error?.message || 'The draft could not be checkpointed. Stay here and save or discard it.', true);
      return false;
    }
    formResult(state, true);
    return true;
  };

  const leave = (root, state) => {
    if (state.leaving) return state.leaving;
    const release = holdCheckpoints(state);
    state.leaving = leaveOnce(root, state).finally(() => {
      state.leaving = undefined;
      release();
      if (current(state) && root.isConnected) state.live?.resume();
    });
    return state.leaving;
  };

  const capabilities = () => ({
    navigation: 'gofastr-history', sheet: 'full-page', presentation: 'modal-overlay', dismiss: 'history-or-root',
    tabs: 'last-route-scroll-focus-with-shared-history',
    share: typeof navigator.share === 'function' ? 'system-with-selection-fallback' : 'select-and-copy',
    haptic: typeof navigator.vibrate === 'function' ? 'vibration-or-announcement' : 'announcement-only',
    announcement: 'aria-live', draft: 'go-checkpoint-with-session-fallback', files: files ? 'user-activated-input-and-download' : 'unavailable',
    photos: files?.photoCapability?.() || 'unavailable', camera: files?.photoCapability?.() || 'unavailable',
  });

  const request = async (root, command, options = {}) => {
    const transport = window.__gofastr_transport || window.fetch.bind(window);
    const headers = { Accept: 'application/json', 'Content-Type': 'application/json', 'X-GoFastr-Mobile-Protocol': '1' };
    const csrf = root.querySelector('[name="_csrf"]');
    if (csrf) headers['X-CSRF-Token'] = csrf.value;
    const response = await transport('/_mobile/actions', { method: 'POST', headers, body: JSON.stringify({ version: 1, ...command }), ...options });
    const reply = await response.json();
    if (!response.ok || reply.version !== 1) throw new Error(reply.error?.message || 'The mobile renderer connection failed. No action was retried.');
    return reply;
  };

  const loadExtensions = async root => {
    const modules = JSON.parse(root.dataset.gfwConfig || '{}').extensions || [];
    for (const name of modules) {
      if (!/^gfn-extension-[a-f0-9]{32}$/.test(name) || typeof window.__gofastr?.loadModule !== 'function') throw new Error('A compiled extension could not be loaded.');
      await window.__gofastr.loadModule(name);
    }
  };
  const legacyCapabilityGroups = [
    ['number-field/v1', 'secure-text-field/v1', 'slider/v1', 'progress/v1', 'rich-text/v1'],
    ['table/v1', 'grid/v1', 'sectioned-list/v1', 'list-reorder/v1'],
    ['view/v1', 'view-patch/v1'],
    ['viewport/v1'],
  ];
  const sendHello = async (root, hello) => {
    const capabilities = { ...hello.capabilities };
    // Negotiate viewport/v1 before sending any viewport object: an older
    // runtime rejects unknown JSON fields in hello before checking capabilities.
    let reply = await request(root, { kind: 'hello', hello: { ...hello, capabilities } });
    while (reply.error?.code === 'protocol') {
      const missing = /^nativeui: invalid capability "([^"]+)"$/.exec(reply.error.message || '')?.[1];
      const group = legacyCapabilityGroups.find(names => names.includes(missing));
      if (!group || !Object.hasOwn(capabilities, missing)) break;
      for (const name of group) delete capabilities[name];
      reply = await request(root, { kind: 'hello', hello: { ...hello, capabilities } });
    }
    reply.viewport = capabilities['viewport/v1'] === 'available' && reply.contract?.capabilities?.['viewport/v1'] !== 'unavailable';
    if (reply.error) throw new Error(reply.error.message);
    return reply;
  };
  const connect = root => connection ||= loadExtensions(root).then(async () => {
    const names = JSON.parse(root.dataset.gfwConfig || '{}').componentExtensions || [];
    if (names.length && !rendering) throw new Error('Required component rendering support is unavailable.');
    const discovered = await services?.negotiate();
    return {
      capabilities: { ...(discovered?.capabilities || { 'live/v1': 'available' }), ...(rendering?.capabilities(names) || {}) },
      operations: discovered?.operations,
    };
  }).then(discovered => sendHello(root, {
    minimum: 1, maximum: 1, renderer: 'webview', capabilities: {
      'navigation/v1': 'available', 'editor/v1': 'available', 'drafts/v1': 'available',
      'number-field/v1': 'available', 'secure-text-field/v1': 'available',
      'slider/v1': 'available', 'progress/v1': 'available', 'rich-text/v1': 'available',
      'table/v1': 'available', 'grid/v1': 'available', 'sectioned-list/v1': 'available', 'list-reorder/v1': 'available', 'view/v1': 'available', 'view-patch/v1': 'available',
      'sheets/v1': 'fallback', 'share/v1': typeof navigator.share === 'function' ? 'available' : 'fallback',
      'haptics/v1': typeof navigator.vibrate === 'function' ? 'fallback' : 'unavailable', 'announcement/v1': 'available',
      'presentation/v1': 'available', 'files/v1': files?.capability || 'unavailable',
      'photos/v1': files?.photoCapability?.() || 'unavailable', 'camera/v1': files?.photoCapability?.() || 'unavailable',
      ...(viewports ? { 'viewport/v1': 'available' } : {}),
      ...(files?.capabilities?.() || {}),
      ...discovered.capabilities,
    },
    operations: discovered.operations,
  }));

  const command = async (root, state, kind, extra = {}, options = {}) => {
    if (!['checkpoint', 'watch', 'render-media', 'render-screen'].includes(kind)) state.checkpointEpoch = (state.checkpointEpoch || 0) + 1;
    const hello = await connect(root);
    const viewport = kind === 'open' && hello.viewport ? viewportWatch?.current : undefined;
    return request(root, { kind, connection: hello.connection, instance: state.instance,
      revision: state.revision, values: currentValues(state, kind === 'action'), ...(viewport ? { viewport } : {}), ...extra }, options);
  };

  const markUncertain = (root, state) => {
    state.uncertain = true;
    components.remaskSecureFields(root, true);
  };

  const observe = (root, state, reply) => {
    if (reply.error?.code === 'unknown' || reply.editor?.unknown) markUncertain(root, state);
    else if (reply.response) state.uncertain = false;
    if (reply.editor && reply.revision === state.revision) {
      state.editor = reply.editor;
      root.dataset.gfwEditor = JSON.stringify(reply.editor);
    }
  };

  const holdCheckpoints = state => {
    state.checkpointHolds = (state.checkpointHolds || 0) + 1;
    state.checkpointEpoch = (state.checkpointEpoch || 0) + 1;
    let released = false;
    return () => {
      if (released) return;
      released = true;
      if (--state.checkpointHolds === 0 && state.checkpointDeferred) {
        state.checkpointDeferred = false;
        void checkpoint(state.root, state, true).catch(error => {
          if (current(state) && state.root.isConnected) status(state.root, error.message || 'Draft checkpoint failed. Your text is still here.', true);
        });
      }
    };
  };

  const checkpoint = async (root, state, background = false) => {
    await state.ready;
    if (!root.isConnected || !current(state) || !state.instance || (!background && state.composing.size)) return;
    if (state.checkpointHolds) { state.checkpointDeferred = true; return; }
    const epoch = state.checkpointEpoch || 0;
    const sequence = state.checkpointSequence = (state.checkpointSequence || 0) + 1;
    const reply = await command(root, state, 'checkpoint', state.unappliedAppend);
    if (!root.isConnected || !current(state) || reply.revision !== state.revision ||
        epoch !== (state.checkpointEpoch || 0) || sequence !== state.checkpointSequence) return;
    observe(root, state, reply);
    if (reply.error) status(root, reply.error.message, true);
    else if (!state.busy && dirty(state)) {
      status(root, reply.editor?.draftStored ? state.config.draft?.changed || 'Unsaved changes · draft kept on this device' :
        'Unsaved changes · this session has a backup, but durable recovery is unavailable.');
    }
  };

  const screenContentKind = screen => {
    if (screen?.form) return 'editor';
    if (screen?.list) return 'list';
    if (screen?.table) return 'table';
    if (screen?.filePreview) return 'file-preview';
    if (screen?.text) return 'text';
    if (screen?.richText?.length) return 'rich-text';
    if (screen?.route || screen?.progress || screen?.components?.length) return 'read-only';
  };

  const screenShell = (screen = {}) => {
    const { progress, richText, text, composer, images, attachments, components, requires, ...shell } = screen;
    shell.hasComposer = Boolean(composer);
    shell.composerMultiline = Boolean(composer?.multiline);
    if (!shell.table) return JSON.stringify(shell);
    const { table, live, values, ...layout } = shell;
    return JSON.stringify({ ...layout, tableSelection: table.selection?.key, live: !!live });
  };

  const start = async (root, state) => {
    const hello = await connect(root);
    const reply = await command(root, state, 'open', { route: state.config.route });
    if (reply.error) throw new Error(reply.error.message);
    if (!root.isConnected || !current(state)) {
      if (reply.instance) void command(root, { ...state, instance: reply.instance }, 'close', { values: {} }).catch(() => {});
      return;
    }
    state.instance = reply.instance;
    root.dataset.gfwInstance = reply.instance;
    root.dataset.gfwContract = JSON.stringify(hello.contract);
    root.dataset.gfwCapabilities = JSON.stringify({ ...capabilities(), ...hello.contract?.capabilities });
    if (reply.screen) {
      state.config.commitActions = Array.isArray(reply.screen.actions)
        ? reply.screen.actions.filter(a => a && a.commit).map(a => a.id)
        : [];
    }
    showImages(root, state, reply.screen?.images || []);
    showAttachments(root, state, reply.screen?.attachments || []);
    showComponents(root, state, reply.screen?.components || []);
    if (reply.screen && (reply.screen.composer?.header || state.config.composer?.header)) {
      showComposer(root, state, reply.screen.composer);
    }
    if (reply.screen) {
      showProgress(root, state, reply.screen.progress);
      showRichText(root, state, reply.screen.richText);
    }
    state.contentKind = screenContentKind(reply.screen);
    state.screenShell = screenShell(reply.screen);
    state.hasEditor = !!reply.screen?.form;
    state.viewModel = reply.screen?.view || null;
    state.viewRevision = reply.viewRevision || 0;
    // Reconcile the initial view DOM against the viewport-aware open screen
    // (and start local state / sequences) so the mounted DOM matches the
    // patch baseline even on a first visit before the viewport cookie exists.
    if (state.viewModel && (viewUsesLocal(state.viewModel) || hello.viewport)) renderLocalView(root, state);
    state.dataVersion = reply.screen?.live?.version || reply.dataVersion || state.config.live?.version || '';
    if (!reply.screen?.list && state.config.live) state.dataVersion = state.config.live.version || '';
    if (live && reply.screen?.list && !state.hasEditor) {
      const collection = root.querySelector('[data-gfw-collection-content]');
      if (collection) {
        const rendered = live.rows({ ...reply.screen, route: reply.screen.route || state.config.route });
        showCollectionActions(root, state, reply.collectionActions);
        collection.replaceChildren(...Array.from(rendered.children));
        state.config.list = reply.screen.list;
        state.config.live = reply.screen.live;
        collectionValues(state, reply.screen);
        root.dataset.gfwConfig = JSON.stringify(state.config);
        state.source = root.dataset.gfwConfig;
        syncSelection(state);
        // The rows are new elements: a ScrollTo tint in progress moves onto them.
        refreshReadingHighlight(root, state);
      }
    }
    if (live && reply.screen?.table && !state.hasEditor) {
      const tableContainer = root.querySelector('[data-gfw-table-content]');
      if (tableContainer) {
        state.config.table = reply.screen.table;
        state.config.live = reply.screen.live;
        state.tableOrder = components.reconcileTableOrder(reply.screen.table, state.tableOrder);
        state.tableSelected = components.reconcileTableSelection(reply.screen.table, state.tableSelected);
        collectionValues(state, reply.screen);
        root.dataset.gfwConfig = JSON.stringify(state.config);
        state.source = root.dataset.gfwConfig;
        renderTable(state);
      }
    }
    if (reply.editor) {
      // The initial HTML predates the renderer capability handshake.
      showCollectionActions(root, state, reply.collectionActions);
      const untouched = state.revision === 0 && state.composing.size === 0;
      state.baseline = reply.editor.baseline;
      if (untouched && reply.editor.restored) {
        for (const field of state.form.querySelectorAll('[data-gfw-field]')) {
          if ((field.type !== 'hidden' || components.isComboboxValueField(field)) && !components.isSecureField(field)) components.setField(field, reply.editor.values[field.dataset.gfwField] ?? '');
        }
        if (dirty(state)) {
          remember(root, state);
          status(root, state.config.draft?.restored || 'Unsaved draft restored.');
        }
      }
      state.editor = reply.editor;
      root.dataset.gfwEditor = JSON.stringify(reply.editor);
      if (reply.editor.unknown) status(root, 'A previous save may have succeeded. Keep this draft and inspect the saved notes before trying again.', true);
    }
    if (live && !state.hasEditor && typeof AbortController === 'function') {
      if (state.config.list) startCollection(root, state);
      else if (reply.screen?.live) startScreenWatch(root, state);
    }
  };

  // A live screen without a collection has no rows to patch. A data change
  // reads the screen's markup again and swaps it into the same root and form,
  // keeping the mounted component containers, so scan() retains their
  // adapters and only updates them. Focus and scroll stay where they were.
  const startScreenWatch = (root, state) => {
    const allowed = () => current(state) && root.isConnected && !state.busy && !modalOpen() && !state.uncertain && !state.composing.size && !state.hasEditor;
    const identity = () => JSON.stringify([state.instance, state.revision, state.config.route]);
    state.live = live.create({ root, version: state.dataVersion, allowed, identity,
      watch: (dataVersion, signal) => command(root, state, 'watch', { dataVersion, values: queryValues(state) }, { signal }),
      refresh: async (signal, options = {}) => {
        const route = local(state.config, options.route || state.config.route);
        if (!route || route !== local(state.config, state.config.route)) {
          navigate(root, state, options.route || state.config.route, { replace: options.replace !== false, force: true });
          return state.dataVersion;
        }
        if (state.viewModel && root.querySelector('[data-gfw-view]') && !state.hasEditor && !state.config.list && !state.config.table) {
          const patched = await refreshViewPatch(root, state, signal);
          if (patched) return state.dataVersion;
          if (signal.aborted || !current(state) || !root.isConnected) return state.dataVersion;
        }
        const answer = await fetch(route, { signal, credentials: 'same-origin', headers: { Accept: 'text/html' } });
        if (!answer.ok) throw new Error('The screen could not be read again.');
        // The answer is this origin's own server-rendered screen. Under the
        // default Trusted Types CSP it reaches the parser through the
        // runtime's policy, as the runtime's own page swaps do.
        const html = await answer.text();
        const next = new DOMParser().parseFromString(runtime?._html?.(html) ?? html, 'text/html').querySelector('[data-gfw-screen]');
        let config;
        try { config = JSON.parse(next?.dataset.gfwConfig); } catch (_) {}
        const form = next?.querySelector('[data-gfw-form]');
        if (signal.aborted || !current(state) || !root.isConnected) return state.dataVersion;
        if (!config || !form || local(config, config.route) !== route) {
          navigate(root, state, route, { replace: true, force: true });
          return state.dataVersion;
        }
        const focused = root.contains(document.activeElement) && document.activeElement !== root ? focusKey(document.activeElement) : '';
        const scroll = { x: window.scrollX, y: window.scrollY };
        captureViewScrolls(root, state.config.route);
        const readingPlace = captureReadingPlace(root, state);
        const group = root.querySelector('[data-gfw-components]');
        const placeholder = next.querySelector('[data-gfw-components]');
        if (group && placeholder) placeholder.replaceWith(group);
        const existingProgress = root.querySelector('[data-gfw-progress]');
        const nextProgress = next.querySelector('[data-gfw-progress]');
        if (existingProgress && nextProgress && config.progress) {
          rendering?.renderProgress(existingProgress, config.progress);
          nextProgress.replaceWith(existingProgress);
        }
        const existingRichText = root.querySelector('[data-gfw-rich-text]');
        const nextRichText = next.querySelector('[data-gfw-rich-text]');
        if (existingRichText && nextRichText && Array.isArray(config.richText)) {
          rendering?.renderRichText(existingRichText, config.richText);
          nextRichText.replaceWith(existingRichText);
        }
        const existingView = root.querySelector('[data-gfw-view]');
        const nextView = next.querySelector('[data-gfw-view]');
        if (existingView && nextView) {
          reconcileViewDOM(existingView, nextView);
          if (nextView.parentElement) {
            nextView.parentElement.insertBefore(existingView, nextView);
            nextView.remove();
          }
        }
        for (const name of state.form.getAttributeNames()) if (!form.hasAttribute(name)) state.form.removeAttribute(name);
        for (const name of form.getAttributeNames()) state.form.setAttribute(name, form.getAttribute(name));
        state.form.replaceChildren(...form.childNodes);
        form.replaceWith(state.form);
        root.replaceChildren(...next.childNodes);
        root.dataset.gfwConfig = next.dataset.gfwConfig;
        syncScreenThemeAttrs(root, next);
        hydrateViewStyles(root);
        hydrateViewMotion(root);
        hydrateViewAccessibility(root);
        hydrateViewControls(root);
        if (focused && (!existingView || !existingView.contains(document.activeElement))) {
          Array.from(root.querySelectorAll('button, a, input, select, textarea')).find(item => focusKey(item) === focused)?.focus({ preventScroll: true });
        }
        window.scrollTo?.({ left: scroll.x, top: scroll.y, behavior: 'instant' });
        if (!existingView) restoreViewScrolls(root, state);
        // scan() starts the refreshed screen next and settles the reading place there.
        pendingReadingPlace = readingPlace;
        return state.dataVersion;
      },
    });
  };
  const focusKey = element => JSON.stringify([element.tagName, element.getAttribute('name'), element.getAttribute('value'),
    element.getAttribute('href'), element.getAttribute('aria-label'), element.dataset?.gfwField, element.textContent.trim().slice(0, 80)]);

  const showCollectionActions = (root, state, actions) => {
    if (!actions) return;
    const nav = root.querySelector('.gfm-nav');
    const floating = root.querySelector('.gfm-fab');
    const next = new DOMParser().parseFromString(runtime?._html?.(actions.html) ?? actions.html, 'text/html');
    const nextNav = next.querySelector('.gfm-nav');
    const nextFloating = next.querySelector('.gfm-fab');
    if (!nav || !nextNav) throw new Error('The collection actions are unavailable.');
    const page = nav.parentElement;
    const active = document.activeElement;
    const focused = active && (nav.contains(active) || floating?.contains(active)) ? focusKey(active) : '';
    // Keep the current controls, including an open More menu, when unchanged.
    if (nav.querySelector('[data-gfw-header-menu]')?.open) {
      const menu = nextNav.querySelector('[data-gfw-header-menu]');
      if (menu) menu.open = true;
    }
    if (!nav.isEqualNode?.(nextNav)) {
      page.insertBefore(nextNav, nav);
      nav.remove();
    }
    if (!floating?.isEqualNode(nextFloating)) {
      floating?.remove();
      if (nextFloating) page.append(nextFloating);
    }
    if (actions.defaultAction) state.config.defaultAction = actions.defaultAction;
    else delete state.config.defaultAction;
    if (focused && !active.isConnected) {
      const control = Array.from(page.querySelectorAll('button, a, summary')).find(item => focusKey(item) === focused);
      if (control) control.focus({ preventScroll: true });
    }
  };

  const startCollection = (root, state) => {
    const allowed = () => current(state) && root.isConnected && !state.busy && !state.leaving && !historyBarrier?.pending &&
      !modalOpen() && !state.uncertain && !state.composing.size && !state.hasEditor;
    const identity = () => JSON.stringify([state.instance, state.revision, state.navigationEpoch, state.config.route, queryValues(state)]);
    state.live = live.create({ root, version: state.dataVersion, allowed, identity,
      watch: (dataVersion, signal) => command(root, state, 'watch', { dataVersion, values: queryValues(state) }, { signal }),
      refresh: async (signal, options) => {
        const before = identity();
        const destination = options.route || components.queryRoute(state.config, queryValues(state), location.href, false);
        const hello = await connect(root);
        if (!allowed() || signal.aborted || before !== identity()) return '';
        const reply = await request(root, { kind: 'open-collection', connection: hello.connection, route: destination, values: {} }, { signal });
        const discard = () => {
          if (reply.instance) void request(root, { kind: 'close', connection: hello.connection, instance: reply.instance, values: {} }).catch(() => {});
        };
        if (!allowed() || signal.aborted || before !== identity()) { discard(); return ''; }
        if (reply.error || !reply.screen) { discard(); throw new Error(reply.error?.message || 'The collection could not be read.'); }
        const commit = () => {
          if (!allowed() || signal.aborted || before !== identity()) { discard(); return ''; }
          const screen = reply.screen;
          if (screenContentKind(screen) !== 'list' || !!screen.list.selection !== !!state.config.list.selection ||
              Boolean(screen.composer) !== Boolean(state.config.composer) ||
              Boolean(screen.composer?.multiline) !== Boolean(state.config.composer?.multiline)) {
            discard();
            navigate(root, state, screen.route || destination, { replace: true, force: true });
            return state.dataVersion;
          }
          const collection = root.querySelector('[data-gfw-collection-content]');
          if (!collection || !reply.instance) throw new Error('The collection display is unavailable.');
          const scroll = { x: window.scrollX || 0, y: window.scrollY || 0 };
          const autoScroll = shouldAutoScrollComposer(root, state, screen.composer);
          // Another page or query that keeps none of the rows on screen is
          // other content and starts at its top. A page that adds to the
          // rows keeps the reader where they are.
          const shownRows = new Set(Array.from(root.querySelectorAll('[data-gfw-row]')).map(row => row.dataset.gfwRow));
          const otherContent = !!options.route && screen.route !== state.config.route && shownRows.size > 0 &&
            !components.listRows(screen.list).some(row => shownRows.has(row.id));
          const readingPlace = autoScroll || otherContent ? null : captureReadingPlace(root, state);
          const active = document.activeElement;
          const focusedRow = active?.closest?.('[data-gfw-row]')?.dataset.gfwRow;
          const oldInstance = state.instance;
          resetSwipe();
          const rendered = live.rows(screen);
          showCollectionActions(root, state, reply.collectionActions);
          collection.replaceChildren(...Array.from(rendered.children));
          state.config.list = screen.list;
          state.config.route = screen.route;
          state.config.live = screen.live;
          state.config.scrollTo = screen.scrollTo;
          state.config.loadEarlier = screen.loadEarlier;
          state.config.components = screen.components || [];
          state.config.commitActions = Array.isArray(screen.actions)
            ? screen.actions.filter(a => a && a.commit).map(a => a.id)
            : [];
          state.screenShell = screenShell(screen);
          state.dataVersion = screen.live?.version || reply.dataVersion || '';
          state.revision = reply.revision || 0;
          state.actionRow = '';
          state.actionMove = null;
          collectionValues(state, screen);
          state.queryPending = '';
          syncSelection(state);
          showImages(root, state, screen.images || []);
          showAttachments(root, state, screen.attachments || []);
          showComponents(root, state, screen.components || []);
          showProgress(root, state, screen.progress);
          showRichText(root, state, screen.richText);
          showComposer(root, state, screen.composer);
          root.dataset.gfwConfig = JSON.stringify(state.config);
          state.source = root.dataset.gfwConfig;
          if (options.route) {
            runtime?._pushURL?.(screen.route, { replace: options.replace !== false });
            const query = root.querySelector('[data-gfw-search]');
            if (query) query.setAttribute('action', screen.route.split('?')[0]);
          }
          if (!restoreReorderFocus(root, state) && focusedRow && !active.isConnected) {
            const row = Array.from(root.querySelectorAll('[data-gfw-row]')).find(item => item.dataset.gfwRow === focusedRow);
            (row?.querySelector(active.hasAttribute?.('data-gfw-select') ? '[data-gfw-select]' : 'a') || root).focus?.({ preventScroll: true });
          }
          if (otherContent) window.scrollTo?.({ left: 0, top: 0, behavior: 'instant' });
          else if (!autoScroll) window.scrollTo?.({ left: scroll.x, top: scroll.y, behavior: 'instant' });
          settleReadingPlace(root, state, readingPlace, autoScroll);
          state.instance = reply.instance;
          root.dataset.gfwInstance = reply.instance;
          void request(root, { kind: 'close', connection: hello.connection, instance: oldInstance, values: {} }).catch(() => {});
          return state.dataVersion;
        };
        commit.dispose = discard;
        return commit;
      },
    });
  };

  const collectionValues = (state, screen) => {
    const present = new Set();
    for (const field of state.form.querySelectorAll('[data-gfw-field]')) {
      const key = field.dataset.gfwField;
      present.add(key);
      if (field.type !== 'hidden') continue;
      if (Object.hasOwn(screen.values || {}, key)) field.value = screen.values[key];
      else field.remove();
    }
    for (const [key, value] of Object.entries(screen.values || {})) {
      if (present.has(key)) continue;
      const field = document.createElement('input');
      field.setAttribute('type', 'hidden');
      field.setAttribute('name', key);
      field.setAttribute('data-gfw-field', key);
      field.value = value;
      state.form.append(field);
    }
    const toolbar = state.root.querySelector('[data-gfw-selection-count]')?.parentElement;
    if (toolbar) {
      const count = toolbar.querySelector('[data-gfw-selection-count]');
      const controls = count ? [count] : [];
      for (const action of screen.actions || []) {
        if (!action.commit || action.primary || action.leading) continue;
        const button = document.createElement('button');
        button.textContent = action.label;
        for (const [key, value] of Object.entries({ type: 'submit', form: 'gfw-form', name: 'action', value: action.id,
          formaction: components.actionTarget(screen.route || state.config.route, action.id) })) button.setAttribute(key, value);
        controls.push(button);
      }
      toolbar.replaceChildren(...controls);
    }
  };

  const isCommitAction = (state, action) => Boolean(
    state.config.commitActions?.includes(action) ||
    (state.config.composer && !state.config.composer.disabled && state.config.composer.action === action)
  );

  const dispatchComponentAction = async (root, state, action, currentComponent) => {
    if (!action || modalOpen() || state.busy || state.leaving || historyBarrier?.pending || state.queryPending || state.uncertain || state.composing.size) return;
    const route = state.config.routes.find((item) => components.matchRoutePath(item.path,
      state.config.route.split('?')[0].split('/').map(decodeURIComponent)));
    if (!route?.actions.includes(action)) {
      status(root, 'Choose an available action.', true);
      return;
    }
    const requestId = crypto.randomUUID();
    const opener = document.activeElement;
    const finish = beginResponse(state);
    showFields(state);
    status(root, 'Working…');
    try {
      await state.ready;
      if (!current(state) || !root.isConnected || !currentComponent()) return;
      if (isCommitAction(state, action) && typeof state.rendering?.flush === 'function') {
        const flushed = await state.rendering.flush();
        if (!current(state) || !root.isConnected || !currentComponent()) return;
        if (!flushed) {
          if (state.form) formResult(state, false);
          status(root, 'Could not save changes before continuing.', true);
          return;
        }
      }
      clearTimeout(state.checkpointTimer);
      const reply = await completeResponse(root, state, 'action', requestId, { action });
      await applyResponse(root, state, requestId, reply, opener);
    } catch (error) {
      if (current(state)) {
        if (state.form) formResult(state, false);
        status(root, error.message || 'Could not complete the action. Your text is still here.', true);
      }
    } finally {
      finish();
    }
  };

  let componentDocumentEpoch = 0;
  const showComponents = (root, state, snapshots) => {
    state.config.components = snapshots;
    root.dataset.gfwConfig = JSON.stringify(state.config);
    state.source = root.dataset.gfwConfig;
    if (!rendering) {
      if (snapshots.length) throw new Error('Required component rendering support is unavailable.');
      return;
    }
    state.rendering ||= rendering.create(root);
    const open = async (snapshot, key, currentComponent) => {
      if (!current(state)) return;
      const latest = state.config.components.find(item => item.id === snapshot.id && item.name === snapshot.name);
      if (latest && Object.hasOwn(latest.actions || {}, key)) {
        const action = typeof latest.actions[key] === 'string' ? latest.actions[key] : '';
        if (!action) { status(root, 'Choose an available action.', true); return; }
        await dispatchComponentAction(root, state, action, currentComponent);
        return;
      }
      const documentEpoch = componentDocumentEpoch;
      const epoch = state.navigationEpoch = (state.navigationEpoch || 0) + 1;
      if (!(await leave(root, state)) || !current(state) || !currentComponent() ||
          epoch !== state.navigationEpoch || documentEpoch !== componentDocumentEpoch) return;
      const currentLatest = state.config.components.find(item => item.id === snapshot.id && item.name === snapshot.name);
      const destination = currentLatest && Object.hasOwn(currentLatest.destinations || {}, key) && local(state.config, currentLatest.destinations[key]);
      if (!destination) { status(root, 'This component destination is not an app screen.', true); return; }
      navigate(root, state, destination);
    };
    state.rendering.reconcile(snapshots, { names: state.config.componentExtensions || [], config: state.config.componentOptions, open });
  };

  const showProgress = (root, state, progress) => {
    let section = Array.from(root.querySelectorAll('[data-gfw-progress]')).find(item => !item.closest('[data-gfw-component]'));
    if (!progress) {
      if (section) section.hidden = true;
      delete state.config.progress;
      return;
    }
    if (!section) {
      section = document.createElement('section');
      section.className = 'gfw-progress';
      section.setAttribute('data-gfw-progress', '');
      const anchor = root.querySelector('[data-gfw-list], [data-gfw-rich-text], [data-gfw-form]');
      if (anchor?.parentElement) anchor.parentElement.insertBefore(section, anchor);
      else root.append(section);
    }
    rendering?.renderProgress(section, progress);
    state.config.progress = progress;
  };

  const showRichText = (root, state, spans) => {
    let container = Array.from(root.querySelectorAll('[data-gfw-rich-text]')).find(item => !item.closest('[data-gfw-component]'));
    if (!Array.isArray(spans) || !spans.length) {
      if (container) container.hidden = true;
      delete state.config.richText;
      return;
    }
    if (!container) {
      container = document.createElement('div');
      container.className = 'gfw-text gfw-rich-text';
      container.setAttribute('data-gfw-rich-text', '');
      if (state.form?.parentElement) state.form.parentElement.insertBefore(container, state.form);
      else root.append(container);
    }
    container.hidden = false;
    rendering?.renderRichText(container, spans);
    state.config.richText = spans;
  };

  const composerScroller = (root) => {
    if (!root) return document.scrollingElement || document.documentElement;
    const viewScrolls = root.querySelectorAll?.('[data-gfw-scroll-id]') || [];
    for (const candidate of viewScrolls) {
      if (candidate?.style?.flexDirection !== 'row') return candidate;
    }
    return root.querySelector?.('.gfm-main') || document.scrollingElement || document.documentElement;
  };

  const isComposerNearBottom = (root, threshold = 80) => {
    if (!root) return false;
    const scroller = composerScroller(root);
    if (scroller && typeof scroller.scrollHeight === 'number' && typeof scroller.clientHeight === 'number' && typeof scroller.scrollTop === 'number') {
      if (scroller.scrollHeight > scroller.clientHeight) {
        return (scroller.scrollHeight - scroller.clientHeight - scroller.scrollTop) <= threshold;
      }
    }
    if (typeof document?.documentElement?.scrollHeight === 'number' && typeof window?.innerHeight === 'number') {
      const scrollY = typeof window.scrollY === 'number' ? window.scrollY : (document.documentElement.scrollTop || 0);
      if (document.documentElement.scrollHeight > window.innerHeight) {
        return (document.documentElement.scrollHeight - window.innerHeight - scrollY) <= threshold;
      }
    }
    return true;
  };

  const shouldAutoScrollComposer = (root, state, composer) => {
    if (!composer?.autoScroll) {
      if (state) state.composerAutoScrollPending = false;
      return false;
    }
    if (state?.composerAutoScrollPending) {
      state.composerAutoScrollPending = false;
      state.didInitialAutoScroll = true;
      return true;
    }
    if (state && !state.didInitialAutoScroll) {
      state.didInitialAutoScroll = true;
      return true;
    }
    return isComposerNearBottom(root);
  };

  const scrollComposerToBottom = (root) => {
    if (!root) return;
    const scroller = composerScroller(root);
    if (scroller && typeof scroller.scrollHeight === 'number') {
      scroller.scrollTop = scroller.scrollHeight;
    }
    if (typeof window?.scrollTo === 'function' && typeof document?.documentElement?.scrollHeight === 'number') {
      window.scrollTo(0, document.documentElement.scrollHeight);
    }
  };

  // --- Opening at an item, keeping the reading place, loading earlier content ---
  //
  // Before a screen's content is replaced or patched, the first visible row
  // or node of each scroll area is remembered with its distance from the top
  // of the area; afterwards the area scrolls so it is at that distance again.
  // Rows added above the reader, or rows above that change height, then leave
  // what is on screen where it was.

  let pendingReadingPlace = null;
  let appliedScrollTo = { route: '', key: '' };
  let firedLoadEarlier = { route: '', page: '' };
  const pageScroller = () => document.scrollingElement || document.documentElement;
  const fixedEdge = (root, selector, edge) => {
    const el = root?.querySelector?.(selector);
    if (!el || typeof window.getComputedStyle !== 'function' || typeof el.getBoundingClientRect !== 'function') return null;
    const position = window.getComputedStyle(el)?.position;
    return position === 'sticky' || position === 'fixed' ? el.getBoundingClientRect()[edge] : null;
  };
  // The visible band of a scroll area, in viewport coordinates.
  const scrollBand = (root, scroller) => {
    if (scroller !== pageScroller()) {
      const rect = scroller.getBoundingClientRect();
      return { top: rect.top, bottom: rect.bottom };
    }
    const height = window.visualViewport?.height || window.innerHeight || 0;
    return { top: Math.max(0, fixedEdge(root, '.gfm-nav', 'bottom') ?? 0), bottom: Math.min(height, fixedEdge(root, '[data-gfw-composer]', 'top') ?? height) };
  };
  const scrollsVertically = (el) => {
    if (typeof window.getComputedStyle !== 'function') return false;
    return /auto|scroll/.test(window.getComputedStyle(el)?.overflowY || '') && el.scrollHeight > el.clientHeight + 1;
  };
  const scrollParentOf = (el) => {
    for (let up = el.parentElement; up && up !== document.body; up = up.parentElement) {
      if (scrollsVertically(up)) return up;
    }
    return pageScroller();
  };
  const readingKey = (el) => (el.hasAttribute?.('data-gfw-row') ? 'row:' + el.getAttribute('data-gfw-row') : 'node:' + viewNodeKey(el));
  const readingItems = (root) => Array.from(root.querySelectorAll?.('[data-gfw-row], [data-gfw-vid]') || []);

  // The keys that kept their order between two lists: the longest run of
  // surviving items whose places still rise. An item that moved is not in it.
  const keptInOrder = (before, after) => {
    const places = new Map();
    after.forEach((key, place) => { if (!places.has(key)) places.set(key, place); });
    const items = [...new Set(before)].filter((key) => places.has(key));
    const ends = [];
    const previous = [];
    items.forEach((key, i) => {
      let low = 0;
      let high = ends.length;
      while (low < high) {
        const middle = (low + high) >> 1;
        if (places.get(items[ends[middle]]) < places.get(key)) low = middle + 1;
        else high = middle;
      }
      previous[i] = low > 0 ? ends[low - 1] : -1;
      ends[low] = i;
    });
    const kept = new Set();
    for (let at = ends.length ? ends[ends.length - 1] : -1; at >= 0; at = previous[at]) kept.add(items[at]);
    return kept;
  };

  const captureReadingPlace = (root, state) => {
    if (!root || !state || typeof root.querySelectorAll !== 'function') return null;
    const route = state.config.route.split('?')[0];
    // A reader at the end of an AutoScroll screen follows new content instead.
    if (state.config.composer?.autoScroll && isComposerNearBottom(root)) return { route, places: [], followEnd: true };
    const places = [];
    const items = readingItems(root);
    const scrollers = new Set([pageScroller(), ...Array.from(root.querySelectorAll('[data-gfw-scroll-id]')).filter(scrollsVertically)]);
    for (const scroller of scrollers) {
      if (!scroller || typeof scroller.scrollTop !== 'number') continue;
      // At the very top new rows above should show, unless they are an earlier page.
      if (scroller.scrollTop <= 0 && !state.config.loadEarlier) continue;
      const band = scrollBand(root, scroller);
      const visible = [];
      const around = [];
      for (const el of items) {
        // A dropped node may go back, so it does not mark the place.
        if (state.placements?.some((placed) => placed.el.contains(el))) continue;
        if (scroller !== pageScroller() && !scroller.contains(el)) continue;
        if (scroller === pageScroller() && scrollParentOf(el) !== scroller) continue;
        const rect = el.getBoundingClientRect?.();
        if (!rect || (rect.width <= 0 && rect.height <= 0) || rect.bottom <= band.top || rect.top >= band.bottom) continue;
        while (around.length && !around[around.length - 1].el.contains(el)) around.pop();
        const item = { key: readingKey(el), top: rect.top - band.top, inside: around.map((up) => up.key) };
        visible.push(item);
        around.push({ el, key: item.key });
      }
      if (visible.length) places.push({ page: scroller === pageScroller(), id: scroller.getAttribute?.('data-gfw-scroll-id') || '', visible });
    }
    return places.length ? { route, places, order: items.map(readingKey), followEnd: false } : null;
  };

  // The first visible item that starts inside the band, then the innermost
  // item inside it that does: a container's own top does not move when rows are
  // added inside it. One that only reaches into the band is the fallback.
  const readingAnchor = (visible) => {
    let anchor = null;
    let fallback = null;
    for (const item of visible) {
      if (anchor && !item.inside.includes(anchor.key)) break;
      if (item.top >= -1) anchor = item;
      else if (!anchor) fallback = item;
    }
    return anchor || fallback;
  };

  const restoreReadingPlace = (root, state, saved) => {
    if (!saved || !root || saved.route !== state.config.route.split('?')[0]) return false;
    const items = readingItems(root);
    const kept = saved.places.length ? keptInOrder(saved.order, items.map(readingKey)) : new Set();
    let moved = false;
    for (const place of saved.places) {
      const scroller = place.page ? pageScroller()
        : Array.from(root.querySelectorAll('[data-gfw-scroll-id]')).find(el => (el.getAttribute('data-gfw-scroll-id') || '') === place.id);
      if (!scroller) continue;
      // An item that moved elsewhere does not take the reader along.
      const here = new Map(items.filter(item => place.page || scroller.contains(item)).map(item => [readingKey(item), item]));
      const anchor = readingAnchor(place.visible.filter(item => kept.has(item.key) && here.has(item.key)));
      if (!anchor) continue;
      const delta = here.get(anchor.key).getBoundingClientRect().top - scrollBand(root, scroller).top - anchor.top;
      if (Math.abs(delta) >= 0.5) {
        scroller.scrollTop += delta;
        moved = true;
      }
    }
    return moved;
  };

  // Scrolls el to the top or the center of its scroll area, and outer areas
  // far enough to show it.
  const revealReadingItem = (root, el, position) => {
    el.scrollIntoView?.({ block: 'nearest', inline: 'nearest', behavior: 'instant' });
    const scroller = scrollParentOf(el);
    const band = scrollBand(root, scroller);
    const rect = el.getBoundingClientRect();
    const delta = position === 'center' ? (rect.top + rect.height / 2) - (band.top + band.bottom) / 2 : rect.top - band.top;
    scroller.scrollTop += delta;
  };

  // The tint follows the item's ID, so it survives the item being re-rendered.
  let readingHighlight = null;
  const findReadingItem = (root, id) => readingItems(root).find(item => item.getAttribute('data-gfw-row') === id || viewNodeKey(item) === id) || null;
  const refreshReadingHighlight = (root, state) => {
    if (!readingHighlight || readingHighlight.route !== state.config.route.split('?')[0]) return;
    findReadingItem(root, readingHighlight.id)?.setAttribute('data-gfw-scroll-highlight', '');
  };
  const highlightReadingItem = (root, state, id) => {
    const mark = readingHighlight = { route: state.config.route.split('?')[0], id };
    refreshReadingHighlight(root, state);
    setTimeout(() => {
      if (readingHighlight === mark) readingHighlight = null;
      for (const el of Array.from(document.querySelectorAll?.('[data-gfw-scroll-highlight]') || [])) el.removeAttribute('data-gfw-scroll-highlight');
    }, 1600);
  };

  // Applies Screen.ScrollTo when its value is new for this screen. The same
  // value on a refresh, and an ID that is not on the screen, move nothing.
  const applyScrollTo = (root, state) => {
    const route = state.config.route.split('?')[0];
    const target = state.config.scrollTo;
    const key = target?.id ? JSON.stringify([target.id, target.position || '', !!target.highlight, target.token || '']) : '';
    const entry = history.state?.gfwScrollTo;
    if (appliedScrollTo.route !== route) {
      appliedScrollTo = { route, key: entry?.route === route ? entry.key : '' };
    }
    if (key === appliedScrollTo.key) return false;
    appliedScrollTo.key = key;
    try { history.replaceState({ ...history.state, gfwScrollTo: { route, key } }, ''); } catch (_) {}
    if (!key) return false;
    const el = findReadingItem(root, target.id);
    if (!el) return false;
    revealReadingItem(root, el, target.position);
    if (target.highlight) highlightReadingItem(root, state, target.id);
    return true;
  };

  // Runs LoadEarlier once for each page while the reader is near the top.
  const loadEarlierThreshold = 160;
  const checkLoadEarlier = (root, state) => {
    const hook = state?.config?.loadEarlier;
    if (!hook?.action || !hook.page || !current(state) || !root.isConnected) return;
    const route = state.config.route;
    // Once for each page of a visit; a failed run may try again after a pause.
    if (firedLoadEarlier.route === route && firedLoadEarlier.page === hook.page &&
        !(firedLoadEarlier.retryAt && Date.now() >= firedLoadEarlier.retryAt)) return;
    // The view's own scroll area when it scrolls; otherwise the page does.
    const inner = composerScroller(root);
    const scroller = inner && inner !== pageScroller() && scrollsVertically(inner) ? inner : pageScroller();
    if (!scroller || (scroller.scrollTop || 0) > loadEarlierThreshold) return;
    if (modalOpen() || state.busy || state.leaving || state.queryPending || state.uncertain || state.composing.size) return;
    const fired = firedLoadEarlier = { route, page: hook.page, retryAt: 0 };
    state.quietAction = true;
    void dispatchViewAction(root, state, hook.action, { ...(hook.values || {}), earlierPage: hook.page }, null).then((outcome) => {
      if (outcome !== 'done') fired.retryAt = Date.now() + 2000;
    }).finally(() => { state.quietAction = false; });
  };
  let loadEarlierQueued = false;
  document.addEventListener('scroll', () => {
    if (loadEarlierQueued) return;
    loadEarlierQueued = true;
    const run = () => {
      loadEarlierQueued = false;
      for (const state of activeScreens) checkLoadEarlier(state.root, state);
    };
    if (typeof requestAnimationFrame === 'function') requestAnimationFrame(run);
    else setTimeout(run, 16);
  }, true);

  // After a screen's content is shown or changed: keep the place, then honor
  // a new ScrollTo, then follow the end of an AutoScroll screen.
  const settleReadingPlace = (root, state, saved, followEnd) => {
    restoreReadingPlace(root, state, saved);
    const jumped = applyScrollTo(root, state);
    refreshReadingHighlight(root, state);
    if (followEnd && !jumped) scrollComposerToBottom(root);
    checkLoadEarlier(root, state);
  };

  const resizeComposerInput = (root, state, input) => {
    if (!input || input.tagName !== 'TEXTAREA') return;
    const wasNearBottom = isComposerNearBottom(root, 64);
    const prevHeight = Number.parseFloat(input.style?.height) || input.offsetHeight || 0;
    const maxHeight = 120;
    if (input.style) {
      input.style.height = 'auto';
      const measured = typeof input.scrollHeight === 'number' && input.scrollHeight > 0 ? input.scrollHeight : 28;
      const nextHeight = Math.min(maxHeight, Math.max(28, measured));
      input.style.height = nextHeight + 'px';
      input.style.overflowY = measured > maxHeight ? 'auto' : 'hidden';
      if (nextHeight > prevHeight && wasNearBottom) {
        scrollComposerToBottom(root);
      }
    }
  };

  const COMPOSER_ICON_PATHS = {
    add: 'M12 5v14M5 12h14',
    file: 'M21.44 11.05l-9.19 9.19a6 6 0 0 1-8.49-8.49l9.19-9.19a4 4 0 0 1 5.66 5.66l-9.2 9.19a2 2 0 0 1-2.83-2.83l8.49-8.48',
    audio: 'M12 2a3 3 0 0 0-3 3v7a3 3 0 0 0 6 0V5a3 3 0 0 0-3-3zM19 10v2a7 7 0 0 1-14 0v-2M12 19v3M8 22h8',
    photo: 'M4 3h16v18H4zM4 16l5-5 4 4 3-3 4 4M16 7h.01',
    compose: 'M13 5H5v14h14v-8M15 5l4-4 4 4-11 11-5 1 1-5 7-7',
    info: 'M12 11v6M12 7v.01M22 12a10 10 0 1 1-20 0 10 10 0 0 1 20 0',
    share: 'M12 16V2M7 7l5-5 5 5M5 12v9h14v-9',
    notes: 'M5 3h14v18H5zM8 8h8M8 12h8M8 16h5',
    settings: 'M12 8a4 4 0 1 0 0 8 4 4 0 0 0 0-8M12 2v3m0 14v3M2 12h3m14 0h3',
    refresh: 'M21 12a9 9 0 1 1-2.64-6.36M21 3v6h-6',
    device: 'M8 2h8a1 1 0 0 1 1 1v18a1 1 0 0 1-1 1H8a1 1 0 0 1-1-1V3a1 1 0 0 1 1-1M10 18h4',
    build: 'M3 7l9-4 9 4-9 4zM3 7v10l9 4 9-4V7M12 11v10',
  };

  const createComposerSVG = (size, strokeWidth, pathData, iconName) => {
    const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
    svg.setAttribute('viewBox', '0 0 24 24');
    svg.setAttribute('width', String(size));
    svg.setAttribute('height', String(size));
    svg.setAttribute('fill', 'none');
    svg.setAttribute('stroke', 'currentColor');
    svg.setAttribute('stroke-width', String(strokeWidth));
    svg.setAttribute('stroke-linecap', 'round');
    svg.setAttribute('stroke-linejoin', 'round');
    svg.setAttribute('aria-hidden', 'true');
    svg.setAttribute('focusable', 'false');
    if (iconName) svg.setAttribute('data-gfw-composer-icon', iconName);
    const path = document.createElementNS('http://www.w3.org/2000/svg', 'path');
    path.setAttribute('d', pathData);
    svg.append(path);
    return svg;
  };

  const createComposerIconSVG = (icon) => {
    if (typeof icon !== 'string' || !Object.hasOwn(COMPOSER_ICON_PATHS, icon)) return null;
    return createComposerSVG(18, '1.8', COMPOSER_ICON_PATHS[icon], icon);
  };

  const createComposerSendArrowSVG = () => createComposerSVG(16, '2.4', 'M12 19V5M6 11l6-6 6 6', '');

  const composerActionEndpoint = (route, actionId) => {
    const params = new URLSearchParams();
    params.set('action', actionId || '');
    params.set('route', route || '');
    return '/_mobile/actions?' + params.toString();
  };

  const setElementClass = (el, className) => {
    if (!el) return;
    el.className = className;
    el.setAttribute('class', className);
  };

  const updateComposerActionButton = (btn, route, act, composerDisabled, busy) => {
    const label = typeof act.label === 'string' ? act.label : '';
    const isClientAction = Boolean(act.dictate || act.activateTrigger || (Array.isArray(act.menu) && act.menu.length > 0));
    btn.setAttribute('type', isClientAction ? 'button' : 'submit');
    setElementClass(btn, 'gfw-composer-action');
    if (isClientAction) {
      btn.removeAttribute?.('formaction');
      btn.removeAttribute?.('formnovalidate');
    } else {
      btn.setAttribute('formaction', composerActionEndpoint(route, act.id));
      btn.setAttribute('formnovalidate', '');
    }
    btn.setAttribute('value', act.id);
    btn.value = act.id;
    btn.setAttribute('aria-label', label);
    btn.setAttribute('title', label);
    btn.setAttribute('data-gfw-composer-action-btn', act.id);
    btn.disabled = Boolean(composerDisabled || busy || act.disabled);
    const iconName = typeof act.icon === 'string' ? act.icon : '';
    const svg = createComposerIconSVG(iconName);
    if (svg) {
      const currentIcon = btn.querySelector?.('svg')?.getAttribute?.('data-gfw-composer-icon') || '';
      if (currentIcon !== iconName || btn.childNodes.length !== 1) {
        btn.replaceChildren(svg);
      }
    } else if (btn.querySelector?.('svg') || btn.textContent !== label) {
      btn.textContent = label;
    }
  };

  const isValidComposerTint = (hex) => typeof hex === 'string' && /^#[0-9a-fA-F]{6}$/.test(hex);

  const serializeComposerValue = (state, raw) => {
    const text = typeof raw === 'string' ? raw : '';
    const tokens = Array.isArray(state?.composerTokens) ? state.composerTokens : [];
    if (!tokens.length) return text;
    const sorted = [...tokens].sort((a, b) => a.start - b.start);
    let out = '';
    let pos = 0;
    for (const tok of sorted) {
      if (typeof tok.start !== 'number' || typeof tok.end !== 'number') continue;
      if (tok.start < pos || tok.end > text.length || tok.end <= tok.start) continue;
      if (text.slice(tok.start, tok.end) !== tok.label) continue;
      if (tok.start > pos) out += text.slice(pos, tok.start);
      out += tok.wire;
      pos = tok.end;
    }
    if (pos < text.length) out += text.slice(pos);
    return out;
  };

  const renderComposerTokenPills = (root, state, form, input) => {
    if (!form) return;
    const tokens = Array.isArray(state?.composerTokens) ? state.composerTokens : [];
    const card = form.querySelector('.gfw-composer-card') || form;
    let bar = form.querySelector('[data-gfw-composer-tokens]');
    if (!tokens.length) {
      if (bar) bar.remove();
      return;
    }
    if (!bar) {
      bar = document.createElement('div');
      setElementClass(bar, 'gfw-composer-tokens');
      bar.setAttribute('data-gfw-composer-tokens', '');
      const rail = card.querySelector('[data-gfw-composer-rail]');
      if (rail && rail.parentElement === card) card.insertBefore(bar, rail);
      else card.append(bar);
    }
    const pills = tokens.map((tok, index) => {
      const chip = document.createElement('span');
      setElementClass(chip, 'gfw-composer-token');
      chip.setAttribute('data-gfw-composer-token', tok.wire);
      if (isValidComposerTint(tok.tint)) {
        chip.style ||= {};
        if (typeof chip.style.setProperty === 'function') chip.style.setProperty('--gfw-token-tint', tok.tint);
        else chip.style['--gfw-token-tint'] = tok.tint;
      }
      const lbl = document.createElement('span');
      lbl.textContent = tok.label;
      const rm = document.createElement('button');
      rm.setAttribute('type', 'button');
      setElementClass(rm, 'gfw-composer-token-remove');
      rm.setAttribute('aria-label', 'Remove ' + tok.label);
      rm.textContent = '×';
      rm.addEventListener('click', (e) => {
        e.preventDefault();
        if (!input || state?.busy || state?.config?.composer?.disabled) return;
        const cur = typeof input.value === 'string' ? input.value : '';
        const s = tok.start;
        let end = tok.end;
        if (end < cur.length && cur[end] === ' ') end++;
        const nextVal = cur.slice(0, s) + cur.slice(end);
        const delta = -(end - s);
        state.composerTokens = tokens
          .filter((_, idx) => idx !== index)
          .map(t => t.start >= end ? { ...t, start: t.start + delta, end: t.end + delta } : t);
        input.value = nextVal;
        state.composerPrevValue = nextVal;
        renderComposerTokenPills(root, state, form, input);
        resizeComposerInput(root, state, input);
        syncComposerSend(root, state);
        input.focus?.({ preventScroll: true });
      });
      chip.append(lbl, rm);
      return chip;
    });
    bar.replaceChildren(...pills);
  };

  const syncComposerTokensOnEdit = (state, input) => {
    if (!state || !input) return;
    const next = typeof input.value === 'string' ? input.value : '';
    const prev = typeof state.composerPrevValue === 'string' ? state.composerPrevValue : '';
    const tokens = Array.isArray(state.composerTokens) ? state.composerTokens : [];
    if (!tokens.length || next === prev) {
      state.composerPrevValue = next;
      return;
    }
    let prefix = 0;
    const minLen = Math.min(prev.length, next.length);
    while (prefix < minLen && prev[prefix] === next[prefix]) prefix++;
    let suffix = 0;
    while (suffix < (minLen - prefix) && prev[prev.length - 1 - suffix] === next[next.length - 1 - suffix]) suffix++;
    const editStart = prefix;
    const editOldEnd = prev.length - suffix;
    const editNewEnd = next.length - suffix;
    const delta = editNewEnd - editOldEnd;

    let adjustedValue = next;
    let extraShift = 0;
    const kept = [];
    for (const tok of [...tokens].sort((a, b) => a.start - b.start)) {
      if (tok.end <= editStart) {
        kept.push({ ...tok, start: tok.start + extraShift, end: tok.end + extraShift });
      } else if (tok.start >= editOldEnd) {
        kept.push({ ...tok, start: tok.start + delta + extraShift, end: tok.end + delta + extraShift });
      } else {
        // Edit intersected this token: remove leftover token fragments outside
        // the newly typed replacement [editStart, editNewEnd).
        if (tok.end > editOldEnd) {
          const sufStart = editNewEnd + extraShift;
          const sufEnd = Math.min(adjustedValue.length, tok.end + delta + extraShift);
          if (sufEnd > sufStart) {
            adjustedValue = adjustedValue.slice(0, sufStart) + adjustedValue.slice(sufEnd);
            extraShift -= (sufEnd - sufStart);
          }
        }
        if (tok.start < editStart) {
          const preStart = Math.max(0, tok.start + extraShift);
          const preEnd = Math.min(adjustedValue.length, editStart + extraShift);
          if (preEnd > preStart) {
            adjustedValue = adjustedValue.slice(0, preStart) + adjustedValue.slice(preEnd);
            extraShift -= (preEnd - preStart);
          }
        }
      }
    }
    state.composerTokens = kept.filter(t => t.start >= 0 && t.end <= adjustedValue.length && adjustedValue.slice(t.start, t.end) === t.label);
    if (adjustedValue !== next) {
      input.value = adjustedValue;
      const pos = Math.max(0, Math.min(editStart, adjustedValue.length));
      try { input.setSelectionRange?.(pos, pos); } catch {}
    }
    state.composerPrevValue = adjustedValue;
  };

  const isComposerWS = (ch) => ch === ' ' || ch === '\t' || ch === '\n' || ch === '\r';

  const detectComposerTrigger = (composer, text, cursor, tokens) => {
    const triggers = Array.isArray(composer?.triggers) ? composer.triggers : [];
    if (!triggers.length || typeof text !== 'string') return null;
    const cur = Math.max(0, Math.min(typeof cursor === 'number' ? cursor : text.length, text.length));
    let lineStart = cur;
    while (lineStart > 0 && text[lineStart - 1] !== '\n' && text[lineStart - 1] !== '\r') lineStart--;
    let wordStart = cur;
    while (wordStart > lineStart && !isComposerWS(text[wordStart - 1])) wordStart--;
    const overlapsToken = (s, e) => Array.isArray(tokens) && tokens.some(t => s < t.end && e > t.start);

    let best = null;
    for (const trigger of triggers) {
      if (!trigger || typeof trigger.prefix !== 'string' || !trigger.prefix.length) continue;
      const prefix = trigger.prefix;
      let candidate = null;
      if (prefix === '[[') {
        const idx = text.lastIndexOf('[[', cur - 1);
        if (idx >= lineStart && idx + 2 <= cur) {
          const query = text.slice(idx + 2, cur);
          const boundaryOk = idx === lineStart || isComposerWS(text[idx - 1]);
          if (boundaryOk && !query.includes(']]') && !overlapsToken(idx, cur)) {
            candidate = { trigger, prefix, query, start: idx, end: cur };
          }
        }
      } else if (wordStart + prefix.length <= cur && text.slice(wordStart, wordStart + prefix.length) === prefix) {
        if (!overlapsToken(wordStart, cur)) {
          candidate = { trigger, prefix, query: text.slice(wordStart + prefix.length, cur), start: wordStart, end: cur };
        }
      }
      if (candidate) {
        if (!best || candidate.start > best.start || (candidate.start === best.start && candidate.prefix.length > best.prefix.length)) {
          best = candidate;
        }
      }
    }
    return best;
  };

  const filterComposerTriggerItems = (trigger, query) => {
    const items = Array.isArray(trigger?.items) ? trigger.items : [];
    const q = (typeof query === 'string' ? query : '').trim().toLowerCase();
    if (!q) return items;
    const prefixMatches = [];
    const otherMatches = [];
    for (const item of items) {
      if (!item || typeof item.label !== 'string') continue;
      const lbl = item.label.toLowerCase();
      if (lbl.startsWith(q)) {
        prefixMatches.push(item);
        continue;
      }
      const sub = typeof item.subtitle === 'string' ? item.subtitle.toLowerCase() : '';
      const badge = typeof item.badge === 'string' ? item.badge.toLowerCase() : '';
      const kw = typeof item.keywords === 'string' ? item.keywords.toLowerCase() : '';
      if (lbl.includes(q) || sub.includes(q) || badge.includes(q) || kw.includes(q)) {
        otherMatches.push(item);
      }
    }
    return [...prefixMatches, ...otherMatches];
  };

  const closeComposerTriggerPopover = (root, state, rememberDismissed = false) => {
    if (rememberDismissed && state?.composerTriggerMatch) {
      state.composerDismissedTriggerKey = state.composerTriggerMatch.prefix + '@' + state.composerTriggerMatch.start;
    }
    if (state) {
      state.composerTriggerMatch = null;
      state.composerTriggerItems = [];
      state.composerTriggerIndex = 0;
    }
    root?.querySelector?.('[data-gfw-composer-popover]')?.remove();
  };

  const closeComposerTriggerSheet = (root, state, rememberDismissed = false) => {
    if (rememberDismissed && state?.composerTriggerSheetMatch) {
      state.composerDismissedTriggerKey = state.composerTriggerSheetMatch.prefix + '@' + state.composerTriggerSheetMatch.start;
    }
    if (state) {
      state.composerTriggerSheetMatch = null;
      state.composerTriggerSheetItems = [];
      state.composerTriggerSheetIndex = 0;
    }
    root?.querySelector?.('[data-gfw-composer-sheet]')?.remove();
  };

  const dispatchComposerTriggerAction = async (root, state, actionId, values, opener) => {
    if (!root || !state || !actionId || state.busy || state.leaving || historyBarrier?.pending || state.queryPending || state.uncertain) return;
    if (state.config?.composer?.disabled) return;
    const route = state.config.routes.find((item) => components.matchRoutePath(item.path,
      state.config.route.split('?')[0].split('/').map(decodeURIComponent)));
    if (!route?.actions.includes(actionId)) return;
    const requestId = crypto.randomUUID();
    state.actionExtra = values && typeof values === 'object' ? { ...values } : null;
    const finish = beginResponse(state);
    try {
      await state.ready;
      if (!current(state) || !root.isConnected) return;
      clearTimeout(state.checkpointTimer);
      const reply = await completeResponse(root, state, 'action', requestId, { action: actionId });
      await applyResponse(root, state, requestId, reply, opener);
    } catch (error) {
      if (current(state)) status(root, error.message || 'Could not complete the action.', true);
    } finally {
      state.actionExtra = null;
      finish();
      if (current(state) && root.isConnected) syncComposerSend(root, state);
    }
  };

  const scheduleComposerTriggerQuery = (root, state, trigger, query, opener) => {
    const queryAction = trigger?.queryAction || '';
    if (!queryAction || state?.config?.composer?.disabled) return;
    const key = (trigger.prefix || '') + '\0' + (query || '');
    if (state.composerLastQueryKey === key) return;
    clearTimeout(state.composerQueryTimer);
    state.composerQueryTimer = setTimeout(() => {
      state.composerQueryTimer = null;
      if (!current(state) || !root.isConnected || state.config?.composer?.disabled) return;
      state.composerLastQueryKey = key;
      void dispatchComposerTriggerAction(root, state, queryAction, { trigger: trigger.prefix, query: query || '' }, opener);
    }, 180);
  };

  const buildComposerTriggerItemButton = (item, selected, onSelect) => {
    const btn = document.createElement('button');
    btn.setAttribute('type', 'button');
    btn.setAttribute('role', 'option');
    btn.setAttribute('aria-selected', selected ? 'true' : 'false');
    setElementClass(btn, 'gfw-composer-trigger-item');
    btn.setAttribute('data-gfw-composer-trigger-item', item.id || '');
    if (isValidComposerTint(item.tint)) {
      btn.style ||= {};
      if (typeof btn.style.setProperty === 'function') btn.style.setProperty('--gfw-trigger-tint', item.tint);
      else btn.style['--gfw-trigger-tint'] = item.tint;
    }
    const svg = createComposerIconSVG(item.icon);
    if (svg) btn.append(svg);
    const copy = document.createElement('span');
    setElementClass(copy, 'gfw-composer-trigger-copy');
    const lbl = document.createElement('span');
    setElementClass(lbl, 'gfw-composer-trigger-label');
    lbl.textContent = item.label || '';
    copy.append(lbl);
    if (item.subtitle) {
      const sub = document.createElement('span');
      setElementClass(sub, 'gfw-composer-trigger-subtitle');
      sub.textContent = item.subtitle;
      copy.append(sub);
    }
    btn.append(copy);
    if (item.badge) {
      const badge = document.createElement('span');
      setElementClass(badge, 'gfw-composer-trigger-badge');
      badge.textContent = item.badge;
      btn.append(badge);
    }
    btn.addEventListener('click', (e) => {
      e.preventDefault();
      onSelect(item);
    });
    return btn;
  };

  const renderComposerTriggerPopover = (root, state, form, input, match, items) => {
    if (!form || !match || !items.length) {
      closeComposerTriggerPopover(root, state, false);
      return;
    }
    state.composerTriggerMatch = match;
    state.composerTriggerItems = items;
    if (typeof state.composerTriggerIndex !== 'number' || state.composerTriggerIndex >= items.length || state.composerTriggerIndex < 0) {
      state.composerTriggerIndex = 0;
    }
    let pop = form.querySelector('[data-gfw-composer-popover]');
    if (!pop) {
      pop = document.createElement('div');
      setElementClass(pop, 'gfw-composer-popover');
      pop.setAttribute('data-gfw-composer-popover', '');
      pop.setAttribute('role', 'listbox');
      form.append(pop);
    }
    const nodes = [];
    if (match.trigger.label) {
      const title = document.createElement('div');
      setElementClass(title, 'gfw-composer-popover-title');
      title.textContent = match.trigger.label;
      nodes.push(title);
    }
    items.slice(0, 8).forEach((item, idx) => {
      nodes.push(buildComposerTriggerItemButton(item, idx === state.composerTriggerIndex, (chosen) => {
        selectComposerTriggerItem(root, state, form, input, chosen, match);
      }));
    });
    pop.replaceChildren(...nodes);
  };

  const renderComposerTriggerSheetList = (root, state, form, input, listEl, trigger, query, match) => {
    const filtered = filterComposerTriggerItems(trigger, query);
    state.composerTriggerSheetItems = filtered;
    if (typeof state.composerTriggerSheetIndex !== 'number' || state.composerTriggerSheetIndex >= filtered.length || state.composerTriggerSheetIndex < 0) {
      state.composerTriggerSheetIndex = 0;
    }
    const nodes = filtered.map((item, idx) => buildComposerTriggerItemButton(item, idx === state.composerTriggerSheetIndex, (chosen) => {
      closeComposerTriggerSheet(root, state, false);
      selectComposerTriggerItem(root, state, form, input, chosen, match);
    }));
    listEl.replaceChildren(...nodes);
  };

  const openComposerTriggerSheet = (root, state, form, input, match) => {
    closeComposerTriggerPopover(root, state, false);
    if (root.querySelector('[data-gfw-composer-sheet]')) {
      refreshComposerTriggerSheet(root, state);
      return;
    }
    state.composerTriggerSheetMatch = match;
    state.composerTriggerSheetIndex = 0;
    const backdrop = document.createElement('div');
    setElementClass(backdrop, 'gfw-composer-sheet-backdrop');
    backdrop.setAttribute('data-gfw-composer-sheet', '');
    backdrop.setAttribute('role', 'dialog');
    backdrop.setAttribute('aria-modal', 'true');

    const sheet = document.createElement('div');
    setElementClass(sheet, 'gfw-composer-sheet');

    const header = document.createElement('div');
    setElementClass(header, 'gfw-composer-sheet-header');
    const title = document.createElement('span');
    setElementClass(title, 'gfw-composer-sheet-title');
    title.textContent = match.trigger.label || match.prefix;
    const cancel = document.createElement('button');
    cancel.setAttribute('type', 'button');
    setElementClass(cancel, 'gfw-composer-sheet-cancel');
    cancel.setAttribute('data-gfw-composer-sheet-cancel', '');
    cancel.textContent = 'Cancel';
    cancel.addEventListener('click', (e) => {
      e.preventDefault();
      closeComposerTriggerSheet(root, state, true);
      input?.focus?.({ preventScroll: true });
    });
    header.append(title, cancel);

    const search = document.createElement('input');
    search.setAttribute('type', 'search');
    setElementClass(search, 'gfw-composer-sheet-search');
    search.setAttribute('data-gfw-composer-sheet-search', '');
    search.setAttribute('placeholder', 'Search…');
    search.value = match.query || '';

    const listEl = document.createElement('div');
    setElementClass(listEl, 'gfw-composer-sheet-list');
    listEl.setAttribute('data-gfw-composer-sheet-list', '');
    listEl.setAttribute('role', 'listbox');

    search.addEventListener('input', () => {
      state.composerTriggerSheetIndex = 0;
      const latestTrigger = (state.config?.composer?.triggers || []).find(t => t && t.prefix === match.prefix) || match.trigger;
      renderComposerTriggerSheetList(root, state, form, input, listEl, latestTrigger, search.value, match);
      scheduleComposerTriggerQuery(root, state, latestTrigger, search.value, search);
    });

    sheet.append(header, search, listEl);
    backdrop.append(sheet);
    root.append(backdrop);
    renderComposerTriggerSheetList(root, state, form, input, listEl, match.trigger, search.value, match);
    search.focus?.({ preventScroll: true });
  };

  const refreshComposerTriggerSheet = (root, state) => {
    const backdrop = root?.querySelector?.('[data-gfw-composer-sheet]');
    const match = state?.composerTriggerSheetMatch;
    if (!backdrop || !match) return;
    const form = root.querySelector('[data-gfw-composer]');
    const input = form?.querySelector?.('[data-gfw-composer-input]');
    const search = backdrop.querySelector('[data-gfw-composer-sheet-search]');
    const listEl = backdrop.querySelector('[data-gfw-composer-sheet-list]');
    const latestTrigger = (state.config?.composer?.triggers || []).find(t => t && t.prefix === match.prefix);
    if (!latestTrigger || !listEl) {
      closeComposerTriggerSheet(root, state, false);
      return;
    }
    renderComposerTriggerSheetList(root, state, form, input, listEl, latestTrigger, search?.value || '', { ...match, trigger: latestTrigger });
  };

  const closeComposerActionMenu = (root) => {
    root?.querySelector?.('[data-gfw-composer-menu]')?.remove?.();
  };

  const activateComposerTrigger = (root, state, prefix) => {
    const form = root?.querySelector?.('[data-gfw-composer]');
    const input = form?.querySelector?.('[data-gfw-composer-input]');
    const composer = state?.config?.composer;
    if (!form || !input || !composer || composer.disabled || !prefix) return;
    closeComposerActionMenu(root);
    state.composerDismissedTriggerKey = '';
    const raw = typeof input.value === 'string' ? input.value : '';
    const cursor = typeof input.selectionStart === 'number' ? input.selectionStart : raw.length;
    const needLead = cursor > 0 && !isComposerWS(raw[cursor - 1]);
    const ins = (needLead ? ' ' : '') + prefix;
    const nextVal = raw.slice(0, cursor) + ins + raw.slice(cursor);
    const delta = ins.length;
    state.composerTokens = (state.composerTokens || []).map(t => t.start >= cursor ? { ...t, start: t.start + delta, end: t.end + delta } : t);
    input.value = nextVal;
    state.composerPrevValue = nextVal;
    const nextCursor = cursor + ins.length;
    try { input.setSelectionRange?.(nextCursor, nextCursor); } catch {}
    input.focus?.({ preventScroll: true });
    renderComposerTokenPills(root, state, form, input);
    resizeComposerInput(root, state, input);
    syncComposerSend(root, state);
    evaluateComposerTriggers(root, state, input, true);
  };

  const insertIntoComposer = (root, state, insert) => {
    const form = root?.querySelector?.('[data-gfw-composer]');
    const input = form?.querySelector?.('[data-gfw-composer-input]');
    const composer = state?.config?.composer;
    if (!form || !input || !composer || composer.disabled || !insert || typeof insert.text !== 'string' || !insert.text.trim()) return;
    closeComposerActionMenu(root);
    closeComposerTriggerPopover(root, state, false);
    const raw = typeof input.value === 'string' ? input.value : '';
    const cursor = typeof input.selectionStart === 'number' ? input.selectionStart : raw.length;
    const needLead = cursor > 0 && !isComposerWS(raw[cursor - 1]);
    const needTrail = cursor >= raw.length || !isComposerWS(raw[cursor]);
    const tokenLabel = typeof insert.tokenLabel === 'string' ? insert.tokenLabel.trim() : '';
    let inserted = '';
    let newToken = null;
    if (tokenLabel) {
      const wire = insert.text.endsWith(' ') ? insert.text.slice(0, -1) : insert.text;
      const lead = needLead ? ' ' : '';
      const trail = needTrail ? ' ' : '';
      const tokenStart = cursor + lead.length;
      inserted = lead + tokenLabel + trail;
      newToken = { label: tokenLabel, wire, tint: insert.tint || '', start: tokenStart, end: tokenStart + tokenLabel.length };
    } else {
      inserted = (needLead ? ' ' : '') + insert.text;
    }
    const nextVal = raw.slice(0, cursor) + inserted + raw.slice(cursor);
    const delta = inserted.length;
    const shifted = (state.composerTokens || []).map(t => t.start >= cursor ? { ...t, start: t.start + delta, end: t.end + delta } : t);
    if (newToken) shifted.push(newToken);
    state.composerTokens = shifted;
    input.value = nextVal;
    state.composerPrevValue = nextVal;
    const nextCursor = cursor + inserted.length;
    try { input.setSelectionRange?.(nextCursor, nextCursor); } catch {}
    renderComposerTokenPills(root, state, form, input);
    resizeComposerInput(root, state, input);
    syncComposerSend(root, state);
  };

  const setComposerText = (root, state, form, value, tokens) => {
    const input = form?.querySelector?.('[data-gfw-composer-input]');
    if (!input) return;
    closeComposerTriggerPopover(root, state, false);
    input.value = value;
    state.composerTokens = tokens;
    state.composerPrevValue = value;
    state.composerDismissedTriggerKey = '';
    state.composerLastActionTriggerKey = '';
    state.composerLastQueryKey = '';
    try { input.setSelectionRange?.(value.length, value.length); } catch {}
    renderComposerTokenPills(root, state, form, input);
    resizeComposerInput(root, state, input);
  };

  const restoreComposerDraft = (root, state, form) => {
    const draft = state.composerDraftAside || { value: '', tokens: [] };
    state.composerEditID = '';
    state.composerDraftAside = null;
    setComposerText(root, state, form, draft.value, draft.tokens);
  };

  const syncComposerEdit = (root, state, form, edit, initial = false) => {
    const wanted = typeof edit?.id === 'string' ? edit.id : '';
    if (wanted !== state.composerEditEnded) state.composerEditEnded = '';
    if (!wanted) {
      if (state.composerEditID) restoreComposerDraft(root, state, form);
      return;
    }
    if (wanted === state.composerEditID || wanted === state.composerEditEnded) return;
    const input = form.querySelector('[data-gfw-composer-input]');
    if (!input) return;
    if (!state.composerEditID && !initial) {
      state.composerDraftAside = { value: input.value || '', tokens: state.composerTokens || [] };
    }
    state.composerEditID = wanted;
    let value = '';
    const tokens = [];
    for (const part of Array.isArray(edit.content) ? edit.content : []) {
      if (typeof part?.text !== 'string') continue;
      const label = typeof part.tokenLabel === 'string' ? part.tokenLabel.trim() : '';
      if (label) tokens.push({ label, wire: part.text, tint: part.tint || '', start: value.length, end: value.length + label.length });
      value += label || (input.tagName === 'TEXTAREA' ? part.text : part.text.replaceAll('\n', ' '));
    }
    setComposerText(root, state, form, value, tokens);
    if (!input.disabled) input.focus?.({ preventScroll: true });
  };

  // The app's next screen can arrive before or after a send is confirmed.
  const finishComposerSend = (root, state, form, sentEdit) => {
    if (!sentEdit) {
      if (state.composerEditID) state.composerDraftAside = null;
      else setComposerText(root, state, form, '', []);
    } else if (state.composerEditID === sentEdit) {
      state.composerEditEnded = sentEdit;
      restoreComposerDraft(root, state, form);
    }
  };

  const toggleComposerActionMenu = (root, state, form, act) => {
    const existing = root?.querySelector?.('[data-gfw-composer-menu]');
    if (existing) {
      const same = existing.getAttribute('data-gfw-composer-menu') === act.id;
      existing.remove();
      if (same) return;
    }
    const menu = document.createElement('div');
    setElementClass(menu, 'gfw-composer-trigger-popover gfw-composer-menu');
    menu.setAttribute('data-gfw-composer-menu', act.id);
    menu.setAttribute('role', 'menu');
    for (const item of act.menu || []) {
      const btn = document.createElement('button');
      btn.setAttribute('type', 'button');
      btn.setAttribute('role', 'menuitem');
      setElementClass(btn, 'gfw-composer-trigger-item');
      btn.setAttribute('data-gfw-composer-menu-item', item.id || '');
      btn.disabled = Boolean(item.disabled);
      const svg = createComposerIconSVG(item.icon);
      if (svg) btn.append(svg);
      const lbl = document.createElement('span');
      setElementClass(lbl, 'gfw-composer-trigger-label');
      lbl.textContent = item.label || '';
      btn.append(lbl);
      btn.addEventListener('click', (e) => {
        e.preventDefault();
        closeComposerActionMenu(root);
        if (item.disabled || state.busy) return;
        if (item.activateTrigger) {
          activateComposerTrigger(root, state, item.activateTrigger);
        } else if (item.action) {
          void dispatchComposerTriggerAction(root, state, item.action, item.values || {}, btn);
        }
      });
      menu.append(btn);
    }
    form.insertBefore(menu, form.firstChild);
  };

  const selectComposerTriggerItem = (root, state, form, input, item, match) => {
    if (!item || !match || !input || state?.config?.composer?.disabled) return;
    clearTimeout(state.composerQueryTimer);
    state.composerQueryTimer = null;
    state.composerDismissedTriggerKey = '';
    state.composerLastQueryKey = '';
    closeComposerTriggerPopover(root, state, false);
    closeComposerTriggerSheet(root, state, false);

    const raw = typeof input.value === 'string' ? input.value : '';
    const start = Math.max(0, Math.min(match.start, raw.length));
    const end = Math.max(start, Math.min(match.end, raw.length));
    const nextIsWs = end < raw.length && isComposerWS(raw[end]);
    const insertText = typeof item.insertText === 'string' ? item.insertText : '';
    const tokenLabel = typeof item.tokenLabel === 'string' ? item.tokenLabel : '';

    let inserted = '';
    let newToken = null;
    if (insertText) {
      if (tokenLabel) {
        const endsWithSpace = insertText.endsWith(' ');
        const wire = endsWithSpace ? insertText.slice(0, -1) : insertText;
        const trailingSpace = (endsWithSpace || (!insertText.endsWith('\n') && !nextIsWs)) ? ' ' : '';
        inserted = tokenLabel + trailingSpace;
        newToken = { label: tokenLabel, wire, tint: item.tint || '', start, end: start + tokenLabel.length };
      } else {
        inserted = insertText;
      }
    }
    const nextVal = raw.slice(0, start) + inserted + raw.slice(end);
    const delta = inserted.length - (end - start);
    const prevTokens = Array.isArray(state.composerTokens) ? state.composerTokens : [];
    const shifted = prevTokens
      .filter(t => t.end <= start || t.start >= end)
      .map(t => t.start >= end ? { ...t, start: t.start + delta, end: t.end + delta } : t);
    if (newToken) shifted.push(newToken);
    state.composerTokens = shifted;
    input.value = nextVal;
    state.composerPrevValue = nextVal;
    const nextCursor = start + inserted.length;
    try { input.setSelectionRange?.(nextCursor, nextCursor); } catch {}
    input.focus?.({ preventScroll: true });
    renderComposerTokenPills(root, state, form, input);
    resizeComposerInput(root, state, input);
    syncComposerSend(root, state);

    if (item.action) {
      const payload = { ...(item.values && typeof item.values === 'object' ? item.values : {}), trigger: match.prefix, itemId: item.id || '' };
      void dispatchComposerTriggerAction(root, state, item.action, payload, input);
    }
  };

  const evaluateComposerTriggers = (root, state, input, allowSideEffects) => {
    const form = root?.querySelector?.('[data-gfw-composer]');
    const composer = state?.config?.composer;
    if (!form || !input || !composer || composer.disabled) {
      closeComposerTriggerPopover(root, state, false);
      return;
    }
    const text = typeof input.value === 'string' ? input.value : '';
    const cursor = typeof input.selectionStart === 'number' ? input.selectionStart : text.length;
    const match = detectComposerTrigger(composer, text, cursor, state.composerTokens);
    if (!match) {
      state.composerDismissedTriggerKey = '';
      state.composerLastActionTriggerKey = '';
      state.composerLastQueryKey = '';
      clearTimeout(state.composerQueryTimer);
      state.composerQueryTimer = null;
      closeComposerTriggerPopover(root, state, false);
      return;
    }
    const spanKey = match.prefix + '@' + match.start;
    if (state.composerDismissedTriggerKey === spanKey) {
      closeComposerTriggerPopover(root, state, false);
      return;
    }
    const presentation = match.trigger.presentation || 'popover';
    if (presentation === 'action') {
      closeComposerTriggerPopover(root, state, false);
      if (!allowSideEffects || state.busy || state.composerLastActionTriggerKey === spanKey || !match.trigger.action) return;
      state.composerLastActionTriggerKey = spanKey;
      const nextVal = text.slice(0, match.start) + text.slice(match.end);
      const delta = -(match.end - match.start);
      state.composerTokens = (state.composerTokens || [])
        .filter(t => t.end <= match.start || t.start >= match.end)
        .map(t => t.start >= match.end ? { ...t, start: t.start + delta, end: t.end + delta } : t);
      input.value = nextVal;
      state.composerPrevValue = nextVal;
      try { input.setSelectionRange?.(match.start, match.start); } catch {}
      renderComposerTokenPills(root, state, form, input);
      syncComposerSend(root, state);
      void dispatchComposerTriggerAction(root, state, match.trigger.action, { trigger: match.prefix }, input);
      return;
    }
    if (presentation === 'sheet') {
      closeComposerTriggerPopover(root, state, false);
      if (allowSideEffects) {
        openComposerTriggerSheet(root, state, form, input, match);
        scheduleComposerTriggerQuery(root, state, match.trigger, match.query, input);
      }
      return;
    }
    const filtered = filterComposerTriggerItems(match.trigger, match.query);
    renderComposerTriggerPopover(root, state, form, input, match, filtered);
    if (allowSideEffects) {
      scheduleComposerTriggerQuery(root, state, match.trigger, match.query, input);
    }
  };

  const syncComposerSend = (root, state) => {
    const form = root?.querySelector?.('[data-gfw-composer]');
    if (!form) return;
    const input = form.querySelector('[data-gfw-composer-input]');
    const button = form.querySelector('[data-gfw-composer-send]');
    const defaultSubmit = form.querySelector('[data-gfw-composer-default-submit]');
    const headerEl = form.querySelector('[data-gfw-composer-header]');
    const composer = state?.config?.composer;
    const disabled = !composer || Boolean(composer.disabled);
    if (input) input.disabled = disabled || Boolean(state?.busy);
    if (headerEl) {
      if (disabled) headerEl.setAttribute('data-gfw-disabled', 'true');
      else headerEl.removeAttribute('data-gfw-disabled');
    }
    const serialized = serializeComposerValue(state, input && typeof input.value === 'string' ? input.value : '');
    const hasText = serialized.trim().length > 0;
    const sendDisabled = disabled || Boolean(state?.busy) || !hasText && !composer.allowEmpty;
    if (button) button.disabled = sendDisabled;
    if (defaultSubmit) defaultSubmit.disabled = sendDisabled;
    const actionsById = new Map();
    for (const item of [...(composer?.leadingActions || []), ...(composer?.trailingActions || [])]) {
      if (item && item.id) actionsById.set(item.id, item);
    }
    for (const btn of form.querySelectorAll?.('[data-gfw-composer-action-btn]') || []) {
      const id = btn.dataset?.gfwComposerActionBtn || btn.getAttribute?.('data-gfw-composer-action-btn') || '';
      const model = actionsById.get(id);
      btn.disabled = disabled || Boolean(state?.busy) || !model || Boolean(model.disabled);
    }
  };

  const reconcileComposerChrome = (root, form, state, composer, sendLabel) => {
    let input = form.querySelector('[data-gfw-composer-input]');
    const button = form.querySelector('[data-gfw-composer-send]');
    if (!input) return;

    const wantMultiline = Boolean(composer.multiline);
    const wasNearBottom = isComposerNearBottom(root, 64);
    const wasFocused = document.activeElement === input;
    const selStart = typeof input.selectionStart === 'number' ? input.selectionStart : null;
    const selEnd = typeof input.selectionEnd === 'number' ? input.selectionEnd : null;
    const selDir = input.selectionDirection;
    const restoreFocus = (target) => {
      if (!wasFocused || !target) return;
      target.focus?.({ preventScroll: true });
      if (selStart !== null && selEnd !== null) {
        try { target.setSelectionRange?.(selStart, selEnd, selDir); } catch {}
      }
    };

    if (wantMultiline !== (input.tagName === 'TEXTAREA')) {
      const replacement = document.createElement(wantMultiline ? 'textarea' : 'input');
      if (wantMultiline) {
        setElementClass(replacement, 'gfw-composer-input gfw-composer-textarea');
        replacement.setAttribute('rows', '1');
      } else {
        replacement.setAttribute('type', 'text');
        setElementClass(replacement, 'gfw-composer-input');
      }
      replacement.setAttribute('autocomplete', 'off');
      replacement.setAttribute('data-gfw-composer-input', '');
      replacement.value = typeof input.value === 'string' ? input.value : '';
      input.replaceWith(replacement);
      input = replacement;
      restoreFocus(input);
    }

    const leading = Array.isArray(composer.leadingActions) ? composer.leadingActions.filter(item => item && item.id) : [];
    const trailing = Array.isArray(composer.trailingActions) ? composer.trailingActions.filter(item => item && item.id) : [];
    const hasHeader = Boolean(composer.header);
    const usesCard = wantMultiline || hasHeader || leading.length > 0 || trailing.length > 0;
    const route = state.config.route || '';
    const action = composer.action || '';
    const composerDisabled = Boolean(composer.disabled);
    const busy = Boolean(state?.busy);
    const existingById = new Map();
    for (const btn of form.querySelectorAll?.('[data-gfw-composer-action-btn]') || []) {
      const id = btn.dataset?.gfwComposerActionBtn || btn.getAttribute?.('data-gfw-composer-action-btn') || '';
      if (id && !existingById.has(id)) existingById.set(id, btn);
      else btn.remove();
    }
    const takeActionButton = (act) => {
      let btn = existingById.get(act.id);
      if (btn) existingById.delete(act.id);
      else btn = document.createElement('button');
      updateComposerActionButton(btn, route, act, composerDisabled, busy);
      return btn;
    };

    let card = form.querySelector('.gfw-composer-card') ||
      (input.parentElement && input.parentElement !== form ? input.parentElement : null);

    if (usesCard) {
      setElementClass(form, 'gfw-composer gfw-composer--card');
      const hadCard = Boolean(card);
      if (!card) {
        card = document.createElement('div');
        setElementClass(card, 'gfw-composer-card');
        form.insertBefore(card, input);
        card.append(input);
      }

      // Reconcile the header separately from the live composer input.
      let headerEl = card.querySelector('[data-gfw-composer-header]');
      if (hasHeader) {
        if (!headerEl) {
          headerEl = document.createElement('div');
          setElementClass(headerEl, 'gfw-composer-header');
          headerEl.setAttribute('data-gfw-composer-header', '');
          card.insertBefore(headerEl, card.children[0] || input);
        } else if (headerEl.parentElement !== card || card.children[0] !== headerEl) {
          card.insertBefore(headerEl, card.children[0] || input);
        }
        if (composerDisabled) headerEl.setAttribute('data-gfw-disabled', 'true');
        else headerEl.removeAttribute('data-gfw-disabled');
        renderComposerHeader(root, state, headerEl, wasNearBottom);
      } else {
        removeComposerHeader(root, state, headerEl);
      }

      let rail = card.querySelector('[data-gfw-composer-rail], .gfw-composer-rail') ||
        card.querySelector('[data-gfw-composer-trailing]')?.parentElement ||
        card.querySelector('[data-gfw-composer-leading]')?.parentElement || null;
      if (rail === card) rail = null;
      if (!rail) {
        rail = document.createElement('div');
        setElementClass(rail, 'gfw-composer-rail');
        rail.setAttribute('data-gfw-composer-rail', '');
        card.append(rail);
      } else {
        rail.setAttribute('data-gfw-composer-rail', '');
      }

      const existingDefault = form.querySelector('[data-gfw-composer-default-submit]');
      if (!wantMultiline) {
        const defaultSubmit = existingDefault || document.createElement('button');
        defaultSubmit.setAttribute('type', 'submit');
        setElementClass(defaultSubmit, 'gfw-composer-default-submit');
        defaultSubmit.setAttribute('value', action);
        defaultSubmit.value = action;
        defaultSubmit.setAttribute('tabindex', '-1');
        defaultSubmit.setAttribute('aria-hidden', 'true');
        defaultSubmit.setAttribute('data-gfw-composer-default-submit', '');
        const cardChildren = Array.from(card.children);
        const railIndex = cardChildren.indexOf(rail);
        if (defaultSubmit.parentElement !== card || cardChildren.indexOf(defaultSubmit) !== railIndex - 1) {
          card.insertBefore(defaultSubmit, rail);
        }
      } else if (existingDefault) {
        existingDefault.remove();
      }

      let leadingEl = rail.querySelector('[data-gfw-composer-leading]');
      if (leading.length > 0) {
        if (!leadingEl) {
          leadingEl = document.createElement('div');
          setElementClass(leadingEl, 'gfw-composer-leading');
          leadingEl.setAttribute('data-gfw-composer-leading', '');
          rail.insertBefore(leadingEl, rail.children[0] || null);
        }
        leadingEl.replaceChildren(...leading.map(takeActionButton));
      } else if (leadingEl) {
        leadingEl.remove();
      }

      let trailingEl = rail.querySelector('[data-gfw-composer-trailing]');
      if (!trailingEl) {
        trailingEl = document.createElement('div');
        setElementClass(trailingEl, 'gfw-composer-trailing');
        trailingEl.setAttribute('data-gfw-composer-trailing', '');
        rail.append(trailingEl);
      }
      const trailingNodes = trailing.map(takeActionButton);
      if (button) {
        setElementClass(button, 'gfw-composer-send gfw-composer-send--circle');
        if (!button.querySelector?.('svg')) {
          button.replaceChildren(createComposerSendArrowSVG());
        }
        trailingNodes.push(button);
      }
      trailingEl.replaceChildren(...trailingNodes);

      for (const stale of existingById.values()) stale.remove();
      if (!hadCard) restoreFocus(input);
      return;
    }

    setElementClass(form, 'gfw-composer');
    removeComposerHeader(root, state, form.querySelector('[data-gfw-composer-header]'));
    form.querySelector('[data-gfw-composer-default-submit]')?.remove();
    for (const stale of existingById.values()) stale.remove();
    if (button) {
      setElementClass(button, 'gfw-composer-send');
      button.textContent = sendLabel;
    }
    if (card) {
      form.insertBefore(input, card);
      if (button) form.insertBefore(button, card);
      card.remove();
      restoreFocus(input);
    }
  };

  const showText = (root, text) => {
    if (typeof text !== 'string') return;
    const container = root?.querySelector?.('[data-gfw-text]');
    if (container) container.textContent = text;
  };

  const showComposer = (root, state, composer) => {
    const form = root?.querySelector?.('[data-gfw-composer]');
    if (!composer) {
      delete state.config.composer;
      closeComposerTriggerPopover(root, state, false);
      closeComposerTriggerSheet(root, state, false);
      if (form) {
        form.hidden = true;
        removeComposerHeader(root, state, form.querySelector('[data-gfw-composer-header]'));
        syncComposerSend(root, state);
      }
      return;
    }
    state.config.composer = composer;
    if (!form) return;
    form.hidden = false;
    const valueKey = composer.valueKey || 'body';
    const sendLabel = (composer.sendLabel || '').trim() || 'Send';
    const action = composer.action || '';
    form.dataset.gfwComposerAction = action;
    form.dataset.gfwComposerKey = valueKey;
    const nextAction = composerActionEndpoint(state.config.route || '', action);
    if (form.getAttribute?.('action') !== nextAction) {
      form.setAttribute?.('action', nextAction);
    }
    if (composer.autoScroll) form.dataset.gfwComposerAutoscroll = 'true';
    else delete form.dataset.gfwComposerAutoscroll;
    if (composer.multiline) form.dataset.gfwComposerMultiline = 'true';
    else delete form.dataset.gfwComposerMultiline;
    if (Array.isArray(composer.triggers) && composer.triggers.length) form.dataset.gfwComposerTriggers = 'true';
    else delete form.dataset.gfwComposerTriggers;
    reconcileComposerChrome(root, form, state, composer, sendLabel);
    syncComposerEdit(root, state, form, composer.edit);
    const input = form.querySelector('[data-gfw-composer-input]');
    if (input) {
      input.name = valueKey;
      // maxlength counts UTF-16 code units, which never undercounts Go's
      // code-point limit, so a fitted value is always accepted.
      input.maxLength = composer.maxLength > 0 ? composer.maxLength : 2000;
      input.placeholder = composer.placeholder || '';
      input.setAttribute('aria-label', composer.placeholder || 'Message');
      resizeComposerInput(root, state, input);
      if (composer.disabled) {
        closeComposerTriggerPopover(root, state, false);
        closeComposerTriggerSheet(root, state, false);
      } else {
        evaluateComposerTriggers(root, state, input, false);
        refreshComposerTriggerSheet(root, state);
      }
    }
    const button = form.querySelector('[data-gfw-composer-send]');
    if (button) {
      button.value = action;
      button.setAttribute('value', action);
      button.setAttribute('aria-label', sendLabel);
      button.setAttribute('title', sendLabel);
    }
    syncComposerSend(root, state);
  };

  const refreshScreenInPlace = async (root, state, stillCurrent) => {
    if (!stillCurrent()) return;
    const reply = await command(root, state, 'render-screen');
    const kind = screenContentKind(reply.screen);
    if (!stillCurrent() || reply.error || !kind) return;
    // Structural changes need a new page and its matching runtime instance.
    if (kind !== state.contentKind || screenShell(reply.screen) !== state.screenShell) {
      navigate(root, state, state.config.route, { replace: true, force: true });
      return;
    }
    const autoScroll = shouldAutoScrollComposer(root, state, reply.screen.composer);
    const readingPlace = autoScroll ? null : captureReadingPlace(root, state);
    showText(root, reply.screen.text);
    showProgress(root, state, reply.screen.progress);
    showRichText(root, state, reply.screen.richText);
    showImages(root, state, reply.screen.images || []);
    showAttachments(root, state, reply.screen.attachments || []);
    showComponents(root, state, reply.screen.components || []);
    showComposer(root, state, reply.screen.composer);
    settleReadingPlace(root, state, readingPlace, autoScroll);
    root.dataset.gfwConfig = JSON.stringify(state.config);
    state.source = root.dataset.gfwConfig;
  };

  const refreshContentAfterResponse = async state => {
    const { root, instance, revision, responseGeneration, navigationEpoch } = state;
    const stillCurrent = () => current(state) && root.isConnected && !state.busy && !state.leaving &&
      !state.queryPending && !state.uncertain && !historyBarrier?.pending &&
      state.instance === instance && state.revision === revision && state.responseGeneration === responseGeneration &&
      state.navigationEpoch === navigationEpoch;
    if (state.hasEditor && stillCurrent()) {
      const refreshed = await command(root, state, 'render-media');
      if (stillCurrent() && !refreshed.error && refreshed.screen) {
        showProgress(root, state, refreshed.screen.progress);
        showImages(root, state, refreshed.screen.images || []);
        showAttachments(root, state, refreshed.screen.attachments || []);
      }
    } else if (!state.hasEditor) {
      await refreshScreenInPlace(root, state, stillCurrent);
    }
  };

  const showAttachments = (root, state, attachments) => {
    const section = Array.from(root.querySelectorAll('[data-gfw-attachments]')).find(item => !item.closest('[data-gfw-component]'));
    if (!section || !Array.isArray(attachments)) return;
    // An unrelated editor action should leave current audio playback alone.
    if (state.attachmentSection === section && JSON.stringify(state.attachments) === JSON.stringify(attachments)) return;
    services?.releasePlayback(section);
    const heading = document.createElement('h2');
    heading.textContent = 'Attachments';
    const list = document.createElement('ul');
    for (const file of attachments) {
      const destination = file && local(state.config, file.destination);
      if (!destination || typeof file.name !== 'string' || typeof file.mediaType !== 'string' || !Number.isInteger(file.size) || file.size < 0) continue;
      const row = document.createElement('li');
      const link = document.createElement('a');
      link.href = destination;
      link.dataset.gfwAttachment = file.id;
      const name = document.createElement('strong');
      name.textContent = file.name;
      const detail = document.createElement('span');
      detail.textContent = typeof file.detail === 'string' ? file.detail : `File · ${file.size} B`;
      const icon = components.fileIcon(document, file.icon);
      const copy = document.createElement('div');
      copy.className = 'gfw-file-copy';
      copy.append(name, detail);
      link.append(icon, copy);
      row.append(link);
      services?.attachPlayback(row, file);
      list.append(row);
    }
    section.replaceChildren(heading, list);
    section.hidden = list.children.length === 0;
    state.attachmentSection = section;
    state.attachments = attachments;
  };

  const showImages = (root, state, images) => {
    const gallery = Array.from(root.querySelectorAll('[data-gfw-images]')).find(item => !item.closest('[data-gfw-component]'));
    if (!gallery || !Array.isArray(images)) return;
    const children = [];
    const heading = document.createElement('h2');
    heading.textContent = 'Photos';
    children.push(heading);
    for (const preview of images) {
      if (!preview || typeof preview.data !== 'string' || preview.data.length > 175000 || !/^[A-Za-z0-9+/]+={0,2}$/.test(preview.data) ||
          !Number.isInteger(preview.width) || !Number.isInteger(preview.height) || preview.width < 1 || preview.height < 1 || preview.width > 1024 || preview.height > 1024) continue;
      const destination = preview.destination && local(state.config, preview.destination);
      const item = document.createElement(destination ? 'a' : 'figure');
      item.dataset.gfwImage = preview.id;
      if (destination) {
        item.href = destination;
        item.setAttribute('aria-label', 'Open photo: ' + preview.alt);
      }
      const image = document.createElement('img');
      image.alt = preview.alt;
      image.width = preview.width;
      image.height = preview.height;
      image.decoding = 'async';
      image.loading = 'lazy';
      image.src = 'data:image/jpeg;base64,' + preview.data;
      item.append(image);
      children.push(item);
    }
    gallery.replaceChildren(...children);
    gallery.hidden = children.length === 1;
  };

  const acknowledge = (root, state, requestId, name, identifier, outcome, message = '') => {
    if (!identifier || observedEffects.has(identifier)) return;
    observedEffects.add(identifier);
    const capability = { share: 'share/v1', haptic: 'haptics/v1', navigation: 'navigation/v1', announcement: 'announcement/v1' }[name];
    const receipt = { id: identifier, capability, status: outcome, message };
    state.receipts.push(receipt);
    root.dataset.gfwEffects = JSON.stringify(state.receipts);
    void command(root, state, 'ack', { requestId, receipt }).catch(() => {});
  };

  let pendingViewScrolls = null;
  let pendingViewFaded = null;
  let pendingViewMounted = null;

  document.addEventListener('animationend', (event) => {
    const el = event.target;
    if (el?.classList?.contains?.('gfw-anim-fade-out')) {
      el.dataset.gfwFadeDone = '1';
    }
  });

  const captureViewScrolls = (root, route) => {
    if (!root || !route || typeof root.querySelectorAll !== 'function') return;
    const nodes = Array.from(root.querySelectorAll('[data-gfw-scroll-id], .gfw-v-scroll'));
    if (nodes.length) {
      const entries = nodes.map((el, index) => ({
        id: el.getAttribute?.('data-gfw-scroll-id') || el.dataset?.gfwVid || '',
        index,
        left: el.scrollLeft || 0,
        top: el.scrollTop || 0,
      }));
      pendingViewScrolls = { route, entries };
    }
    const fades = Array.from(root.querySelectorAll('.gfw-anim-fade-out'));
    if (fades.length) {
      const keys = new Set();
      fades.forEach((el, index) => {
        const done = el.dataset?.gfwFadeDone === '1' ||
          el.style?.opacity === '0' ||
          (typeof window.getComputedStyle === 'function' && parseFloat(window.getComputedStyle(el).opacity) <= 0.01);
        if (done) {
          keys.add(el.dataset?.gfwVid || ('__idx:' + index));
        }
      });
      pendingViewFaded = keys.size ? { route, keys } : null;
    } else {
      pendingViewFaded = null;
    }
    const mounted = Array.from(root.querySelectorAll('.gfw-anim-spring, .gfw-anim-ease-out'));
    if (mounted.length) {
      const keys = new Set();
      mounted.forEach((el) => {
        if (el.dataset?.gfwVid) keys.add(el.dataset.gfwVid);
      });
      pendingViewMounted = keys.size ? { route, keys } : null;
    } else {
      pendingViewMounted = null;
    }
  };

  const restoreViewScrolls = (root, state) => {
    const pending = pendingViewScrolls;
    if (pending) {
      if (pending.route === state.config.route) {
        const nodes = Array.from(root.querySelectorAll('[data-gfw-scroll-id], .gfw-v-scroll'));
        for (const saved of pending.entries) {
          let target = null;
          if (saved.id) {
            target = nodes.find(el => (el.getAttribute?.('data-gfw-scroll-id') || el.dataset?.gfwVid || '') === saved.id) || null;
          }
          if (!target && saved.index >= 0 && saved.index < nodes.length) {
            target = nodes[saved.index];
          }
          if (target) {
            target.scrollLeft = saved.left;
            target.scrollTop = saved.top;
          }
        }
      }
      pendingViewScrolls = null;
    }
    const faded = pendingViewFaded;
    if (faded) {
      if (faded.route === state.config.route && typeof root.querySelectorAll === 'function') {
        const fades = Array.from(root.querySelectorAll('.gfw-anim-fade-out'));
        fades.forEach((el, index) => {
          const key = el.dataset?.gfwVid || ('__idx:' + index);
          if (faded.keys.has(key)) {
            el.dataset.gfwFadeDone = '1';
            if (el.style) {
              el.style.animation = 'none';
              el.style.opacity = '0';
            }
          }
        });
      }
      pendingViewFaded = null;
    }
    const mounted = pendingViewMounted;
    if (mounted) {
      if (mounted.route === state.config.route && typeof root.querySelectorAll === 'function') {
        const nodes = Array.from(root.querySelectorAll('.gfw-anim-spring, .gfw-anim-ease-out'));
        nodes.forEach((el) => {
          if (el.dataset?.gfwVid && mounted.keys.has(el.dataset.gfwVid)) {
            if (el.style) el.style.animation = 'none';
          }
        });
      }
      pendingViewMounted = null;
    }
  };

  const viewFocusSelector = '[data-gfw-view-action], [data-gfw-hold-action], [data-gfw-view-switch], [data-gfw-view-dest], [data-gfw-a11y-key], ' +
    '[data-gfw-view-input], [data-gfw-view-slider], [data-gfw-view-select], [data-gfw-pick-value]';
  const viewFocusAction = (el) => el?.dataset?.gfwViewAction || el?.dataset?.gfwHoldAction || el?.dataset?.gfwViewSwitch || el?.dataset?.gfwViewDest ||
    el?.dataset?.gfwViewInput || el?.dataset?.gfwViewSlider || el?.dataset?.gfwViewSelect || el?.dataset?.gfwPickValue || '';

  const captureViewFocus = (root, route, opener) => {
    if (!root || !opener || !route) return null;
    const active = document.activeElement;
    if (active !== opener && !(typeof opener.contains === 'function' && active && opener.contains(active))) return null;
    const all = Array.from(root.querySelectorAll(viewFocusSelector));
    const index = all.indexOf(opener);
    // Actions-bar buttons are found again by their key under the same host.
    const a11yKey = opener.dataset?.gfwA11yKey || '';
    const vid = opener.dataset?.gfwVid || opener.dataset?.gfwA11yFor || '';
    const action = viewFocusAction(opener);
    if (!vid && index < 0 && !action && !a11yKey) return null;
    return { route, vid, action, index, a11yKey };
  };

  const restoreViewFocus = (root, state, committed) => {
    const pending = pendingViewFocus;
    if (!pending) return false;
    if (pending.route !== state.config.route) {
      pendingViewFocus = null;
      return false;
    }
    const candidates = Array.from(root.querySelectorAll(viewFocusSelector)).filter(el => !el.disabled && !el.hasAttribute?.('disabled'));
    let target = null;
    if (pending.a11yKey) {
      target = candidates.find(el => el.dataset?.gfwA11yKey === pending.a11yKey && (el.dataset?.gfwA11yFor || '') === pending.vid) || null;
    } else if (pending.vid) {
      target = candidates.find(el => el.dataset?.gfwVid === pending.vid) || null;
    }
    if (!target && pending.index >= 0 && pending.index < candidates.length) {
      const byIndex = candidates[pending.index];
      if (!pending.action || viewFocusAction(byIndex) === pending.action) target = byIndex;
    }
    if (!target && pending.action) {
      target = candidates.find(el => viewFocusAction(el) === pending.action) || null;
    }
    if (committed) pendingViewFocus = null;
    if (!target) return false;
    target.focus?.({ preventScroll: true });
    Promise.resolve().then(() => {
      if (target.isConnected && document.activeElement !== target) {
        const cur = document.activeElement;
        if (!cur || cur === document.body || cur.tagName === 'MAIN') {
          target.focus?.({ preventScroll: true });
        }
      }
    });
    return true;
  };

  const restoreReorderFocus = (root, state) => {
    const pending = state.focusAfterReorder || (pendingReorderFocus?.route === state.config.route ? pendingReorderFocus : null);
    if (!pending) return false;
    state.focusAfterReorder = null;
    pendingReorderFocus = null;
    const row = Array.from(root.querySelectorAll('[data-gfw-row]')).find(item => item.dataset.gfwRow === pending.rowId);
    if (!row) return false;
    const buttons = Array.from(row.querySelectorAll('[data-gfw-reorder]'));
    const preferred = buttons.find(button => button.dataset.gfwReorder === pending.direction && !button.disabled);
    const fallback = buttons.find(button => !button.disabled);
    const target = preferred || fallback || row.querySelector('a') || root;
    target?.focus?.({ preventScroll: true });
    return true;
  };

  const syncReorderControls = state => {
    if (!current(state) || !state.config.list?.reorderAction) return;
    const blocked = state.busy || !!state.queryPending || state.uncertain || modalOpen();
    for (const button of state.root.querySelectorAll('[data-gfw-reorder]')) {
      const rowId = button.dataset.gfwRowId;
      const offset = button.dataset.gfwReorder === 'up' ? -1 : 1;
      const neighbor = components.moveNeighbor(state.config.list, rowId, offset);
      button.disabled = blocked || !neighbor;
    }
  };

  const syncTableControls = state => {
    if (!current(state) || !state.config.table) return;
    const table = state.config.table;
    const blocked = state.busy || !!state.queryPending || state.uncertain || modalOpen();
    state.tableSelected = components.reconcileTableSelection(table, state.tableSelected);
    tableState = { route: state.config.route, order: state.tableOrder, selected: state.tableSelected };
    if (table.selection?.key) {
      const encoded = JSON.stringify(state.tableSelected);
      let input = Array.from(state.form.querySelectorAll('[data-gfw-field]')).find(field => field.dataset.gfwField === table.selection.key);
      if (!input) {
        input = document.createElement('input');
        input.setAttribute('type', 'hidden');
        input.setAttribute('name', table.selection.key);
        input.setAttribute('data-gfw-field', table.selection.key);
        state.form.append(input);
      }
      input.value = encoded;
    }
    for (const button of state.root.querySelectorAll('[data-gfw-table-sort]')) button.disabled = blocked;
    const rowsById = new Map((table.rows || []).map(row => [row.id, row]));
    for (const radio of state.root.querySelectorAll('[data-gfw-table-select]')) {
      const row = rowsById.get(radio.dataset.gfwTableSelect);
      radio.checked = !row?.disabled && state.tableSelected.includes(radio.dataset.gfwTableSelect);
      radio.disabled = blocked || !!row?.disabled;
    }
    for (const tr of state.root.querySelectorAll('[data-gfw-table-row]')) {
      const row = rowsById.get(tr.dataset.gfwTableRow);
      if (row?.disabled) continue;
      tr.setAttribute('aria-selected', String(state.tableSelected.includes(tr.dataset.gfwTableRow)));
    }
  };

  const renderTable = (state, focusSortColumn = '') => {
    if (!current(state) || !state.config.table || !live?.table) return;
    const container = state.root.querySelector('[data-gfw-table-content]');
    if (!container) return;
    const rendered = live.table({ ...state.config, table: state.config.table }, state.tableOrder, state.tableSelected);
    container.replaceChildren(...Array.from(rendered.children));
    syncTableControls(state);
    if (focusSortColumn) {
      const sortButton = Array.from(state.root.querySelectorAll('[data-gfw-table-sort]')).find(button => button.dataset.gfwTableSort === focusSortColumn);
      if (sortButton && !sortButton.disabled) sortButton.focus?.({ preventScroll: true });
    }
  };

  const selectTableRow = (state, rowId) => {
    if (!current(state) || !state.config.table || state.busy || state.queryPending || state.uncertain || modalOpen()) return false;
    const row = (state.config.table.rows || []).find(item => item.id === rowId);
    if (!row || row.disabled) return false;
    state.tableSelected = [row.id];
    syncTableControls(state);
    return true;
  };

  const refreshTable = async (root, state) => {
    const { instance: originalInstance, responseGeneration, navigationEpoch } = state;
    const stillCurrent = () => current(state) && root.isConnected && !state.busy && !state.leaving &&
      !modalOpen() && !state.uncertain && !state.hasEditor && !historyBarrier?.pending &&
      state.instance === originalInstance && state.responseGeneration === responseGeneration && state.navigationEpoch === navigationEpoch;
    if (!stillCurrent()) return;
    const hello = await connect(root);
    if (!stillCurrent()) return;
    const reply = await request(root, { kind: 'open', connection: hello.connection, route: state.config.route, values: {} });
    const discard = () => {
      if (reply.instance) void request(root, { kind: 'close', connection: hello.connection, instance: reply.instance, values: {} }).catch(() => {});
    };
    if (!stillCurrent() || reply.error || !reply.instance || !reply.screen) {
      discard();
      return;
    }
    if (screenContentKind(reply.screen) !== 'table' || screenShell(reply.screen) !== state.screenShell) {
      discard();
      navigate(root, state, reply.screen.route || state.config.route, { replace: true, force: true });
      return;
    }
    const scroll = { x: window.scrollX || 0, y: window.scrollY || 0 };
    const autoScroll = shouldAutoScrollComposer(root, state, reply.screen.composer);
    const active = document.activeElement;
    const focusedSort = active?.getAttribute?.('data-gfw-table-sort') || '';
    const focusedRow = active?.closest?.('[data-gfw-table-row]')?.dataset.gfwTableRow || '';
    state.instance = reply.instance;
    root.dataset.gfwInstance = reply.instance;
    state.config.table = reply.screen.table;
    state.config.route = reply.screen.route || state.config.route;
    state.config.live = reply.screen.live;
    state.dataVersion = reply.screen.live?.version || reply.dataVersion || '';
    state.revision = reply.revision || 0;
    state.tableOrder = components.reconcileTableOrder(reply.screen.table, state.tableOrder);
    state.tableSelected = components.reconcileTableSelection(reply.screen.table, state.tableSelected);
    collectionValues(state, reply.screen);
    showProgress(root, state, reply.screen.progress);
    showRichText(root, state, reply.screen.richText);
    showImages(root, state, reply.screen.images || []);
    showAttachments(root, state, reply.screen.attachments || []);
    showComponents(root, state, reply.screen.components || []);
    showComposer(root, state, reply.screen.composer);
    root.dataset.gfwConfig = JSON.stringify(state.config);
    state.source = root.dataset.gfwConfig;
    renderTable(state, focusedSort);
    if (!focusedSort && focusedRow && !active?.isConnected) {
      const row = Array.from(root.querySelectorAll('[data-gfw-table-row]')).find(item => item.dataset.gfwTableRow === focusedRow && item.dataset.gfwDisabled !== 'true');
      (row?.querySelector(active?.hasAttribute?.('data-gfw-table-select') ? '[data-gfw-table-select]' : '[data-gfw-table-open]') || row || root).focus?.({ preventScroll: true });
    }
    if (autoScroll) scrollComposerToBottom(root);
    else window.scrollTo?.({ left: scroll.x, top: scroll.y, behavior: 'instant' });
    if (originalInstance) void request(root, { kind: 'close', connection: hello.connection, instance: originalInstance, values: {} }).catch(() => {});
  };

  const toggleGridTile = (state, rowId) => {
    if (!current(state) || !state.config.list?.selection || state.busy || state.queryPending || state.uncertain || modalOpen()) return false;
    const rows = components.listRows(state.config.list);
    const row = rows.find(item => item.id === rowId);
    if (!row || row.disabled) return false;
    const maximum = state.config.list.selection.maximum || 0;
    if (state.selected.includes(rowId)) {
      state.selected = state.selected.filter(item => item !== rowId);
    } else {
      if (maximum > 0 && state.selected.length >= maximum) return false;
      state.selected = [...state.selected, rowId];
    }
    syncSelection(state);
    return true;
  };

  const syncSelection = state => {
    if (!current(state)) return;
    syncReorderControls(state);
    syncTableControls(state);
    const selection = state.config.list?.selection;
    if (!selection) return;
    const allRows = components.listRows(state.config.list);
    state.selected = components.reconcile(state.selected, allRows, selection.maximum);
    const identity = components.collectionIdentity(state.config, location.href);
    collectionSelections.delete(identity.key);
    collectionSelections.set(identity.key, { query: identity.query, selected: state.selected });
    if (collectionSelections.size > 32) collectionSelections.delete(collectionSelections.keys().next().value);
    for (const checkbox of state.root.querySelectorAll('[data-gfw-select]')) {
      checkbox.checked = state.selected.includes(checkbox.dataset.gfwSelect);
      const row = allRows.find(item => item.id === checkbox.dataset.gfwSelect);
      checkbox.disabled = state.busy || !!state.queryPending || state.uncertain || modalOpen() || !!row?.disabled || (!checkbox.checked && selection.maximum > 0 && state.selected.length >= selection.maximum);
    }
    for (const tile of state.root.querySelectorAll('[data-gfw-grid-tile]')) {
      const row = allRows.find(item => item.id === tile.dataset.gfwGridTile);
      tile.setAttribute('aria-selected', String(!row?.disabled && state.selected.includes(tile.dataset.gfwGridTile)));
    }
    const count = state.root.querySelector('[data-gfw-selection-count]');
    if (count) count.textContent = state.selected.length ? `${state.selected.length} selected` : 'Choose items';
    if (state.selected.length) state.selecting = true;
    state.root.dataset.gfwSelecting = String(!!state.selecting);
    const toggle = state.root.querySelector('[data-gfw-selection-toggle]');
    if (toggle) {
      toggle.textContent = state.selecting ? 'Done' : 'Select';
      toggle.setAttribute('aria-pressed', String(!!state.selecting));
      toggle.disabled = state.busy || !!state.queryPending || state.uncertain || modalOpen();
    }
    for (const control of state.root.querySelectorAll('[data-gfw-select-loaded], [data-gfw-clear-selection]')) {
      control.hidden = !state.selecting;
      control.disabled = state.busy || !!state.queryPending || state.uncertain || modalOpen() || (control.hasAttribute('data-gfw-clear-selection') && !state.selected.length);
    }
  };

  const persistTabs = config => {
    if (!tabsMetadata) return;
    try {
      const clean = components.restoreMetadata(config, JSON.stringify(tabsMetadata), location.href);
      const raw = JSON.stringify(clean);
      if (raw.length <= 32768) localStorage.setItem(tabsScope, raw);
    } catch (_) {}
  };

  const saveTab = state => {
    if (!current(state) || !tabsMetadata || tabsScope !== components.metadataKey(state.config) || !state.tabID || !state.root.isConnected) return;
    const safe = local(state.config, state.config.route);
    if (!safe) return;
    const destination = new URL(safe, location.href);
    for (const field of state.form.querySelectorAll('[data-gfw-field]')) {
      if (field.type !== 'hidden' || components.isComboboxValueField(field)) destination.searchParams.delete(field.dataset.gfwField);
    }
    for (const key of ['action', 'row', '_csrf', state.config.list?.selection?.key].filter(Boolean)) destination.searchParams.delete(key);
    const active = document.activeElement;
    tabsMetadata.contexts[state.tabID] = { route: destination.pathname + destination.search,
      scroll: Math.max(0, window.scrollY || 0), focus: state.root.contains(active) ? active?.dataset?.gfwField || active?.dataset?.gfwFilter || active?.dataset?.gfwQuery || '' : '' };
    tabsMetadata.active = state.tabID;
    persistTabs(state.config);
  };

  const restoreTabContext = (state, context) => {
    const restore = () => {
      if (!state.root.isConnected || !current(state)) return;
      window.scrollTo?.({ top: context?.scroll || 0, behavior: 'instant' });
      if (context?.focus) {
        const field = Array.from(state.root.querySelectorAll('[data-gfw-field], [data-gfw-filter], [data-gfw-query]'))
          .find(item => (item.dataset.gfwField ?? item.dataset.gfwFilter ?? item.dataset.gfwQuery) === context.focus && !item.disabled && item.type !== 'hidden');
        field?.focus({ preventScroll: true });
      }
    };
    (window.requestAnimationFrame || (callback => setTimeout(callback, 0)))(restore);
  };

  const initializeTabs = state => {
    const { config } = state;
    if (!config.tabs?.length || config.tabs.length > 16) return;
    const scope = components.metadataKey(config);
    if (scope !== tabsScope) {
      tabsScope = scope;
      let raw;
      try { raw = localStorage.getItem(scope); } catch (_) {}
      tabsMetadata = components.restoreMetadata(config, raw, location.href);
    }
    state.tabID = config.tabs.find(tab => tab.id === config.activeTab)?.id ||
      config.tabs.find(tab => tab.route.split('?')[0] === config.route.split('?')[0])?.id || tabsMetadata.active || config.tabs[0].id;
    for (const anchor of state.root.querySelectorAll('[data-gfw-tab]')) {
      if (anchor.dataset.gfwTab === state.tabID) anchor.setAttribute('aria-current', 'page');
      else anchor.removeAttribute('aria-current');
    }
    if (pendingTab) {
      const context = pendingTab.route === config.route && pendingTab.id === state.tabID ? pendingTab.context : null;
      pendingTab = null;
      tabsMetadata.active = state.tabID;
      persistTabs(config);
      if (context) restoreTabContext(state, context);
    }
    if (!restoredTabs) {
      restoredTabs = true;
      const entry = tabsMetadata.contexts[tabsMetadata.active];
      const address = new URL(location.href);
      const atRoot = !address.search && (address.pathname === '/' || address.pathname === config.root.split('?')[0]);
      if (atRoot && entry && entry.route !== config.route) {
        const id = tabsMetadata.active;
        void state.ready.then(async () => {
          if (!state.root.isConnected || state.navigationEpoch || state.queryEpoch || state.revision || !(await leave(state.root, state))) return;
          pendingTab = { id, route: entry.route, context: entry };
          navigate(state.root, state, entry.route, { replace: true, force: true });
        }).catch(() => {});
      } else if (entry?.route === config.route) restoreTabContext(state, entry);
    }
  };

  const retire = (state, retainRendering = false) => {
    if (state.retired) return;
    state.retired = true;
    state.live?.close();
    if (!retainRendering) state.rendering?.dispose();
    components.remaskSecureFields(state.root, !retainRendering);
    clearTimeout(state.checkpointTimer);
    if (swipe?.state === state) resetSwipe();
    presentations.close(state.root, false);
    files?.close(state.root, false);
    services?.close(state.root, false);
    services?.releasePlayback(state.root);
    activeScreens.delete(state);
    if (state.instance) void command(state.root, state, 'close', { values: {} }).catch(() => {});
  };

  const scan = (committed = false) => {
    for (const root of document.querySelectorAll('[data-gfw-screen]')) {
      hydrateViewStyles(root);
      hydrateViewMotion(root);
      hydrateViewAccessibility(root);
      hydrateViewControls(root);
      const source = root.dataset.gfwConfig;
      const form = root.querySelector('[data-gfw-form]');
      const previous = initialized.get(root);
      if (previous && committed !== true && previous.source === source && previous.form === form) continue;
      let config;
      try { config = JSON.parse(source); } catch (_) { continue; }
      if (!form) continue;
      const retainRendering = previous && previous.form === form && previous.config.route === config.route;
      if (previous) retire(previous, retainRendering);
      delete root.dataset.gfwInstance;
      delete root.dataset.gfwEditor;
      const state = { config, source, form, root, baseline: values(form, true, true), initialStatus: root.querySelector('[data-gfw-status]').textContent,
        busy: false, revision: 0, receipts: [], checkpointTimer: null, composing: retainRendering ? previous.composing : new Set(),
        rendering: retainRendering ? previous.rendering : undefined,
        selected: components.reconcile(config.list?.selection?.selected, components.listRows(config.list), config.list?.selection?.maximum),
        tableOrder: config.table ? (tableState?.route === config.route ? components.reconcileTableOrder(config.table, tableState.order) : components.initialTableOrder(config.table)) : null,
        tableSelected: config.table ? (tableState?.route === config.route ? components.reconcileTableSelection(config.table, tableState.selected) : components.reconcileTableSelection(config.table, config.table.selection?.selected)) : [],
        actionRow: '', actionMove: null };
      if (config.table) tableState = { route: config.route, order: state.tableOrder, selected: state.tableSelected };
      else tableState = null;
      if (pendingReorderFocus && pendingReorderFocus.route !== config.route) pendingReorderFocus = null;
      if (pendingViewFocus && pendingViewFocus.route !== config.route) pendingViewFocus = null;
      const identity = components.collectionIdentity(config, location.href);
      const previousSelection = identity && collectionSelections.get(identity.key);
      if (identity && previousSelection?.query === identity.query) state.selected = previousSelection.selected;
      initialized.set(root, state);
      activeScreens.add(state);
      // Another screen ends the visit, so coming back can load the same page again.
      if (firedLoadEarlier.route !== config.route) firedLoadEarlier = { route: '', page: '' };
      const overflow = root.querySelector('[data-gfw-header-menu]');
      const headerActions = root.querySelector('.gfm-nav > .gfm-nav-actions:last-child');
      if (overflow && headerActions && overflow.parentElement !== headerActions) headerActions.append(overflow);
      root.dataset.gfwCapabilities = JSON.stringify(capabilities());
      for (const slider of form.querySelectorAll('input[type="range"][data-gfw-field]')) components.syncSlider(slider);
      components.remaskSecureFields(root, false);
      const composerForm = config.composer?.edit && root.querySelector('[data-gfw-composer]');
      if (composerForm) syncComposerEdit(root, state, composerForm, config.composer.edit, true);
      syncComposerSend(root, state);
      const readingPlace = pendingReadingPlace;
      pendingReadingPlace = null;
      // A refreshed screen keeps its place; a newly opened AutoScroll screen starts at the end.
      const followEnd = !!config.composer?.autoScroll && (!readingPlace || readingPlace.followEnd || readingPlace.route !== config.route.split('?')[0]);
      if (config.composer?.autoScroll) state.didInitialAutoScroll = true;
      if (dirty(state)) {
        remember(root, state);
      } else if (config.committed) {
        if (!removeDraft(state)) status(root, 'Saved, but the old local draft could not be removed.', true);
      } else if (storageKey(state) && form.dataset.gfwError !== 'true' && !state.composing.size) {
        try {
          const raw = sessionStorage.getItem(storageKey(state));
          const draft = raw ? JSON.parse(raw) : null;
          if (draft && draft.values && typeof draft.values === 'object') {
            for (const field of form.querySelectorAll('[data-gfw-field]')) {
              if ((field.type !== 'hidden' || components.isComboboxValueField(field)) && !components.isSecureField(field) && Object.hasOwn(draft.values, field.dataset.gfwField) && typeof draft.values[field.dataset.gfwField] === 'string') {
                components.setField(field, draft.values[field.dataset.gfwField]);
              }
            }
            if (dirty(state)) {
              formResult(state, false);
              status(root, config.draft.restored || 'Unsaved draft restored · save to keep it');
            } else {
              removeDraft(state);
            }
          }
        } catch (_) {
          status(root, 'Local draft recovery is unavailable. Save changes before leaving this screen.', true);
        }
      }
      if (pendingAnnouncement) {
        status(root, pendingAnnouncement);
        pendingAnnouncement = '';
      }
      state.ready = start(root, state).catch(error => {
        if (current(state)) status(root, error.message || 'This screen could not connect to its Go services.', true);
        throw error;
      });
      void state.ready.catch(() => {});
      if (config.table && root.querySelector('[data-gfw-table-content]')) renderTable(state);
      syncSelection(state);
      restoreReorderFocus(root, state);
      restoreViewScrolls(root, state);
      settleReadingPlace(root, state, readingPlace, followEnd);
      restoreViewFocus(root, state, committed === true);
      initializeTabs(state);
    }
    for (const state of activeScreens) {
      if (!state.root.isConnected) retire(state);
    }
  };

  window.addEventListener('gofastr:navigate', (event) => {
    if (pendingNavigation) {
      const pending = pendingNavigation;
      pendingNavigation = null;
      acknowledge(pending.root, pending.state, pending.requestId, 'navigation', pending.id, 'completed');
    }
    const root = document.querySelector('[data-gfw-screen]');
    let config;
    try { config = JSON.parse(root?.dataset.gfwConfig); } catch (_) { return; }
    if (!history.state?.gfwAnnotated) {
      const previous = local(config, event.detail?.prevPath);
      try { history.replaceState({ ...history.state, gfwAnnotated: true, gfwPrevious: previous }, ''); } catch (_) {}
    }
    scan(true);
  });

  const background = () => {
    for (const state of activeScreens) {
      components.remaskSecureFields(state.root, false);
      saveTab(state); state.live?.suspend();
      if (!state.hasEditor || !current(state) || !state.root.isConnected) continue;
      clearTimeout(state.checkpointTimer);
      remember(state.root, state);
      void checkpoint(state.root, state, true).catch(error => {
        if (current(state)) status(state.root, error.message || 'The latest draft has not been checkpointed.', true);
      });
    }
  };
  window.addEventListener('pagehide', () => { componentDocumentEpoch++; background(); });
  window.addEventListener('pageshow', () => { for (const state of activeScreens) state.live?.resume(); });
  document.addEventListener('visibilitychange', () => {
    if (document.hidden) background();
    else for (const state of activeScreens) state.live?.resume();
  });
  const activeScreen = () => Array.from(activeScreens).find(state => current(state) && state.root.isConnected);
  const historyBarrier = window.__gofastr_lifecycle?.createHistory({
    required: () => {
      const state = activeScreen();
      return !!state && (state.hasEditor || state.config.draft || state.form.querySelector('[data-gfw-field]:not([type="hidden"])') ||
        state.busy || state.uncertain || state.composing.size > 0 || modalOpen());
    },
    authorize: async () => {
      const state = activeScreen();
      if (!state || !(await leave(state.root, state))) return null;
      const revision = state.revision;
      return () => current(state) && state.root.isConnected && state.revision === revision && !state.busy &&
        !state.uncertain && !state.composing.size && !state.editor?.pending && !state.editor?.unknown && !modalOpen();
    },
    report: message => { const state = activeScreen(); if (state) status(state.root, message, true); },
  });
  let tabSaveTimer;
  window.addEventListener('scroll', () => {
    clearTimeout(tabSaveTimer);
    tabSaveTimer = setTimeout(() => { for (const state of activeScreens) saveTab(state); }, 120);
  }, { passive: true });
  // viewport/v1: report the window's size once a resize or rotation has
  // settled. The runtime keeps it for the connection; a screen with a view
  // reads its patch for the new size, and any other screen that is not an
  // editor is read again when a layout class (orientation, size class or
  // device class) changes.
  const viewportChanged = async (next, previous) => {
    if (!connection) return;
    let hello;
    try { hello = await connection; } catch (_) { return; }
    if (!hello.viewport) return;
    const screens = Array.from(activeScreens).filter(state => current(state) && state.root.isConnected);
    const root = screens[0]?.root || document.querySelector('[data-gfw-screen]');
    if (!root) return;
    let reply;
    try { reply = await request(root, { kind: 'viewport', connection: hello.connection, viewport: next }); } catch (_) { return; }
    if (reply.error) return;
    const reclassified = viewports.classKey(next) !== viewports.classKey(previous);
    for (const state of screens) {
      if (!current(state) || !state.root.isConnected || state.busy || state.uncertain || state.hasEditor ||
          state.composing.size || modalOpen() || historyBarrier?.pending) continue;
      const hasView = Boolean(state.viewModel && state.root.querySelector('[data-gfw-view]'));
      if (hasView && await refreshViewPatch(state.root, state)) continue;
      if ((hasView || reclassified) && current(state) && state.root.isConnected && !state.busy) {
        navigate(state.root, state, state.config.route, { replace: true, force: true });
      }
    }
  };
  const viewportWatch = viewports?.watch({ win: window, doc: document, onChange: (next, previous) => void viewportChanged(next, previous) });
  if (typeof window?.visualViewport?.addEventListener === 'function') {
    let lastVisualHeight = typeof window.visualViewport.height === 'number' ? window.visualViewport.height : 0;
    window.visualViewport.addEventListener('resize', () => {
      const nextHeight = typeof window.visualViewport.height === 'number' ? window.visualViewport.height : 0;
      const shrink = lastVisualHeight > 0 && nextHeight > 0 ? Math.max(0, lastVisualHeight - nextHeight) : 0;
      lastVisualHeight = nextHeight;
      if (shrink <= 0) return;
      for (const state of activeScreens) {
        if (!current(state) || !state.root.isConnected || !state.config.composer || state.config.composer.disabled) continue;
        const form = state.root.querySelector?.('[data-gfw-composer]');
        if (!form || form.hidden) continue;
        if (isComposerNearBottom(state.root, 64 + shrink)) {
          scrollComposerToBottom(state.root);
        }
      }
    });
  }

  window.__gofastr_webview = {
    async openRoute(destination) {
      const state = Array.from(activeScreens).find(item => item.root.isConnected);
      if (!state || historyBarrier?.pending || typeof runtime?.navigate !== 'function' || !local(state.config, destination)) return false;
      const epoch = state.navigationEpoch = (state.navigationEpoch || 0) + 1;
      if (!(await leave(state.root, state)) || !state.root.isConnected || epoch !== state.navigationEpoch) return false;
      navigate(state.root, state, destination, { force: true });
      return true;
    },
  };

  document.addEventListener('compositionstart', event => {
    const root = event.target.closest('[data-gfw-screen]');
    const state = root && initialized.get(root);
    if (state && event.target.matches('[data-gfw-field], [data-gfw-filter], [data-gfw-composer-input], [data-gfw-combobox-input]')) {
      state.composing.add(event.target);
      clearTimeout(state.checkpointTimer);
    }
  });

  document.addEventListener('compositionend', event => {
    const root = event.target.closest('[data-gfw-screen]');
    const state = root && initialized.get(root);
    if (!state) return;
    state.composing.delete(event.target);
    if (event.target.matches('[data-gfw-field]')) scheduleCheckpoint(root, state);
    if (event.target.matches('[data-gfw-filter]')) void updateQuery(root, state);
    if (event.target.matches('[data-gfw-composer-input]')) syncComposerSend(root, state);
    if (event.target.matches('[data-gfw-combobox-input]') && !event.target.disabled) {
      const box = event.target.closest('[data-gfw-combobox]');
      if (box) openCombobox(box, event.target.value);
    }
  });

  const scheduleCheckpoint = (root, state) => {
    clearTimeout(state.checkpointTimer);
    if (state.composing.size) return;
    state.checkpointTimer = setTimeout(() => void checkpoint(root, state).catch(error => {
      if (root.isConnected && current(state)) status(root, error.message || 'The latest draft has not been checkpointed.', true);
    }), 250);
  };

  const updateQuery = async (root, state, paging = false) => {
    if (state.busy || state.composing.size || modalOpen()) return;
    const epoch = state.queryEpoch = (state.queryEpoch || 0) + 1;
    const query = queryValues(state);
    if (paging && state.config.list?.paging) query[state.config.list.paging.key] = state.config.list.paging.next;
    const destination = components.queryRoute(state.config, query, location.href, !paging);
    state.queryPending = destination;
    if (!(await leave(root, state)) || !root.isConnected || epoch !== state.queryEpoch) {
      if (epoch === state.queryEpoch) { state.queryPending = ''; syncSelection(state); }
      return;
    }
    if (!paging) state.selected = [];
    syncSelection(state);
    if (state.live) {
      await state.live.refresh({ route: destination, replace: !paging });
      if (current(state) && epoch === state.queryEpoch) { state.queryPending = ''; syncSelection(state); }
      return;
    }
    navigate(root, state, destination, { replace: !paging, force: true });
  };

  document.addEventListener('invalid', event => {
    const disclosure = event.target.closest('[data-gfw-details], [data-gfw-filters]');
    if (disclosure) disclosure.open = true;
  }, true);

  const positionMenu = menu => {
    if (!menu.matches?.('[data-gfw-row-menu], [data-gfw-header-menu]') || !menu.open) return;
    for (const other of document.querySelectorAll('[data-gfw-row-menu], [data-gfw-header-menu]')) {
      if (other !== menu) other.open = false;
    }
    const controls = menu.querySelector('div');
    const anchor = menu.querySelector('summary');
    if (!controls || !anchor) return;
    const bounds = anchor.getBoundingClientRect();
    const root = menu.closest('[data-gfw-screen]');
    const tabs = root?.querySelector('[aria-label="App tabs"]');
    const top = Math.max(12, root?.querySelector('.gfm-nav')?.getBoundingClientRect().bottom ?? 12);
    const bottom = Math.min(window.innerHeight - 12, tabs?.getBoundingClientRect().top ?? window.innerHeight - 12);
    controls.style.position = 'fixed';
    controls.style.boxSizing = 'border-box';
    controls.style.minWidth = '0';
    controls.style.maxWidth = Math.max(0, window.innerWidth - 24) + 'px';
    controls.style.width = 'max-content';
    controls.style.width = Math.min(Math.max(160, controls.offsetWidth), Math.max(0, window.innerWidth - 24)) + 'px';
    controls.style.maxHeight = Math.max(44, bottom - top - 16) + 'px';
    controls.style.overflowY = 'auto';
    controls.style.insetInlineEnd = 'auto';
    controls.style.bottom = 'auto';
    controls.style.top = Math.max(top + 8, Math.min(bounds.bottom + 4, bottom - controls.offsetHeight - 8)) + 'px';
    controls.style.left = Math.max(12, Math.min(bounds.right - controls.offsetWidth, window.innerWidth - controls.offsetWidth - 12)) + 'px';
  };
  document.addEventListener('toggle', event => positionMenu(event.target), true);
  // Native details toggle events are queued. Position in the summary click
  // itself so the next pointer or keyboard activation sees the final bounds.
  document.addEventListener('click', event => {
    const summary = event.target.closest?.('summary');
    const menu = summary?.parentElement;
    if (event.defaultPrevented || !menu?.matches('[data-gfw-row-menu], [data-gfw-header-menu]')) return;
    event.preventDefault();
    menu.open = !menu.open;
    if (menu.open) positionMenu(menu);
  }, true);

  const setComboboxActive = (box, activeOption) => {
    const input = box?.querySelector?.('[data-gfw-combobox-input]');
    for (const option of box?.querySelectorAll?.('[data-gfw-combobox-option]') || []) {
      if (option === activeOption) option.dataset.gfwActive = 'true';
      else delete option.dataset.gfwActive;
    }
    if (input) {
      if (activeOption?.id) input.setAttribute('aria-activedescendant', activeOption.id);
      else input.removeAttribute('aria-activedescendant');
    }
  };
  const openCombobox = (box, query = '') => {
    const input = box?.querySelector?.('[data-gfw-combobox-input]');
    const listbox = box?.querySelector?.('[data-gfw-combobox-listbox]');
    if (!input || !listbox || input.disabled) return [];
    const visible = components.filterCombobox(box, query);
    listbox.hidden = false;
    listbox.removeAttribute?.('hidden');
    input.setAttribute('aria-expanded', 'true');
    const selected = visible.find(opt => opt.getAttribute('aria-selected') === 'true') || visible[0] || null;
    setComboboxActive(box, selected);
    return visible;
  };
  const closeCombobox = (box, restoreText = true) => {
    const input = box?.querySelector?.('[data-gfw-combobox-input]');
    const listbox = box?.querySelector?.('[data-gfw-combobox-listbox]');
    const statusNode = box?.querySelector?.('[data-gfw-combobox-status]');
    if (listbox) {
      listbox.hidden = true;
      listbox.setAttribute?.('hidden', '');
    }
    if (input) input.setAttribute('aria-expanded', 'false');
    if (statusNode) statusNode.textContent = '';
    setComboboxActive(box, null);
    if (restoreText) {
      const hiddenInput = box?.querySelector?.('[data-gfw-combobox-value="true"]');
      if (hiddenInput) components.syncCombobox(box, hiddenInput.value);
    }
  };
  const commitCombobox = (root, state, box, value) => {
    const hiddenInput = box?.querySelector?.('[data-gfw-combobox-value="true"]');
    if (!hiddenInput || hiddenInput.disabled) return;
    const changed = hiddenInput.value !== value;
    components.syncCombobox(box, value);
    closeCombobox(box, false);
    if (!changed) return;
    if (hiddenInput.matches?.('[data-gfw-filter]')) {
      void updateQuery(root, state);
      return;
    }
    state.revision++;
    remember(root, state);
    scheduleCheckpoint(root, state);
  };

  document.addEventListener('focusin', (event) => {
    const comboInput = event.target.closest?.('[data-gfw-combobox-input]');
    if (!comboInput || comboInput.disabled) return;
    const box = comboInput.closest('[data-gfw-combobox]');
    if (box) openCombobox(box, '');
  });

  document.addEventListener('focusout', (event) => {
    const box = event.target?.closest?.('[data-gfw-combobox]');
    if (!box) return;
    const next = event.relatedTarget;
    if (next && box.contains?.(next)) return;
    closeCombobox(box, true);
  });

  document.addEventListener('mousedown', (event) => {
    if (event.target?.closest?.('[data-gfw-combobox-option]')) event.preventDefault();
  });

  document.addEventListener('input', (event) => {
    const root = event.target.closest('[data-gfw-screen]');
    const state = root && initialized.get(root);
    if (state && event.target.matches('[data-gfw-combobox-input]')) {
      if (event.target.disabled || event.isComposing) return;
      const box = event.target.closest('[data-gfw-combobox]');
      if (box) openCombobox(box, event.target.value);
      return;
    }
    if (state && event.target.matches('[data-gfw-composer-input]')) {
      const form = event.target.closest?.('[data-gfw-composer]');
      syncComposerTokensOnEdit(state, event.target);
      renderComposerTokenPills(root, state, form, event.target);
      resizeComposerInput(root, state, event.target);
      syncComposerSend(root, state);
      evaluateComposerTriggers(root, state, event.target, true);
      return;
    }
    if (state && event.target.matches('[data-gfw-field]')) {
      if (event.target.disabled || event.target.readOnly) return;
      if (event.target.type === 'range') {
        if (state.busy || modalOpen()) {
          components.syncSlider(event.target);
          return;
        }
        components.syncSlider(event.target);
      }
      if (event.target.type === 'checkbox') event.target.dataset.gfwOptionalEmpty = 'false';
      state.revision++;
      if (components.isSecureField(event.target)) return;
      remember(root, state);
      if (!event.isComposing) scheduleCheckpoint(root, state);
    }
  });

  document.addEventListener('change', event => {
    const root = event.target.closest('[data-gfw-screen]');
    const state = root && initialized.get(root);
    if (!state || event.target.disabled) return;
    if (event.target.matches('[data-gfw-select]')) {
      if (state.busy || state.queryPending || modalOpen()) { syncSelection(state); return; }
      const identifier = event.target.dataset.gfwSelect;
      state.selected = event.target.checked ? [...state.selected, identifier] : state.selected.filter(item => item !== identifier);
      syncSelection(state);
    } else if (event.target.matches('[data-gfw-table-select]')) {
      if (state.busy || state.queryPending || state.uncertain || modalOpen()) { syncTableControls(state); return; }
      selectTableRow(state, event.target.dataset.gfwTableSelect);
    } else if (event.target.matches('[data-gfw-filter]')) {
      if (event.target.type === 'checkbox') event.target.dataset.gfwOptionalEmpty = 'false';
      void updateQuery(root, state);
    }
  });

  // Registered after the listeners above, which return early for controls that
  // are not part of the baseline, such as secure fields and combobox searches.
  for (const type of ['input', 'change']) document.addEventListener(type, event => {
    const root = event.target.closest?.('[data-gfw-screen]');
    const state = root && initialized.get(root);
    if (!state) return;
    holdGuard(state);
    if (components.isSecureField(event.target) && !dirty(state)) releaseGuard(state);
  });

  document.addEventListener('keydown', async (event) => {
    const root = event.target.closest?.('[data-gfw-screen]');
    const state = root && initialized.get(root);
    if (!state || event.isComposing || state.composing?.size) return;
    if (event.target.matches?.('[data-gfw-composer-sheet-search]')) {
      const items = Array.isArray(state.composerTriggerSheetItems) ? state.composerTriggerSheetItems : [];
      const backdrop = event.target.closest?.('[data-gfw-composer-sheet]');
      const form = root?.querySelector?.('[data-gfw-composer]');
      const input = form?.querySelector?.('[data-gfw-composer-input]');
      if (event.key === 'Escape') {
        event.preventDefault();
        closeComposerTriggerSheet(root, state, true);
        input?.focus?.({ preventScroll: true });
        return;
      }
      if ((event.key === 'ArrowDown' || event.key === 'ArrowUp') && items.length) {
        event.preventDefault();
        const dir = event.key === 'ArrowDown' ? 1 : -1;
        state.composerTriggerSheetIndex = ((state.composerTriggerSheetIndex || 0) + dir + items.length) % items.length;
        const listEl = backdrop?.querySelector?.('[data-gfw-composer-sheet-list]');
        const match = state.composerTriggerSheetMatch;
        if (listEl && match) {
          const latestTrigger = (state.config?.composer?.triggers || []).find(t => t && t.prefix === match.prefix) || match.trigger;
          renderComposerTriggerSheetList(root, state, form, input, listEl, latestTrigger, event.target.value || '', match);
        }
        return;
      }
      if (event.key === 'Enter' && items.length) {
        event.preventDefault();
        const chosen = items[state.composerTriggerSheetIndex || 0];
        const match = state.composerTriggerSheetMatch;
        if (chosen && match) {
          closeComposerTriggerSheet(root, state, false);
          selectComposerTriggerItem(root, state, form, input, chosen, match);
        }
        return;
      }
      return;
    }
    if (event.target.matches?.('[data-gfw-composer-input]')) {
      const form = event.target.closest?.('[data-gfw-composer]');
      const pop = form?.querySelector?.('[data-gfw-composer-popover]');
      const triggerItems = Array.isArray(state.composerTriggerItems) ? state.composerTriggerItems : [];
      if (pop && triggerItems.length && state.composerTriggerMatch) {
        const visibleCount = Math.min(triggerItems.length, 8);
        if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
          event.preventDefault();
          const dir = event.key === 'ArrowDown' ? 1 : -1;
          state.composerTriggerIndex = ((state.composerTriggerIndex || 0) + dir + visibleCount) % visibleCount;
          renderComposerTriggerPopover(root, state, form, event.target, state.composerTriggerMatch, triggerItems);
          return;
        }
        if (event.key === 'Enter' || event.key === 'Tab') {
          event.preventDefault();
          const chosen = triggerItems[state.composerTriggerIndex || 0];
          if (chosen) selectComposerTriggerItem(root, state, form, event.target, chosen, state.composerTriggerMatch);
          return;
        }
        if (event.key === 'Escape') {
          event.preventDefault();
          closeComposerTriggerPopover(root, state, true);
          return;
        }
      }
      const isTextarea = event.target.tagName === 'TEXTAREA';
      const shouldSubmit = isTextarea
        ? (event.key === 'Enter' && (event.metaKey || event.ctrlKey))
        : (event.key === 'Enter' && !event.altKey);
      if (shouldSubmit) {
        event.preventDefault();
        const send = form?.querySelector?.('[data-gfw-composer-send]');
        if (form && !send?.disabled) {
          if (typeof form.requestSubmit === 'function') form.requestSubmit(send || undefined);
          else form.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
        }
      }
      return;
    }
    const comboInput = event.target.closest?.('[data-gfw-combobox-input]');
    if (comboInput && !comboInput.disabled) {
      const box = comboInput.closest('[data-gfw-combobox]');
      const listbox = box?.querySelector?.('[data-gfw-combobox-listbox]');
      const isOpen = listbox && !listbox.hidden;
      if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
        event.preventDefault();
        const visible = isOpen
          ? Array.from(box.querySelectorAll('[data-gfw-combobox-option]')).filter(opt => !opt.hidden && opt.getAttribute('aria-disabled') !== 'true')
          : openCombobox(box, '');
        if (!visible.length) return;
        const currentIndex = visible.findIndex(opt => opt.dataset.gfwActive === 'true');
        const nextIndex = event.key === 'ArrowDown'
          ? (currentIndex < 0 ? 0 : (currentIndex + 1) % visible.length)
          : (currentIndex <= 0 ? visible.length - 1 : currentIndex - 1);
        setComboboxActive(box, visible[nextIndex]);
        return;
      }
      if (event.key === 'Enter' && isOpen) {
        const visible = Array.from(box.querySelectorAll('[data-gfw-combobox-option]')).filter(opt => !opt.hidden && opt.getAttribute('aria-disabled') !== 'true');
        const active = visible.find(opt => opt.dataset.gfwActive === 'true') || visible[0];
        event.preventDefault();
        if (active) commitCombobox(root, state, box, active.dataset.gfwValue ?? active.getAttribute('data-gfw-value') ?? '');
        else closeCombobox(box, true);
        return;
      }
      if (event.key === 'Escape' && isOpen) {
        event.preventDefault();
        closeCombobox(box, true);
        return;
      }
    }
    const tableRow = event.target.closest?.('[data-gfw-table-row]');
    if (tableRow && state.config.table && !event.target.closest?.('[data-gfw-table-sort], [data-gfw-table-open]')) {
      const rowId = tableRow.dataset.gfwTableRow;
      const row = (state.config.table.rows || []).find(item => item.id === rowId);
      if (event.key === 'Enter') {
        if (!row || row.disabled || state.busy || state.uncertain || modalOpen()) return;
        selectTableRow(state, row.id);
        if (row.destination && local(state.config, row.destination)) {
          event.preventDefault();
          if (await leave(root, state)) navigate(root, state, row.destination);
        }
        return;
      }
      if (event.key === ' ' && !event.target.matches?.('[data-gfw-table-select]')) {
        if (!row || row.disabled || state.busy || state.uncertain || modalOpen()) return;
        event.preventDefault();
        selectTableRow(state, row.id);
        return;
      }
    }
    const gridTile = event.target.closest?.('[data-gfw-grid-tile]');
    if (gridTile && state.config.list?.grid) {
      const rowId = gridTile.dataset.gfwGridTile;
      const row = components.listRows(state.config.list).find(item => item.id === rowId);
      if (event.key === ' ' && state.config.list.selection && !event.target.matches?.('[data-gfw-select]')) {
        event.preventDefault();
        toggleGridTile(state, rowId);
        return;
      }
      if (event.key === 'Enter' && !event.target.closest?.('a[href], input, button')) {
        if (!row || row.disabled || state.busy || state.uncertain || modalOpen()) return;
        if (row.destination && !state.selecting && local(state.config, row.destination)) {
          event.preventDefault();
          if (await leave(root, state)) navigate(root, state, row.destination);
        } else if (state.config.list.selection) {
          event.preventDefault();
          toggleGridTile(state, rowId);
        }
        return;
      }
      if (['ArrowLeft', 'ArrowRight', 'ArrowUp', 'ArrowDown', 'Home', 'End'].includes(event.key)) {
        if (state.busy || state.queryPending || state.uncertain || modalOpen()) return;
        const grid = gridTile.closest('[data-gfw-grid]');
        const tiles = grid ? Array.from(grid.querySelectorAll('[data-gfw-grid-tile]')) : [];
        const index = tiles.indexOf(gridTile);
        if (index >= 0 && tiles.length > 1) {
          const top = tiles[0].getBoundingClientRect().top;
          const columns = tiles.findIndex(tile => tile.getBoundingClientRect().top > top + 1);
          const stride = columns > 0 ? columns : tiles.length;
          const step = { ArrowRight: 1, ArrowLeft: -1, ArrowDown: stride, ArrowUp: -stride, Home: 1, End: -1 }[event.key];
          let nextIndex = event.key === 'Home' ? 0 : event.key === 'End' ? tiles.length - 1 : index + step;
          event.preventDefault();
          for (; nextIndex >= 0 && nextIndex < tiles.length; nextIndex += step) {
            const tile = tiles[nextIndex];
            if (tile.getAttribute('aria-disabled') === 'true') continue;
            const target = Array.from(tile.querySelectorAll('[data-gfw-grid-link], [data-gfw-select], [tabindex]'))
              .find(control => !control.disabled && !control.hidden && control.getAttribute('aria-disabled') !== 'true');
            if (target) {
              target.focus();
              break;
            }
          }
          return;
        }
      }
    }
    if (event.key !== 'Enter' || !event.target.matches?.('input[data-gfw-field]:not([type="hidden"])') ||
        ['checkbox', 'date', 'time'].includes(event.target.type)) return;
    if (!state.config.defaultAction) return;
    const primary = Array.from(root.querySelectorAll('button[form="gfw-form"]')).find((button) => button.value === state.config.defaultAction);
    if (primary && !primary.disabled) {
      event.preventDefault();
      state.form.requestSubmit(primary);
    }
  });

  document.addEventListener('dblclick', async (event) => {
    const root = event.target.closest?.('[data-gfw-screen]');
    const state = root && initialized.get(root);
    const tableRow = event.target.closest?.('[data-gfw-table-row]');
    if (!state?.config.table || !tableRow || state.busy || state.uncertain || modalOpen()) return;
    const row = (state.config.table.rows || []).find(item => item.id === tableRow.dataset.gfwTableRow);
    if (!row || row.disabled || !row.destination || !local(state.config, row.destination)) return;
    selectTableRow(state, row.id);
    if (await leave(root, state)) navigate(root, state, row.destination);
  });

  document.addEventListener('gofastr:beforenavigate', (event) => {
    const root = event.target.closest?.('[data-gfw-screen]') || document.querySelector('[data-gfw-screen]');
    const state = root && initialized.get(root);
    if (historyBarrier?.pending || modalOpen() || (state && (state.busy || state.leaving || state.editor?.pending || state.editor?.unknown))) {
      event.preventDefault();
      event.stopImmediatePropagation();
      if (state) status(root, 'Finish the open task or resolve the pending action before leaving.', true);
    } else if (state && !local(state.config, event.detail?.path)) {
      event.preventDefault();
      status(root, 'This destination is not an app screen.', true);
    } else state?.live?.suspend();
  }, true);

  document.addEventListener('click', (event) => {
    const btn = event.target?.closest?.('[data-gfw-composer-action-btn]');
    if (!btn || btn.getAttribute('type') !== 'button' || btn.disabled) return;
    const root = btn.closest?.('[data-gfw-root]');
    const state = root && screens.get(root);
    const form = btn.closest?.('[data-gfw-composer]');
    const composer = state?.config?.composer;
    if (!state || !form || !composer || composer.disabled || state.busy) return;
    const actionId = btn.dataset?.gfwComposerActionBtn || btn.getAttribute?.('data-gfw-composer-action-btn') || '';
    const declared = [...(composer.leadingActions || []), ...(composer.trailingActions || [])].find(item => item && item.id === actionId);
    if (!declared || declared.disabled) return;
    event.preventDefault();
    if (Array.isArray(declared.menu) && declared.menu.length > 0) {
      toggleComposerActionMenu(root, state, form, declared);
    } else if (declared.activateTrigger) {
      activateComposerTrigger(root, state, declared.activateTrigger);
    } else if (declared.dictate) {
      if (declared.dictate.policy === 'requireOnDevice') {
        status(root, 'On-device voice dictation is unavailable in this browser.', true);
        return;
      }
      const SR = typeof window !== 'undefined' ? (window.SpeechRecognition || window.webkitSpeechRecognition) : null;
      if (!SR) {
        status(root, 'Voice dictation is unavailable in this browser.', true);
        return;
      }
      if (state.composerDictation) {
        try { state.composerDictation.stop(); } catch {}
        state.composerDictation = null;
        return;
      }
      const rec = new SR();
      if (declared.dictate.language) rec.lang = declared.dictate.language;
      rec.interimResults = false;
      rec.onresult = (ev) => {
        const text = ev?.results?.[0]?.[0]?.transcript || '';
        if (text) insertIntoComposer(root, state, { text });
      };
      rec.onend = () => { state.composerDictation = null; };
      rec.onerror = () => { state.composerDictation = null; status(root, 'Voice dictation could not complete.', true); };
      state.composerDictation = rec;
      try { rec.start(); } catch { state.composerDictation = null; status(root, 'Voice dictation could not start.', true); }
    }
  });

  document.addEventListener('click', async (event) => {
    const clickedCombobox = event.target?.closest?.('[data-gfw-combobox]');
    for (const openBox of document.querySelectorAll?.('[data-gfw-combobox]') || []) {
      if (openBox !== clickedCombobox) {
        const list = openBox.querySelector?.('[data-gfw-combobox-listbox]');
        if (list && !list.hidden) closeCombobox(openBox, true);
      }
    }
    if (suppressedClick && event.detail !== 0 && Date.now() <= suppressedClick.until && suppressedClick.row.contains(event.target)) {
      event.preventDefault();
      event.stopImmediatePropagation();
      suppressedClick = null;
      return;
    }
    const root = event.target.closest('[data-gfw-screen]');
    const state = root && initialized.get(root);
    if (!state || event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    if (state.leaving || historyBarrier?.pending) {
      event.preventDefault();
      event.stopImmediatePropagation();
      status(root, 'Wait for the draft and navigation check to finish. Your text is still here.');
      return;
    }
    if (event.target.closest('[data-gfw-file-download-link], [data-gfw-service-download-link]')) return;
    if (event.target.closest('[data-gfw-live-controls]')) return;
    if (modalOpen() && !event.target.closest('[data-gfw-file], [data-gfw-presentation], [data-gfw-service]')) {
      event.preventDefault();
      event.stopImmediatePropagation();
      status(root, 'Finish or cancel the open modal task first.', true);
      return;
    }
    const secureToggle = event.target.closest('[data-gfw-secure-toggle]');
    if (secureToggle) {
      if (secureToggle.disabled) return;
      const key = secureToggle.dataset.gfwSecureToggle;
      const input = Array.from(state.form.querySelectorAll('[data-gfw-secure="true"]')).find(item => item.dataset.gfwField === key);
      if (input && !input.disabled) {
        const revealed = input.getAttribute('type') === 'password';
        components.setSecureVisibility(input, secureToggle, revealed);
      }
      return;
    }
    const comboOption = event.target.closest('[data-gfw-combobox-option]');
    if (comboOption) {
      if (comboOption.getAttribute('aria-disabled') === 'true') return;
      const box = comboOption.closest('[data-gfw-combobox]');
      if (box) commitCombobox(root, state, box, comboOption.dataset.gfwValue ?? comboOption.getAttribute('data-gfw-value') ?? '');
      return;
    }
    const comboClear = event.target.closest('[data-gfw-combobox-clear]');
    if (comboClear) {
      if (comboClear.disabled) return;
      const box = comboClear.closest('[data-gfw-combobox]');
      if (box) {
        commitCombobox(root, state, box, '');
        box.querySelector('[data-gfw-combobox-input]')?.focus();
      }
      return;
    }
    if (event.target.closest('[data-gfw-combobox-input]')) {
      const box = event.target.closest('[data-gfw-combobox]');
      const list = box?.querySelector('[data-gfw-combobox-listbox]');
      if (box && list?.hidden) openCombobox(box, '');
      return;
    }
    if (event.target.closest('[data-gfw-selection-toggle]')) {
      if (state.busy || state.queryPending || state.uncertain) return;
      state.selecting = !state.selecting;
      if (!state.selecting) state.selected = [];
      syncSelection(state);
      return;
    }
    if (event.target.closest('[data-gfw-select-loaded], [data-gfw-clear-selection]')) {
      if (state.busy || state.queryPending || state.uncertain || modalOpen()) return;
      const allRows = components.listRows(state.config.list);
      state.selected = event.target.closest('[data-gfw-clear-selection]') ? [] : components.reconcile(allRows.map(row => row.id), allRows, state.config.list.selection.maximum);
      syncSelection(state);
      return;
    }
    const sortButton = event.target.closest('[data-gfw-table-sort]');
    if (sortButton && state.config.table) {
      event.preventDefault();
      if (state.busy || state.queryPending || state.uncertain || modalOpen()) return;
      const colId = sortButton.dataset.gfwTableSort;
      const nextOrder = components.nextTableOrder(state.config.table, state.tableOrder, colId);
      if (!nextOrder) return;
      state.tableOrder = nextOrder;
      renderTable(state, colId);
      return;
    }
    const tableOpen = event.target.closest('[data-gfw-table-open]');
    if (tableOpen && state.config.table) {
      const row = (state.config.table.rows || []).find(item => item.id === tableOpen.dataset.gfwTableOpen);
      if (!row || row.disabled || state.busy || state.uncertain || modalOpen()) {
        event.preventDefault();
        return;
      }
      selectTableRow(state, row.id);
    }
    const tableRow = event.target.closest('[data-gfw-table-row]');
    if (tableRow && state.config.table && !tableOpen && !event.target.closest('[data-gfw-table-select]')) {
      const row = (state.config.table.rows || []).find(item => item.id === tableRow.dataset.gfwTableRow);
      if (!row || row.disabled || state.busy || state.uncertain || modalOpen()) return;
      selectTableRow(state, row.id);
      if (!state.config.table.selection && row.destination && local(state.config, row.destination)) {
        event.preventDefault();
        if (await leave(root, state)) navigate(root, state, row.destination);
      }
      return;
    }
    const gridTile = event.target.closest('[data-gfw-grid-tile]');
    if (gridTile && state.config.list?.grid && !event.target.closest('[data-gfw-select]')) {
      const rowId = gridTile.dataset.gfwGridTile;
      const row = components.listRows(state.config.list).find(item => item.id === rowId);
      if (!row || row.disabled || state.busy || state.queryPending || state.uncertain || modalOpen()) {
        if (event.target.closest('a[href]')) event.preventDefault();
        return;
      }
      if (state.config.list.selection && (state.selecting || !row.destination)) {
        event.preventDefault();
        toggleGridTile(state, rowId);
        return;
      }
    }
    const discard = event.target.closest('[data-gfw-discard]');
    if (discard) {
      if (state.busy || !window.confirm(state.config.draft.discard + '?')) return;
      const finish = beginResponse(state);
      const release = holdCheckpoints(state);
      try {
        await state.ready;
        state.revision++;
        const revision = state.revision;
        const reply = await command(root, state, 'leave', { choice: 'discard' });
        if (!current(state) || !root.isConnected) return;
        observe(root, state, reply);
        if (reply.error || !reply.editor?.canLeave || state.revision !== revision || state.composing.size) {
          status(root, reply.error?.message || 'The draft changed or has a pending save. Your text is still here.', true);
          return;
        }
        // Go allowed the leave, so no outcome is open and its baseline is the
        // saved form, also when the reply to a save was lost.
        state.uncertain = false;
        state.baseline = reply.editor.baseline;
        for (const field of state.form.querySelectorAll('[data-gfw-field]')) {
          if ((field.type !== 'hidden' || components.isComboboxValueField(field)) && !components.isSecureField(field)) components.setField(field, state.baseline[field.dataset.gfwField] ?? '');
        }
        components.remaskSecureFields(root, true);
        const removed = removeDraft(state);
        showFields(state);
        formResult(state, true);
        status(root, removed ? 'Draft discarded. Saved fields have not been changed.' : 'Fields restored, but the local draft could not be removed.', !removed);
      } catch (error) {
        if (current(state)) status(root, error.message || 'The draft could not be discarded. Your text is still here.', true);
      } finally {
        finish();
        release();
      }
      return;
    }
    const anchor = event.target.closest('a[href]');
    if (!anchor) return;
    if (anchor.hasAttribute('data-gfw-tab')) {
      event.preventDefault();
      const tab = state.config.tabs?.find(item => item.id === anchor.dataset.gfwTab);
      if (!tab || tab.id === state.tabID) return;
      const epoch = state.navigationEpoch = (state.navigationEpoch || 0) + 1;
      if (!(await leave(root, state)) || !root.isConnected || epoch !== state.navigationEpoch) return;
      const context = tabsMetadata?.contexts[tab.id];
      const destination = local(state.config, context?.route) || local(state.config, tab.route);
      if (!destination) return;
      pendingTab = { id: tab.id, route: destination, context };
      navigate(root, state, destination, { force: true });
      return;
    }
    if (anchor.hasAttribute('data-gfw-load-more')) {
      event.preventDefault();
      if (!state.queryPending) void updateQuery(root, state, true);
      return;
    }
    if (!local(state.config, anchor.getAttribute('href'))) {
      event.preventDefault();
      status(root, 'This destination is not an app screen.', true);
    } else if (anchor.matches('.gfm-back')) {
      event.preventDefault();
      if (await leave(root, state)) back(root, state, anchor.getAttribute('href'));
    } else if (anchor.hasAttribute('data-gfw-refresh')) {
      event.preventDefault();
      if (await leave(root, state)) {
        if (state.live) await state.live.refresh({ live: true });
        else navigate(root, state, state.config.route, { replace: true, force: true });
      }
    } else {
      event.preventDefault();
      if (await leave(root, state)) navigate(root, state, anchor.getAttribute('href'));
    }
  }, true);

  let swipe;
  let suppressedClick;
  const rowSides = row => Object.fromEntries(['leading', 'trailing'].map(side => [side,
    Array.from(row.querySelectorAll('[data-gfw-row-action]')).filter(button => button.dataset.gfwSide === side && !button.disabled)
      .map(button => ({ id: button.dataset.gfwRowAction, label: button.textContent, role: button.dataset.gfwRole,
        fullSwipe: button.dataset.gfwFullSwipe === 'true', button }))]));
  const resetSwipe = () => {
    if (!swipe) return;
    const previous = swipe;
    swipe = null;
    const content = previous.row.querySelector('.gfw-row-content');
    if (content) content.style.transform = '';
    delete previous.row.dataset.gfwSwipeLabel;
    previous.row.classList.remove('gfw-swiping');
    try { previous.row.releasePointerCapture?.(previous.gesture.pointerId); } catch (_) {}
  };
  document.addEventListener('pointerdown', event => {
    suppressedClick = null;
    resetSwipe();
    if (event.target.closest('input, button, select, textarea, summary, details')) return;
    const row = event.target.closest('[data-gfw-row]');
    const root = row?.closest('[data-gfw-screen]');
    const state = root && initialized.get(root);
    if (!state || !row.querySelector('[data-gfw-row-action]')) return;
    const gesture = components.gestureStart({ x: event.clientX, y: event.clientY, width: row.getBoundingClientRect().width,
      pointerId: event.pointerId, primary: event.isPrimary, button: event.button,
      blocked: state.busy || state.queryPending || state.uncertain || state.editor?.pending || state.editor?.unknown || state.composing.size > 0 || modalOpen() || row.dataset.gfwDisabled === 'true' });
    if (gesture) swipe = { row, state, gesture };
  }, { passive: true });
  document.addEventListener('pointermove', event => {
    if (!swipe || swipe.gesture.pointerId !== event.pointerId) return;
    if (swipe.state.busy || !swipe.row.isConnected || modalOpen()) { resetSwipe(); return; }
    const sides = rowSides(swipe.row);
    swipe.gesture = components.gestureMove(swipe.gesture, { x: event.clientX, y: event.clientY, pointerId: event.pointerId }, sides);
    if (swipe.gesture.phase !== 'horizontal') return;
    if (event.cancelable) event.preventDefault();
    try { swipe.row.setPointerCapture?.(event.pointerId); } catch (_) {}
    swipe.row.classList.add('gfw-swiping');
    swipe.row.dataset.gfwSwipeLabel = sides[swipe.gesture.side][0]?.label || 'Actions';
    const content = swipe.row.querySelector('.gfw-row-content');
    if (content) content.style.transform = `translateX(${swipe.gesture.dx}px)`;
  }, { passive: false });
  const finishSwipe = (event, cancelled = false) => {
    if (!swipe || swipe.gesture.pointerId !== event.pointerId) return;
    const { row, state, gesture } = swipe;
    const sides = rowSides(row);
    const outcome = components.gestureEnd(gesture, sides, cancelled || state.busy || modalOpen() || !row.isConnected);
    if (gesture.phase !== 'tracking') suppressedClick = { row, until: Date.now() + 500 };
    resetSwipe();
    if (outcome.kind === 'action') sides[outcome.side].find(action => action.id === outcome.id)?.button.click();
    else if (outcome.kind === 'menu') {
      const menu = row.querySelector('[data-gfw-row-menu]');
      menu.open = true;
      positionMenu(menu);
      sides[outcome.side][0]?.button.focus({ preventScroll: true });
    }
  };
  document.addEventListener('pointerup', event => finishSwipe(event));
  document.addEventListener('pointercancel', event => finishSwipe(event, true));
  document.addEventListener('lostpointercapture', event => {
    if (event.target === swipe?.row) finishSwipe(event, true);
  });

  const share = async (root, text) => {
    if (typeof navigator.share === 'function') {
      try { await navigator.share({ text }); return { status: 'completed', message: 'Shared.' }; }
      catch (error) { if (error.name === 'AbortError') return { status: 'cancelled', message: 'Sharing cancelled. Your text is unchanged.' }; }
    }
    const disclosure = root.querySelector('[data-gfw-share]');
    disclosure.hidden = false;
    disclosure.open = true;
    disclosure.querySelector('textarea').value = text;
    return { status: 'unsupported', message: 'System sharing unavailable. Select and copy the share text below.' };
  };

  const showFields = (state, fields = {}) => {
    for (const field of state.root.querySelectorAll('[data-gfw-field], [data-gfw-filter]')) {
      const key = field.dataset.gfwField ?? field.dataset.gfwFilter;
      const message = Object.hasOwn(fields, key) ? fields[key] : '';
      const targetField = components.isComboboxValueField(field)
        ? field.closest('[data-gfw-combobox]')?.querySelector('[data-gfw-combobox-input]') || field
        : field;
      if (message) targetField.setAttribute('aria-invalid', 'true');
      else targetField.removeAttribute('aria-invalid');
      if (message) {
        const group = field.closest('[data-gfw-details]') || field.closest('[data-gfw-filters]');
        if (group) group.open = true;
      }
      const error = Array.from(state.root.querySelectorAll('[data-gfw-field-error], [data-gfw-filter-error]')).find(item => (item.dataset.gfwFieldError ?? item.dataset.gfwFilterError) === key);
      if (error) {
        error.textContent = message;
        if (message) targetField.setAttribute('aria-describedby', error.id);
        else targetField.removeAttribute('aria-describedby');
      }
    }
  };

  /** Marks the refused fields. Returns the message with the errors of fields that are not on the page. */
  const refuse = (state, reply) => {
    const fields = reply.editor?.fields || reply.error.fields || {};
    showFields(state, fields);
    const shown = new Set(Array.from(state.root.querySelectorAll('[data-gfw-field], [data-gfw-filter]'), field => field.dataset.gfwField ?? field.dataset.gfwFilter));
    const rest = Object.keys(fields).filter(key => !shown.has(key) && fields[key] && fields[key] !== reply.error.message);
    return [reply.error.message, ...rest.map(key => fields[key])].join('\n');
  };

  const beginResponse = (state) => {
    state.live?.suspend();
    state.responseGeneration = (state.responseGeneration || 0) + 1;
    const buttons = new Map(Array.from(state.root.querySelectorAll('button[form="gfw-form"]')).map((button) => [button, button.disabled]));
    const sliders = new Map(Array.from(state.root.querySelectorAll('input[type="range"][data-gfw-field]')).map((slider) => [slider, slider.disabled]));
    state.busy = true;
    state.form.setAttribute('aria-busy', 'true');
    for (const button of buttons.keys()) button.disabled = true;
    for (const slider of sliders.keys()) slider.disabled = true;
    syncSelection(state);
    syncComposerSend(state.root, state);
    resetSwipe();
    return () => {
      const release = state.completionCheckpoint;
      state.completionCheckpoint = undefined;
      if (!current(state)) { release?.(); return; }
      state.busy = false;
      state.form.removeAttribute('aria-busy');
      for (const [button, wasDisabled] of buttons) button.disabled = wasDisabled;
      for (const [slider, wasDisabled] of sliders) slider.disabled = wasDisabled;
      syncSelection(state);
      syncComposerSend(state.root, state);
      if (state.refreshAfterResponse && state.live) {
        state.refreshAfterResponse = false;
        void state.live.refresh({ live: true });
      } else if (state.refreshTableAfterResponse) {
        state.refreshTableAfterResponse = false;
        void refreshTable(state.root, state).catch(() => {});
      } else state.live?.resume();
      release?.();
      if (state.refreshContentAfterResponse) {
        state.refreshContentAfterResponse = false;
        void refreshContentAfterResponse(state).catch(() => {});
      }
    };
  };

  const readCompletion = async (root, state, requestId) => {
    state.completionCheckpoint ||= holdCheckpoints(state);
    try {
      for (let attempt = 0; attempt < 2; attempt++) {
        const pending = state.unappliedAppend;
        const reply = await command(root, state, 'complete', pending?.requestId === requestId ? pending : { requestId });
        if (!root.isConnected || !current(state)) return reply;
        if (reply.error?.code === 'stale') continue;
        if (reply.draftAppended && (reply.revision !== state.revision || state.composing.size)) {
          // Check completion and intervening checkpoints still use the pre-append buffer.
          state.unappliedAppend = { requestId, unappliedRevision: reply.revision };
          continue;
        }
        if (reply.revision !== state.revision && !reply.error) continue;
        if (!reply.response) markUncertain(root, state);
        return reply;
      }
      throw new Error('The operation outcome could not be confirmed for this buffer. It was not retried. Keep this draft and inspect saved items.');
    } catch (error) {
      markUncertain(root, state);
      throw error;
    }
  };

  const completeResponse = async (root, state, kind, requestId, extra) => {
    // Extensions join a call only if the page stayed in front since then.
    if (kind === 'action') document.dispatchEvent(new CustomEvent('gofastr:action', { detail: requestId }));
    let submitted;
    let writeReply = false;
    try {
      submitted = await command(root, state, kind, { requestId, ...extra });
      writeReply = true;
    } catch (_) {
      submitted = await readCompletion(root, state, requestId);
    }
    if (submitted.error?.code === 'unknown' || submitted.editor?.unknown) markUncertain(root, state);
    if (submitted.error && !submitted.response) return { ...submitted, writeRejected: writeReply };
    if (kind === 'action' && !submitted.error) components.remaskSecureFields(root, true);
    return readCompletion(root, state, requestId);
  };

  const refocusOpener = (root, state, opener) => {
    if (current(state) && !modalOpen() && root.isConnected && opener?.isConnected && !opener.disabled) opener.focus({ preventScroll: true });
  };

  const respond = async (root, state, presentationId, choice, selected, opener) => {
    if (state.busy || !root.isConnected) return;
    const finish = beginResponse(state);
    const requestId = crypto.randomUUID();
    clearTimeout(state.checkpointTimer);
    try {
      const reply = await completeResponse(root, state, 'respond', requestId, { presentationId, choice, selected });
      if (!current(state)) return;
      observe(root, state, reply);
      if (reply.error) {
        if (reply.response || !['invalid_request', 'validation'].includes(reply.error.code)) presentations.close(root, false);
        throw new Error(refuse(state, reply));
      }
      presentations.close(root, false);
      await applyResponse(root, state, requestId, reply, opener);
    } catch (error) {
      if (current(state)) status(root, error.message || 'Could not complete this response. Your text is still here.', true);
      throw error;
    } finally {
      finish();
      refocusOpener(root, state, opener);
    }
  };

  const settleModalResult = async (root, state, kind, payload, opener, plan) => {
    const requestId = crypto.randomUUID();
    const run = async (readOnly = false) => {
      const finish = beginResponse(state);
      clearTimeout(state.checkpointTimer);
      let observed = false;
      try {
        const reply = readOnly ? await readCompletion(root, state, requestId) :
          await completeResponse(root, state, kind, requestId, payload);
        if (plan.stale()) return;
        if (!reply.response && plan.unconfirmed(reply)) throw new Error(reply.error?.message || plan.unconfirmedMessage);
        observed = true;
        observe(root, state, reply);
        if (reply.error) {
          plan.reject(reply, refuse(state, reply));
        }
        plan.close();
        await applyResponse(root, state, requestId, reply, opener, kind === 'service-result');
        plan.settled?.();
      } catch (error) {
        if (!observed) error.complete = () => run(true);
        if (current(state)) status(root, error.message || plan.uncertainMessage, true);
        throw error;
      } finally {
        if (observed && state.unappliedAppend?.requestId === requestId) state.unappliedAppend = undefined;
        finish();
        refocusOpener(root, state, opener);
      }
    };
    await run();
  };

  const respondFile = async (root, state, fileId, fileResult, opener) => {
    if (state.busy || !root.isConnected) throw Object.assign(new Error('Wait for the pending action.'), { fileRetryable: true });
    await settleModalResult(root, state, 'file-result', { fileId, fileResult }, opener, {
      stale: () => !current(state),
      unconfirmed: reply => !reply.error || !reply.writeRejected || reply.error.code === 'pending',
      unconfirmedMessage: 'The file result has not been observed. It was not retried.',
      reject: (reply, message) => {
        const retryable = reply.writeRejected && !reply.response && ['invalid_request', 'validation'].includes(reply.error.code);
        if (!retryable) files.close(root, false);
        throw Object.assign(new Error(message), { fileRetryable: retryable });
      },
      close: () => files.close(root, false),
      settled: () => {
        if (fileResult.status === 'completed' && !fileResult.file) {
          const message = root.querySelector('[data-gfw-status]')?.textContent || '';
          status(root, 'Download initiated. This WebView cannot confirm an external disk save. ' + message);
        }
      },
      uncertainMessage: 'The file result is uncertain. It was not retried.',
    });
  };

  const respondService = async (root, state, serviceId, serviceResult, opener) => {
    if (state.busy || !current(state) || !root.isConnected) throw new Error('The service screen is no longer ready. No operation was repeated.');
    await settleModalResult(root, state, 'service-result', { serviceId, serviceResult }, opener, {
      stale: () => !current(state) || !root.isConnected,
      unconfirmed: reply => !reply.writeRejected || ['pending', 'unknown'].includes(reply.error?.code),
      unconfirmedMessage: 'The service result has not been observed. Only completion can be checked.',
      reject: (reply, message) => {
        services.close(root, false);
        if (reply.error.code === 'draft' && reply.draftAppended && reply.revision === state.revision) {
          // Go kept the append in memory even though durable storage failed.
          applyEditor(state, reply.editor, true);
          remember(root, state);
          formResult(state, false);
        }
        throw new Error(message);
      },
      close: () => services.close(root, false),
      uncertainMessage: 'The service result is uncertain. It was not retried.',
    });
  };

  const applyEditor = (state, editor, serviceResult) => {
    state.baseline = editor.baseline;
    if (editor.dirty && !serviceResult) return;
    for (const field of state.form.querySelectorAll('[data-gfw-field]')) {
      if ((field.type === 'hidden' && !components.isComboboxValueField(field)) || components.isSecureField(field)) continue;
      const confirmed = editor.values[field.dataset.gfwField] ?? '';
      const composingTarget = components.isComboboxValueField(field)
        ? field.closest?.('[data-gfw-combobox]')?.querySelector?.('[data-gfw-combobox-input]')
        : field;
      if (!state.composing.has(field) && (!composingTarget || !state.composing.has(composingTarget))) components.setField(field, confirmed);
    }
  };

  const applyResponse = async (root, state, requestId, reply, opener, serviceResult = false) => {
    if (!current(state) || !root.isConnected) return;
    observe(root, state, reply);
    if (reply.error) {
      throw new Error(refuse(state, reply));
    }
    components.remaskSecureFields(root, true);
    runtime?.invalidate?.('*');
    if (!root.isConnected) return;
    const result = reply.response;
    if (!result) throw new Error('The action has no observed result. It was not retried.');
    if (result.saved) {
      const oldKey = storageKey(state);
      state.config.route = result.saved.route;
      if (state.config.draft && result.saved.draftKey) state.config.draft.key = result.saved.draftKey;
      if (oldKey && oldKey !== storageKey(state)) sessionStorage.removeItem(oldKey);
      const previous = history.state;
      runtime?._pushURL?.(result.saved.route, { replace: true });
      history.replaceState({ ...history.state, gfwAnnotated: true, gfwPrevious: previous?.gfwPrevious }, '');
      root.dataset.gfwConfig = JSON.stringify(state.config);
      state.source = root.dataset.gfwConfig;
    }
    if (reply.editor && reply.revision === state.revision) applyEditor(state, reply.editor, serviceResult);
    const messages = [];
    if (reply.editor?.dirty) {
      remember(root, state);
      formResult(state, false);
      if (result.saved || result.clearDraft) messages.push('The submitted version was saved. Newer edits remain unsaved; save again to keep them.');
    } else if (result.clearDraft) {
      const removed = removeDraft(state);
      formResult(state, true);
      if (!removed) messages.push('Saved, but the old local draft could not be removed.');
    } else if (reply.editor && !dirty(state)) releaseGuard(state);
    if (result.share) {
      const outcome = await share(root, result.share);
      messages.push(outcome.message);
      acknowledge(root, state, requestId, 'share', reply.effectIds?.share, outcome.status, outcome.message);
    }
    if (result.haptic) {
      let vibrated = false;
      try { vibrated = typeof navigator.vibrate === 'function' && navigator.vibrate(result.haptic === 'success' ? [15, 30, 15] : 20); } catch (_) {}
      // A Mac has no haptics to miss: say nothing there.
      if (!vibrated && !root.querySelector?.('[data-gfm-platform="macos"]')) messages.push('Haptic feedback is unavailable in this WebView.');
      acknowledge(root, state, requestId, 'haptic', reply.effectIds?.haptic, vibrated ? 'completed' : 'unsupported');
    }
    if (result.composerInsert) {
      insertIntoComposer(root, state, result.composerInsert);
    }
    if (result.announcement) {
      messages.push(result.announcement);
      acknowledge(root, state, requestId, 'announcement', reply.effectIds?.announcement, 'completed');
    }
    if (result.navigation?.kind === 'sheet') messages.push('Opened as a full page in this WebView, not a native sheet.');
    const message = messages.join(' ') || (result.service ? 'Choose a device service in the open dialog.' : result.files ? 'Choose a file task in the open dialog.' :
      result.presentation ? 'Choose an action in the open presentation.' : result.clearDraft ? 'Saved.' : 'Action completed.');
    // An action the screen ran by itself reports only what Go announced.
    if (!state.quietAction || messages.length) status(root, message);
    if (result.presentation) {
      if (!reply.presentationId) throw new Error('The presentation has no issued identity. Your text is still here.');
      presentations.open({ root, presentation: result.presentation, presentationId: reply.presentationId, opener,
        respond: (choice, selected, originalOpener) => respond(root, state, reply.presentationId, choice, selected, originalOpener) });
      syncSelection(state);
    }
    if (result.files) {
      if (!reply.fileId || !files) throw new Error('The file task has no issued identity or adapter. Your text is still here.');
      files.open({ root, files: result.files, fileId: reply.fileId, opener,
        respond: (fileResult, originalOpener) => respondFile(root, state, reply.fileId, fileResult, originalOpener) });
      syncSelection(state);
    }
    if (result.service) {
      if (!reply.serviceId || !services) throw new Error('The service has no issued identity or adapter. Your text is still here.');
      services.open({ root, request: result.service, serviceId: reply.serviceId, opener,
        respond: async (outcome, originalOpener) => {
          for (let i = 0; i < 2 && state.busy; i++) await Promise.resolve();
          return respondService(root, state, reply.serviceId, outcome, originalOpener);
        } });
      syncSelection(state);
    }
    if (result.navigation) {
      pendingNavigation = { root, state, requestId, id: reply.effectIds?.navigation };
      pendingAnnouncement = message;
      switch (result.navigation.kind) {
        case 'push':
        case 'sheet':
          navigate(root, state, result.navigation.route, { force: true });
          break;
        case 'pop':
        case 'dismiss':
          back(root, state, result.navigation.route || state.config.root);
          break;
        default:
          pendingAnnouncement = '';
          status(root, 'Unsupported navigation. Your text is still here.', true);
      }
    } else if (state.config.list && !result.presentation && !result.files && !result.service) {
      pendingAnnouncement = message;
      if (state.live) {
        state.refreshAfterResponse = true;
        pendingAnnouncement = '';
      } else navigate(root, state, state.config.route, { replace: true, force: true });
    } else if (state.config.table && !result.presentation && !result.files && !result.service) {
      state.refreshTableAfterResponse = true;
    } else if (root.querySelector('[data-gfw-view]') && !result.presentation && !result.files && !result.service) {
      if (state.viewModel) {
        const patched = await refreshViewPatch(root, state);
        if (patched) return;
      }
      pendingAnnouncement = message;
      if (state.pendingViewFocus) pendingViewFocus = state.pendingViewFocus;
      navigate(root, state, state.config.route, { replace: true, force: true });
    } else if (!result.presentation && !result.files && !result.service && (state.hasEditor || state.contentKind)) {
      state.refreshContentAfterResponse = true;
    }
  };

  document.addEventListener('submit', async (event) => {
    const form = event.target;
    if (!(form instanceof HTMLFormElement)) return;
    const root = form.closest('[data-gfw-screen]');
    const state = root && initialized.get(root);
    if (!state) return;
    event.preventDefault();
    if (modalOpen()) return;
    if (form.hasAttribute('data-gfw-search')) {
      void updateQuery(root, state);
      return;
    }
    if (form.hasAttribute('data-gfw-composer')) {
      if (state.busy || state.leaving || historyBarrier?.pending || state.queryPending || state.uncertain || state.composing.size) return;
      const composer = state.config.composer;
      const input = form.querySelector('[data-gfw-composer-input]');
      if (!composer || composer.disabled || !input) return;
      const accessoryBtn = event.submitter?.hasAttribute?.('data-gfw-composer-action-btn') ? event.submitter : null;
      if (accessoryBtn) {
        const actionId = accessoryBtn.dataset?.gfwComposerActionBtn || accessoryBtn.getAttribute?.('data-gfw-composer-action-btn') || '';
        const declared = [...(composer.leadingActions || []), ...(composer.trailingActions || [])].find(item => item && item.id === actionId);
        if (!declared || declared.disabled || accessoryBtn.disabled) return;
        const route = state.config.routes.find((item) => components.matchRoutePath(item.path,
          state.config.route.split('?')[0].split('/').map(decodeURIComponent)));
        if (!route?.actions.includes(actionId)) {
          status(root, 'Choose an available action.', true);
          return;
        }
        const requestId = crypto.randomUUID();
        const finish = beginResponse(state);
        status(root, 'Working…');
        try {
          await state.ready;
          if (!current(state) || !root.isConnected) return;
          clearTimeout(state.checkpointTimer);
          const reply = await completeResponse(root, state, 'action', requestId, { action: actionId });
          await applyResponse(root, state, requestId, reply, accessoryBtn);
        } catch (error) {
          if (current(state)) {
            status(root, error.message || 'Could not complete the action.', true);
          }
        } finally {
          finish();
          if (current(state) && root.isConnected) syncComposerSend(root, state);
        }
        return;
      }
      closeComposerTriggerPopover(root, state, false);
      closeComposerTriggerSheet(root, state, false);
      const trimmed = serializeComposerValue(state, input.value || '').trim();
      if (!trimmed && !composer.allowEmpty) return;
      const sentEdit = state.composerEditID || '';
      const action = composer.action || '';
      const route = state.config.routes.find((item) => components.matchRoutePath(item.path,
        state.config.route.split('?')[0].split('/').map(decodeURIComponent)));
      if (!route?.actions.includes(action)) {
        status(root, 'Choose an available action.', true);
        return;
      }
      const valueKey = composer.valueKey || 'body';
      state.actionExtra = { [valueKey]: trimmed, _gfw_composer_edit: sentEdit };
      const requestId = crypto.randomUUID();
      const opener = event.submitter || input;
      const finish = beginResponse(state);
      status(root, 'Working…');
      try {
        await state.ready;
        if (!current(state) || !root.isConnected) return;
        if (typeof state.rendering?.flush === 'function') {
          const flushed = await state.rendering.flush();
          if (!current(state) || !root.isConnected) return;
          if (!flushed) {
            status(root, 'Could not save changes before continuing.', true);
            return;
          }
        }
        clearTimeout(state.checkpointTimer);
        const reply = await completeResponse(root, state, 'action', requestId, { action });
        if (!sentEdit && current(state) && root.isConnected && !reply.error && state.config.composer?.autoScroll) {
          state.composerAutoScrollPending = true;
        }
        await applyResponse(root, state, requestId, reply, opener);
        if (current(state) && root.isConnected && !reply.error) {
          finishComposerSend(root, state, form, sentEdit);
        }
      } catch (error) {
        if (current(state)) {
          status(root, error.message || 'Could not complete the action. Your text is still here.', true);
        }
      } finally {
        state.actionExtra = null;
        finish();
        if (current(state) && root.isConnected) syncComposerSend(root, state);
      }
      return;
    }
    if (form !== state.form || state.busy || state.leaving || historyBarrier?.pending || state.queryPending || state.uncertain || state.composing.size) return;
    const action = event.submitter?.value || '';
    const route = state.config.routes.find((item) => components.matchRoutePath(item.path,
      state.config.route.split('?')[0].split('/').map(decodeURIComponent)));
    if (!route?.actions.includes(action)) {
      status(root, 'Choose an available action.', true);
      return;
    }
    const rowButton = event.submitter?.hasAttribute('data-gfw-row-action') && event.submitter;
    if (rowButton) {
      const row = components.listRows(state.config.list).find(item => item.id === rowButton.dataset.gfwRowId);
      if (!row || row.disabled || event.submitter.disabled || ![...(row.leadingActions || []), ...(row.trailingActions || [])].some(item => item.id === action)) return;
    }
    const reorderButton = event.submitter?.hasAttribute('data-gfw-reorder') && event.submitter;
    let actionMove = null;
    if (reorderButton) {
      if (state.config.list?.reorderAction !== action || reorderButton.disabled) return;
      const direction = reorderButton.dataset.gfwReorder;
      const rowId = reorderButton.dataset.gfwRowId;
      const offset = direction === 'up' ? -1 : direction === 'down' ? 1 : 0;
      const neighbor = components.moveNeighbor(state.config.list, rowId, offset);
      const declared = direction === 'up' ? reorderButton.dataset.gfwMoveBefore : reorderButton.dataset.gfwMoveAfter;
      if (!neighbor || neighbor !== declared) return;
      actionMove = direction === 'up' ? { moveBefore: neighbor } : { moveAfter: neighbor };
      state.focusAfterReorder = { rowId, direction };
      pendingReorderFocus = { route: state.config.route, rowId, direction };
    }
    state.actionRow = rowButton ? rowButton.dataset.gfwRowId : reorderButton ? reorderButton.dataset.gfwRowId : '';
    state.actionMove = actionMove;
    const requestId = crypto.randomUUID();
    const opener = event.submitter || document.activeElement;
    const finish = beginResponse(state);
    showFields(state);
    status(root, 'Working…');
    try {
      await state.ready;
      if (!current(state) || !root.isConnected) return;
      if (!rowButton && !reorderButton && isCommitAction(state, action) && typeof state.rendering?.flush === 'function') {
        const flushed = await state.rendering.flush();
        if (!current(state) || !root.isConnected) return;
        if (!flushed) {
          formResult(state, false);
          status(root, 'Could not save changes before continuing.', true);
          return;
        }
      }
      clearTimeout(state.checkpointTimer);
      const reply = await completeResponse(root, state, 'action', requestId, { action });
      await applyResponse(root, state, requestId, reply, opener);
    } catch (error) {
      state.focusAfterReorder = null;
      pendingReorderFocus = null;
      if (current(state)) {
        formResult(state, false);
        status(root, error.message || 'Could not complete the action. Your text is still here.', true);
      }
    } finally {
      state.actionRow = '';
      state.actionMove = null;
      finish();
    }
  }, true);

  const clearAppliedVstyle = (el) => {
    const prev = el?.dataset?.gfwVstyleApplied || el?.getAttribute?.('data-gfw-vstyle') || '';
    if (prev && el.style) {
      for (const decl of prev.split(';')) {
        const colon = decl.indexOf(':');
        if (colon <= 0) continue;
        const prop = decl.slice(0, colon).trim();
        if (!prop) continue;
        if (typeof el.style.removeProperty === 'function') el.style.removeProperty(prop);
        else delete el.style[prop];
      }
    }
    if (el?.dataset) delete el.dataset.gfwVstyleApplied;
    el?.removeAttribute?.('data-gfw-vstyle-applied');
  };

  const syncScreenThemeAttrs = (root, next) => {
    if (!root || !next) return;
    clearAppliedVstyle(root);
    for (const attr of ['data-gfw-themed', 'data-gfw-fullbleed', 'data-gfw-appearance', 'data-gfw-vstyle']) {
      if (next.hasAttribute?.(attr)) root.setAttribute(attr, next.getAttribute(attr));
      else root.removeAttribute?.(attr);
    }
  };

  const hydrateViewStyles = (scope) => {
    if (!scope || typeof scope.querySelectorAll !== 'function') return;
    const apply = (el) => {
      const raw = el.getAttribute?.('data-gfw-vstyle');
      if (!raw || el.dataset?.gfwVstyleApplied === raw) return;
      el.style ||= {};
      for (const decl of raw.split(';')) {
        const colon = decl.indexOf(':');
        if (colon <= 0) continue;
        const prop = decl.slice(0, colon).trim();
        const val = decl.slice(colon + 1).trim();
        if (!prop || !val) continue;
        if (typeof el.style?.setProperty === 'function') el.style.setProperty(prop, val);
        else if (el.style) el.style[prop] = val;
      }
      if (el.dataset) el.dataset.gfwVstyleApplied = raw;
    };
    if (scope.hasAttribute?.('data-gfw-vstyle')) apply(scope);
    for (const el of scope.querySelectorAll('[data-gfw-vstyle]')) apply(el);
  };

  // --- Keyed View-Tree Patching & In-Place DOM Reconciliation (view-patch/v1) ---

  const cloneJSON = (val) => val == null ? val : JSON.parse(JSON.stringify(val));

  const resolveViewPath = (root, path, depth) => {
    let cur = root;
    for (let i = 0; i < depth; i++) {
      const idx = path[i];
      if (!Array.isArray(cur?.children) || idx < 0 || idx >= cur.children.length) return null;
      cur = cur.children[idx];
    }
    return cur;
  };

  const ensureOwnedViewChildren = (parent, owned) => {
    if (!Array.isArray(parent?.children)) return null;
    if (!owned.has(parent.children)) {
      parent.children = parent.children.slice();
      owned.add(parent.children);
    }
    return parent.children;
  };

  const resolveOwnedViewPath = (root, path, depth, owned) => {
    let cur = root;
    for (let i = 0; i < depth; i++) {
      const idx = path[i];
      const kids = ensureOwnedViewChildren(cur, owned);
      if (!kids || idx < 0 || idx >= kids.length) return null;
      let child = kids[idx];
      if (!child || typeof child !== 'object') return null;
      if (!owned.has(child)) {
        child = { ...child };
        kids[idx] = child;
        owned.add(child);
      }
      cur = child;
    }
    return cur;
  };

  // Mirrors Go's omitempty: zero values leave the model, as in a fresh snapshot.
  const setOrDelete = (target, key, value) => {
    if (value === undefined || value === null || value === '' || value === false || value === 0) delete target[key];
    else target[key] = value;
  };

  const applyViewPatch = (base, patch) => {
    if (!base || !patch || typeof patch !== 'object') return null;
    if (patch.replaceRoot) return cloneJSON(patch.replaceRoot);
    const ops = Array.isArray(patch.ops) ? patch.ops : [];
    const owned = new Set();
    let next = { ...base };
    owned.add(next);
    for (const op of ops) {
      if (!op || typeof op !== 'object') return null;
      const path = Array.isArray(op.path) ? op.path : [];
      if (op.op === 'replace') {
        if (!op.node) return null;
        if (path.length === 0) {
          next = cloneJSON(op.node);
          owned.add(next);
          continue;
        }
        const parent = resolveOwnedViewPath(next, path, path.length - 1, owned);
        const kids = ensureOwnedViewChildren(parent, owned);
        const idx = path[path.length - 1];
        if (!kids || idx < 0 || idx >= kids.length) return null;
        const cloned = cloneJSON(op.node);
        kids[idx] = cloned;
        owned.add(cloned);
        continue;
      }
      const target = resolveOwnedViewPath(next, path, path.length, owned);
      if (!target) return null;
      switch (op.op) {
        case 'set-text':
          if (op.text) target.text = op.text; else delete target.text;
          break;
        case 'set-label':
          if (op.label) target.label = op.label; else delete target.label;
          break;
        case 'set-checked':
          if (typeof op.checked !== 'boolean') return null;
          if (op.checked) target.checked = true; else delete target.checked;
          break;
        case 'set-disabled':
          if (typeof op.disabled !== 'boolean') return null;
          if (op.disabled) target.disabled = true; else delete target.disabled;
          break;
        case 'set-style':
          if (op.clearStyle || !op.style) delete target.style; else target.style = cloneJSON(op.style);
          break;
        case 'set-typography':
          if (op.clearTypography || !op.typography) delete target.typography; else target.typography = cloneJSON(op.typography);
          break;
        case 'set-gestures':
          if (op.action) target.action = op.action; else delete target.action;
          if (op.values && Object.keys(op.values).length) target.values = cloneJSON(op.values); else delete target.values;
          if (op.destination) target.destination = op.destination; else delete target.destination;
          if (op.localMutation) target.localMutation = cloneJSON(op.localMutation); else delete target.localMutation;
          if (op.clearGestures || !op.gestures) delete target.gestures; else target.gestures = cloneJSON(op.gestures);
          break;
        case 'set-local-state':
          if (op.localState && typeof op.localState === 'object' && Object.keys(op.localState).length) target.localState = cloneJSON(op.localState);
          else delete target.localState;
          break;
        case 'set-bindings':
          if (op.bindings && typeof op.bindings === 'object') target.bindings = cloneJSON(op.bindings); else delete target.bindings;
          break;
        case 'set-animation':
          if (op.clearAnimation || !op.animation) delete target.animation; else target.animation = cloneJSON(op.animation);
          break;
        case 'set-vector':
          if (op.pathData) target.pathData = op.pathData; else delete target.pathData;
          if (op.tintHex) target.tintHex = op.tintHex; else delete target.tintHex;
          if (op.thickness > 0) target.thickness = op.thickness; else delete target.thickness;
          break;
        case 'set-accessibility':
          if (op.accessibilityLabel) target.accessibilityLabel = op.accessibilityLabel; else delete target.accessibilityLabel;
          if (op.accessibilityHint) target.accessibilityHint = op.accessibilityHint; else delete target.accessibilityHint;
          if (op.accessibilityId) target.accessibilityId = op.accessibilityId; else delete target.accessibilityId;
          break;
        case 'set-image':
          setOrDelete(target, 'imageSource', op.imageSource);
          setOrDelete(target, 'contentMode', op.contentMode);
          setOrDelete(target, 'placeholderHex', op.placeholderHex);
          break;
        case 'set-value':
          setOrDelete(target, 'value', op.value);
          setOrDelete(target, 'placeholder', op.placeholder);
          setOrDelete(target, 'secure', op.secure === true);
          setOrDelete(target, 'keyboard', op.keyboard);
          setOrDelete(target, 'maxLength', op.maxLength > 0 ? op.maxLength : 0);
          setOrDelete(target, 'changeAction', op.changeAction);
          break;
        case 'set-slider':
          for (const key of ['sliderValue', 'min', 'max', 'step']) {
            const value = op[key] === undefined ? 0 : op[key];
            if (typeof value !== 'number' || !Number.isFinite(value)) return null;
            setOrDelete(target, key, value);
          }
          break;
        case 'set-picker':
          if (op.options !== undefined && !Array.isArray(op.options)) return null;
          setOrDelete(target, 'options', op.options?.length ? cloneJSON(op.options) : null);
          setOrDelete(target, 'selected', op.selected);
          break;
        case 'set-open':
          if (typeof op.open !== 'boolean') return null;
          setOrDelete(target, 'open', op.open);
          setOrDelete(target, 'backdropHex', op.backdropHex);
          setOrDelete(target, 'dismissAction', op.dismissAction);
          if (op.dismissLocalMutation) target.dismissLocalMutation = cloneJSON(op.dismissLocalMutation); else delete target.dismissLocalMutation;
          break;
        case 'remove': {
          const kids = ensureOwnedViewChildren(target, owned);
          if (!kids || !Number.isInteger(op.index) || op.index < 0 || op.index >= kids.length) return null;
          kids.splice(op.index, 1);
          if (kids.length === 0) delete target.children;
          break;
        }
        case 'insert': {
          if (!op.node || !Number.isInteger(op.index)) return null;
          const kids = Array.isArray(target.children) ? ensureOwnedViewChildren(target, owned) : [];
          if (op.index < 0 || op.index > kids.length) return null;
          const cloned = cloneJSON(op.node);
          kids.splice(op.index, 0, cloned);
          target.children = kids;
          owned.add(kids);
          owned.add(cloned);
          break;
        }
        case 'reorder': {
          const kids = target.children;
          const order = op.order;
          if (!Array.isArray(kids) || !Array.isArray(order) || order.length !== kids.length) return null;
          const seen = new Set();
          const reordered = [];
          for (const src of order) {
            if (!Number.isInteger(src) || src < 0 || src >= kids.length || seen.has(src)) return null;
            seen.add(src);
            reordered.push(kids[src]);
          }
          target.children = reordered;
          owned.add(reordered);
          break;
        }
        default:
          return null;
      }
    }
    return next;
  };

  // --- view/v1 client-side local state (mirrors nativeui/view_local.go) ---
  // A store keeps each LocalState scope's values by scope key across new
  // screens and patches. resolveLocalView turns Go's tree into the tree the
  // DOM shows: hidden nodes leave it, bindings fill text, checked, selected,
  // open and active styles, and every LocalMutation learns the scope that
  // declares its key.

  const localScopeKey = (node, parent, index) => {
    if (node?.id) return '#' + node.id;
    if (parent === '') return '/';
    return parent === '/' ? '/' + index : parent + '/' + index;
  };
  // localSourcePath is a node's reconcile identity in Go's tree: its parent's
  // path, then "#" and its ID, or "~" and its index among its unkeyed
  // siblings, hidden ones counted. Keyed siblings are not counted, so Go
  // adding or removing one leaves an unkeyed control's path, and its element,
  // as they were.
  const localSourcePath = (parent, seg) => parent === '' ? '/' : (parent === '/' ? '/' : parent + '/') + seg;
  const localInitial = (decl) => ({ type: decl?.type, bool: !!decl?.bool, number: Number(decl?.number || 0), string: String(decl?.string ?? '') });
  const localSame = (a, b) => a.type === b.type && !!a.bool === !!b.bool && Number(a.number || 0) === Number(b.number || 0) &&
    String(a.string ?? '') === String(b.string ?? '');
  const localClamp = (value, decl) => {
    if (value.type !== 'number') return value;
    let n = Math.max(-1e9, Math.min(1e9, Number(value.number) || 0));
    if (typeof decl?.min === 'number') n = Math.max(decl.min, n);
    if (typeof decl?.max === 'number') n = Math.min(decl.max, n);
    return { ...value, number: n };
  };
  const hasLocalState = (node) => !!node?.localState && typeof node.localState === 'object' && Object.keys(node.localState).length > 0;

  const syncLocalStore = (store, root) => {
    const seen = new Set();
    const walk = (node, key) => {
      if (!node || typeof node !== 'object') return;
      if (hasLocalState(node)) {
        seen.add(key);
        let vars = store.scopes.get(key);
        if (!vars) store.scopes.set(key, vars = new Map());
        for (const name of [...vars.keys()]) if (!(name in node.localState)) vars.delete(name);
        for (const [name, decl] of Object.entries(node.localState)) {
          const entry = vars.get(name);
          if (!entry || entry.decl.type !== decl.type) {
            vars.set(name, { decl, value: localInitial(decl) });
            continue;
          }
          if (decl.reconcile === 'server' && !localSame(localInitial(entry.decl), localInitial(decl))) entry.value = localInitial(decl);
          entry.decl = decl;
          entry.value = localClamp(entry.value, decl);
        }
      }
      (Array.isArray(node.children) ? node.children : []).forEach((child, i) => walk(child, localScopeKey(child, key, i)));
    };
    if (root) walk(root, localScopeKey(root, '', 0));
    for (const key of [...store.scopes.keys()]) if (!seen.has(key)) store.scopes.delete(key);
  };

  const localScopeOf = (store, chain, key) => {
    for (let i = chain.length - 1; i >= 0; i--) if (store.scopes.get(chain[i])?.has(key)) return chain[i];
    return '';
  };
  const localEntryOf = (store, chain, key) => store.scopes.get(localScopeOf(store, chain, key))?.get(key) || null;

  const localTruthy = (v) => v.type === 'bool' ? !!v.bool : v.type === 'number' ? Number(v.number) !== 0 : v.type === 'string' ? String(v.string ?? '') !== '' : false;
  const localHolds = (c, v) => {
    switch (c?.op) {
      case 'truthy': return localTruthy(v);
      case 'falsy': return !localTruthy(v);
      case 'eq': case 'neq': {
        const same = v.type === 'bool' ? !!v.bool === !!c.bool : v.type === 'number' ? Number(v.number) === Number(c.number || 0) :
          v.type === 'string' ? String(v.string ?? '') === String(c.string ?? '') : false;
        return same === (c.op === 'eq');
      }
      case 'gt': return v.type === 'number' && Number(v.number) > Number(c.number || 0);
      case 'gte': return v.type === 'number' && Number(v.number) >= Number(c.number || 0);
      case 'lt': return v.type === 'number' && Number(v.number) < Number(c.number || 0);
      case 'lte': return v.type === 'number' && Number(v.number) <= Number(c.number || 0);
    }
    return false;
  };

  // Writes a number as Go's strconv.FormatFloat(x, 'f', -1, 64) does.
  const localNumberText = (n) => {
    const text = String(Number(n));
    if (!/e/i.test(text)) return text;
    const [mantissa, exponent] = text.split(/e/i);
    const negative = mantissa.startsWith('-');
    const bare = mantissa.replace('-', '');
    const dot = bare.indexOf('.');
    const digits = bare.replace('.', '');
    const point = (dot < 0 ? bare.length : dot) + Number(exponent);
    let out;
    if (point <= 0) out = '0.' + '0'.repeat(-point) + digits;
    else if (point >= digits.length) out = digits + '0'.repeat(point - digits.length);
    else out = digits.slice(0, point) + '.' + digits.slice(point);
    return (negative ? '-' : '') + out;
  };
  const localFormat = (v) => v.type === 'bool' ? String(!!v.bool) : v.type === 'number' ? localNumberText(v.number) : String(v.string ?? '');
  const localTemplateToken = /\{\{([A-Za-z0-9_.:-]+)\}\}/g;

  const resolveLocalView = (store, root) => {
    const scoped = (m, chain) => m && typeof m === 'object' ? { ...m, scope: localScopeOf(store, chain, m.key) } : m;
    const resolve = (node, key, chain, source) => {
      if (!node || typeof node !== 'object') return node;
      if (hasLocalState(node)) chain = [...chain, key];
      const out = { ...node, localSourceKey: source };
      const b = node.bindings;
      if (b && typeof b === 'object') {
        if (b.visible) {
          const e = localEntryOf(store, chain, b.visible.key);
          if (e && !localHolds(b.visible, e.value)) return null;
        }
        if (b.textTemplate) {
          const text = String(b.textTemplate).replace(localTemplateToken, (token, name) => {
            const e = localEntryOf(store, chain, name);
            return e ? localFormat(e.value) : token;
          });
          if (node.kind === 'text') setOrDelete(out, 'text', text);
          else setOrDelete(out, 'label', text);
        }
        const bound = (name, type) => {
          if (!name) return null;
          const e = localEntryOf(store, chain, name);
          return e && e.value.type === type ? e.value : null;
        };
        const checked = bound(b.checkedKey, 'bool');
        if (checked) setOrDelete(out, 'checked', !!checked.bool);
        const selected = bound(b.selectedKey, 'string');
        if (selected) setOrDelete(out, 'selected', selected.string);
        const open = bound(b.openKey, 'bool');
        if (open) setOrDelete(out, 'open', !!open.bool);
        if (b.activeWhen) {
          const e = localEntryOf(store, chain, b.activeWhen.key);
          if (e && localHolds(b.activeWhen, e.value)) {
            if (b.activeStyle) out.style = { ...(node.style || {}), ...b.activeStyle };
            if (b.activeTypography) out.typography = { ...(node.typography || {}), ...b.activeTypography };
          }
        }
      }
      if (node.localMutation) out.localMutation = scoped(node.localMutation, chain);
      if (node.dismissLocalMutation) out.dismissLocalMutation = scoped(node.dismissLocalMutation, chain);
      const g = node.gestures;
      if (g && (g.onTap?.localMutation || g.onHold?.localMutation)) {
        out.gestures = { ...g };
        if (g.onTap?.localMutation) out.gestures.onTap = { ...g.onTap, localMutation: scoped(g.onTap.localMutation, chain) };
        if (g.onHold?.localMutation) out.gestures.onHold = { ...g.onHold, localMutation: scoped(g.onHold.localMutation, chain) };
      }
      const a = node.animation;
      if (a && Array.isArray(a.sequence) && a.sequence.length) {
        out.animation = { ...a, sequence: a.sequence.map((step) => step?.onComplete ? { ...step, onComplete: scoped(step.onComplete, chain) } : step) };
        if (a.onComplete) out.animation.onComplete = scoped(a.onComplete, chain);
        if (a.triggerKey) {
          const e = localEntryOf(store, chain, a.triggerKey);
          out.animation.triggerValue = e ? e.value.type + ':' + localFormat(e.value) : '';
        }
      }
      if (Array.isArray(node.children)) {
        const kids = [];
        let unkeyed = 0;
        node.children.forEach((child, i) => {
          const seg = child?.id ? '#' + child.id : '~' + unkeyed++;
          const resolved = resolve(child, localScopeKey(child, key, i), chain, localSourcePath(source, seg));
          if (resolved) kids.push(resolved);
        });
        if (kids.length) out.children = kids; else delete out.children;
      }
      return out;
    };
    return root ? resolve(root, localScopeKey(root, '', 0), [], localSourcePath('', '')) : root;
  };

  const nextLocalValue = (current, m, control) => {
    const next = { ...current };
    switch (m?.op) {
      case 'toggle':
        if (current.type !== 'bool') return null;
        next.bool = !current.bool;
        return next;
      case 'set': {
        const src = control || { type: current.type, bool: !!m.bool, number: Number(m.number || 0), string: String(m.string ?? '') };
        if (src.type !== current.type) return null;
        return { type: current.type, bool: !!src.bool, number: Number(src.number || 0), string: String(src.string ?? '') };
      }
      case 'increment': case 'decrement': {
        if (current.type !== 'number') return null;
        const step = Number(m.number || 0) || 1;
        next.number = Number(current.number) + (m.op === 'decrement' ? -step : step);
        return next;
      }
      case 'cycle': {
        const cycle = Array.isArray(m.cycle) ? m.cycle : [];
        if (current.type !== 'string' || !cycle.length) return null;
        next.string = String(cycle[(cycle.indexOf(current.string) + 1) % cycle.length]);
        return next;
      }
    }
    return null;
  };

  const applyLocalMutation = (store, m, control) => {
    const entry = m && store?.scopes.get(m.scope)?.get(m.key);
    if (!entry) return false;
    let next = nextLocalValue(entry.value, m, control);
    if (!next) return false;
    next = localClamp(next, entry.decl);
    if (localSame(next, entry.value)) return false;
    entry.value = next;
    return true;
  };

  const viewUsesLocal = (node) => !!node && typeof node === 'object' && (hasLocalState(node) || !!node.bindings ||
    (Array.isArray(node.animation?.sequence) && node.animation.sequence.length > 0) ||
    (Array.isArray(node.children) && node.children.some(viewUsesLocal)));

  // Builds the element for model as local state shows it.
  const buildLocalViewElement = (store, model, compsById) => {
    syncLocalStore(store, model);
    return buildViewElement(document, resolveLocalView(store, model), compsById);
  };

  const hydrateLocalView = (root, state, viewRoot) => {
    hydrateViewStyles(viewRoot);
    hydrateViewMotion(viewRoot);
    hydrateViewAccessibility(viewRoot);
    hydrateViewControls(viewRoot);
    syncViewSequences(root, state, viewRoot);
  };

  // Shows a view tree with its own store's values in place.
  const reconcileLocalView = (root, state, viewRoot, model, store) => {
    const comps = state.config.components || [];
    const nextEl = buildLocalViewElement(store, model, Object.fromEntries(comps.map(c => [c.id, c])));
    const focused = document.activeElement;
    const hadFocus = focused && viewRoot.contains(focused);
    const curChild = viewRoot.children?.[0];
    if (curChild) reconcileViewElement(curChild, nextEl);
    else viewRoot.replaceChildren(nextEl);
    hydrateLocalView(root, state, viewRoot);
    if (hadFocus && !focused.isConnected &&
        (!document.activeElement || document.activeElement === document.body || document.activeElement === focused)) {
      viewRoot.setAttribute('tabindex', '-1');
      viewRoot.focus({ preventScroll: true });
    }
    return true;
  };

  const renderLocalView = (root, state) => {
    const viewRoot = root?.querySelector?.('[data-gfw-view]');
    if (!viewRoot || !state?.viewModel) return false;
    return reconcileLocalView(root, state, viewRoot, state.viewModel, state.localStore ||= { scopes: new Map() });
  };

  const renderComposerHeader = (root, state, headerEl, wasNearBottom = false) => {
    const model = state.config.composer?.header;
    if (!model) return false;
    const before = Array.from(headerEl.querySelectorAll('[data-gfw-component]'));
    const oldHeight = headerEl.offsetHeight;
    reconcileLocalView(root, state, headerEl, model, state.composerHeaderStore ||= { scopes: new Map() });
    const after = Array.from(headerEl.querySelectorAll('[data-gfw-component]'));
    if (before.length !== after.length || before.some((el, i) => el !== after[i])) {
      showComponents(root, state, state.config.components || []);
    }
    if (wasNearBottom && oldHeight !== headerEl.offsetHeight) scrollComposerToBottom(root);
    return true;
  };

  const removeComposerHeader = (root, state, headerEl) => {
    state.composerHeaderStore = null;
    if (!headerEl) return;
    const hadComponents = headerEl.querySelector('[data-gfw-component]');
    headerEl.remove();
    if (hadComponents) showComponents(root, state, state.config.components || []);
  };

  const applyViewLocal = (root, state, el, mutation, control) => {
    if (!state) return false;
    const header = el?.closest?.('[data-gfw-composer-header]');
    if (header && state.config.composer?.disabled) return false;
    const store = header ? state.composerHeaderStore : state.localStore;
    if (!applyLocalMutation(store, mutation, control)) return false;
    if (header) renderComposerHeader(root, state, header, isComposerNearBottom(root));
    else renderLocalView(root, state);
    return true;
  };

  // Runs a LocalMutation carried by el in raw, with a control's new value,
  // and shows the result at once. It reports whether a value changed.
  const runViewLocal = (el, raw, control) => {
    if (!raw) return false;
    const root = el?.closest?.('[data-gfw-screen]');
    const state = root && initialized.get(root);
    let m;
    try { m = JSON.parse(raw); } catch (_) { return false; }
    return applyViewLocal(root, state, el, m, control);
  };

  // --- view/v1 animation sequences ---
  // Each step moves the node's pose from where the last step left it; the
  // pose is drawn with the CSS translate, rotate and scale properties and an
  // opacity filter, so it composes with the node's own style transform.

  const seqRest = () => ({ scale: 1, rot: 0, rotY: 0, x: 0, y: 0, opacity: 1 });
  const seqStepMs = (step) => (Number(step?.durationMs) > 0 ? Number(step.durationMs) : 300);
  const seqEaseOut = (t) => 1 - Math.pow(1 - t, 3);
  const seqEaseInOut = (t) => (t < 0.5 ? 4 * t * t * t : 1 - Math.pow(-2 * t + 2, 3) / 2);
  const seqSpring = (t, damping) => {
    if (t <= 0) return 0;
    if (t >= 1) return 1;
    const zeta = Math.max(0.1, Math.min(1, Number(damping) || 0.72));
    const omega = Math.max(12, 6 / zeta);
    if (zeta >= 0.999) return 1 - Math.exp(-omega * t) * (1 + omega * t);
    const wd = omega * Math.sqrt(1 - zeta * zeta);
    return 1 - Math.exp(-zeta * omega * t) * (Math.cos(wd * t) + (zeta * omega / wd) * Math.sin(wd * t));
  };
  const seqTarget = (from, step) => {
    switch (step?.kind) {
      case 'fade-out': return { ...from, opacity: typeof step.opacity === 'number' ? step.opacity : 0 };
      case 'pulse': return { ...from };
      case 'spin': return { ...from, rot: from.rot + (Number(step.rotationDeg) || 360) };
      case 'flip-y': return { ...from, rotY: from.rotY + (Number(step.rotationDeg) || 360) };
    }
    return { scale: Number(step?.scale) || 1, rot: Number(step?.rotationDeg) || 0, rotY: from.rotY,
      x: Number(step?.offsetX) || 0, y: Number(step?.offsetY) || 0, opacity: typeof step?.opacity === 'number' ? step.opacity : 1 };
  };
  const seqLerp = (a, b, e) => a + (b - a) * e;
  const seqSample = (from, to, step, t) => {
    const out = { ...to };
    if (step.kind === 'pulse') {
      out.scale = from.scale * (1 + ((Number(step.scale) || 1.15) - 1) * Math.sin(Math.PI * t));
      return out;
    }
    let e = t;
    if (step.kind === 'spring') e = seqSpring(t, step.damping);
    else if (step.kind === 'ease-out' || step.kind === 'fade-out') e = seqEaseOut(t);
    else if (step.kind === 'ease-in-out' || step.kind === 'flip-y') e = seqEaseInOut(t);
    for (const k of ['scale', 'rot', 'rotY', 'x', 'y', 'opacity']) out[k] = seqLerp(from[k], to[k], e);
    out.scale = Math.max(0, out.scale);
    out.opacity = Math.max(0, Math.min(1, out.opacity));
    return out;
  };
  // seqPoseAt is the pose of a sequence at elapsed ms and how many steps
  // have ended by then.
  const seqPoseAt = (steps, elapsed) => {
    let pose = seqRest();
    let at = 0;
    for (let i = 0; i < steps.length; i++) {
      const step = steps[i];
      const start = at + Math.max(0, Number(step.delayMs) || 0);
      const end = start + seqStepMs(step);
      const to = seqTarget(pose, step);
      if (elapsed < end) return { pose: elapsed <= start ? pose : seqSample(pose, to, step, (elapsed - start) / (end - start)), done: i };
      pose = to;
      at = end;
    }
    return { pose, done: steps.length };
  };
  const seqFinalPose = (steps) => seqPoseAt(steps, Infinity).pose;

  const seqApplyPose = (el, pose) => {
    const style = el.style || (el.style = {});
    const set = (name, value) => {
      if (typeof style.setProperty === 'function') {
        if (value) style.setProperty(name, value); else style.removeProperty(name);
      } else if (value) style[name] = value;
      else delete style[name];
    };
    const flip = Math.cos(pose.rotY * Math.PI / 180);
    const moved = pose.x || pose.y;
    set('translate', moved ? `${pose.x.toFixed(2)}px ${pose.y.toFixed(2)}px` : '');
    set('rotate', pose.rot ? `${(pose.rot % 360).toFixed(2)}deg` : '');
    set('scale', pose.scale !== 1 || Math.abs(flip - 1) > 1e-6 ? `${(pose.scale * flip).toFixed(4)} ${pose.scale.toFixed(4)}` : '');
    set('filter', pose.opacity < 1 ? `opacity(${pose.opacity.toFixed(3)})` : '');
  };

  const seqNow = () => (typeof performance !== 'undefined' && typeof performance.now === 'function' ? performance.now() : Date.now());
  const seqFrame = (fn) => (typeof requestAnimationFrame === 'function' ? requestAnimationFrame(fn) : setTimeout(fn, 16));
  const seqStates = new WeakMap();
  const seqReduced = () => typeof window.matchMedia === 'function' && !!window.matchMedia('(prefers-reduced-motion: reduce)')?.matches;

  // Sends a sequence's completion action, after any action in flight.
  const sendSeqAction = (root, state, run) => {
    const { anim, el } = run;
    const send = () => {
      if (seqStates.get(el) !== run || !current(state) || !root.isConnected) return;
      if (state.busy) {
        setTimeout(send, 50);
        return;
      }
      void dispatchViewAction(root, state, anim.onCompleteAction, { ...(anim.onCompleteValues || {}) }, el);
    };
    send();
  };

  // Fires the completions of steps [from, to) and, when the last step is
  // among them, the animation's own.
  const seqComplete = (root, state, run, from, to) => {
    const { anim, el } = run;
    const steps = anim.sequence;
    for (let i = from; i < to; i++) {
      if (steps[i]?.onComplete) runViewLocalIn(root, state, el, steps[i].onComplete);
    }
    if (to >= steps.length && from < to) {
      if (anim.onComplete) runViewLocalIn(root, state, el, anim.onComplete);
      if (run.anim.onCompleteAction) sendSeqAction(root, state, run);
    }
  };

  const runViewLocalIn = (root, state, el, m) => {
    if (current(state) && el.isConnected) applyViewLocal(root, state, el, m, null);
  };

  const startSequence = (root, state, el, run) => {
    run.token = {};
    run.ran = true;
    const token = run.token;
    const steps = run.anim.sequence;
    if (seqReduced()) {
      const final = seqFinalPose(steps);
      seqApplyPose(el, { ...seqRest(), opacity: final.opacity });
      run.token = null;
      run.pending = token;
      setTimeout(() => {
        if (run.pending !== token || !current(state)) return;
        run.pending = null;
        seqComplete(root, state, run, 0, steps.length);
      }, 0);
      return;
    }
    run.pending = null;
    const started = seqNow();
    let fired = 0;
    const frame = () => {
      if (run.token !== token) return;
      if (!el.isConnected || !current(state)) {
        run.token = null;
        return;
      }
      const { pose, done } = seqPoseAt(steps, seqNow() - started);
      seqApplyPose(el, pose);
      if (done > fired) {
        const from = fired;
        fired = done;
        seqComplete(root, state, run, from, done);
      }
      if (fired < steps.length) {
        if (run.token === token) seqFrame(frame);
      } else if (run.token === token) {
        run.token = null;
      }
    };
    seqApplyPose(el, seqRest());
    seqFrame(frame);
  };

  // Starts each sequence that appeared, changed or whose trigger moved,
  // and keeps the others where they are.
  const syncViewSequences = (root, state, viewRoot) => {
    if (typeof viewRoot?.querySelectorAll !== 'function') return;
    for (const el of viewRoot.querySelectorAll('[data-gfw-seq]')) {
      let anim;
      try { anim = JSON.parse(el.getAttribute('data-gfw-seq')); } catch (_) { continue; }
      if (!Array.isArray(anim?.sequence) || !anim.sequence.length) continue;
      const { triggerValue = '', ...rest } = anim;
      const spec = JSON.stringify(rest);
      const prev = seqStates.get(el);
      if (!prev) {
        const run = { anim, spec, trigger: triggerValue, el, token: null };
        seqStates.set(el, run);
        if (!anim.triggerKey) startSequence(root, state, el, run);
        continue;
      }
      prev.anim = anim;
      if (prev.spec !== spec) {
        prev.spec = spec;
        prev.trigger = triggerValue;
        prev.token = prev.pending = null;
        prev.ran = false;
        if (anim.triggerKey) seqApplyPose(el, seqRest());
        else startSequence(root, state, el, prev);
      } else if (anim.triggerKey && prev.trigger !== triggerValue) {
        prev.trigger = triggerValue;
        prev.pending = null;
        startSequence(root, state, el, prev);
      } else if (!prev.token) {
        // A finished sequence keeps its final pose across updates; one
        // waiting for its trigger stays at rest.
        const final = seqFinalPose(anim.sequence);
        if (!prev.ran) seqApplyPose(el, seqRest());
        else seqApplyPose(el, seqReduced() ? { ...seqRest(), opacity: final.opacity } : final);
      }
    }
  };

  const cssFillFromModel = (f) => {
    if (!f) return '';
    if (f.solidHex) return f.solidHex;
    if (f.gradient && Array.isArray(f.gradient.stops) && f.gradient.stops.length >= 2) {
      const stops = f.gradient.stops.map(s => `${s.colorHex} ${(Number(s.location || 0) * 100).toFixed(1)}%`).join(', ');
      if (f.gradient.kind === 'radial') return `radial-gradient(circle, ${stops})`;
      return `linear-gradient(${Number(f.gradient.angleDeg || 0).toFixed(1)}deg, ${stops})`;
    }
    return '';
  };

  const cssAlignFromModel = (a) => (a === 'leading' ? 'flex-start' : a === 'trailing' ? 'flex-end' : a === 'center' ? 'center' : a === 'stretch' ? 'stretch' : '');
  const cssJustifyFromModel = (j) => (j === 'start' ? 'flex-start' : j === 'center' ? 'center' : j === 'end' ? 'flex-end' : j === 'space-between' ? 'space-between' : '');

  // Mirrors applyViewAccessibility in view.go. A tap or hold node with no nested
  // controls and no other actions is one role="button"; one that also holds
  // controls, or offers hold beside tap, drag and drop, or snap points, is a
  // role="group" host that hydrateViewAccessibility gives an actions bar.
  const viewControlKinds = ['button', 'switch', 'text-input', 'slider', 'picker'];
  const viewHasNestedControl = (node) => (node.children || []).some((child) => {
    if (['button', 'switch', 'slot', 'scroll', 'text-input', 'slider', 'picker', 'overlay'].includes(child.kind)) return true;
    const g = child.gestures;
    if (g && (g.onTap || g.onHold || g.onScrub || g.draggable || g.motion)) return true;
    return viewHasNestedControl(child);
  });

  const viewOffersSnaps = (motion) => !!motion && motion.axis !== 'press' && Array.isArray(motion.snapPoints) && motion.snapPoints.length > 0;

  const applyViewAccessibilityAttrs = (node, kind, attrs) => {
    const g = node.gestures || {};
    const control = viewControlKinds.includes(kind);
    const primary = !control && !!(g.onTap || g.onHold);
    const extra = !control && !!((g.onTap && g.onHold) || g.onScrub || g.draggable || viewOffersSnaps(g.motion));
    const gestured = !!(g.onTap || g.onHold || g.onScrub || g.draggable || g.motion || g.dropTarget);
    const label = String(node.accessibilityLabel || '').trim();
    let role = '';
    if ((primary || extra) && (extra || viewHasNestedControl(node))) {
      role = 'group';
      attrs['data-gfw-a11y-host'] = '';
    } else if (primary) {
      role = 'button';
      attrs.tabindex = '0';
    } else if ((kind === 'vector' || kind === 'image') && label) {
      role = 'img';
    }
    if (role) attrs.role = role;
    if ((kind === 'vector' || kind === 'image') && !label && !gestured) attrs['aria-hidden'] = 'true';
    if ((kind === 'divider' || kind === 'spacer') && !label) attrs['aria-hidden'] = 'true';
    if (node.disabled && !control && gestured) {
      attrs['data-gfw-vdisabled'] = '';
      if (role === 'button' || role === 'group') attrs['aria-disabled'] = 'true';
    }
    if (node.checked && !control) {
      if (role === 'button') attrs['aria-pressed'] = 'true';
      else if (role === 'group') attrs['data-gfw-vchecked'] = '';
    }
    if (node.accessibilityHint && kind !== 'switch') {
      if (role === 'group') attrs['data-gfw-vhint'] = node.accessibilityHint;
      else attrs['aria-description'] = node.accessibilityHint;
    }
  };

  const buildViewElement = (doc, node, compsById) => {
    const kind = node.kind || 'box';
    const classes = ['gfw-v', `gfw-v-${kind}`];
    const attrs = { 'data-gfw-vkind': kind };
    if (node.id) attrs['data-gfw-vid'] = node.id;
    else if (node.localSourceKey) attrs['data-gfw-local-source'] = node.localSourceKey;
    if (node.accessibilityLabel) attrs['aria-label'] = node.accessibilityLabel;
    if (node.accessibilityId) attrs['data-testid'] = node.accessibilityId;
    const sequence = Array.isArray(node.animation?.sequence) && node.animation.sequence.length > 0;
    if (sequence) attrs['data-gfw-seq'] = JSON.stringify(node.animation);
    else if (node.animation?.kind) classes.push(`gfw-anim-${node.animation.kind}`);
    if (node.localMutation) attrs['data-gfw-local'] = JSON.stringify(node.localMutation);

    const styles = [];
    if (node.animation && !sequence) {
      if (node.animation.durationMs > 0) styles.push(`animation-duration:${node.animation.durationMs}ms`);
      if (node.animation.delayMs > 0) styles.push(`animation-delay:${node.animation.delayMs}ms`);
    }
    if (kind === 'vstack' || kind === 'hstack') {
      styles.push('display:flex', `flex-direction:${kind === 'vstack' ? 'column' : 'row'}`);
      if (node.spacing > 0) styles.push(`gap:${Number(node.spacing).toFixed(2)}px`);
      const a = cssAlignFromModel(node.align);
      if (a) styles.push(`align-items:${a}`);
      const j = cssJustifyFromModel(node.justify);
      if (j) styles.push(`justify-content:${j}`);
    } else if (kind === 'zstack') {
      styles.push('display:grid');
      const alignMap = {
        center: ['place-items:center'],
        leading: ['align-items:center', 'justify-items:start'],
        trailing: ['align-items:center', 'justify-items:end'],
        top: ['align-items:start', 'justify-items:center'],
        bottom: ['align-items:end', 'justify-items:center'],
        'top-leading': ['align-items:start', 'justify-items:start'],
        'top-trailing': ['align-items:start', 'justify-items:end'],
        'bottom-leading': ['align-items:end', 'justify-items:start'],
        'bottom-trailing': ['align-items:end', 'justify-items:end'],
      };
      if (alignMap[node.align]) styles.push(...alignMap[node.align]);
    } else if (kind === 'scroll') {
      attrs['data-gfw-scroll-id'] = node.id || '';
      if (node.axis === 'horizontal') {
        attrs['data-gfw-scroll-axis'] = 'horizontal';
        styles.push('display:flex', 'flex-direction:row', 'overflow-x:auto');
      }
      else styles.push('display:flex', 'flex-direction:column', 'overflow-y:auto');
      if (node.spacing > 0) styles.push(`gap:${Number(node.spacing).toFixed(2)}px`);
    } else if (kind === 'grid') {
      styles.push('display:grid');
      if (node.columns > 0) styles.push(`grid-template-columns:repeat(${node.columns},minmax(0,1fr))`);
      else styles.push(`grid-template-columns:repeat(auto-fill,minmax(min(${Number(node.minItemWidth || 0).toFixed(2)}px,100%),1fr))`);
      const columnGap = node.columnSpacing > 0 ? node.columnSpacing : node.spacing;
      if (node.spacing > 0) styles.push(`row-gap:${Number(node.spacing).toFixed(2)}px`);
      if (columnGap > 0) styles.push(`column-gap:${Number(columnGap).toFixed(2)}px`);
    } else if (kind === 'image') {
      if (node.placeholderHex) styles.push(`--gfw-image-placeholder:${node.placeholderHex}`);
      if (node.tintHex) styles.push(`--gfw-image-tint:${node.tintHex}`);
    } else if (kind === 'slider' || kind === 'picker') {
      if (node.tintHex) styles.push(`accent-color:${node.tintHex}`, `--gfw-control-tint:${node.tintHex}`);
    } else if (kind === 'overlay') {
      if (node.backdropHex) styles.push(`--gfw-overlay-backdrop:${node.backdropHex}`);
    } else if (kind === 'divider') {
      const t = node.thickness > 0 ? node.thickness : 1;
      styles.push(`--gfw-divider-thickness:${Number(t).toFixed(2)}px`, `background:${node.tintHex || 'rgba(255,255,255,0.16)'}`);
    }

    if (node.style) {
      const s = node.style;
      const bg = cssFillFromModel(s.background);
      if (bg) styles.push(`background:${bg}`);
      if (s.blur) styles.push('backdrop-filter:blur(16px)', '-webkit-backdrop-filter:blur(16px)');
      if (s.border) {
        if (s.border.radius > 0) styles.push(`border-radius:${Number(s.border.radius).toFixed(2)}px`);
        const bc = s.border.colorHex || s.border.gradient?.stops?.[0]?.colorHex || '';
        if (s.border.width > 0 && bc) styles.push(`border:${Number(s.border.width).toFixed(2)}px solid ${bc}`);
      }
      if (s.shadow) styles.push(`box-shadow:${Number(s.shadow.dx || 0).toFixed(1)}px ${Number(s.shadow.dy || 0).toFixed(1)}px ${Number(s.shadow.radius || 0).toFixed(1)}px ${s.shadow.colorHex || '#000'}`);
      if (s.safeArea) {
        attrs['data-gfw-safe-area'] = 'true';
        const p = s.padding || {};
        styles.push(
          `padding-top:calc(${Number(p.top || 0).toFixed(2)}px + max(env(safe-area-inset-top, 0px), var(--gfw-titlebar-height, 0px)))`,
          `padding-right:calc(${Number(p.trailing || 0).toFixed(2)}px + env(safe-area-inset-right, 0px))`,
          `padding-bottom:calc(${Number(p.bottom || 0).toFixed(2)}px + env(safe-area-inset-bottom, 0px))`,
          `padding-left:calc(${Number(p.leading || 0).toFixed(2)}px + env(safe-area-inset-left, 0px))`
        );
      } else if (s.padding) {
        styles.push(`padding:${Number(s.padding.top || 0).toFixed(2)}px ${Number(s.padding.trailing || 0).toFixed(2)}px ${Number(s.padding.bottom || 0).toFixed(2)}px ${Number(s.padding.leading || 0).toFixed(2)}px`);
      }
      if (s.flex > 0) styles.push(`flex:${Number(s.flex).toFixed(2)}`);
      if (s.width > 0) styles.push(`width:${Number(s.width).toFixed(2)}px`);
      if (s.height > 0) styles.push(`height:${Number(s.height).toFixed(2)}px`);
      if (s.minWidth > 0) styles.push(`min-width:${Number(s.minWidth).toFixed(2)}px`);
      if (s.minHeight > 0) styles.push(`min-height:${Number(s.minHeight).toFixed(2)}px`);
      if (s.maxWidth > 0) styles.push(`max-width:${Number(s.maxWidth).toFixed(2)}px`);
      if (s.maxHeight > 0) styles.push(`max-height:${Number(s.maxHeight).toFixed(2)}px`);
      if (s.opacity != null) styles.push(`opacity:${Number(s.opacity).toFixed(3)}`);
      const xforms = [];
      if (s.offsetX || s.offsetY) xforms.push(`translate(${Number(s.offsetX || 0).toFixed(2)}px, ${Number(s.offsetY || 0).toFixed(2)}px)`);
      if (s.rotationDeg) xforms.push(`rotate(${Number(s.rotationDeg).toFixed(1)}deg)`);
      if (s.scale > 0 && s.scale !== 1) xforms.push(`scale(${Number(s.scale).toFixed(3)})`);
      if (xforms.length) styles.push(`transform:${xforms.join(' ')}`);
      if (s.clipToBounds) styles.push('overflow:hidden');
      if (s.ignoreHitTest) styles.push('pointer-events:none');
      if (s.aspectRatio > 0) styles.push(`aspect-ratio:${Number(s.aspectRatio).toFixed(4)}`);
      if (s.widthFraction > 0) styles.push(`width:${(Number(s.widthFraction) * 100).toFixed(3)}%`);
      if (s.heightFraction > 0) styles.push(`height:${(Number(s.heightFraction) * 100).toFixed(3)}%`);
      if (s.clipShape === 'circle') styles.push('border-radius:50%', 'overflow:hidden');
      else if (s.clipShape === 'capsule') styles.push('border-radius:9999px', 'overflow:hidden');
      else if (s.clipShape === 'rounded-rect') styles.push(`border-radius:${Number(s.border?.radius > 0 ? s.border.radius : 12).toFixed(2)}px`, 'overflow:hidden');
    }

    if (node.typography) {
      const t = node.typography;
      if (t.size > 0) styles.push(`font-size:${Number(t.size).toFixed(1)}px`);
      const wMap = { bold: '700', heavy: '800', semibold: '600', medium: '500', regular: '400' };
      if (wMap[t.weight]) styles.push(`font-weight:${wMap[t.weight]}`);
      if (t.colorHex) styles.push(`color:${t.colorHex}`);
      if (t.tabular) styles.push('font-variant-numeric:tabular-nums');
      if (t.monospace) styles.push('font-family:ui-monospace,SFMono-Regular,Menlo,monospace');
      if (t.tracking) styles.push(`letter-spacing:${Number(t.tracking).toFixed(2)}px`);
      if (t.align === 'center' || t.align === 'leading' || t.align === 'trailing') {
        styles.push(`text-align:${t.align === 'leading' ? 'left' : t.align === 'trailing' ? 'right' : 'center'}`);
      }
    }

    applyViewAccessibilityAttrs(node, kind, attrs);
    if (node.gestures) {
      const g = node.gestures;
      if (g.onTap) {
        attrs['data-gfw-view-action'] = g.onTap.action || '';
        if (g.onTap.localMutation) attrs['data-gfw-tap-local'] = JSON.stringify(g.onTap.localMutation);
        if (g.onTap.values && Object.keys(g.onTap.values).length) attrs['data-gfw-view-values'] = JSON.stringify(g.onTap.values);
        if (g.onTap.guardInset > 0) attrs['data-gfw-guard-inset'] = Number(g.onTap.guardInset).toFixed(2);
        if (g.onTap.guardInsets) {
          const gi = g.onTap.guardInsets;
          attrs['data-gfw-guard-insets'] = `${Number(gi.top || 0).toFixed(2)},${Number(gi.leading || 0).toFixed(2)},${Number(gi.bottom || 0).toFixed(2)},${Number(gi.trailing || 0).toFixed(2)}`;
        }
        if (g.onTap.flashHex) {
          attrs['data-gfw-flash-hex'] = g.onTap.flashHex;
          styles.push('position:relative');
        }
        styles.push('cursor:pointer');
      }
      if (g.onHold) {
        attrs['data-gfw-hold-action'] = g.onHold.action || '';
        if (g.onHold.localMutation) attrs['data-gfw-hold-local'] = JSON.stringify(g.onHold.localMutation);
        if (g.onHold.values && Object.keys(g.onHold.values).length) attrs['data-gfw-hold-values'] = JSON.stringify(g.onHold.values);
        attrs['data-gfw-hold-delay'] = String(g.onHold.delayMs > 0 ? g.onHold.delayMs : 380);
        if (g.onHold.repeatMs > 0) attrs['data-gfw-hold-repeat'] = String(g.onHold.repeatMs);
        attrs['data-gfw-hold-cancel'] = Number(g.onHold.dragCancelPt > 0 ? g.onHold.dragCancelPt : 20).toFixed(2);
        styles.push('cursor:pointer');
      }
      if (g.onScrub) {
        attrs['data-gfw-scrub'] = JSON.stringify(g.onScrub);
        styles.push('position:relative', 'touch-action:none');
      }
      if (g.draggable) {
        attrs['data-gfw-draggable'] = g.draggable.payload || '';
        if (g.draggable.swirlMultiply) {
          attrs['data-gfw-swirl-multiply'] = 'true';
          attrs['data-gfw-swirl-max'] = String(g.draggable.swirlMax > 0 ? g.draggable.swirlMax : 20);
        }
        if (g.draggable.multiTouchRemove) attrs['data-gfw-multi-remove'] = 'true';
        if (g.draggable.excludeTargetId) attrs['data-gfw-exclude-target'] = g.draggable.excludeTargetId;
        if (g.draggable.previewTintHex) attrs['data-gfw-preview-tint'] = g.draggable.previewTintHex;
        if (g.draggable.holdDelayMs > 0) attrs['data-gfw-drag-hold'] = String(g.draggable.holdDelayMs);
        if (g.draggable.snapshotSource) attrs['data-gfw-drag-snapshot'] = 'true';
        if (g.draggable.edgeScroll) attrs['data-gfw-drag-edge-scroll'] = 'true';
        if (g.draggable.moveLabel) attrs['data-gfw-move-label'] = g.draggable.moveLabel;
        if (g.draggable.cancelLabel) attrs['data-gfw-cancel-label'] = g.draggable.cancelLabel;
        if (g.draggable.moveHint) attrs['data-gfw-move-hint'] = g.draggable.moveHint;
      }
      if (g.dropTarget) {
        attrs['data-gfw-droptarget'] = g.dropTarget.action || '';
        if (node.id) attrs['data-gfw-drop-id'] = node.id;
        if (g.dropTarget.values && Object.keys(g.dropTarget.values).length) attrs['data-gfw-drop-values'] = JSON.stringify(g.dropTarget.values);
        if (g.dropTarget.banner) attrs['data-gfw-drop-banner'] = g.dropTarget.banner;
        if (g.dropTarget.highlightTintHex) attrs['data-gfw-drop-tint'] = g.dropTarget.highlightTintHex;
        if (g.dropTarget.positions) attrs['data-gfw-drop-positions'] = JSON.stringify(g.dropTarget.positions);
      }
      if (g.motion) {
        attrs['data-gfw-motion'] = JSON.stringify(g.motion);
        if (g.motion.axis === 'x') styles.push('touch-action:pan-y', 'cursor:grab');
        else if (g.motion.axis === 'y') styles.push('touch-action:pan-x', 'cursor:grab');
        else if (g.motion.axis === 'both') styles.push('touch-action:none', 'cursor:grab');
        else if (g.motion.axis === 'press') styles.push('cursor:pointer');
      }
    }

    attrs.class = classes.join(' ');
    if (styles.length) attrs['data-gfw-vstyle'] = styles.join(';');

    const applyAttrs = (el, map) => {
      for (const [k, v] of Object.entries(map)) el.setAttribute(k, v);
      return el;
    };

    if (kind === 'text') {
      const el = applyAttrs(doc.createElement('div'), attrs);
      el.textContent = node.text || '';
      return el;
    }
    const built = buildViewControl(doc, node, kind, attrs, applyAttrs, compsById);
    if (built) return built;
    if (kind === 'badge') {
      const el = applyAttrs(doc.createElement('span'), attrs);
      el.textContent = node.label || '';
      return el;
    }
    if (kind === 'divider' || kind === 'spacer') {
      return applyAttrs(doc.createElement('div'), attrs);
    }
    if (kind === 'button') {
      if (node.destination) {
        attrs.href = node.destination;
        attrs['data-gfw-view-dest'] = node.destination;
        const a = applyAttrs(doc.createElement('a'), attrs);
        a.textContent = node.label || '';
        return a;
      }
      attrs.type = 'button';
      if (node.action || node.localMutation) {
        attrs['data-gfw-view-action'] = node.action || '';
        if (node.values && Object.keys(node.values).length) attrs['data-gfw-view-values'] = JSON.stringify(node.values);
      }
      if (node.disabled) attrs.disabled = '';
      const btn = applyAttrs(doc.createElement('button'), attrs);
      btn.textContent = node.label || '';
      return btn;
    }
    if (kind === 'switch') {
      delete attrs['aria-label'];
      const lbl = applyAttrs(doc.createElement('label'), attrs);
      const span = doc.createElement('span');
      span.setAttribute('aria-hidden', 'true');
      span.textContent = node.label || '';
      const input = doc.createElement('input');
      input.setAttribute('type', 'checkbox');
      // The input carries the name, so the visible text is read once with the state.
      input.setAttribute('role', 'switch');
      const switchName = String(node.accessibilityLabel || '').trim() || String(node.label || '').trim();
      if (switchName) input.setAttribute('aria-label', switchName);
      if (node.accessibilityHint) input.setAttribute('aria-description', node.accessibilityHint);
      if (node.checked) {
        input.setAttribute('checked', '');
        input.checked = true;
      }
      if (node.disabled) input.setAttribute('disabled', '');
      if (node.action || node.localMutation) {
        input.setAttribute('data-gfw-view-switch', node.action || '');
        if (node.values && Object.keys(node.values).length) input.setAttribute('data-gfw-view-values', JSON.stringify(node.values));
      }
      if (node.localMutation) {
        delete attrs['data-gfw-local'];
        lbl.removeAttribute('data-gfw-local');
        input.setAttribute('data-gfw-local', JSON.stringify(node.localMutation));
      }
      lbl.append(span, input);
      return lbl;
    }
    if (kind === 'vector') {
      const el = applyAttrs(doc.createElement('div'), attrs);
      const svg = doc.createElementNS('http://www.w3.org/2000/svg', 'svg');
      svg.setAttribute('viewBox', '0 0 24 24');
      svg.setAttribute('aria-hidden', 'true');
      const path = doc.createElementNS('http://www.w3.org/2000/svg', 'path');
      path.setAttribute('d', node.pathData || '');
      const tint = node.tintHex || '#F8FAFC';
      if (node.thickness > 0) {
        path.setAttribute('fill', 'none');
        path.setAttribute('stroke', tint);
        path.setAttribute('stroke-width', Number(node.thickness).toFixed(2));
        path.setAttribute('stroke-linecap', 'round');
        path.setAttribute('stroke-linejoin', 'round');
      } else {
        path.setAttribute('fill', tint);
      }
      svg.append(path);
      el.append(svg);
      return el;
    }
    if (kind === 'slot') {
      const el = applyAttrs(doc.createElement('div'), attrs);
      const comp = compsById?.[node.componentId];
      if (comp) {
        const host = doc.createElement('div');
        host.setAttribute('data-gfw-component', comp.id);
        host.setAttribute('data-gfw-component-name', comp.name);
        host.textContent = 'Loading component…';
        el.append(host);
      }
      return el;
    }
    const el = applyAttrs(doc.createElement('div'), attrs);
    for (const child of (node.children || [])) {
      el.append(buildViewElement(doc, child, compsById));
    }
    return el;
  };

  // --- view/v1 images, text inputs, sliders, pickers and overlays ---
  // Mirrors imageMarkup, textInputMarkup, sliderMarkup, pickerMarkup and
  // overlayMarkup in view.go.

  const viewControlName = (node) => String(node.accessibilityLabel || '').trim() || String(node.label || '').trim();
  const viewImageURL = (source) => source.startsWith('asset:') ? 'assets/' + source.slice(6) : source;
  const viewNumber = (value) => String(Number(value || 0));
  const viewValuesAttr = (attrs, key, values) => {
    if (values && Object.keys(values).length) attrs[key] = JSON.stringify(values);
  };
  const viewInputModes = { number: 'numeric', decimal: 'decimal', email: 'email', phone: 'tel', url: 'url', search: 'search' };
  const viewInputTypes = { email: 'email', phone: 'tel', url: 'url', search: 'search' };

  const buildViewControl = (doc, node, kind, attrs, applyAttrs, compsById) => {
    if (kind === 'image') {
      attrs['data-gfw-image-fit'] = node.contentMode || 'contain';
      const source = node.imageSource || '';
      if (!source) {
        attrs['data-gfw-image-state'] = 'empty';
        return applyAttrs(doc.createElement('div'), attrs);
      }
      attrs['data-gfw-image-state'] = 'loading';
      if (node.tintHex) {
        attrs['data-gfw-image-mask'] = viewImageURL(source);
        const el = applyAttrs(doc.createElement('div'), attrs);
        el.append(applyAttrs(doc.createElement('span'), { class: 'gfw-image-mask', 'aria-hidden': 'true' }));
        return el;
      }
      const img = { src: viewImageURL(source), alt: '', decoding: 'async', draggable: 'false', 'data-gfw-image': '' };
      if (!source.startsWith('data:')) {
        img.loading = 'lazy';
        img.referrerpolicy = 'no-referrer';
      }
      const el = applyAttrs(doc.createElement('div'), attrs);
      el.append(applyAttrs(doc.createElement('img'), img));
      return el;
    }
    if (kind === 'text-input') {
      const name = viewControlName(node);
      if (name) attrs['aria-label'] = name;
      if (node.placeholder) attrs.placeholder = node.placeholder;
      // Go counts maxLength in code points; the maxlength attribute counts
      // UTF-16 units, so fitViewInput enforces it instead.
      if (node.maxLength > 0) attrs['data-gfw-max-length'] = String(node.maxLength);
      if (node.disabled) attrs.disabled = '';
      attrs['data-gfw-view-input'] = node.action || '';
      if (node.changeAction) attrs['data-gfw-view-change'] = node.changeAction;
      viewValuesAttr(attrs, 'data-gfw-view-values', node.values);
      attrs.autocomplete = 'off';
      if (viewInputModes[node.keyboard]) attrs.inputmode = viewInputModes[node.keyboard];
      if (node.keyboard === 'search') attrs.enterkeyhint = 'search';
      if (node.multiline) {
        attrs.rows = '3';
        const area = applyAttrs(doc.createElement('textarea'), attrs);
        area.textContent = node.value || '';
        area.value = node.value || '';
        return area;
      }
      attrs.type = node.secure ? 'password' : (viewInputTypes[node.keyboard] || 'text');
      if (node.secure) attrs.autocomplete = 'current-password';
      if (node.value) attrs.value = node.value;
      const input = applyAttrs(doc.createElement('input'), attrs);
      input.value = node.value || '';
      return input;
    }
    if (kind === 'slider') {
      const name = viewControlName(node);
      if (name) attrs['aria-label'] = name;
      Object.assign(attrs, { type: 'range', min: viewNumber(node.min), max: viewNumber(node.max), value: viewNumber(node.sliderValue),
        step: node.step > 0 ? viewNumber(node.step) : 'any' });
      if (node.disabled) attrs.disabled = '';
      attrs['data-gfw-view-slider'] = node.action || '';
      viewValuesAttr(attrs, 'data-gfw-view-values', node.values);
      const input = applyAttrs(doc.createElement('input'), attrs);
      input.value = viewNumber(node.sliderValue);
      return input;
    }
    if (kind === 'picker') {
      const name = viewControlName(node);
      const options = Array.isArray(node.options) ? node.options : [];
      viewValuesAttr(attrs, 'data-gfw-view-values', node.values);
      if (node.pickerStyle === 'menu') {
        if (name) attrs['aria-label'] = name;
        if (node.disabled) attrs.disabled = '';
        attrs['data-gfw-view-select'] = node.action || '';
        const select = applyAttrs(doc.createElement('select'), attrs);
        if (!node.selected) {
          const blank = applyAttrs(doc.createElement('option'), { value: '', selected: '', disabled: '' });
          blank.textContent = 'Choose…';
          select.append(blank);
        }
        for (const option of options) {
          const optionAttrs = { value: option.value };
          if (option.value === node.selected) optionAttrs.selected = '';
          const el = applyAttrs(doc.createElement('option'), optionAttrs);
          el.textContent = option.label;
          select.append(el);
        }
        select.value = node.selected || '';
        return select;
      }
      attrs.role = 'radiogroup';
      if (name) attrs['aria-label'] = name;
      if (node.disabled) attrs['aria-disabled'] = 'true';
      attrs['data-gfw-view-picker'] = node.action || '';
      const group = applyAttrs(doc.createElement('div'), attrs);
      const focusable = node.selected || options[0]?.value;
      for (const option of options) {
        const b = { type: 'button', role: 'radio', class: 'gfw-v-segment', 'data-gfw-pick-value': option.value,
          'aria-checked': option.value === node.selected ? 'true' : 'false', tabindex: option.value === focusable ? '0' : '-1' };
        if (node.disabled) b.disabled = '';
        const button = applyAttrs(doc.createElement('button'), b);
        button.textContent = option.label;
        group.append(button);
      }
      return group;
    }
    if (kind === 'overlay') {
      const panel = { class: 'gfw-overlay-panel', 'data-gfw-overlay-panel': '', role: 'dialog', 'aria-modal': 'true', tabindex: '-1' };
      const name = viewControlName(node);
      if (name) panel['aria-label'] = name;
      delete attrs['aria-label'];
      if (attrs['aria-description']) panel['aria-description'] = attrs['aria-description'];
      delete attrs['aria-description'];
      const rootStyles = [];
      const panelStyles = [];
      for (const decl of String(attrs['data-gfw-vstyle'] || '').split(';')) {
        if (!decl) continue;
        if (decl.startsWith('--gfw-overlay-backdrop:')) rootStyles.push(decl);
        else panelStyles.push(decl);
      }
      delete attrs['data-gfw-vstyle'];
      if (rootStyles.length) attrs['data-gfw-vstyle'] = rootStyles.join(';');
      if (panelStyles.length) panel['data-gfw-vstyle'] = panelStyles.join(';');
      attrs['data-gfw-overlay'] = node.overlayStyle || 'sheet';
      if (node.open) attrs['data-gfw-open'] = '';
      else {
        attrs.inert = '';
        attrs['aria-hidden'] = 'true';
      }
      if (node.dismissAction || node.dismissLocalMutation) {
        attrs['data-gfw-overlay-dismiss'] = node.dismissAction || '';
        viewValuesAttr(attrs, 'data-gfw-overlay-values', node.values);
      }
      if (node.dismissLocalMutation) attrs['data-gfw-dismiss-local'] = JSON.stringify(node.dismissLocalMutation);
      const el = applyAttrs(doc.createElement('div'), attrs);
      el.append(applyAttrs(doc.createElement('div'), { class: 'gfw-overlay-scrim', 'data-gfw-overlay-scrim': '', 'aria-hidden': 'true' }));
      const panelEl = applyAttrs(doc.createElement('div'), panel);
      for (const child of (node.children || [])) panelEl.append(buildViewElement(doc, child, compsById));
      el.append(panelEl);
      return el;
    }
    return null;
  };

  // A text input the person typed into since its value last came from Go
  // keeps their text and caret until it is submitted, sent or blurred.
  const viewInputDirty = new WeakSet();
  const viewChangeTimers = new WeakMap();
  const viewOverlayOpeners = new WeakMap();
  const viewOverlayState = new WeakMap();
  const viewChangeDelayMs = 200;

  // Text inputs hold what Go's validation accepts (uitext.FitInput in Go):
  // a line break becomes "\n" in a textarea and a space otherwise, a tab
  // stays only in a textarea, other control characters and lone surrogates
  // go, and the text stops at maxLength code points and viewTextMaxBytes
  // UTF-8 bytes. nativeui's TestTextInputFitContract checks the constant.
  const viewTextMaxBytes = 8192;
  const viewTextBytes = (cp) => (cp < 0x80 ? 1 : cp < 0x800 ? 2 : cp < 0x10000 ? 3 : 4);
  const viewTextUsage = (text) => {
    let count = 0, bytes = 0;
    for (let i = 0; i < text.length;) {
      const cp = text.codePointAt(i);
      i += cp > 0xffff ? 2 : 1;
      count++;
      bytes += viewTextBytes(cp);
    }
    return { count, bytes };
  };
  const viewFitText = (text, multiline, maxCodePoints, maxBytes) => {
    let out = '', count = 0, bytes = 0;
    for (let i = 0; i < text.length;) {
      let cp = text.codePointAt(i);
      i += cp > 0xffff ? 2 : 1;
      if (cp === 0x0d && text.charCodeAt(i) === 0x0a) continue;
      if (cp === 0x0d || cp === 0x0a) cp = multiline ? 0x0a : 0x20;
      else if (cp === 0x09) { if (!multiline) cp = 0x20; }
      else if (cp < 0x20 || (cp >= 0x7f && cp <= 0x9f) || (cp >= 0xd800 && cp <= 0xdfff)) continue;
      const size = viewTextBytes(cp);
      if ((maxCodePoints >= 0 && count >= maxCodePoints) || bytes + size > maxBytes) break;
      out += String.fromCodePoint(cp);
      count++;
      bytes += size;
    }
    return out;
  };
  // The last text each input held, to find what an edit inserted.
  const viewInputAccepted = new WeakMap();
  const fitViewInput = (input) => {
    const value = String(input.value ?? '');
    // Until the field is edited or synced, its markup value came from Go.
    const prev = viewInputAccepted.has(input) ? viewInputAccepted.get(input)
      : String(input.defaultValue ?? input.getAttribute?.('value') ?? input.textContent ?? '');
    let start = 0;
    while (start < prev.length && start < value.length && prev[start] === value[start]) start++;
    let tail = 0;
    while (tail < prev.length - start && tail < value.length - start &&
      prev[prev.length - 1 - tail] === value[value.length - 1 - tail]) tail++;
    // Never split a surrogate pair between kept and inserted text.
    if (start > 0 && (value.charCodeAt(start - 1) & 0xfc00) === 0xd800) start--;
    if (tail > 0 && (value.charCodeAt(value.length - tail) & 0xfc00) === 0xdc00) tail--;
    const multiline = input.tagName === 'TEXTAREA';
    const maxLength = Number(input.getAttribute?.('data-gfw-max-length')) || 0;
    // The kept text was in prev, which this function or Go already accepted.
    const head = value.slice(0, start);
    const rest = value.slice(value.length - tail);
    const inserted = value.slice(start, value.length - tail);
    const kept = viewTextUsage(head + rest);
    const fitted = viewFitText(inserted, multiline, maxLength > 0 ? Math.max(0, maxLength - kept.count) : -1,
      Math.max(0, viewTextMaxBytes - kept.bytes));
    const next = head + fitted + rest;
    if (next !== value) {
      input.value = next;
      const caret = head.length + fitted.length;
      if (typeof input.setSelectionRange === 'function') {
        try { input.setSelectionRange(caret, caret); } catch (_) {}
      }
    }
    viewInputAccepted.set(input, next);
  };

  const syncViewInputValue = (cur, value) => {
    if (cur.value === value) {
      viewInputDirty.delete(cur);
      return;
    }
    const focused = document.activeElement === cur;
    if (focused && viewInputDirty.has(cur)) return;
    viewInputAccepted.set(cur, value);
    let start = null;
    let end = null;
    if (focused) {
      try {
        start = cur.selectionStart;
        end = cur.selectionEnd;
      } catch (_) {}
    }
    cur.value = value;
    if (focused && Number.isInteger(start) && typeof cur.setSelectionRange === 'function') {
      try { cur.setSelectionRange(Math.min(start, value.length), Math.min(end, value.length)); } catch (_) {}
    }
  };

  const syncViewControl = (cur, next) => {
    if (cur.hasAttribute?.('data-gfw-view-input')) {
      const value = cur.tagName === 'TEXTAREA' ? (next.value ?? next.textContent ?? '') : (next.getAttribute?.('value') ?? '');
      syncViewInputValue(cur, String(value));
      cur.disabled = next.hasAttribute?.('disabled');
    } else if (cur.hasAttribute?.('data-gfw-view-slider')) {
      const value = next.getAttribute?.('value') ?? '';
      if (!cur.dataset?.gfwSliding && String(cur.value) !== value) cur.value = value;
      cur.disabled = next.hasAttribute?.('disabled');
    } else if (cur.hasAttribute?.('data-gfw-view-select')) {
      cur.disabled = next.hasAttribute?.('disabled');
    }
  };

  const viewTopOverlay = () => {
    const open = Array.from(document.querySelectorAll('[data-gfw-overlay][data-gfw-open]'));
    return open[open.length - 1] || null;
  };

  const dismissViewOverlay = (overlay) => {
    const action = overlay?.dataset?.gfwOverlayDismiss;
    const localRaw = overlay?.getAttribute?.('data-gfw-dismiss-local');
    if ((!action && !localRaw) || !overlay.hasAttribute?.('data-gfw-open')) return false;
    const root = overlay.closest('[data-gfw-screen]');
    const state = root && initialized.get(root);
    if (!state) return false;
    const values = parseViewValues(overlay.dataset.gfwOverlayValues);
    runViewLocal(overlay, localRaw, null);
    if (action) void dispatchViewAction(root, state, action, values, overlay);
    return true;
  };

  const viewFocusables = (scope) => Array.from(scope.querySelectorAll('button, input, select, textarea, a[href], [tabindex]'))
    .filter((el) => !el.disabled && el.getAttribute?.('tabindex') !== '-1' && !el.closest?.('[inert]'));

  // Loads tinted image masks and moves focus into an overlay that opened,
  // and back to what opened it when it closes.
  const hydrateViewControls = (scope) => {
    if (!scope || typeof scope.querySelectorAll !== 'function') return;
    const masks = Array.from(scope.querySelectorAll('[data-gfw-image-mask]'));
    if (scope.hasAttribute?.('data-gfw-image-mask')) masks.unshift(scope);
    for (const el of masks) {
      const url = el.getAttribute('data-gfw-image-mask');
      const mask = el.children?.[0];
      if (!mask || el.dataset.gfwMaskApplied === url || /["\\\s]/.test(url)) continue;
      mask.style ||= {};
      const value = `url("${url}")`;
      if (typeof mask.style.setProperty === 'function') {
        mask.style.setProperty('-webkit-mask-image', value);
        mask.style.setProperty('mask-image', value);
      } else {
        mask.style['mask-image'] = value;
      }
      el.dataset.gfwMaskApplied = url;
      el.setAttribute('data-gfw-image-state', 'loaded');
    }
    const overlays = Array.from(scope.querySelectorAll('[data-gfw-overlay]'));
    if (scope.hasAttribute?.('data-gfw-overlay')) overlays.unshift(scope);
    for (const overlay of overlays) {
      const open = overlay.hasAttribute('data-gfw-open');
      const was = viewOverlayState.get(overlay) === true;
      viewOverlayState.set(overlay, open);
      if (open === was) continue;
      const panel = overlay.querySelector('[data-gfw-overlay-panel]');
      if (open) {
        const active = document.activeElement;
        if (active && !overlay.contains(active)) viewOverlayOpeners.set(overlay, active);
        panel?.focus?.();
      } else {
        const opener = viewOverlayOpeners.get(overlay);
        viewOverlayOpeners.delete(overlay);
        const active = document.activeElement;
        if (opener?.isConnected && (!active || overlay.contains(active) || active === document.body)) opener.focus?.();
      }
    }
  };

  const dispatchViewValue = (el, action, value, control) => {
    const root = el.closest('[data-gfw-screen]');
    const state = root && initialized.get(root);
    if (!state) return;
    const values = { ...parseViewValues(el.dataset.gfwViewValues), value };
    // Rendering the local change can detach the control before dispatch.
    if (control) runViewLocal(el, el.getAttribute('data-gfw-local'), control);
    void dispatchViewAction(root, state, action, values, el);
  };

  const flushViewChange = (input) => {
    const timer = viewChangeTimers.get(input);
    if (timer) clearTimeout(timer);
    viewChangeTimers.delete(input);
  };

  const scheduleViewChange = (input) => {
    flushViewChange(input);
    const send = () => {
      viewChangeTimers.delete(input);
      if (!input.isConnected || input.disabled) return;
      const root = input.closest('[data-gfw-screen]');
      const state = root && initialized.get(root);
      if (!state) return;
      if (state.busy) {
        // Another action is settling; send the latest text after it.
        viewChangeTimers.set(input, setTimeout(send, viewChangeDelayMs));
        return;
      }
      viewInputDirty.delete(input);
      dispatchViewValue(input, input.dataset.gfwViewChange, String(input.value ?? ''));
    };
    viewChangeTimers.set(input, setTimeout(send, viewChangeDelayMs));
  };

  const pickViewSegment = (segment, focus) => {
    const group = segment.closest('[data-gfw-view-picker]');
    if (!group || segment.disabled || group.getAttribute('aria-disabled') === 'true') return;
    const radios = Array.from(group.querySelectorAll('[data-gfw-pick-value]'));
    for (const radio of radios) {
      radio.setAttribute('aria-checked', radio === segment ? 'true' : 'false');
      radio.setAttribute('tabindex', radio === segment ? '0' : '-1');
    }
    if (focus) segment.focus?.();
    if (group.dataset.gfwViewSelected === segment.dataset.gfwPickValue) return;
    group.dataset.gfwViewSelected = segment.dataset.gfwPickValue;
    const value = segment.dataset.gfwPickValue;
    dispatchViewValue(group, group.dataset.gfwViewPicker, value, { type: 'string', string: value });
  };

  const viewNodeKey = (el) => el?.getAttribute?.('data-gfw-vid') || el?.dataset?.gfwVid || '';
  const viewLocalSource = (el) => el?.getAttribute?.('data-gfw-local-source') || '';
  const viewReconcileKey = (el) => {
    const id = viewNodeKey(el);
    return id ? '#' + id : viewLocalSource(el);
  };
  const isViewA11yBar = (el) => !!el?.hasAttribute?.('data-gfw-a11y');

  const canReconcileViewEl = (cur, next) => {
    if (!cur || !next || cur.nodeType !== 1 || next.nodeType !== 1) return false;
    if (cur.tagName !== next.tagName) return false;
    if ((cur.getAttribute?.('data-gfw-vkind') || '') !== (next.getAttribute?.('data-gfw-vkind') || '')) return false;
    if (viewNodeKey(cur) !== viewNodeKey(next)) return false;
    return true;
  };

  const clearInlineVstyle = (el, prevRaw) => {
    if (!prevRaw || !el?.style) return;
    for (const decl of prevRaw.split(';')) {
      const colon = decl.indexOf(':');
      if (colon <= 0) continue;
      const prop = decl.slice(0, colon).trim();
      if (!prop) continue;
      if (typeof el.style.removeProperty === 'function') el.style.removeProperty(prop);
      else delete el.style[prop];
    }
  };

  const syncElementAttributes = (cur, next) => {
    const sequence = seqStates.get(cur);
    if (sequence && !next.hasAttribute?.('data-gfw-seq')) {
      sequence.token = sequence.pending = null;
      seqStates.delete(cur);
      seqApplyPose(cur, seqRest());
    }
    const prevVstyle = cur.getAttribute?.('data-gfw-vstyle') || '';
    const nextVstyle = next.getAttribute?.('data-gfw-vstyle') || '';
    const curNames = cur.getAttributeNames ? cur.getAttributeNames() : [];
    const nextNames = next.getAttributeNames ? next.getAttributeNames() : [];
    const runtimeOwned = (name) => name === 'style' || name === 'data-gfw-vstyle-applied' || name === 'data-gfw-mask-applied' ||
      name === 'data-gfw-view-selected' || name === 'data-gfw-sliding' ||
      (name === 'data-gfw-image-state' && cur.getAttribute?.(name) !== 'empty' && next.getAttribute?.(name) !== 'empty');
    if (cur.tagName === 'IMG' && cur.getAttribute?.('src') !== next.getAttribute?.('src')) {
      cur.parentElement?.setAttribute?.('data-gfw-image-state', 'loading');
    }
    for (const name of curNames) {
      if (runtimeOwned(name)) continue;
      if (!next.hasAttribute?.(name)) {
        cur.removeAttribute?.(name);
        if (name.startsWith('data-') && cur.dataset) {
          delete cur.dataset[name.slice(5).replace(/-([a-z])/g, (_, l) => l.toUpperCase())];
        }
      }
    }
    for (const name of nextNames) {
      if (runtimeOwned(name)) continue;
      const val = next.getAttribute(name);
      if (cur.getAttribute?.(name) !== val) cur.setAttribute?.(name, val);
    }
    if (cur.tagName === 'INPUT' && cur.getAttribute?.('type') === 'checkbox') {
      const nextChecked = next.hasAttribute?.('checked') || !!next.checked;
      if (cur.checked !== nextChecked) cur.checked = nextChecked;
      cur.disabled = next.hasAttribute?.('disabled') || !!next.disabled;
    }
    syncViewControl(cur, next);
    if (prevVstyle !== nextVstyle) {
      clearInlineVstyle(cur, prevVstyle);
      if (cur.dataset) delete cur.dataset.gfwVstyleApplied;
    }
  };

  const reconcileViewElement = (cur, next) => {
    if (!canReconcileViewEl(cur, next)) {
      if (cur.parentElement) {
        cur.parentElement.insertBefore(next, cur);
        cur.remove();
      }
      return next;
    }
    // Preserve mounted component slot hosts in place so adapters/canvases never reset.
    if (cur.hasAttribute?.('data-gfw-component') && next.hasAttribute?.('data-gfw-component')) {
      if (cur.getAttribute('data-gfw-component') === next.getAttribute('data-gfw-component') &&
          cur.getAttribute('data-gfw-component-name') === next.getAttribute('data-gfw-component-name')) {
        return cur;
      }
    }
    syncElementAttributes(cur, next);

    // The actions bar is runtime-owned: keep it first, in place, so a focused
    // action button survives the update, and let hydrateViewAccessibility refresh it.
    let bar = Array.from(cur.children || []).find(isViewA11yBar) || null;
    if (bar && !next.hasAttribute?.('data-gfw-a11y-host')) {
      bar.remove();
      bar = null;
    }
    const curElems = Array.from(cur.children || []).filter(el => !isViewA11yBar(el));
    const nextElems = Array.from(next.children || []);
    if (cur.tagName === 'TEXTAREA') return cur;
    if (curElems.length === 0 && nextElems.length === 0) {
      const nextText = next.textContent ?? '';
      if (bar) {
        const textNodes = Array.from(cur.childNodes || []).filter(n => n.nodeType === 3);
        if (textNodes.map(n => n.textContent).join('') !== nextText) {
          textNodes.forEach(n => n.remove());
          if (nextText) cur.append(nextText);
        }
      } else if ((cur.textContent ?? '') !== nextText) {
        cur.textContent = nextText;
      }
      return cur;
    }

    const keyed = new Map();
    const unkeyed = [];
    for (const child of curElems) {
      const k = viewReconcileKey(child);
      if (k) keyed.set(k, child);
      else unkeyed.push(child);
    }
    let unkeyedIdx = 0;
    const matched = [];
    const retained = new Set();
    for (const nextChild of nextElems) {
      const k = viewReconcileKey(nextChild);
      let existing = null;
      if (k && keyed.has(k)) {
        existing = keyed.get(k);
        keyed.delete(k);
      } else if (!viewNodeKey(nextChild) && unkeyedIdx < unkeyed.length) {
        // First paint has no client source keys. Adopt them as the DOM is hydrated.
        existing = unkeyed[unkeyedIdx++];
      }
      if (existing && canReconcileViewEl(existing, nextChild)) {
        const reconciled = reconcileViewElement(existing, nextChild);
        matched.push(reconciled);
        retained.add(reconciled);
      } else {
        matched.push(nextChild);
      }
    }
    for (const oldChild of curElems) {
      if (!retained.has(oldChild)) oldChild.remove();
    }
    if (bar && cur.children[0] !== bar) cur.insertBefore(bar, cur.children[0] || null);
    const offset = bar ? 1 : 0;
    for (let i = 0; i < matched.length; i++) {
      const desired = matched[i];
      const currentAt = cur.children[i + offset];
      if (currentAt !== desired) {
        cur.insertBefore(desired, currentAt || null);
      }
    }
    if (cur.tagName === 'SELECT' && cur.hasAttribute?.('data-gfw-view-select')) {
      const chosen = Array.from(next.children || []).find((option) => option.hasAttribute?.('selected'));
      const value = chosen?.getAttribute?.('value') ?? '';
      if (cur.value !== value) cur.value = value;
    }
    if (cur.hasAttribute?.('data-gfw-view-picker')) delete cur.dataset.gfwViewSelected;
    return cur;
  };

  const reconcileViewDOM = (curRoot, nextRoot) => {
    if (!curRoot || !nextRoot) return;
    syncElementAttributes(curRoot, nextRoot);
    const curChild = curRoot.children?.[0];
    const nextChild = nextRoot.children?.[0];
    if (curChild && nextChild) {
      reconcileViewElement(curChild, nextChild);
    } else if (nextChild) {
      curRoot.replaceChildren(nextChild);
    } else {
      curRoot.replaceChildren();
    }
  };

  const DIRECT_LEAF_PATCH_OPS = new Set([
    'set-text', 'set-label', 'set-checked', 'set-disabled',
    'set-style', 'set-typography', 'set-vector', 'set-gestures',
    'set-animation', 'set-accessibility', 'set-image', 'set-value',
    'set-slider', 'set-picker',
  ]);
  const DIRECT_CONTAINER_KINDS = new Set(['vstack', 'hstack', 'zstack', 'box', 'scroll', 'grid']);

  const resolveMountedViewEl = (rootEl, model, path) => {
    let el = rootEl;
    let node = model;
    if (!el || !node) return null;
    const rootKind = node.kind || 'box';
    if (el.getAttribute?.('data-gfw-vkind') !== rootKind) return null;
    if (node.id && el.getAttribute?.('data-gfw-vid') !== node.id) return null;
    for (let i = 0; i < path.length; i++) {
      const parentKind = node.kind || 'box';
      if (!DIRECT_CONTAINER_KINDS.has(parentKind) || !Array.isArray(node.children)) return null;
      const idx = path[i];
      if (!Number.isInteger(idx) || idx < 0 || idx >= node.children.length) return null;
      let seen = 0;
      let childEl = null;
      const domKids = el.children || [];
      for (let j = 0; j < domKids.length; j++) {
        if (isViewA11yBar(domKids[j])) continue;
        if (seen === idx) {
          childEl = domKids[j];
          break;
        }
        seen++;
      }
      if (!childEl) return null;
      const childNode = node.children[idx];
      if (!childNode) return null;
      const childKind = childNode.kind || 'box';
      if (childEl.getAttribute?.('data-gfw-vkind') !== childKind) return null;
      if (childNode.id && childEl.getAttribute?.('data-gfw-vid') !== childNode.id) return null;
      el = childEl;
      node = childNode;
    }
    return { el, prevNode: node };
  };

  const viewHasUnkeyedNode = (node) => {
    if (!node || typeof node !== 'object') return false;
    if (!node.id) return true;
    return Array.isArray(node.children) && node.children.some(viewHasUnkeyedNode);
  };

  // Controls show what the person did before Go answers. Only a full reconcile
  // puts back one that Go's tree leaves as it was.
  const viewHasValueControl = (node) => !!node && (['switch', 'slider', 'picker', 'text-input'].includes(node.kind) ||
    (Array.isArray(node.children) && node.children.some(viewHasValueControl)));

  const tryApplyDirectViewPatch = (curChild, prevModel, nextModel, patch, compsById, adopted) => {
    if (!curChild || !patch || patch.replaceRoot || !Array.isArray(patch.ops) || patch.ops.length === 0) return false;
    if (viewUsesLocal(prevModel) || viewUsesLocal(nextModel)) return false;
    if (viewHasValueControl(prevModel)) return false;
    if (!adopted && viewHasUnkeyedNode(prevModel)) return false;
    const targets = new Map();
    for (const op of patch.ops) {
      if (!op || !DIRECT_LEAF_PATCH_OPS.has(op.op)) return false;
      const path = Array.isArray(op.path) ? op.path : [];
      const resolved = resolveMountedViewEl(curChild, prevModel, path);
      if (!resolved) return false;
      const nextNode = resolveViewPath(nextModel, path, path.length);
      if (!nextNode) return false;
      const prevKind = resolved.prevNode.kind || 'box';
      const nextKind = nextNode.kind || 'box';
      if (prevKind !== nextKind || nextKind === 'overlay' || nextKind === 'slot') return false;
      if ((resolved.prevNode.children && resolved.prevNode.children.length > 0) ||
          (nextNode.children && nextNode.children.length > 0)) return false;
      let entry = targets.get(resolved.el);
      if (!entry) {
        entry = { el: resolved.el, nextNode, textOnly: op.op === 'set-text' };
        targets.set(resolved.el, entry);
      } else {
        entry.nextNode = nextNode;
        if (op.op !== 'set-text') entry.textOnly = false;
      }
    }
    const a11yHosts = new Set();
    for (const { el, nextNode, textOnly } of targets.values()) {
      let mounted = el;
      if (textOnly && nextNode.kind === 'text' && !Array.from(el.children || []).some(isViewA11yBar)) {
        const nextText = nextNode.text || '';
        if ((el.textContent ?? '') !== nextText) el.textContent = nextText;
      } else {
        const nextEl = buildViewElement(document, nextNode, compsById);
        mounted = reconcileViewElement(el, nextEl);
        hydrateViewStyles(mounted);
        hydrateViewMotion(mounted);
        hydrateViewAccessibility(mounted);
        hydrateViewControls(mounted);
      }
      for (let up = mounted.parentElement; up && up !== curChild.parentElement; up = up.parentElement) {
        if (up.hasAttribute?.('data-gfw-a11y-host')) a11yHosts.add(up);
        if (up === curChild) break;
      }
    }
    for (const host of a11yHosts) {
      hydrateViewAccessibility(host);
    }
    return true;
  };

  const refreshViewPatch = async (root, state, signal) => {
    const viewRoot = root.querySelector('[data-gfw-view]');
    if (!viewRoot || !state.viewModel || !state.instance || !state.viewRevision) return false;
    state.viewUnchanged = false;
    const instance = state.instance;
    const baseRevision = state.viewRevision;
    const navigationEpoch = state.navigationEpoch;
    let reply;
    try {
      reply = await command(root, state, 'refresh-view', { viewRevision: baseRevision }, signal ? { signal } : {});
    } catch (_) {
      return false;
    }
    if (!root.isConnected || !current(state) || signal?.aborted || state.instance !== instance ||
        state.navigationEpoch !== navigationEpoch || state.viewRevision !== baseRevision) return true;
    if (!reply) return false;
    if (reply.error) return reply.error.code === 'pending';
    if (reply.changed === false && reply.viewRevision === baseRevision) {
      if (reply.dataVersion) state.dataVersion = reply.dataVersion;
      state.viewUnchanged = true;
      for (const placed of [...(state.placements || [])].reverse()) if (placed.answered) undoPlacement(root, state, placed);
      return true;
    }
    // Full snapshots may also change navigation, values or toolbar actions.
    // The calling refresh path renders those fields from the complete screen.
    if (reply.viewPatch?.baseRevision !== baseRevision || !(reply.viewRevision > baseRevision)) return false;
    const nextModel = applyViewPatch(state.viewModel, reply.viewPatch);
    if (!nextModel) return false;
    const autoScroll = shouldAutoScrollComposer(root, state, state.config.composer);
    const readingPlace = autoScroll ? null : captureReadingPlace(root, state);
    const comps = reply.componentsUpdated ? (reply.components || []) : (state.config.components || []);
    const compsById = Object.fromEntries(comps.map(c => [c.id, c]));
    const curChild = viewRoot.children?.[0];
    const directApplied = !reply.componentsUpdated && !(state.placements?.length) &&
      tryApplyDirectViewPatch(curChild, state.viewModel, nextModel, reply.viewPatch, compsById, !!state.viewAdopted);
    if (!directApplied) {
      const nextEl = buildLocalViewElement(state.localStore ||= { scopes: new Map() }, nextModel, compsById);
      if (curChild) reconcileViewElement(curChild, nextEl);
      else viewRoot.replaceChildren(nextEl);
      state.viewAdopted = true;
    }
    state.viewModel = nextModel;
    state.placements = [];
    if (reply.dataVersion) state.dataVersion = reply.dataVersion;
    if (reply.componentsUpdated) {
      showComponents(root, state, comps);
      const headerEl = root.querySelector('[data-gfw-composer-header]');
      if (headerEl) renderComposerHeader(root, state, headerEl);
    }
    if (!directApplied) {
      hydrateLocalView(root, state, viewRoot);
    }
    state.viewRevision = reply.viewRevision;
    settleReadingPlace(root, state, readingPlace, autoScroll);
    return true;
  };

  // --- Pointer-Driven UI-Thread ViewMotion (data-gfw-motion) ---

  const motionStates = new WeakMap();
  let activeMotion = null;
  let lastMotionDragEndMs = 0;

  const parseViewMotion = (el) => {
    const raw = el?.getAttribute?.('data-gfw-motion');
    if (!raw) return null;
    try {
      const parsed = JSON.parse(raw);
      return parsed && typeof parsed === 'object' ? parsed : null;
    } catch (_) {
      return null;
    }
  };

  const applyRubberBand = (val, min, max, rubber) => {
    if (val < min) {
      if (!rubber) return min;
      const over = min - val;
      return min - (1 - 1 / (1 + over / 120)) * 72;
    }
    if (val > max) {
      if (!rubber) return max;
      const over = val - max;
      return max + (1 - 1 / (1 + over / 120)) * 72;
    }
    return val;
  };

  const evaluateMotionBinding = (inputVal, inMin, inMax, outMin, outMax, clamp) => {
    const span = inMax - inMin;
    let t = Math.abs(span) > 1e-9 ? (inputVal - inMin) / span : 0;
    if (clamp) t = Math.max(0, Math.min(1, t));
    return outMin + (outMax - outMin) * t;
  };

  const applyMotionTransformAndBindings = (el, motion, tx, ty, pressed) => {
    el.style ||= {};
    const setProp = (target, prop, val) => {
      target.style ||= {};
      if (typeof target.style.setProperty === 'function') target.style.setProperty(prop, val);
      else target.style[prop] = val;
    };

    const transforms = new Map();
    transforms.set(el, { x: tx, y: ty, hasTranslate: true, rot: null, scale: null });
    const getTransform = (target) => {
      let entry = transforms.get(target);
      if (!entry) {
        entry = { x: 0, y: 0, hasTranslate: false, rot: null, scale: null };
        transforms.set(target, entry);
      }
      return entry;
    };

    const bindings = Array.isArray(motion.bindings) ? motion.bindings : [];
    if (bindings.length) {
      const minX = Number(motion.minX || 0), maxX = Number(motion.maxX || 0);
      const minY = Number(motion.minY || 0), maxY = Number(motion.maxY || 0);
      let progress = 0;
      if (motion.axis === 'y') {
        const span = maxY - minY;
        progress = Math.abs(span) > 1e-6 ? (ty - minY) / span : 0;
      } else if (motion.axis === 'press') {
        progress = pressed ? 1 : 0;
      } else {
        const span = maxX - minX;
        progress = Math.abs(span) > 1e-6 ? (tx - minX) / span : 0;
      }
      const screen = el.closest?.('[data-gfw-screen]') || document;
      for (const b of bindings) {
        const target = b.targetId ? screen.querySelector?.(`[data-gfw-vid="${b.targetId}"]`) : el;
        if (!target) continue;
        let inputVal = tx;
        if (b.input === 'ty') inputVal = ty;
        else if (b.input === 'progress') inputVal = progress;
        else if (b.input === 'press') inputVal = pressed ? 1 : 0;
        const out = evaluateMotionBinding(
          inputVal,
          Number(b.inputMin || 0),
          Number(b.inputMax ?? 1),
          Number(b.outputMin || 0),
          Number(b.outputMax ?? 1),
          !!b.clamp
        );
        if (b.property === 'opacity') {
          setProp(target, 'opacity', String(Math.max(0, Math.min(1, out)).toFixed(3)));
        } else if (b.property === 'scale') {
          getTransform(target).scale = Math.max(0.05, out);
        } else if (b.property === 'rotationDeg') {
          getTransform(target).rot = out;
        } else if (b.property === 'offsetX') {
          const entry = getTransform(target);
          entry.x = target === el ? tx + out : out;
          entry.hasTranslate = true;
        } else if (b.property === 'offsetY') {
          const entry = getTransform(target);
          entry.y = target === el ? ty + out : out;
          entry.hasTranslate = true;
        }
      }
    }

    for (const [target, entry] of transforms.entries()) {
      const parts = [];
      if (entry.hasTranslate) parts.push(`translate3d(${entry.x.toFixed(2)}px, ${entry.y.toFixed(2)}px, 0)`);
      if (entry.rot !== null) parts.push(`rotate(${entry.rot.toFixed(1)}deg)`);
      if (entry.scale !== null) parts.push(`scale(${entry.scale.toFixed(3)})`);
      if (parts.length) setProp(target, 'transform', parts.join(' '));
    }
  };

  const hydrateViewMotion = (scope) => {
    if (!scope || typeof scope.querySelectorAll !== 'function') return;
    const init = (el) => {
      const motion = parseViewMotion(el);
      if (!motion) return;
      let st = motionStates.get(el);
      if (!st) {
        st = { tx: 0, ty: 0, pressed: false, rafId: 0 };
        if (motion.initialSnapId && Array.isArray(motion.snapPoints)) {
          const sp = motion.snapPoints.find(s => s.id === motion.initialSnapId);
          if (sp) {
            st.tx = Number(sp.x || 0);
            st.ty = Number(sp.y || 0);
          }
        }
        motionStates.set(el, st);
      }
      applyMotionTransformAndBindings(el, motion, st.tx, st.ty, st.pressed);
    };
    if (scope.hasAttribute?.('data-gfw-motion')) init(scope);
    for (const el of scope.querySelectorAll('[data-gfw-motion]')) init(el);
  };

  // --- Keyboard and screen-reader actions for view/v1 hosts (data-gfw-a11y-host) ---
  //
  // A group host gets a visually hidden actions bar, shown while it holds focus.
  // Its buttons send the same values as the pointer paths: the primary button
  // carries the tap (or hold) action, "Hold" the hold action, "Drop on" and
  // "Remove from" a drop with a count of 1 or -1, and "Move to" a snap.

  const viewA11ySpecs = new WeakMap();
  const spokenViewToken = (token) => String(token || '').replace(/[_-]/g, ' ').trim();

  const isViewDisabled = (el) => !!el && (!!el.disabled || !!el.hasAttribute?.('disabled') ||
    el.getAttribute?.('aria-disabled') === 'true' || !!el.hasAttribute?.('data-gfw-vdisabled'));

  // A disabled gestured node keeps its pointer input, so an actionable
  // ancestor does not act on it either.
  const viewActionBlocked = (target, el) => {
    if (!el || isViewDisabled(el)) return true;
    const disabled = target?.closest?.('[data-gfw-vdisabled], [disabled], [aria-disabled="true"]');
    if (!disabled || !(disabled === el || el.contains?.(disabled))) return false;
    return !!disabled.matches?.('[data-gfw-view-action], [data-gfw-hold-action], [data-gfw-scrub], [data-gfw-draggable], [data-gfw-motion]');
  };

  const isInteractiveViewEl = (el) => ['BUTTON', 'A', 'INPUT', 'SELECT', 'TEXTAREA'].includes(el.tagName) ||
    ['button', 'switch', 'slot', 'scroll'].includes(el.getAttribute?.('data-gfw-vkind') || '') ||
    el.getAttribute?.('role') === 'button' ||
    ['data-gfw-a11y-host', 'data-gfw-component', 'data-gfw-draggable', 'data-gfw-motion'].some(name => el.hasAttribute?.(name));

  // Visible text of non-interactive descendants in reading order.
  const viewVisibleText = (el) => {
    const out = [];
    const walk = (node) => {
      const kids = Array.from(node.childNodes || []);
      if (!kids.length) {
        const text = String(node.textContent || '').trim();
        if (text) out.push(text);
        return;
      }
      for (const child of kids) {
        if (child.nodeType === 3) {
          const text = String(child.textContent || '').trim();
          if (text) out.push(text);
          continue;
        }
        if (child.nodeType !== 1 || isViewA11yBar(child) || child.getAttribute?.('aria-hidden') === 'true') continue;
        if (isInteractiveViewEl(child)) continue;
        const label = String(child.getAttribute?.('aria-label') || '').trim();
        if (label) out.push(label);
        else walk(child);
      }
    };
    walk(el);
    return out.join(' ');
  };

  const viewHostActionSpecs = (host) => {
    const specs = [];
    const name = String(host.getAttribute?.('aria-label') || '').trim() || viewVisibleText(host);
    const tap = !!host.hasAttribute?.('data-gfw-view-action');
    const hold = !!host.hasAttribute?.('data-gfw-hold-action');
    if (tap || hold) specs.push({ key: 'primary', kind: 'primary', label: name || 'Activate' });
    if (isViewDisabled(host)) return specs;
    if (tap && hold) specs.push({ key: 'hold', kind: 'hold', label: 'Hold' });
    if (host.hasAttribute?.('data-gfw-draggable')) {
      const scope = host.closest?.('[data-gfw-view]') || host.closest?.('[data-gfw-screen]') || document;
      const excluded = host.dataset?.gfwExcludeTarget || '';
      const removable = host.dataset?.gfwMultiRemove === 'true';
      Array.from(scope.querySelectorAll('[data-gfw-droptarget]')).forEach((target, index) => {
        if (target === host || isViewDisabled(target)) return;
        const id = target.dataset?.gfwDropId || target.dataset?.gfwVid || '';
        if (excluded && id === excluded) return;
        const targetName = String(target.dataset?.gfwDropBanner || '').trim() ||
          String(target.getAttribute?.('aria-label') || '').trim() || spokenViewToken(id) ||
          viewVisibleText(target) || `target ${index + 1}`;
        const key = id || String(index);
        specs.push({ key: `drop:${key}`, kind: 'drop', label: `Drop on ${targetName}`, target, remove: false });
        if (removable) specs.push({ key: `remove:${key}`, kind: 'drop', label: `Remove from ${targetName}`, target, remove: true });
      });
      // Picking the node up lets any item of a positional target take it.
      if (scopeHasPositions(host)) {
        const picked = viewMove?.el === host;
        specs.push({ key: 'move', kind: 'move', label: picked ? (host.dataset?.gfwCancelLabel || 'Cancel move') : (host.dataset?.gfwMoveLabel || 'Move') });
      }
    }
    if (viewMove && viewMove.el !== host && viewMove.el.isConnected) {
      const home = dropItemHome(host);
      const excluded = viewMove.el.dataset?.gfwExcludeTarget || '';
      if (home && !isViewDisabled(home.zone) && !(excluded && dropTargetKey(home.zone) === excluded)) {
        specs.push({ key: 'drop-before', kind: 'drop-at', label: home.positions.beforeLabel || 'Drop before', edge: 'before' });
        specs.push({ key: 'drop-after', kind: 'drop-at', label: home.positions.afterLabel || 'Drop after', edge: 'after' });
      }
    }
    const motion = parseViewMotion(host);
    if (motion && motion.axis !== 'press' && Array.isArray(motion.snapPoints)) {
      for (const snap of motion.snapPoints) {
        if (!snap?.id) continue;
        specs.push({ key: `snap:${snap.id}`, kind: 'snap', label: `Move to ${spokenViewToken(snap.id)}`, snap });
      }
    }
    if (host.hasAttribute?.('data-gfw-scrub')) {
      try {
        const cfg = JSON.parse(host.getAttribute('data-gfw-scrub') || '{}');
        if (cfg && cfg.action) {
          const step = Math.max(1, Number(cfg.step || 1));
          const fast = Math.max(step, Number(cfg.fastStep || 5));
          const lbl = String(cfg.label || '').trim() || 'value';
          specs.push({ key: `scrub:+${step}`, kind: 'scrub', label: `Increase ${lbl} by ${step}`, scrub: cfg, delta: step });
          specs.push({ key: `scrub:-${step}`, kind: 'scrub', label: `Decrease ${lbl} by ${step}`, scrub: cfg, delta: -step });
          if (fast !== step) {
            specs.push({ key: `scrub:+${fast}`, kind: 'scrub', label: `Increase ${lbl} by ${fast}`, scrub: cfg, delta: fast });
            specs.push({ key: `scrub:-${fast}`, kind: 'scrub', label: `Decrease ${lbl} by ${fast}`, scrub: cfg, delta: -fast });
          }
          if (cfg.tapHoldAction) {
            specs.push({ key: 'scrub:exact', kind: 'scrub-exact', label: `Set exact ${lbl}`, scrub: cfg });
          }
        }
      } catch (_) {}
    }
    return specs;
  };

  const setOrRemoveAttr = (el, name, value) => {
    if (value === null || value === undefined || value === '') {
      if (el.hasAttribute?.(name)) el.removeAttribute(name);
    } else if (el.getAttribute?.(name) !== value) {
      el.setAttribute(name, value);
    }
  };

  const syncViewA11yBar = (host) => {
    const doc = host.ownerDocument || document;
    let bar = Array.from(host.children || []).find(isViewA11yBar) || null;
    if (!bar) {
      bar = doc.createElement('div');
      bar.setAttribute('data-gfw-a11y', '');
      bar.setAttribute('class', 'gfw-v-a11y');
      host.insertBefore(bar, host.childNodes?.[0] || null);
    } else if (host.children[0] !== bar) {
      host.insertBefore(bar, host.children[0] || null);
    }
    const existing = new Map(Array.from(bar.children || []).map(b => [b.dataset?.gfwA11yKey || '', b]));
    const vid = host.dataset?.gfwVid || '';
    const disabled = isViewDisabled(host);
    const buttons = viewHostActionSpecs(host).map((spec) => {
      let button = existing.get(spec.key);
      existing.delete(spec.key);
      if (!button) {
        button = doc.createElement('button');
        button.setAttribute('type', 'button');
        button.setAttribute('data-gfw-a11y-key', spec.key);
      }
      if (button.textContent !== spec.label) button.textContent = spec.label;
      setOrRemoveAttr(button, 'data-gfw-a11y-for', vid);
      if (spec.kind === 'primary') {
        const tap = host.dataset?.gfwViewAction || '';
        const tapLocal = host.getAttribute?.('data-gfw-tap-local') || '';
        const useTap = !!(tap || tapLocal);
        const local = useTap ? tapLocal : (host.getAttribute?.('data-gfw-hold-local') || '');
        // A local-only primary action keeps an empty action, so a click still runs it.
        const action = useTap ? tap : (host.dataset?.gfwHoldAction || '');
        if (action || local) {
          if (button.getAttribute?.('data-gfw-view-action') !== action) button.setAttribute('data-gfw-view-action', action);
        } else setOrRemoveAttr(button, 'data-gfw-view-action', '');
        setOrRemoveAttr(button, 'data-gfw-tap-local', local);
        setOrRemoveAttr(button, 'data-gfw-view-values', useTap ? host.dataset?.gfwViewValues : host.dataset?.gfwHoldValues);
        setOrRemoveAttr(button, 'aria-pressed', host.hasAttribute?.('data-gfw-vchecked') ? 'true' : '');
        setOrRemoveAttr(button, 'aria-disabled', disabled ? 'true' : '');
        setOrRemoveAttr(button, 'aria-description', host.dataset?.gfwVhint || '');
      } else {
        setOrRemoveAttr(button, 'data-gfw-a11y-action', spec.kind);
      }
      viewA11ySpecs.set(button, spec);
      return button;
    });
    for (const stale of existing.values()) stale.remove();
    buttons.forEach((button, index) => {
      if (bar.children[index] !== button) bar.insertBefore(button, bar.children[index] || null);
    });
  };

  const hydrateViewAccessibility = (scope) => {
    if (!scope || typeof scope.querySelectorAll !== 'function') return;
    reviewDragAfterUpdate();
    settleViewImages(scope);
    // A reconcile drops attributes the tree does not carry: put the ScrollTo tint back.
    if (readingHighlight) for (const state of activeScreens) refreshReadingHighlight(state.root, state);
    for (const bar of Array.from(scope.querySelectorAll('[data-gfw-a11y]'))) {
      if (!bar.parentElement?.hasAttribute?.('data-gfw-a11y-host')) bar.remove();
    }
    const hosts = Array.from(scope.querySelectorAll('[data-gfw-a11y-host]'));
    if (scope.hasAttribute?.('data-gfw-a11y-host')) hosts.unshift(scope);
    hosts.forEach(syncViewA11yBar);
  };

  // Moves a motion node straight to a snap point and sends OnSnap with the
  // values a pointer settle on that point sends.
  const snapViewMotionTo = (el, state, snap, opener) => {
    const motion = parseViewMotion(el);
    if (!motion) return;
    let st = motionStates.get(el);
    if (!st) {
      st = { tx: 0, ty: 0, pressed: false, rafId: 0 };
      motionStates.set(el, st);
    }
    if (st.rafId && typeof cancelAnimationFrame === 'function') cancelAnimationFrame(st.rafId);
    st.rafId = 0;
    st.pressed = false;
    st.tx = Number(snap.x || 0);
    st.ty = Number(snap.y || 0);
    applyMotionTransformAndBindings(el, motion, st.tx, st.ty, false);
    if (!motion.onSnap?.action) return;
    const vals = { ...(motion.onSnap.values || {}), snapId: snap.id, x: String(Math.round(st.tx)), y: String(Math.round(st.ty)) };
    void dispatchViewAction(state.root, state, motion.onSnap.action, vals, opener);
  };

  const runViewA11yAction = (button) => {
    const host = button.closest?.('[data-gfw-a11y-host]');
    const spec = viewA11ySpecs.get(button);
    const root = host?.closest?.('[data-gfw-screen]');
    const state = root && initialized.get(root);
    if (!host || !spec || !state || !current(state) || isViewDisabled(host)) return;
    if (spec.kind === 'hold') {
      // Read the action first: the local render can remove this host.
      const action = host.dataset.gfwHoldAction;
      const values = parseViewValues(host.dataset.gfwHoldValues);
      runViewLocal(host, host.getAttribute?.('data-gfw-hold-local'), null);
      void dispatchViewAction(root, state, action, values, button);
    } else if (spec.kind === 'drop') {
      const target = spec.target;
      if (!target?.isConnected || isViewDisabled(target)) return;
      // On a positional target this is a drop at the end.
      const slot = spec.remove ? null : dropSlotFor(target, host, 0, 0, Infinity);
      if (viewMove) setViewMove(null);
      void commitDrop(root, state, target, host, host.dataset.gfwDraggable || '', 1, spec.remove, slot, button);
    } else if (spec.kind === 'move') {
      if (viewMove?.el === host) {
        setViewMove(null);
      } else {
        setViewMove(host);
        if (host.dataset.gfwMoveHint) status(root, host.dataset.gfwMoveHint);
      }
    } else if (spec.kind === 'drop-at') {
      const source = viewMove?.el;
      const home = dropItemHome(host);
      setViewMove(null);
      if (!source?.isConnected || isViewDisabled(source) || !home) return;
      const at = home.items.filter(el => el !== source).indexOf(host) + (spec.edge === 'after' ? 1 : 0);
      const slot = dropSlotFor(home.zone, source, 0, 0, at);
      const handle = Array.from(source.children || []).find(isViewA11yBar)?.querySelector?.('[data-gfw-a11y-key="move"]') || null;
      // Focus follows the moved node, so the next action starts from it.
      handle?.focus?.({ preventScroll: true });
      if (!slot || slot.same) return;
      void commitDrop(root, state, home.zone, source, source.dataset.gfwDraggable || '', 1, false, slot, handle || button);
    } else if (spec.kind === 'snap') {
      snapViewMotionTo(host, state, spec.snap, button);
    } else if (spec.kind === 'scrub') {
      const cfg = spec.scrub || {};
      const initVal = Number(cfg.initialValue || 0);
      let next = initVal + Number(spec.delta || 0);
      if (cfg.minValue !== undefined && cfg.minValue !== null) next = Math.max(Number(cfg.minValue), next);
      if (cfg.maxValue !== undefined && cfg.maxValue !== null) next = Math.min(Number(cfg.maxValue), next);
      const applied = next - initVal;
      if (applied !== 0 && cfg.action) {
        const vals = { ...(cfg.values || {}), value: String(next), delta: String(applied) };
        void dispatchViewAction(root, state, cfg.action, vals, button);
      }
    } else if (spec.kind === 'scrub-exact') {
      const cfg = spec.scrub || {};
      if (cfg.tapHoldAction) {
        void dispatchViewAction(root, state, cfg.tapHoldAction, { ...(cfg.tapHoldValues || {}) }, button);
      }
    }
  };

  const viewMotionCurrent = ({ el, state, navigationEpoch }) => current(state) && el.isConnected &&
    state.navigationEpoch === navigationEpoch && el.closest('[data-gfw-screen]') === state.root;

  const settleViewMotion = (gesture, commit) => {
    const { el, motion, st, state, vx, vy } = gesture;
    if (!viewMotionCurrent(gesture)) return;
    const minX = Number(motion.minX || 0), maxX = Number(motion.maxX || 0);
    const minY = Number(motion.minY || 0), maxY = Number(motion.maxY || 0);
    let targetX = Math.max(minX, Math.min(maxX, st.tx));
    let targetY = Math.max(minY, Math.min(maxY, st.ty));
    let snapId = '';
    if (Array.isArray(motion.snapPoints) && motion.snapPoints.length) {
      const projX = (motion.axis === 'x' || motion.axis === 'both') && commit ? st.tx + vx * 0.14 : st.tx;
      const projY = (motion.axis === 'y' || motion.axis === 'both') && commit ? st.ty + vy * 0.14 : st.ty;
      let best = motion.snapPoints[0];
      let bestD = Infinity;
      for (const sp of motion.snapPoints) {
        const dx = projX - Number(sp.x || 0);
        const dy = projY - Number(sp.y || 0);
        const d = dx * dx + dy * dy;
        if (d < bestD) { bestD = d; best = sp; }
      }
      snapId = best.id || '';
      targetX = Number(best.x || 0);
      targetY = Number(best.y || 0);
    }
    const dispatchSnap = () => {
      if (!commit || !snapId || !motion.onSnap?.action || !viewMotionCurrent(gesture)) return;
      const vals = { ...(motion.onSnap.values || {}), snapId, x: String(Math.round(targetX)), y: String(Math.round(targetY)) };
      void dispatchViewAction(state.root, state, motion.onSnap.action, vals, el);
    };
    const reduceMotion = typeof window.matchMedia === 'function' && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
    if (reduceMotion || typeof requestAnimationFrame !== 'function' || (Math.abs(targetX - st.tx) < 0.25 && Math.abs(targetY - st.ty) < 0.25)) {
      st.tx = targetX;
      st.ty = targetY;
      applyMotionTransformAndBindings(el, motion, st.tx, st.ty, false);
      dispatchSnap();
      return;
    }
    const fromX = st.tx, fromY = st.ty;
    const dur = Math.max(50, Number(motion.springDurationMs || 280));
    const zeta = Math.max(0.15, Math.min(1.0, Number(motion.springDamping || 0.78)));
    const omega = 10.0;
    const start = Date.now();
    const step = () => {
      st.rafId = 0;
      if (!viewMotionCurrent(gesture)) return;
      const t = Math.min(1, (Date.now() - start) / dur);
      let ease = t;
      if (t > 0 && t < 1) {
        if (zeta >= 0.999) ease = 1 - Math.exp(-omega * t) * (1 + omega * t);
        else {
          const wd = omega * Math.sqrt(1 - zeta * zeta);
          ease = 1 - Math.exp(-zeta * omega * t) * (Math.cos(wd * t) + (zeta * omega / wd) * Math.sin(wd * t));
        }
      }
      st.tx = fromX + (targetX - fromX) * ease;
      st.ty = fromY + (targetY - fromY) * ease;
      applyMotionTransformAndBindings(el, motion, st.tx, st.ty, false);
      if (t < 1) st.rafId = requestAnimationFrame(step);
      else {
        st.rafId = 0;
        st.tx = targetX;
        st.ty = targetY;
        applyMotionTransformAndBindings(el, motion, st.tx, st.ty, false);
        dispatchSnap();
      }
    };
    st.rafId = requestAnimationFrame(step);
  };

  const parseViewValues = (raw) => {
    if (!raw) return {};
    try {
      const parsed = JSON.parse(raw);
      return parsed && typeof parsed === 'object' && !Array.isArray(parsed) ? parsed : {};
    } catch (_) {
      return {};
    }
  };

  // Resolves to 'done', to 'failed' after showing why, or to 'skipped' when
  // the screen could not take an action now.
  const dispatchViewAction = async (root, state, action, extraValues, opener) => {
    if (!action || modalOpen() || state.busy || state.leaving || historyBarrier?.pending || state.queryPending || state.uncertain || state.composing.size) return 'skipped';
    const route = state.config.routes.find((item) => components.matchRoutePath(item.path,
      state.config.route.split('?')[0].split('/').map(decodeURIComponent)));
    if (!route?.actions.includes(action)) {
      status(root, 'Choose an available action.', true);
      return 'failed';
    }
    state.actionExtra = extraValues || null;
    state.pendingViewFocus = captureViewFocus(root, state.config.route, opener);
    const requestId = crypto.randomUUID();
    const finish = beginResponse(state);
    if (!state.quietAction) status(root, 'Working…');
    try {
      await state.ready;
      if (!current(state) || !root.isConnected) return 'skipped';
      clearTimeout(state.checkpointTimer);
      const reply = await completeResponse(root, state, 'action', requestId, { action });
      await applyResponse(root, state, requestId, reply, opener);
      return 'done';
    } catch (error) {
      if (pendingViewFocus === state.pendingViewFocus) pendingViewFocus = null;
      if (current(state)) {
        status(root, error.message || 'Could not complete the action. Your text is still here.', true);
      }
      return 'failed';
    } finally {
      state.actionExtra = null;
      state.pendingViewFocus = null;
      finish();
    }
  };

  const inGuardMargin = (el, clientX, clientY, isPointer) => {
    if (!isPointer || typeof el?.getBoundingClientRect !== 'function') return false;
    const rawInsets = el?.dataset?.gfwGuardInsets || '';
    let top = 0, lead = 0, bot = 0, trail = 0;
    if (rawInsets) {
      const parts = rawInsets.split(',').map(v => parseFloat(v) || 0);
      if (parts.length === 4) [top, lead, bot, trail] = parts;
    } else {
      const inset = parseFloat(el?.dataset?.gfwGuardInset || '0');
      if (inset > 0) top = lead = bot = trail = inset;
    }
    if (!(top > 0 || lead > 0 || bot > 0 || trail > 0)) return false;
    const rect = el.getBoundingClientRect();
    if (!(rect.width > 0 && rect.height > 0)) return false;
    const lx = clientX - rect.left;
    const ly = clientY - rect.top;
    return (lead > 0 && lx < lead) || (trail > 0 && lx > rect.width - trail) ||
      (top > 0 && ly < top) || (bot > 0 && ly > rect.height - bot);
  };

  let activeHold = null;
  let lastHoldEndMs = 0;
  let activeDrag = null;
  let lastDragEndMs = 0;
  let activeScrub = null;
  let lastScrubEndMs = 0;

  const cancelScrub = () => {
    if (!activeScrub) return;
    clearTimeout(activeScrub.delayTimer);
    clearTimeout(activeScrub.tickTimer);
    if (activeScrub.overlay) {
      activeScrub.overlay.remove?.();
    }
    if (activeScrub.active) lastScrubEndMs = Date.now();
    activeScrub = null;
  };

  const renderScrubOverlay = (sc) => {
    if (!sc.overlay) {
      const mk = (tag, css) => {
        const el = document.createElement(tag);
        if (!el.style) el.style = {};
        if (css) el.style.cssText = css;
        return el;
      };
      const rect = sc.el.getBoundingClientRect ? sc.el.getBoundingClientRect() : null;
      const boxCss = rect && rect.width > 0 && rect.height > 0
        ? `position:fixed;left:${rect.left}px;top:${rect.top}px;width:${rect.width}px;height:${rect.height}px;`
        : 'position:fixed;inset:0;';
      const ov = mk('div', boxCss + 'pointer-events:none;z-index:9999;display:flex;align-items:center;justify-content:flex-end;padding:6px;gap:8px;box-sizing:border-box;');
      ov.setAttribute('data-gfw-scrub-overlay', '');
      ov.setAttribute('aria-hidden', 'true');
      const pill = mk('div', 'background:rgba(12,16,26,0.95);border:1.2px solid rgba(245,158,11,0.75);border-radius:14px;padding:6px 12px;text-align:center;min-width:86px;box-shadow:0 4px 14px rgba(0,0,0,0.7);');
      const val = mk('div', 'font-size:24px;font-weight:800;color:#fff;font-variant-numeric:tabular-nums;line-height:1.1;');
      const del = mk('div', 'font-size:12px;font-weight:800;font-variant-numeric:tabular-nums;');
      pill.append(val, del);
      const track = mk('div', 'position:relative;width:32px;height:86%;min-height:84px;background:rgba(10,13,22,0.92);border:1.2px solid rgba(255,255,255,0.24);border-radius:16px;display:flex;flex-direction:column;justify-content:space-between;align-items:center;padding:4px 0;');
      const up = mk('span', 'font-size:13px;font-weight:800;color:#86efac;');
      up.textContent = '+';
      const dn = mk('span', 'font-size:13px;font-weight:800;color:#fca5a5;');
      dn.textContent = '−';
      const thumb = mk('div', 'position:absolute;left:50%;width:20px;height:20px;border-radius:10px;background:#f59e0b;border:2px solid #fff;transform:translate(-50%,-50%);top:50%;');
      track.append(up, dn, thumb);
      ov.append(pill, track);
      const mountHost = document.body || sc.el.parentElement || sc.el;
      mountHost.append(ov);
      sc.overlay = ov;
      sc.valEl = val;
      sc.delEl = del;
      sc.thumbEl = thumb;
    }
    const delta = sc.currentValue - sc.initialValue;
    sc.valEl.textContent = String(sc.currentValue);
    sc.delEl.textContent = delta > 0 ? '+' + delta : (delta < 0 ? String(delta) : '±0');
    sc.delEl.style.color = delta > 0 ? '#86efac' : (delta < 0 ? '#fca5a5' : '#94a3b8');
    const pct = 50 - sc.norm * 38;
    sc.thumbEl.style.top = pct.toFixed(1) + '%';
    sc.thumbEl.style.background = sc.norm > 0.14 ? '#22c55e' : (sc.norm < -0.14 ? '#ef4444' : (sc.cfg.accentHex || '#f59e0b'));
  };

  const cancelHold = () => {
    if (!activeHold) return;
    clearTimeout(activeHold.timer);
    if (activeHold.fired) lastHoldEndMs = Date.now();
    activeHold = null;
  };

  // Hit-tests enabled drop targets, skipping the source's ExcludeTargetID.
  const findDropTargetAt = (x, y, excludeId = '') => {
    if (!Number.isFinite(x) || !Number.isFinite(y)) return null;
    const zones = Array.from(document.querySelectorAll('[data-gfw-droptarget]'));
    for (let i = zones.length - 1; i >= 0; i--) {
      const el = zones[i];
      if (typeof el.getBoundingClientRect !== 'function' || isViewDisabled(el)) continue;
      if (excludeId && (el.dataset?.gfwDropId || el.dataset?.gfwVid || '') === excludeId) continue;
      const rect = el.getBoundingClientRect();
      if (rect.width > 0 && rect.height > 0 && x >= rect.left && x <= rect.right && y >= rect.top && y <= rect.bottom) {
        return el;
      }
    }
    return null;
  };

  // Outlines the hovered drop target through CSS only, so assistive tech never sees it.
  const setDropHover = (drag, el) => {
    if (drag.hoverEl === el) return;
    if (drag.hoverEl) {
      drag.hoverEl.removeAttribute?.('data-gfw-drop-hover');
      drag.hoverEl.style?.removeProperty?.('--gfw-drop-tint');
    }
    drag.hoverEl = el || null;
    if (!el) return;
    el.setAttribute('data-gfw-drop-hover', drag.removeMode ? 'remove' : 'drop');
    const tint = drag.removeMode ? '' : (drag.previewTint || el.dataset?.gfwDropTint || '');
    if (tint) el.style?.setProperty?.('--gfw-drop-tint', tint);
  };

  // --- Board drags: hold to lift, a place among items, edge scrolling ---
  //
  // A DropZone with Positions takes a drop between its items (the direct
  // children, with an ID and a Draggable, of the target or of its
  // ContainerID node). The dropped node moves to its new place at once and
  // the action runs; the next tree from Go decides where it really is, and a
  // failed action moves it back.

  const DRAG_HOLD_SLOP = 14;
  const DRAG_POINTER_SLOP = 6;
  const DRAG_EDGE_ZONE = 64;
  const DRAG_EDGE_SPEED = 900;

  const findViewNode = (scope, id) => {
    if (!scope || !id) return null;
    if (viewNodeKey(scope) === id) return scope;
    for (const child of Array.from(scope.children || [])) {
      const found = findViewNode(child, id);
      if (found) return found;
    }
    return null;
  };

  const dropPositionsOf = (zone) => {
    const raw = zone?.getAttribute?.('data-gfw-drop-positions');
    return raw ? parseViewValues(raw) : null;
  };

  // The container and items of a positional target, or null when its
  // ContainerID node is gone.
  const dropItemsOf = (zone, positions) => {
    const container = positions.containerId ? findViewNode(zone, positions.containerId) : zone;
    if (!container) return null;
    const items = Array.from(container.children || []).filter(el =>
      !isViewA11yBar(el) && viewNodeKey(el) && el.hasAttribute?.('data-gfw-draggable'));
    return { container, items };
  };

  // The index a point takes among item rectangles along one axis.
  const dropIndexAt = (rects, x, y, horizontal, rtl) => {
    for (let i = 0; i < rects.length; i++) {
      const rect = rects[i];
      if (horizontal) {
        const mid = (rect.left + rect.right) / 2;
        if (rtl ? x > mid : x < mid) return i;
      } else if (y < (rect.top + rect.bottom) / 2) return i;
    }
    return rects.length;
  };

  // The place a node takes in a positional target: at a point, or at index
  // (the end when index is past the last item). same means it is there already.
  const dropSlotFor = (zone, dragEl, x, y, index) => {
    const positions = dropPositionsOf(zone);
    const found = positions && dropItemsOf(zone, positions);
    if (!found) return null;
    const others = found.items.filter(el => el !== dragEl);
    const horizontal = positions.axis === 'horizontal';
    if (index === undefined) {
      const rtl = horizontal && typeof window.getComputedStyle === 'function' &&
        window.getComputedStyle(found.container)?.direction === 'rtl';
      index = dropIndexAt(others.map(el => el.getBoundingClientRect()), x, y, horizontal, rtl);
    }
    index = Math.max(0, Math.min(others.length, index));
    return { zone, positions, container: found.container, horizontal, index,
      before: others[index] || null, after: others[index - 1] || null,
      same: found.items.indexOf(dragEl) === index };
  };

  const dropTargetKey = (el) => el?.dataset?.gfwDropId || el?.dataset?.gfwVid || '';

  const dropValuesFor = (zone, payload, count, remove, slot) => {
    const vals = {
      ...parseViewValues(zone.dataset.gfwDropValues),
      dragPayload: payload,
      dropTarget: dropTargetKey(zone),
      count: String(remove ? -count : count),
      remove: remove ? 'true' : 'false',
    };
    if (slot) {
      vals.dropBefore = slot.before ? viewNodeKey(slot.before) : '';
      vals.dropAfter = slot.after ? viewNodeKey(slot.after) : '';
    }
    return vals;
  };

  let dropLine = null;
  const hideDropLine = () => {
    dropLine?.remove?.();
    dropLine = null;
  };
  // The insertion line sits in the gap the dropped node would open.
  const showDropLine = (slot, tint) => {
    if (!slot || slot.same || typeof document.createElement !== 'function') {
      hideDropLine();
      return;
    }
    const box = slot.container.getBoundingClientRect();
    const after = slot.after?.getBoundingClientRect();
    const before = slot.before?.getBoundingClientRect();
    const style = typeof window.getComputedStyle === 'function' ? window.getComputedStyle(slot.container) : null;
    const gap = Math.max(0, Math.min(24, parseFloat(slot.horizontal ? style?.columnGap : style?.rowGap) || 8));
    const thick = 3;
    let left, top, width, height;
    if (slot.horizontal) {
      const rtl = style?.direction === 'rtl';
      const lead = (rect) => (rtl ? rect.right : rect.left);
      const trail = (rect) => (rtl ? rect.left : rect.right);
      const sign = rtl ? -1 : 1;
      const x = after && before ? (trail(after) + lead(before)) / 2
        : before ? lead(before) - sign * gap / 2
        : after ? trail(after) + sign * gap / 2
        : (rtl ? box.right - thick - (parseFloat(style?.paddingRight) || 0) : box.left + thick + (parseFloat(style?.paddingLeft) || 0));
      left = x - thick / 2; top = box.top + 4; width = thick; height = Math.max(8, box.height - 8);
    } else {
      const y = after && before ? (after.bottom + before.top) / 2
        : before ? before.top - gap / 2
        : after ? after.bottom + gap / 2
        : box.top + thick + (parseFloat(style?.paddingTop) || 0);
      left = box.left + 4; top = y - thick / 2; width = Math.max(8, box.width - 8); height = thick;
    }
    if (!dropLine) {
      dropLine = document.createElement('div');
      dropLine.setAttribute('data-gfw-drop-line', '');
      dropLine.setAttribute('aria-hidden', 'true');
      if (!dropLine.style) dropLine.style = {};
      dropLine.style.cssText = 'position:fixed;pointer-events:none;z-index:10000;border-radius:2px;';
      (document.body || slot.container).append(dropLine);
    }
    const color = slot.positions.indicatorHex || tint || '';
    dropLine.style.background = /^#[0-9a-fA-F]{6}([0-9a-fA-F]{2})?$/.test(color) ? color : '#2F6FED';
    dropLine.style.left = left + 'px';
    dropLine.style.top = top + 'px';
    dropLine.style.width = width + 'px';
    dropLine.style.height = height + 'px';
    dropLine.setAttribute('data-gfw-drop-line', slot.before ? viewNodeKey(slot.before) : '');
  };

  // The lifted preview is a copy of the source that follows the pointer.
  // Its styles count as applied: applying them again would undo the fixed position.
  const ghostKeeps = new Set(['data-gfw-vkind', 'data-gfw-vstyle', 'data-gfw-vstyle-applied', 'data-gfw-image']);
  const stripGhost = (el) => {
    for (const name of Array.from(el.getAttributeNames?.() || [])) {
      if (name === 'id' || name === 'name' || name === 'tabindex' || name === 'role' || name === 'href' || name.startsWith('aria-') ||
          (name.startsWith('data-gfw-') && !ghostKeeps.has(name))) el.removeAttribute(name);
    }
    for (const child of Array.from(el.children || [])) {
      if (isViewA11yBar(child)) child.remove();
      else stripGhost(child);
    }
  };
  const liftDragGhost = (drag) => {
    if (!drag.snapshot || typeof drag.el.cloneNode !== 'function') return;
    const rect = drag.el.getBoundingClientRect();
    const ghost = drag.el.cloneNode(true);
    stripGhost(ghost);
    ghost.setAttribute('data-gfw-drag-ghost', '');
    ghost.setAttribute('aria-hidden', 'true');
    ghost.setAttribute('inert', '');
    drag.grabX = drag.x - rect.left;
    drag.grabY = drag.y - rect.top;
    Object.assign(ghost.style, { position: 'fixed', left: rect.left + 'px', top: rect.top + 'px', width: rect.width + 'px',
      height: rect.height + 'px', margin: '0', zIndex: '9999', pointerEvents: 'none', boxSizing: 'border-box' });
    (drag.el.closest('[data-gfw-screen]') || document.body).append(ghost);
    drag.ghost = ghost;
    if (!seqReduced()) {
      ghost.style.transition = 'transform .12s ease-out';
      const lift = () => { if (drag.ghost === ghost) ghost.style.transform = 'scale(1.03)'; };
      if (typeof requestAnimationFrame === 'function') requestAnimationFrame(lift);
      else lift();
    }
  };
  const moveDragGhost = (drag) => {
    if (!drag.ghost) return;
    drag.ghost.style.left = (drag.x - drag.grabX) + 'px';
    drag.ghost.style.top = (drag.y - drag.grabY) + 'px';
  };
  // Lands the preview on rect (or drops it at once) and removes it.
  const dropDragGhost = (drag, rect) => {
    const ghost = drag.ghost;
    drag.ghost = null;
    if (!ghost) return;
    if (!rect || seqReduced() || !ghost.isConnected) {
      ghost.remove();
      return;
    }
    ghost.style.transition = 'left .16s ease-out, top .16s ease-out, transform .16s ease-out, opacity .16s ease-out';
    ghost.style.left = rect.left + 'px';
    ghost.style.top = rect.top + 'px';
    ghost.style.transform = 'scale(1)';
    ghost.style.opacity = '0.2';
    setTimeout(() => ghost.remove(), 180);
  };

  const viewportBox = () => {
    const vv = window.visualViewport;
    return { left: 0, top: 0, right: vv?.width || window.innerWidth || 0, bottom: vv?.height || window.innerHeight || 0 };
  };

  // How fast an edge scrolls, in px per second, for a pointer dist px inside
  // an edge zone of the given size: faster nearer the edge.
  const edgeScrollSpeed = (dist, zone) => {
    if (!(zone > 0) || dist >= zone) return 0;
    const depth = 1 - Math.max(0, dist) / zone;
    return Math.round(DRAG_EDGE_SPEED * depth * depth) || 60;
  };

  // The scroll areas a point can drive, innermost first, ending with the
  // page: those under it, and those it has just left past an edge, since a
  // finger at the screen edge is often outside a padded area.
  const scrollAreasAt = (x, y, drag) => {
    const areas = [];
    if (typeof document.elementFromPoint !== 'function' || typeof window.getComputedStyle !== 'function') return areas;
    const page = document.scrollingElement || document.documentElement;
    const seen = new Set();
    const add = (el) => {
      if (!el || seen.has(el) || el === page || el === document.body || el === drag.ghost || drag.ghost?.contains?.(el)) return;
      seen.add(el);
      const style = window.getComputedStyle(el);
      const scrollsX = /auto|scroll/.test(style.overflowX) && el.scrollWidth > el.clientWidth + 1;
      const scrollsY = /auto|scroll/.test(style.overflowY) && el.scrollHeight > el.clientHeight + 1;
      if (!scrollsX && !scrollsY) return;
      const rect = el.getBoundingClientRect();
      if (rect.width <= 0 || rect.height <= 0) return;
      let depth = 0;
      for (let up = el; up; up = up.parentElement) depth++;
      areas.push({ el, scrollsX, scrollsY, rect, depth });
    };
    for (let el = document.elementFromPoint(x, y); el; el = el.parentElement) add(el);
    const screen = drag.el.closest?.('[data-gfw-screen]');
    for (const el of Array.from(screen?.querySelectorAll?.('[data-gfw-scroll-id]') || [])) add(el);
    areas.sort((a, b) => b.depth - a.depth);
    if (page) {
      areas.push({ el: page, scrollsX: page.scrollWidth > page.clientWidth + 1, scrollsY: page.scrollHeight > page.clientHeight + 1, rect: viewportBox() });
    }
    return areas;
  };

  // One frame of edge scrolling: on each axis the innermost area that the
  // pointer is at the edge of, and that can still move that way, scrolls.
  const edgeScrollStep = (drag, dt) => {
    const view = viewportBox();
    const areas = scrollAreasAt(drag.x, drag.y, drag);
    let moved = false;
    for (const axis of ['x', 'y']) {
      const pos = axis === 'x' ? drag.x : drag.y;
      const cross = axis === 'x' ? drag.y : drag.x;
      for (const area of areas) {
        if (!(axis === 'x' ? area.scrollsX : area.scrollsY)) continue;
        const rect = area.rect;
        const lo = Math.max(axis === 'x' ? rect.left : rect.top, axis === 'x' ? view.left : view.top);
        const hi = Math.min(axis === 'x' ? rect.right : rect.bottom, axis === 'x' ? view.right : view.bottom);
        const crossLo = axis === 'x' ? rect.top : rect.left;
        const crossHi = axis === 'x' ? rect.bottom : rect.right;
        // Only an area the pointer is in, or has just left past this edge.
        if (hi <= lo || cross < crossLo || cross > crossHi || pos < lo - DRAG_EDGE_ZONE || pos > hi + DRAG_EDGE_ZONE) continue;
        const zone = Math.min(DRAG_EDGE_ZONE, (hi - lo) / 3);
        const back = edgeScrollSpeed(pos - lo, zone);
        const forward = edgeScrollSpeed(hi - pos, zone);
        const speed = forward > back ? forward : -back;
        if (!speed) continue;
        const prop = axis === 'x' ? 'scrollLeft' : 'scrollTop';
        const beforeValue = area.el[prop];
        area.el[prop] = beforeValue + speed * dt;
        if (Math.abs(area.el[prop] - beforeValue) >= 0.5) {
          moved = true;
          break;
        }
        // At its end: an outer area may take over.
      }
    }
    return moved;
  };

  const stopEdgeScroll = (drag) => {
    if (drag.edgeFrame && typeof cancelAnimationFrame === 'function') cancelAnimationFrame(drag.edgeFrame);
    drag.edgeFrame = 0;
  };
  const runEdgeScroll = (drag) => {
    if (!drag.edgeScroll || drag.edgeFrame || typeof requestAnimationFrame !== 'function') return;
    let last = 0;
    const frame = (now) => {
      drag.edgeFrame = 0;
      if (activeDrag !== drag || !drag.lifted) return;
      const dt = last ? Math.min(0.05, Math.max(0, (now - last) / 1000)) : 0.016;
      last = now;
      if (edgeScrollStep(drag, dt)) updateDragHover(drag);
      drag.edgeFrame = requestAnimationFrame(frame);
    };
    drag.edgeFrame = requestAnimationFrame(frame);
  };

  // Recomputes what the pointer is over. Runs on every move, after an edge
  // scroll and after the tree was refreshed under a held drag.
  const updateDragHover = (drag) => {
    const hit = findDropTargetAt(drag.x, drag.y, drag.excludeId);
    setDropHover(drag, hit);
    drag.slot = hit ? dropSlotFor(hit, drag.el, drag.x, drag.y) : null;
    showDropLine(drag.slot, drag.previewTint || hit?.dataset?.gfwDropTint || '');
    return hit;
  };

  // Lifts the source: from here the drag can drop and shows its preview.
  const liftDrag = (drag) => {
    if (drag.lifted) return;
    clearTimeout(drag.holdTimer);
    drag.holdTimer = null;
    drag.started = true;
    drag.lifted = true;
    cancelHold();
    try { drag.el.setPointerCapture?.(drag.pointerId); } catch (_) {}
    if (drag.pointerType === 'touch') {
      try { navigator.vibrate?.(10); } catch (_) {}
    }
    drag.el.setAttribute('data-gfw-drag-source', '');
    liftDragGhost(drag);
    updateDragHover(drag);
    runEdgeScroll(drag);
  };

  // Ends a drag without a drop: a second finger, a lost pointer, a hidden or
  // rotated page, Escape, or a source that left the tree.
  const cancelDrag = () => {
    const drag = activeDrag;
    if (!drag) return;
    activeDrag = null;
    clearTimeout(drag.holdTimer);
    stopEdgeScroll(drag);
    setDropHover(drag, null);
    hideDropLine();
    try { drag.el.releasePointerCapture?.(drag.pointerId); } catch (_) {}
    drag.el.removeAttribute?.('data-gfw-drag-source');
    dropDragGhost(drag, drag.lifted && drag.el.isConnected ? drag.el.getBoundingClientRect() : null);
    if (drag.lifted) lastDragEndMs = Date.now();
  };

  // Keeps a held drag honest after the tree changed under it.
  const reviewDragAfterUpdate = () => {
    const drag = activeDrag;
    if (drag) {
      if (!drag.el.isConnected || isViewDisabled(drag.el) || !drag.el.hasAttribute?.('data-gfw-draggable')) {
        cancelDrag();
      } else if (drag.lifted) {
        drag.payload = drag.el.dataset.gfwDraggable || drag.payload;
        drag.el.setAttribute('data-gfw-drag-source', '');
        if (drag.hoverEl && !drag.hoverEl.isConnected) drag.hoverEl = null;
        updateDragHover(drag);
      }
    }
    if (viewMove && (!viewMove.el.isConnected || isViewDisabled(viewMove.el) || !viewMove.el.hasAttribute?.('data-gfw-draggable'))) {
      viewMove = null;
    } else if (viewMove) {
      viewMove.el.setAttribute('data-gfw-move-picked', '');
    }
  };

  // Puts el in slot at once and returns how to undo it.
  const placeOptimistically = (el, slot) => {
    const origin = { parent: el.parentElement, next: null };
    const siblings = Array.from(origin.parent?.children || []);
    origin.next = siblings[siblings.indexOf(el) + 1] || null;
    if (slot.before) slot.container.insertBefore(el, slot.before);
    else if (slot.after) slot.container.insertBefore(el, Array.from(slot.container.children)[Array.from(slot.container.children).indexOf(slot.after) + 1] || null);
    else slot.container.append(el);
    return () => {
      if (!el.isConnected || !origin.parent?.isConnected) return false;
      const next = origin.next && origin.next.parentElement === origin.parent ? origin.next : null;
      const from = el.getBoundingClientRect?.();
      origin.parent.insertBefore(el, next);
      const to = el.getBoundingClientRect?.();
      if (from && to && !seqReduced() && typeof el.animate === 'function' && (from.left !== to.left || from.top !== to.top)) {
        el.animate([{ transform: `translate(${from.left - to.left}px, ${from.top - to.top}px)` }, { transform: 'none' }],
          { duration: 220, easing: 'ease-out' });
      }
      return true;
    };
  };

  // Sends a drop. On a positional target the node sits in its new place
  // while the action runs; Go's next tree is the authority. A refused or
  // failed action, or one that leaves the tree as it was, puts it back.
  // An answer can also be a question or a file, with the refresh still to come:
  // state.placements keeps each undo until then.
  const undoPlacement = (root, state, placed) => {
    state.placements = state.placements.filter((other) => other !== placed);
    const held = placed.el.contains?.(document.activeElement) ? document.activeElement : null;
    if (!placed.undo()) return false;
    if (held && document.activeElement !== held) held.focus?.({ preventScroll: true });
    hydrateViewAccessibility(root.querySelector?.('[data-gfw-view]') || root);
    return true;
  };
  const commitDrop = async (root, state, zone, el, payload, count, remove, slot, opener) => {
    if (slot?.same) return 'same';
    const vals = dropValuesFor(zone, payload, count, remove, slot);
    const undo = slot && !remove ? placeOptimistically(el, slot) : null;
    const placed = undo && { el, undo, answered: false };
    if (placed) state.placements = [...(state.placements || []), placed];
    // Moving a node blurs what it holds: keep focus on the moved node's button.
    const refocus = () => { if (undo && opener && el.contains?.(opener) && document.activeElement !== opener) opener.focus?.({ preventScroll: true }); };
    refocus();
    state.viewUnchanged = false;
    const outcome = await dispatchViewAction(root, state, zone.dataset.gfwDroptarget, vals, opener);
    if (!placed || !state.placements.includes(placed)) return outcome;
    placed.answered = true;
    if (outcome !== 'done' || state.viewUnchanged) {
      const restored = undoPlacement(root, state, placed);
      refocus();
      if (restored && outcome === 'skipped' && current(state)) status(root, 'That did not move. Try again.', true);
    }
    return outcome;
  };

  // --- Moving without dragging: pick up, then drop before or after an item ---
  let viewMove = null;
  const viewMoveScope = (el) => el.closest?.('[data-gfw-view]') || el.closest?.('[data-gfw-screen]') || document;
  const setViewMove = (host) => {
    const previous = viewMove?.el;
    previous?.removeAttribute?.('data-gfw-move-picked');
    viewMove = host ? { el: host } : null;
    host?.setAttribute?.('data-gfw-move-picked', '');
    const scope = viewMoveScope(host || previous);
    if (scope && scope !== document) hydrateViewAccessibility(scope);
  };
  // The positional target and items a host belongs to, if any.
  const dropItemHome = (host) => {
    for (let zone = host.parentElement?.closest?.('[data-gfw-drop-positions]'); zone; zone = zone.parentElement?.closest?.('[data-gfw-drop-positions]')) {
      const positions = dropPositionsOf(zone);
      const found = positions && dropItemsOf(zone, positions);
      if (found?.items.includes(host)) return { zone, positions, items: found.items };
    }
    return null;
  };
  const scopeHasPositions = (host) => !!viewMoveScope(host).querySelector?.('[data-gfw-drop-positions]');

  document.addEventListener('pointerdown', (event) => {
    const target = event.target && typeof event.target.closest === 'function' ? event.target : null;
    if (!target) return;
    if (typeof event.button === 'number' && event.button !== 0) return;
    // A second finger ends a hold-to-drag, pending or lifted.
    if (activeDrag?.holdMs && event.pointerId !== activeDrag.pointerId) {
      cancelDrag();
      return;
    }
    if (target.closest('[data-gfw-a11y]')) return;

    const flashEl = target.closest('[data-gfw-flash-hex]');
    if (flashEl && !viewActionBlocked(target, flashEl) && !inGuardMargin(flashEl, event.clientX, event.clientY, true)) {
      const hex = flashEl.dataset?.gfwFlashHex || '';
      if (/^#[0-9a-fA-F]{6}([0-9a-fA-F]{2})?$/.test(hex) && typeof document.createElement === 'function') {
        const wash = document.createElement('span');
        wash.className = 'gfw-flash-wash';
        wash.setAttribute('aria-hidden', 'true');
        wash.style.background = hex;
        flashEl.appendChild(wash);
        setTimeout(() => wash.remove(), 240);
      }
    }

    const dragEl = target.closest('[data-gfw-draggable]');
    if (dragEl && !viewActionBlocked(target, dragEl)) {
      cancelHold();
      // With HoldDelayMs a touch lifts after a still press and a mouse after a
      // short move, so a tap stays a tap and a touch can still scroll.
      const holdMs = Math.max(0, parseInt(dragEl.dataset.gfwDragHold || '0', 10) || 0);
      if (!holdMs) {
        event.preventDefault?.();
        try { dragEl.setPointerCapture?.(event.pointerId); } catch (_) {}
      }
      const multiRemove = dragEl.dataset.gfwMultiRemove === 'true';
      const startX = Number.isFinite(event.clientX) ? event.clientX : 0;
      const startY = Number.isFinite(event.clientY) ? event.clientY : 0;
      const drag = activeDrag = {
        pointerId: event.pointerId,
        pointerType: event.pointerType || 'mouse',
        holdMs,
        started: !holdMs,
        lifted: false,
        holdTimer: null,
        startX, startY, x: startX, y: startY,
        viewWidth: window.innerWidth || 0,
        snapshot: dragEl.dataset.gfwDragSnapshot === 'true',
        edgeScroll: dragEl.dataset.gfwDragEdgeScroll === 'true',
        ghost: null,
        slot: null,
        edgeFrame: 0,
        el: dragEl,
        payload: dragEl.dataset.gfwDraggable || '',
        swirlMultiply: dragEl.dataset.gfwSwirlMultiply === 'true',
        swirlMax: Math.max(1, parseInt(dragEl.dataset.gfwSwirlMax || '20', 10) || 20),
        multiRemove,
        removeMode: multiRemove && !!event.altKey,
        excludeId: dragEl.dataset.gfwExcludeTarget || '',
        previewTint: dragEl.dataset.gfwPreviewTint || '',
        hoverEl: null,
        count: 1,
        hoveredId: null,
        lastX: 0,
        lastY: 0,
        hasLast: false,
        prevVx: 0,
        prevVy: 0,
        hasPrevVec: false,
        accAngle: 0,
      };
      if (holdMs && drag.pointerType === 'touch') {
        drag.holdTimer = setTimeout(() => { if (activeDrag === drag) liftDrag(drag); }, holdMs);
      }
      return;
    }

    const motionEl = target.closest('[data-gfw-motion]');
    if (motionEl && !viewActionBlocked(target, motionEl)) {
      const motion = parseViewMotion(motionEl);
      const screen = motionEl.closest('[data-gfw-screen]');
      const state = screen && initialized.get(screen);
      if (motion && state && current(state)) {
        let st = motionStates.get(motionEl);
        if (!st) {
          st = { tx: 0, ty: 0, pressed: false, rafId: 0 };
          motionStates.set(motionEl, st);
        }
        if (st.rafId && typeof cancelAnimationFrame === 'function') {
          cancelAnimationFrame(st.rafId);
          st.rafId = 0;
        }
        st.pressed = true;
        applyMotionTransformAndBindings(motionEl, motion, st.tx, st.ty, true);
        try { motionEl.setPointerCapture?.(event.pointerId); } catch (_) {}
        const now = Date.now();
        activeMotion = {
          pointerId: event.pointerId,
          el: motionEl,
          state,
          navigationEpoch: state.navigationEpoch,
          motion,
          st,
          startX: Number.isFinite(event.clientX) ? event.clientX : 0,
          startY: Number.isFinite(event.clientY) ? event.clientY : 0,
          startTX: st.tx,
          startTY: st.ty,
          lastX: Number.isFinite(event.clientX) ? event.clientX : 0,
          lastY: Number.isFinite(event.clientY) ? event.clientY : 0,
          lastT: now,
          vx: 0,
          vy: 0,
          dragging: false,
        };
      }
    }

    const scrubEl = target.closest('[data-gfw-scrub]');
    if (scrubEl && !viewActionBlocked(target, scrubEl)) {
      try {
        const cfg = JSON.parse(scrubEl.getAttribute('data-gfw-scrub') || '{}');
        const rect = scrubEl.getBoundingClientRect ? scrubEl.getBoundingClientRect() : null;
        const frac = Number(cfg.centerFraction || 0);
        let inBand = true;
        if (frac > 0 && frac < 1 && rect && rect.width > 0 && Number.isFinite(event.clientX)) {
          const half = rect.width * frac * 0.5;
          inBand = Math.abs(event.clientX - (rect.left + rect.width * 0.5)) <= half;
        }
        if (inBand && cfg.action) {
          cancelScrub();
          const delayMs = Math.max(120, parseInt(cfg.delayMs || '240', 10) || 240);
          const sc = {
            pointerId: event.pointerId,
            el: scrubEl,
            cfg,
            startX: Number.isFinite(event.clientX) ? event.clientX : 0,
            startY: Number.isFinite(event.clientY) ? event.clientY : 0,
            halfSpan: Math.max(56, Math.min(((rect && rect.height) || 160) * 0.44, 150)),
            initialValue: Number(cfg.initialValue || 0),
            currentValue: Number(cfg.initialValue || 0),
            norm: 0,
            active: false,
            lastTickMs: 0,
            delayTimer: null,
            tickTimer: null,
            overlay: null,
          };
          const stepValue = (dir, mag) => {
            let next = sc.currentValue + dir * mag;
            if (cfg.minValue !== undefined && cfg.minValue !== null) next = Math.max(Number(cfg.minValue), next);
            if (cfg.maxValue !== undefined && cfg.maxValue !== null) next = Math.min(Number(cfg.maxValue), next);
            sc.currentValue = next;
          };
          const scheduleTick = () => {
            sc.tickTimer = setTimeout(() => {
              if (activeScrub !== sc || !sc.active || !sc.el.isConnected || isViewDisabled(sc.el)) {
                cancelScrub();
                return;
              }
              const mag = Math.abs(sc.norm);
              if (mag >= 0.14) {
                const dir = sc.norm > 0 ? 1 : -1;
                const step = Math.max(1, Number(cfg.step || 1));
                const fast = Math.max(step, Number(cfg.fastStep || 5));
                const interval = mag >= 0.80 ? 95 : (mag >= 0.48 ? 70 : 190);
                const amount = mag >= 0.80 ? fast : step;
                const now = Date.now();
                if (now - sc.lastTickMs >= interval) {
                  sc.lastTickMs = now;
                  stepValue(dir, amount);
                  renderScrubOverlay(sc);
                }
              }
              if (activeScrub === sc && sc.active) scheduleTick();
            }, 30);
          };
          sc.delayTimer = setTimeout(() => {
            if (activeScrub !== sc || !sc.el.isConnected || isViewDisabled(sc.el)) {
              cancelScrub();
              return;
            }
            cancelHold();
            sc.active = true;
            sc.lastTickMs = Date.now();
            renderScrubOverlay(sc);
            scheduleTick();
          }, delayMs);
          activeScrub = sc;
        }
      } catch (_) {}
    }

    const holdEl = target.closest('[data-gfw-hold-action]');
    if (!holdEl || viewActionBlocked(target, holdEl)) return;
    if (activeScrub && activeScrub.el === holdEl) return;
    if (inGuardMargin(holdEl, event.clientX, event.clientY, Number.isFinite(event.clientX) && Number.isFinite(event.clientY))) return;
    cancelHold();
    const delayMs = Math.max(50, parseInt(holdEl.dataset.gfwHoldDelay || '380', 10) || 380);
    const repeatMs = Math.max(0, parseInt(holdEl.dataset.gfwHoldRepeat || '0', 10) || 0);
    const cancelPt = parseFloat(holdEl.dataset.gfwHoldCancel || '20') || 20;
    const holdState = {
      pointerId: event.pointerId,
      startX: Number.isFinite(event.clientX) ? event.clientX : 0,
      startY: Number.isFinite(event.clientY) ? event.clientY : 0,
      cancelPt,
      action: holdEl.dataset.gfwHoldAction || '',
      values: parseViewValues(holdEl.dataset.gfwHoldValues),
      local: holdEl.getAttribute('data-gfw-hold-local') || '',
      el: holdEl,
      repeatMs,
      fired: false,
      timer: null,
    };
    const fireHold = () => {
      if (activeHold !== holdState) return;
      holdState.fired = true;
      const currentRoot = document.querySelector('[data-gfw-screen]');
      const currentState = currentRoot && initialized.get(currentRoot);
      if (currentRoot && currentState) {
        runViewLocal(holdState.el, holdState.local, null);
        void dispatchViewAction(currentRoot, currentState, holdState.action, holdState.values, null);
      }
      if (holdState.repeatMs > 0 && activeHold === holdState) {
        holdState.timer = setTimeout(fireHold, holdState.repeatMs);
      }
    };
    activeHold = holdState;
    holdState.timer = setTimeout(fireHold, delayMs);
  });

  document.addEventListener('pointermove', (event) => {
    if (activeScrub && (activeScrub.pointerId === undefined || activeScrub.pointerId === event.pointerId)) {
      const sc = activeScrub;
      if (!sc.el.isConnected || isViewDisabled(sc.el)) {
        cancelScrub();
        return;
      }
      const cx = Number.isFinite(event.clientX) ? event.clientX : sc.startX;
      const cy = Number.isFinite(event.clientY) ? event.clientY : sc.startY;
      if (!sc.active) {
        if (Math.hypot(cx - sc.startX, cy - sc.startY) > 18) cancelScrub();
      } else {
        event.preventDefault?.();
        const dy = -(cy - sc.startY);
        const norm = Math.max(-1, Math.min(1, dy / sc.halfSpan));
        const prevZ = sc.norm >= 0.14 ? 1 : (sc.norm <= -0.14 ? -1 : 0);
        const nextZ = norm >= 0.14 ? 1 : (norm <= -0.14 ? -1 : 0);
        sc.norm = norm;
        if (prevZ === 0 && nextZ !== 0) {
          const step = Math.max(1, Number(sc.cfg.step || 1));
          let next = sc.currentValue + (nextZ > 0 ? step : -step);
          if (sc.cfg.minValue !== undefined && sc.cfg.minValue !== null) next = Math.max(Number(sc.cfg.minValue), next);
          if (sc.cfg.maxValue !== undefined && sc.cfg.maxValue !== null) next = Math.min(Number(sc.cfg.maxValue), next);
          sc.currentValue = next;
          sc.lastTickMs = Date.now();
        }
        renderScrubOverlay(sc);
        return;
      }
    }
    if (activeHold && (activeHold.pointerId === undefined || activeHold.pointerId === event.pointerId)) {
      const dx = (event.clientX ?? activeHold.startX) - activeHold.startX;
      const dy = (event.clientY ?? activeHold.startY) - activeHold.startY;
      if (Math.hypot(dx, dy) > activeHold.cancelPt) cancelHold();
    }
    if (activeMotion && (activeMotion.pointerId === undefined || activeMotion.pointerId === event.pointerId)) {
      const m = activeMotion;
      if (!viewMotionCurrent(m)) {
        activeMotion = null;
        m.st.pressed = false;
        return;
      }
      if (m.motion.axis !== 'press') {
        const cx = Number.isFinite(event.clientX) ? event.clientX : m.lastX;
        const cy = Number.isFinite(event.clientY) ? event.clientY : m.lastY;
        const dx = cx - m.startX;
        const dy = cy - m.startY;
        const allowX = m.motion.axis === 'x' || m.motion.axis === 'both';
        const allowY = m.motion.axis === 'y' || m.motion.axis === 'both';
        if (!m.dragging) {
          const primary = (allowX && allowY) ? Math.hypot(dx, dy) : (allowX ? Math.abs(dx) : Math.abs(dy));
          if (primary >= 4) {
            m.dragging = true;
            cancelHold();
          }
        }
        if (m.dragging) {
          event.preventDefault?.();
          const now = Date.now();
          const dt = Math.max(0.004, (now - m.lastT) / 1000);
          m.vx = (cx - m.lastX) / dt;
          m.vy = (cy - m.lastY) / dt;
          m.lastX = cx;
          m.lastY = cy;
          m.lastT = now;
          const minX = Number(m.motion.minX || 0), maxX = Number(m.motion.maxX || 0);
          const minY = Number(m.motion.minY || 0), maxY = Number(m.motion.maxY || 0);
          if (allowX) m.st.tx = applyRubberBand(m.startTX + dx, minX, maxX, !!m.motion.rubberBand);
          if (allowY) m.st.ty = applyRubberBand(m.startTY + dy, minY, maxY, !!m.motion.rubberBand);
          applyMotionTransformAndBindings(m.el, m.motion, m.st.tx, m.st.ty, true);
        }
      }
      return;
    }
    if (!activeDrag || (activeDrag.pointerId !== undefined && activeDrag.pointerId !== event.pointerId)) return;
    const x = event.clientX;
    const y = event.clientY;
    if (!activeDrag.el.isConnected) {
      cancelDrag();
      return;
    }
    if (Number.isFinite(x) && Number.isFinite(y)) {
      activeDrag.x = x;
      activeDrag.y = y;
    }
    if (!activeDrag.started) {
      const moved = Math.hypot(activeDrag.x - activeDrag.startX, activeDrag.y - activeDrag.startY);
      if (activeDrag.pointerType === 'touch') {
        // The finger moved before the lift: this touch scrolls instead.
        if (moved > DRAG_HOLD_SLOP) cancelDrag();
        return;
      }
      if (moved < DRAG_POINTER_SLOP) return;
    }
    event.preventDefault?.();
    if (!activeDrag.lifted) liftDrag(activeDrag);
    moveDragGhost(activeDrag);
    const hit = updateDragHover(activeDrag);
    const hitId = hit ? (hit.dataset.gfwDropId || hit.dataset.gfwVid || hit.dataset.gfwDroptarget) : null;
    if (hitId !== activeDrag.hoveredId) {
      activeDrag.hoveredId = hitId;
      activeDrag.count = 1;
      activeDrag.accAngle = 0;
      activeDrag.hasLast = false;
      activeDrag.hasPrevVec = false;
    }
    if (activeDrag.swirlMultiply && hitId !== null && Number.isFinite(x) && Number.isFinite(y)) {
      if (!activeDrag.hasLast) {
        activeDrag.lastX = x;
        activeDrag.lastY = y;
        activeDrag.hasLast = true;
      } else {
        const vx = x - activeDrag.lastX;
        const vy = y - activeDrag.lastY;
        if (Math.hypot(vx, vy) >= 7) {
          activeDrag.lastX = x;
          activeDrag.lastY = y;
          if (activeDrag.hasPrevVec) {
            const dTheta = Math.atan2(activeDrag.prevVx * vy - activeDrag.prevVy * vx, activeDrag.prevVx * vx + activeDrag.prevVy * vy);
            if (Math.abs(dTheta) >= 1.8) activeDrag.accAngle *= 0.5;
            else if (Math.abs(dTheta) < 0.05) activeDrag.accAngle *= 0.82;
            else activeDrag.accAngle += dTheta;
            if (Math.abs(activeDrag.accAngle) >= 5.4) {
              activeDrag.accAngle = 0;
              if (activeDrag.count < activeDrag.swirlMax) activeDrag.count++;
            }
          }
          activeDrag.prevVx = vx;
          activeDrag.prevVy = vy;
          activeDrag.hasPrevVec = true;
        }
      }
    }
  });

  const finishPointer = (event, commit) => {
    if (activeScrub && (activeScrub.pointerId === undefined || activeScrub.pointerId === event.pointerId)) {
      const sc = activeScrub;
      const wasActive = sc.active;
      const connected = !!sc.el.isConnected && !isViewDisabled(sc.el);
      const inDeadzone = Math.abs(sc.norm) < 0.14;
      const delta = sc.currentValue - sc.initialValue;
      const finalVal = sc.currentValue;
      const cfg = sc.cfg;
      const el = sc.el;
      cancelScrub();
      if (wasActive && commit && connected) {
        const root = el.closest('[data-gfw-screen]') || document.querySelector('[data-gfw-screen]');
        const state = root && initialized.get(root);
        if (root && state) {
          if (delta !== 0) {
            const vals = { ...(cfg.values || {}), value: String(finalVal), delta: String(delta) };
            void dispatchViewAction(root, state, cfg.action, vals, el);
          } else if (inDeadzone && cfg.tapHoldAction) {
            void dispatchViewAction(root, state, cfg.tapHoldAction, { ...(cfg.tapHoldValues || {}) }, el);
          }
        }
        return;
      }
    }
    if (activeHold && (activeHold.pointerId === undefined || activeHold.pointerId === event.pointerId)) {
      cancelHold();
    }
    if (activeMotion && (activeMotion.pointerId === undefined || activeMotion.pointerId === event.pointerId)) {
      const m = activeMotion;
      activeMotion = null;
      try { m.el.releasePointerCapture?.(m.pointerId); } catch (_) {}
      m.st.pressed = false;
      if (!viewMotionCurrent(m)) return;
      if (m.motion.axis === 'press') {
        applyMotionTransformAndBindings(m.el, m.motion, m.st.tx, m.st.ty, false);
      } else if (m.dragging) {
        lastMotionDragEndMs = Date.now();
        settleViewMotion(m, commit);
      } else {
        applyMotionTransformAndBindings(m.el, m.motion, m.st.tx, m.st.ty, false);
      }
      return;
    }
    if (!activeDrag || (activeDrag.pointerId !== undefined && activeDrag.pointerId !== event.pointerId)) return;
    const drag = activeDrag;
    if (!commit || !drag.started || !drag.el.isConnected) {
      // A press that never lifted stays a tap: its click follows.
      cancelDrag();
      return;
    }
    activeDrag = null;
    clearTimeout(drag.holdTimer);
    stopEdgeScroll(drag);
    setDropHover(drag, null);
    hideDropLine();
    try { drag.el.releasePointerCapture?.(drag.pointerId); } catch (_) {}
    drag.el.removeAttribute?.('data-gfw-drag-source');
    lastDragEndMs = Date.now();
    const dropEl = findDropTargetAt(event.clientX, event.clientY, drag.excludeId);
    const root = dropEl && (dropEl.closest('[data-gfw-screen]') || document.querySelector('[data-gfw-screen]'));
    const state = root && initialized.get(root);
    if (!root || !state) {
      dropDragGhost(drag, drag.el.getBoundingClientRect?.());
      return;
    }
    const slot = dropSlotFor(dropEl, drag.el, event.clientX, event.clientY);
    // The node is in its new place before this returns; the preview lands on it.
    void commitDrop(root, state, dropEl, drag.el, drag.payload, Math.max(1, drag.count), drag.removeMode, slot, dropEl);
    dropDragGhost(drag, drag.el.getBoundingClientRect?.());
  };

  // A lifted touch drag owns the gesture: the page under it must not pan.
  document.addEventListener('touchmove', (event) => {
    if (activeDrag?.lifted && activeDrag.pointerType === 'touch' && event.cancelable) event.preventDefault();
  }, { passive: false });
  document.addEventListener('contextmenu', (event) => {
    if (activeDrag?.holdMs && activeDrag.pointerType === 'touch') event.preventDefault?.();
  });
  document.addEventListener('visibilitychange', () => { if (document.hidden) cancelDrag(); });
  document.addEventListener('keydown', (event) => {
    if (event.key !== 'Escape' || (!activeDrag?.lifted && !viewMove)) return;
    cancelDrag();
    if (viewMove) setViewMove(null);
  });
  if (typeof window.addEventListener === 'function') {
    for (const type of ['pagehide', 'blur', 'orientationchange', 'popstate']) {
      window.addEventListener(type, () => { if (activeDrag?.holdMs || activeDrag?.lifted) cancelDrag(); });
    }
    // A new width is a rotation or a split view; a browser bar only changes the height.
    window.addEventListener('resize', () => {
      if ((activeDrag?.holdMs || activeDrag?.lifted) && (window.innerWidth || 0) !== activeDrag.viewWidth) cancelDrag();
    });
  }

  document.addEventListener('pointerup', (event) => finishPointer(event, true));
  document.addEventListener('pointercancel', (event) => finishPointer(event, false));

  document.addEventListener('click', (event) => {
    const target = event.target && typeof event.target.closest === 'function' ? event.target : null;
    if (!target) return;
    const a11yButton = target.closest('[data-gfw-a11y-action]');
    if (a11yButton) {
      event.preventDefault();
      runViewA11yAction(a11yButton);
      return;
    }
    const scrim = target.closest('[data-gfw-overlay-scrim]');
    if (scrim) {
      event.preventDefault();
      if (!modalOpen()) dismissViewOverlay(scrim.closest('[data-gfw-overlay]'));
      return;
    }
    const segment = target.closest('[data-gfw-pick-value]');
    if (segment) {
      event.preventDefault();
      pickViewSegment(segment, false);
      return;
    }
    if (target.closest('[data-gfw-view-input], [data-gfw-view-slider], [data-gfw-view-select]')) return;
    const destEl = target.closest('[data-gfw-view-dest]');
    if (destEl) {
      const root = destEl.closest('[data-gfw-screen]');
      const state = root && initialized.get(root);
      if (state) {
        event.preventDefault();
        if (destEl.closest('[data-gfw-composer-header]') && state.config?.composer?.disabled) return;
        navigate(root, state, destEl.dataset.gfwViewDest);
      }
      return;
    }
    if (target.closest('[data-gfw-view-switch]')) return;
    const actionEl = target.closest('[data-gfw-view-action]');
    if (!actionEl) return;
    const localRaw = actionEl.getAttribute('data-gfw-local') || actionEl.getAttribute('data-gfw-tap-local');
    if (viewActionBlocked(target, actionEl)) {
      event.preventDefault();
      return;
    }
    if (Date.now() - lastHoldEndMs < 240 || Date.now() - lastDragEndMs < 240 || Date.now() - lastMotionDragEndMs < 240 || Date.now() - lastScrubEndMs < 240) {
      event.preventDefault();
      return;
    }
    const isPointerClick = Number.isFinite(event.clientX) && Number.isFinite(event.clientY) &&
      (event.detail !== 0 || event.clientX !== 0 || event.clientY !== 0);
    if (inGuardMargin(actionEl, event.clientX, event.clientY, isPointerClick)) {
      event.preventDefault();
      return;
    }
    const root = actionEl.closest('[data-gfw-screen]');
    const state = root && initialized.get(root);
    if (!state) return;
    event.preventDefault();
    if (actionEl.closest('[data-gfw-composer-header]') && state.config?.composer?.disabled) return;
    // Read the action and values before the local render, which can remove
    // or rebuild actionEl.
    const action = actionEl.dataset.gfwViewAction;
    const values = parseViewValues(actionEl.dataset.gfwViewValues);
    runViewLocal(actionEl, localRaw, null);
    void dispatchViewAction(root, state, action, values, actionEl);
  });

  document.addEventListener('keydown', (event) => {
    if (event.key !== 'Enter' && event.key !== ' ') return;
    const target = event.target && typeof event.target.closest === 'function' ? event.target : null;
    if (!target || target.tagName === 'BUTTON' || target.tagName === 'A' || target.tagName === 'INPUT' || target.tagName === 'TEXTAREA' || target.tagName === 'SELECT') return;
    const actionEl = target.closest('[data-gfw-view-action], [data-gfw-hold-action]');
    // A group host acts through its actions bar buttons, never through a key on a descendant.
    if (!actionEl || actionEl.hasAttribute?.('data-gfw-a11y-host')) return;
    if (viewActionBlocked(target, actionEl)) {
      event.preventDefault();
      return;
    }
    const root = actionEl.closest('[data-gfw-screen]');
    const state = root && initialized.get(root);
    if (!state) return;
    event.preventDefault();
    const tap = actionEl.hasAttribute('data-gfw-view-action');
    // Read the action and values before the local render, as a click does.
    const action = tap ? actionEl.dataset.gfwViewAction : actionEl.dataset.gfwHoldAction;
    const values = parseViewValues(tap ? actionEl.dataset.gfwViewValues : actionEl.dataset.gfwHoldValues);
    runViewLocal(actionEl, tap ? (actionEl.getAttribute('data-gfw-local') || actionEl.getAttribute('data-gfw-tap-local')) :
      actionEl.getAttribute('data-gfw-hold-local'), null);
    void dispatchViewAction(root, state, action, values, actionEl);
  });

  document.addEventListener('change', (event) => {
    const target = event.target;
    if (target && typeof target.hasAttribute === 'function' && !target.disabled) {
      if (target.hasAttribute('data-gfw-view-slider')) {
        delete target.dataset.gfwSliding;
        const value = String(target.value ?? '');
        dispatchViewValue(target, target.dataset.gfwViewSlider, value, { type: 'number', number: Number(value) || 0 });
        return;
      }
      if (target.hasAttribute('data-gfw-view-select')) {
        const value = String(target.value ?? '');
        dispatchViewValue(target, target.dataset.gfwViewSelect, value, { type: 'string', string: value });
        return;
      }
    }
    if (!target || typeof target.hasAttribute !== 'function' || !target.hasAttribute('data-gfw-view-switch') || target.disabled) return;
    const root = target.closest('[data-gfw-screen]');
    const state = root && initialized.get(root);
    if (!state) return;
    // Read the action and values before the local render, as a click does.
    const action = target.dataset.gfwViewSwitch;
    const extra = { ...parseViewValues(target.dataset.gfwViewValues), checked: String(!!target.checked) };
    runViewLocal(target, target.getAttribute('data-gfw-local'), { type: 'bool', bool: !!target.checked });
    void dispatchViewAction(root, state, action, extra, target);
  });

  document.addEventListener('input', (event) => {
    const target = event.target;
    if (!target || typeof target.hasAttribute !== 'function' || target.disabled) return;
    if (target.hasAttribute('data-gfw-view-slider')) {
      target.dataset.gfwSliding = '1';
      return;
    }
    if (!target.hasAttribute('data-gfw-view-input')) return;
    // Rewriting the value mid-composition would break the IME's text.
    if (!event.isComposing) fitViewInput(target);
    viewInputDirty.add(target);
    if (target.dataset.gfwViewChange && !event.isComposing) scheduleViewChange(target);
  });

  document.addEventListener('compositionend', (event) => {
    const target = event.target;
    if (!target?.hasAttribute?.('data-gfw-view-input') || target.disabled) return;
    fitViewInput(target);
    if (target.dataset?.gfwViewChange) scheduleViewChange(target);
  });

  const viewLoadState = (event, state) => {
    const img = event.target;
    if (img?.tagName !== 'IMG' || !img.hasAttribute?.('data-gfw-image')) return;
    img.parentElement?.setAttribute?.('data-gfw-image-state', state);
  };
  // A picture from the cache, or a data URI, can finish before this script
  // listens for its load event. Read the state such pictures are already in.
  const settleViewImages = (scope) => {
    for (const img of Array.from(scope?.querySelectorAll?.('img[data-gfw-image]') || [])) {
      if (!img.complete || !img.getAttribute?.('src') || img.parentElement?.getAttribute?.('data-gfw-image-state') !== 'loading') continue;
      img.parentElement?.setAttribute?.('data-gfw-image-state', img.naturalWidth > 0 ? 'loaded' : 'error');
    }
  };
  document.addEventListener('load', (event) => viewLoadState(event, 'loaded'), true);
  document.addEventListener('error', (event) => viewLoadState(event, 'error'), true);

  document.addEventListener('keydown', (event) => {
    if (event.isComposing) return;
    const target = event.target && typeof event.target.closest === 'function' ? event.target : null;
    if (event.key === 'Escape') {
      const overlay = viewTopOverlay();
      if (overlay && !modalOpen() && dismissViewOverlay(overlay)) event.preventDefault();
      return;
    }
    if (!target) return;
    if (event.key === 'Tab') {
      const overlay = target.closest('[data-gfw-overlay][data-gfw-open]');
      if (!overlay || overlay !== viewTopOverlay()) return;
      const stops = viewFocusables(overlay.querySelector('[data-gfw-overlay-panel]') || overlay);
      if (!stops.length) {
        event.preventDefault();
        return;
      }
      const first = stops[0];
      const last = stops[stops.length - 1];
      if (event.shiftKey && (target === first || !stops.includes(target))) {
        event.preventDefault();
        last.focus?.();
      } else if (!event.shiftKey && (target === last || !stops.includes(target))) {
        event.preventDefault();
        first.focus?.();
      }
      return;
    }
    if (event.key === 'Enter' && target.hasAttribute?.('data-gfw-view-input') && !target.disabled) {
      if (target.tagName === 'TEXTAREA' && !event.metaKey && !event.ctrlKey) return;
      event.preventDefault();
      flushViewChange(target);
      viewInputDirty.delete(target);
      dispatchViewValue(target, target.dataset.gfwViewInput, String(target.value ?? ''));
      return;
    }
    const segment = target.closest('[data-gfw-pick-value]');
    if (segment && ['ArrowRight', 'ArrowDown', 'ArrowLeft', 'ArrowUp', 'Home', 'End'].includes(event.key)) {
      const group = segment.closest('[data-gfw-view-picker]');
      const radios = Array.from(group?.querySelectorAll('[data-gfw-pick-value]') || []).filter((radio) => !radio.disabled);
      const at = radios.indexOf(segment);
      if (at < 0) return;
      event.preventDefault();
      let next = at;
      if (event.key === 'Home') next = 0;
      else if (event.key === 'End') next = radios.length - 1;
      else if (event.key === 'ArrowRight' || event.key === 'ArrowDown') next = (at + 1) % radios.length;
      else next = (at - 1 + radios.length) % radios.length;
      pickViewSegment(radios[next], true);
    }
  });

  new MutationObserver(() => scan()).observe(document.documentElement, {
    childList: true, subtree: true, attributes: true, attributeFilter: ['data-gfw-config'],
  });
  scan();
  if (runtime) (runtime.loadedModules ||= {})['gfm-webview'] = true;
})();
