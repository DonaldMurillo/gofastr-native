(() => {
  'use strict';
  const namePattern = /^[a-z][a-z0-9.-]{0,79}\/v[1-9][0-9]{0,2}$/;
  const tokenPattern = /^[A-Za-z0-9_.:-]{1,128}$/;
  const isSafeToken = value => typeof value === 'string' && tokenPattern.test(value) && value !== '.' && value !== '..';
  const validEventMap = (map, valueCheck) => {
    if (map === undefined || map === null) return true;
    if (typeof map !== 'object' || Array.isArray(map)) return false;
    const keys = Object.keys(map);
    if (keys.length > 200) return false;
    return keys.every(key => isSafeToken(key) && valueCheck(map[key]));
  };
  const adapters = names => {
    if (!Array.isArray(names) || new Set(names).size !== names.length) throw new Error('Invalid selected component extensions.');
    const definitions = window.__gofastr_component_extension_definitions || [];
    if (!Array.isArray(definitions)) throw new Error('Invalid compiled component registrations.');
    return new Map(names.map(name => {
      const matches = definitions.filter(item => item?.name === name);
      const adapter = matches[0];
      if (!namePattern.test(name) || matches.length !== 1 || typeof adapter.mount !== 'function' || typeof adapter.capabilities !== 'function') {
        throw new Error('Required rendering adapter is missing or invalid: ' + name);
      }
      const facts = adapter.capabilities();
      if (!facts || Object.keys(facts).length !== 1 || !Object.hasOwn(facts, name) || !['available', 'fallback', 'unavailable'].includes(facts[name])) {
        throw new Error('Invalid rendering adapter capabilities: ' + name);
      }
      return [name, { adapter, support: facts[name] }];
    }));
  };
  const capabilities = (names = []) => Object.fromEntries(Array.from(adapters(names), ([name, entry]) => [name, entry.support]));
  const create = root => {
    const entries = new Map();
    let disposed = false;
    let open;
    const release = entry => {
      entry.active = false;
      try { entry.instance?.dispose(); } catch (_) {}
      entry.container.remove();
    };
    const reconcile = (snapshots = [], options = {}) => {
      if (disposed) return;
      if (!Array.isArray(snapshots)) throw new Error('Invalid component snapshots.');
      const selected = adapters(options.names || []);
      const identifiers = new Set();
      for (const snapshot of snapshots) {
        if (!snapshot || !isSafeToken(snapshot.id) || identifiers.has(snapshot.id) ||
            typeof snapshot.payload !== 'string' || new TextEncoder().encode(snapshot.payload).length > 2 * 1024 * 1024 ||
            !validEventMap(snapshot.destinations, value => typeof value === 'string' && value.length > 0 && new TextEncoder().encode(value).length <= 4096) ||
            !validEventMap(snapshot.actions, isSafeToken) ||
            Object.keys(snapshot.actions || {}).some(key => Object.hasOwn(snapshot.destinations || {}, key))) {
          throw new Error('Invalid or oversized component snapshot.');
        }
        identifiers.add(snapshot.id);
      }
      open = options.open;
      for (const [identifier, entry] of entries) {
        const snapshot = snapshots.find(item => item.id === identifier);
        if (!snapshot || snapshot.name !== entry.snapshot.name) { release(entry); entries.delete(identifier); }
      }
      const viewRoots = Array.from(root.querySelectorAll('[data-gfw-view], [data-gfw-composer-header]'));
      const findSlottedHost = id => {
        for (const viewRoot of viewRoots) {
          for (const el of viewRoot.querySelectorAll('[data-gfw-component]')) {
            if (el.getAttribute('data-gfw-component') === id) return el;
          }
        }
        return null;
      };
      let group = root.querySelector('[data-gfw-components]');
      const containers = [];
      let failure;
      for (const snapshot of snapshots) {
        const slottedHost = findSlottedHost(snapshot.id);
        let entry = entries.get(snapshot.id);
        if (slottedHost) {
          if (!entry) {
            slottedHost.replaceChildren();
            slottedHost.setAttribute('data-gfw-component-name', snapshot.name);
            entry = { container: slottedHost, snapshot, active: true, slotted: true };
            entries.set(snapshot.id, entry);
          } else {
            if (entry.container !== slottedHost) {
              if (typeof slottedHost.replaceWith === 'function') slottedHost.replaceWith(entry.container);
              else if (slottedHost.parentElement) {
                slottedHost.parentElement.insertBefore(entry.container, slottedHost);
                slottedHost.remove();
              }
            }
            entry.slotted = true;
          }
        } else {
          if (!entry) {
            const container = document.createElement('div');
            container.setAttribute('data-gfw-component', snapshot.id);
            container.setAttribute('data-gfw-component-name', snapshot.name);
            entry = { container, snapshot, active: true, slotted: false };
            entries.set(snapshot.id, entry);
          } else {
            entry.slotted = false;
          }
          containers.push(entry.container);
        }
        entry.snapshot = snapshot;
        try {
          const selectedAdapter = selected.get(snapshot.name);
          if (!selectedAdapter || selectedAdapter.support !== 'available') throw new Error('Required rendering adapter is unavailable: ' + snapshot.name);
          if (entry.instance) entry.instance.update(snapshot);
          else {
            entry.active = true;
            const generation = entry.generation = (entry.generation || 0) + 1;
            entry.instance = selectedAdapter.adapter.mount(entry.container, snapshot, {
              config: options.config?.[snapshot.name],
              open: key => {
                const source = entry.snapshot;
                const current = () => entry.active && entry.generation === generation && !disposed && root.isConnected &&
                  entry.snapshot === source && typeof key === 'string' &&
                  (Object.hasOwn(source.actions || {}, key) || Object.hasOwn(source.destinations || {}, key));
                if (current()) return open?.(source, key, current);
              },
            });
            if (typeof entry.instance?.update !== 'function' || typeof entry.instance?.dispose !== 'function') {
              throw new Error('Invalid mounted rendering adapter: ' + snapshot.name);
            }
          }
          entry.container.removeAttribute('data-gfw-component-error');
          entry.container.removeAttribute('role');
        } catch (error) {
          entry.active = false;
          try { entry.instance?.dispose?.(); } catch (_) {}
          entry.instance = undefined;
          entry.container.replaceChildren();
          entry.container.setAttribute('data-gfw-component-error', '');
          entry.container.setAttribute('role', 'alert');
          entry.container.textContent = 'Component unavailable: ' + snapshot.name;
          failure ||= error;
        }
      }
      if (!group && containers.length > 0) {
        group = document.createElement('div');
        group.setAttribute('data-gfw-components', '');
        (root.querySelector('[data-gfw-form]') || root).append(group);
      }
      if (group && (group.children.length !== containers.length || containers.some((container, index) => group.children[index] !== container))) {
        for (const child of Array.from(group.children)) if (!containers.includes(child)) child.remove();
        containers.forEach((container, index) => { if (group.children[index] !== container) group.insertBefore(container, group.children[index] || null); });
      }
      if (failure) throw failure;
    };
    const flush = async () => {
      if (disposed) return false;
      const maxPasses = 4;
      for (let pass = 0; pass < maxPasses; pass++) {
        let ran = false;
        for (const entry of Array.from(entries.values())) {
          if (!entry.active || !entry.instance || typeof entry.instance.flush !== 'function') continue;
          if (pass > 0 && typeof entry.instance.needsFlush === 'function' && !entry.instance.needsFlush()) continue;
          ran = true;
          const ok = await entry.instance.flush();
          if (disposed || ok === false) return false;
        }
        const stillDirty = Array.from(entries.values()).some(
          entry => entry.active && entry.instance && typeof entry.instance.needsFlush === 'function' && entry.instance.needsFlush()
        );
        if (!stillDirty) return true;
        if (!ran) return false;
      }
      return false;
    };
    return { reconcile, flush, dispose() {
      if (disposed) return;
      disposed = true;
      for (const entry of entries.values()) release(entry);
      entries.clear();
    } };
  };
  const normalizeRichText = spans => {
    if (!Array.isArray(spans)) return [];
    const runs = [];
    for (const span of spans) {
      if (!span || typeof span !== 'object' || typeof span.text !== 'string' || span.text.length === 0) continue;
      const bold = span.bold === true;
      const previous = runs[runs.length - 1];
      if (previous && previous.bold === bold) previous.text += span.text;
      else runs.push({ text: span.text, bold });
    }
    return runs;
  };
  const renderRichText = (container, spans) => {
    if (!container) return false;
    const runs = normalizeRichText(spans);
    const signature = JSON.stringify(runs);
    if (container.dataset.gfwRichTextSignature === signature) return false;
    const nodes = [];
    for (const run of runs) {
      if (run.bold) {
        const strong = document.createElement('strong');
        strong.append(document.createTextNode(run.text));
        nodes.push(strong);
      } else {
        nodes.push(document.createTextNode(run.text));
      }
    }
    container.replaceChildren(...nodes);
    container.dataset.gfwRichTextSignature = signature;
    return true;
  };
  const renderProgress = (container, progress) => {
    if (!container) return false;
    if (!progress || typeof progress !== 'object') {
      container.hidden = true;
      return false;
    }
    const label = typeof progress.label === 'string' && progress.label.trim() ? progress.label : 'Progress';
    let labelNode = container.querySelector('[data-gfw-progress-label]');
    let statusNode = container.querySelector('[data-gfw-progress-status]');
    let bar = container.querySelector('progress[data-gfw-progress-bar], progress');
    if (!labelNode || !statusNode || !bar) {
      const header = document.createElement('div');
      header.className = 'gfw-progress-header';
      labelNode = document.createElement('span');
      labelNode.className = 'gfw-progress-label';
      labelNode.setAttribute('id', 'gfw-progress-label');
      labelNode.setAttribute('data-gfw-progress-label', '');
      statusNode = document.createElement('span');
      statusNode.className = 'gfw-progress-status';
      statusNode.setAttribute('data-gfw-progress-status', '');
      header.append(labelNode, statusNode);
      bar = document.createElement('progress');
      bar.className = 'gfw-progress-bar';
      bar.setAttribute('data-gfw-progress-bar', '');
      container.replaceChildren(header, bar);
    }
    const labelId = labelNode.getAttribute('id') || 'gfw-progress-label';
    if (!labelNode.getAttribute('id')) labelNode.setAttribute('id', labelId);
    container.hidden = false;
    container.setAttribute('aria-label', label);
    labelNode.textContent = label;
    bar.setAttribute('aria-labelledby', labelId);
    bar.setAttribute('aria-label', label);
    const max = Number(progress.max);
    const hasValue = progress.value !== null && progress.value !== undefined && progress.value !== '' && Number.isFinite(Number(progress.value));
    const determinate = !progress.indeterminate && Number.isFinite(max) && max > 0 && hasValue;
    if (determinate) {
      const clamped = Math.min(max, Math.max(0, Number(progress.value)));
      const percent = Math.round((clamped / max) * 100);
      const summary = `${clamped} of ${max} (${percent}%)`;
      bar.setAttribute('max', String(max));
      bar.setAttribute('value', String(clamped));
      bar.setAttribute('aria-valuetext', summary);
      statusNode.textContent = summary;
    } else {
      bar.removeAttribute('value');
      bar.removeAttribute('max');
      const status = typeof progress.status === 'string' && progress.status.trim() ? progress.status : 'In progress';
      bar.setAttribute('aria-valuetext', status);
      statusNode.textContent = status;
    }
    return true;
  };
  window.__gofastr_rendering = { capabilities, create, normalizeRichText, renderRichText, renderProgress };
  if (window.__gofastr) (window.__gofastr.loadedModules ||= {})['gfm-webview-rendering'] = true;
})();
