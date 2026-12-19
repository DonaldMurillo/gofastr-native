(() => {
  'use strict';
  const name = 'gofastr.blockeditor/v1';
  const SAVE_PATH = '/_blockeditor/save';
  const MAX_MARKDOWN_BYTES = 1024 * 1024;
  const MAX_BLOCKS = 2000;
  const SINGLE_LINE_KINDS = new Set(['heading1', 'heading2', 'heading3', 'todo', 'bullet', 'numbered']);
  const KINDS = [
    { kind: 'heading1', label: 'Heading 1', shortcut: '#' },
    { kind: 'heading2', label: 'Heading 2', shortcut: '##' },
    { kind: 'heading3', label: 'Heading 3', shortcut: '###' },
    { kind: 'paragraph', label: 'Text', shortcut: 'Aa' },
    { kind: 'todo', label: 'To-do', shortcut: '[]' },
    { kind: 'bullet', label: 'Bullet', shortcut: '-' },
    { kind: 'numbered', label: 'Numbered', shortcut: '1.' },
    { kind: 'quote', label: 'Quote', shortcut: '>' },
    { kind: 'callout', label: 'Callout', shortcut: '!>' },
    { kind: 'code', label: 'Code', shortcut: '```' },
    { kind: 'divider', label: 'Divider', shortcut: '---' },
  ];
  const LIST_KINDS = new Set(['todo', 'bullet', 'numbered']);
  const HEADING_LEVELS = { heading1: '1', heading2: '2', heading3: '3' };
  const KIND_ARIA_LABELS = {
    heading1: 'Heading 1',
    heading2: 'Heading 2',
    heading3: 'Heading 3',
    paragraph: 'Paragraph',
    todo: 'To-do item',
    bullet: 'Bullet list item',
    numbered: 'Numbered list item',
    quote: 'Quote',
    callout: 'Callout note',
    code: 'Code block',
    divider: 'Divider',
  };
  const CALLOUT_MARKERS = ['[!NOTE]', '[!CALLOUT]', '[!TIP]', '[!INFO]', '[!IMPORTANT]', '[!WARNING]', '[!CAUTION]'];

  const stylesheet = `
    [data-gfw-blockeditor] { display: grid; gap: .75rem; min-width: 0; color: var(--color-text, inherit); font-family: inherit; }
    [data-gfw-blockeditor] [hidden] { display: none !important; }
    [data-gfw-blockeditor] .gfw-be-header { display: flex; align-items: center; gap: .5rem; flex-wrap: wrap; }
    [data-gfw-blockeditor] .gfw-be-badge { font: 600 .75rem/1.2 ui-monospace, monospace; padding: .25rem .5rem; border-radius: .5rem; background: var(--color-surface-soft, rgba(127,127,127,.14)); color: var(--color-text-muted, inherit); }
    [data-gfw-blockeditor] .gfw-be-spacer { flex: 1 1 auto; }
    [data-gfw-blockeditor] .gfw-be-status { font-size: .75rem; font-weight: 600; padding: .25rem .55rem; border-radius: 999px; background: var(--color-surface-soft, rgba(127,127,127,.14)); }
    [data-gfw-blockeditor] .gfw-be-save { border: 0; border-radius: 999px; padding: .35rem .85rem; font: 600 .8rem/1.2 inherit; cursor: pointer; background: var(--color-primary, #2563eb); color: #fff; }
    [data-gfw-blockeditor] .gfw-be-title { width: 100%; border: 0; background: transparent; color: inherit; font: 700 1.625rem/1.25 inherit; padding: .15rem 0; outline: none; }
    [data-gfw-blockeditor] .gfw-be-subtitle { margin: 0; font-size: .8125rem; color: var(--color-text-muted, inherit); }
    [data-gfw-blockeditor] .gfw-be-rule { height: 1px; border: 0; margin: 0; background: var(--color-border, rgba(127,127,127,.25)); }
    [data-gfw-blockeditor] .gfw-be-blocks { display: grid; gap: .45rem; }
    [data-gfw-blockeditor] .gfw-be-row { display: flex; align-items: flex-start; gap: .5rem; min-width: 0; }
    [data-gfw-blockeditor] .gfw-be-body { flex: 1 1 auto; min-width: 0; display: flex; align-items: flex-start; gap: .5rem; }
    [data-gfw-blockeditor] .gfw-be-input { width: 100%; min-width: 0; border: 0; background: transparent; color: inherit; font: 400 1rem/1.5 inherit; padding: .2rem 0; resize: vertical; outline: none; }
    [data-gfw-blockeditor] .gfw-be-row[data-kind="heading1"] .gfw-be-input { font-size: 1.45rem; font-weight: 700; }
    [data-gfw-blockeditor] .gfw-be-row[data-kind="heading2"] .gfw-be-input { font-size: 1.2rem; font-weight: 700; }
    [data-gfw-blockeditor] .gfw-be-row[data-kind="heading3"] .gfw-be-input { font-size: 1.05rem; font-weight: 600; }
    [data-gfw-blockeditor] .gfw-be-row[data-kind="quote"] .gfw-be-body { border-left: 3px solid var(--color-primary, #2563eb); padding: .45rem .75rem; border-radius: .5rem; background: var(--color-surface-soft, rgba(127,127,127,.1)); font-style: italic; }
    [data-gfw-blockeditor] .gfw-be-row[data-kind="callout"] .gfw-be-body { padding: .55rem .75rem; border-radius: .65rem; border: 1px solid var(--color-border, rgba(127,127,127,.25)); background: var(--color-surface-soft, rgba(127,127,127,.12)); }
    [data-gfw-blockeditor] .gfw-be-row[data-kind="code"] .gfw-be-body { flex-direction: column; padding: .55rem .75rem; border-radius: .65rem; border: 1px solid var(--color-border, rgba(127,127,127,.25)); background: var(--color-surface-soft, rgba(127,127,127,.12)); }
    [data-gfw-blockeditor] .gfw-be-row[data-kind="code"] .gfw-be-input { font: 400 .875rem/1.45 ui-monospace, monospace; }
    [data-gfw-blockeditor] .gfw-be-checked { text-decoration: line-through; opacity: .6; }
    [data-gfw-blockeditor] .gfw-be-controls { display: flex; gap: .2rem; flex: 0 0 auto; }
    [data-gfw-blockeditor] .gfw-be-btn { border: 1px solid var(--color-border, rgba(127,127,127,.25)); border-radius: .45rem; background: transparent; color: inherit; font: 600 .75rem/1.2 inherit; padding: .25rem .45rem; cursor: pointer; }
    [data-gfw-blockeditor] .gfw-be-toolbar { display: flex; gap: .35rem; flex-wrap: wrap; }
    [data-gfw-blockeditor] .gfw-be-slash { display: flex; gap: .35rem; flex-wrap: wrap; padding: .5rem; border-radius: .65rem; border: 1px solid var(--color-border, rgba(127,127,127,.25)); background: var(--color-surface, inherit); }
  `;

  const el = (tag, text = '', attrs = {}) => {
    const node = document.createElement(tag);
    if (text) node.textContent = text;
    for (const [k, v] of Object.entries(attrs)) node.setAttribute(k, v);
    return node;
  };

  const isSafeToken = token => {
    if (typeof token !== 'string' || !token || token.length > 128 || token === '.' || token === '..') return false;
    for (let i = 0; i < token.length; i++) {
      const c = token.charCodeAt(i);
      const ok = (c >= 97 && c <= 122) || (c >= 65 && c <= 90) || (c >= 48 && c <= 57) ||
        c === 45 || c === 95 || c === 46 || c === 58;
      if (!ok) return false;
    }
    return true;
  };

  const isValidSaveSession = session => (
    typeof session === 'string' && session.startsWith('blk-') && session.length > 4 && isSafeToken(session)
  );

  const parseOpeningFence = trimmed => {
    let count = 0;
    while (count < trimmed.length && trimmed[count] === '`') count++;
    if (count < 3) return null;
    const rest = trimmed.slice(count);
    if (rest.includes('`')) return null;
    return { len: count, language: rest.trim() };
  };

  const isClosingFence = (trimmed, openLen) => {
    if (trimmed.length < openLen) return false;
    for (let i = 0; i < trimmed.length; i++) {
      if (trimmed[i] !== '`') return false;
    }
    return true;
  };

  const codeFence = text => {
    let maxRun = 0;
    let run = 0;
    for (let i = 0; i < text.length; i++) {
      if (text[i] === '`') {
        run++;
        if (run > maxRun) maxRun = run;
      } else {
        run = 0;
      }
    }
    return '`'.repeat(Math.max(3, maxRun + 1));
  };

  const parseTodo = trimmed => {
    for (const p of ['- [x] ', '- [X] ', '* [x] ', '* [X] ']) {
      if (trimmed.startsWith(p)) return { kind: 'todo', text: trimmed.slice(p.length), checked: true, language: '' };
    }
    for (const p of ['- [ ] ', '* [ ] ']) {
      if (trimmed.startsWith(p)) return { kind: 'todo', text: trimmed.slice(p.length), checked: false, language: '' };
    }
    if (trimmed === '- [x]' || trimmed === '- [X]' || trimmed === '* [x]' || trimmed === '* [X]') {
      return { kind: 'todo', text: '', checked: true, language: '' };
    }
    if (trimmed === '- [ ]' || trimmed === '* [ ]') {
      return { kind: 'todo', text: '', checked: false, language: '' };
    }
    return null;
  };

  const stripBullet = trimmed => {
    if (trimmed.startsWith('- ') || trimmed.startsWith('* ') || trimmed.startsWith('\u2022 ')) {
      return trimmed.slice(2);
    }
    if (trimmed === '-' || trimmed === '*' || trimmed === '\u2022') {
      return '';
    }
    return null;
  };

  const stripNumbered = trimmed => {
    const dot = trimmed.indexOf('.');
    if (dot <= 0) return null;
    for (let i = 0; i < dot; i++) {
      const c = trimmed.charCodeAt(i);
      if (c < 48 || c > 57) return null;
    }
    if (dot + 1 === trimmed.length) return '';
    if (trimmed[dot + 1] !== ' ') return null;
    return trimmed.slice(dot + 2);
  };

  const parseCallout = lines => {
    if (!lines.length) return null;
    const first = lines[0].trim();
    for (const marker of CALLOUT_MARKERS) {
      if (first === marker) return lines.slice(1).join('\n');
      if (first.startsWith(marker + ' ')) return [first.slice(marker.length + 1), ...lines.slice(1)].join('\n');
    }
    return null;
  };

  const isStarter = trimmed => (
    parseOpeningFence(trimmed) !== null ||
    trimmed === '---' || trimmed === '***' || trimmed === '___' ||
    trimmed === '#' || trimmed === '##' || trimmed === '###' ||
    trimmed.startsWith('# ') || trimmed.startsWith('## ') || trimmed.startsWith('### ') ||
    parseTodo(trimmed) !== null ||
    stripBullet(trimmed) !== null ||
    trimmed.startsWith('>') ||
    stripNumbered(trimmed) !== null
  );

  const parseMarkdown = (raw, maxBlocks = MAX_BLOCKS) => {
    if (typeof raw !== 'string' || !raw) return [];
    const lines = raw.replace(/\r\n/g, '\n').replace(/\r/g, '\n').split('\n');
    const blocks = [];
    let i = 0;
    while (i < lines.length) {
      if (maxBlocks > 0 && blocks.length >= maxBlocks) break;
      const line = lines[i];
      const trimmed = line.trim();
      if (!trimmed) { i++; continue; }

      const openFence = parseOpeningFence(trimmed);
      if (openFence) {
        i++;
        const codeLines = [];
        while (i < lines.length) {
          if (isClosingFence(lines[i].trim(), openFence.len)) { i++; break; }
          codeLines.push(lines[i]);
          i++;
        }
        blocks.push({ kind: 'code', text: codeLines.join('\n'), checked: false, language: openFence.language });
        continue;
      }

      if (trimmed === '---' || trimmed === '***' || trimmed === '___') {
        blocks.push({ kind: 'divider', text: '', checked: false, language: '' });
        i++;
        continue;
      }
      if (trimmed.startsWith('### ')) { blocks.push({ kind: 'heading3', text: trimmed.slice(4), checked: false, language: '' }); i++; continue; }
      if (trimmed === '###') { blocks.push({ kind: 'heading3', text: '', checked: false, language: '' }); i++; continue; }
      if (trimmed.startsWith('## ')) { blocks.push({ kind: 'heading2', text: trimmed.slice(3), checked: false, language: '' }); i++; continue; }
      if (trimmed === '##') { blocks.push({ kind: 'heading2', text: '', checked: false, language: '' }); i++; continue; }
      if (trimmed.startsWith('# ')) { blocks.push({ kind: 'heading1', text: trimmed.slice(2), checked: false, language: '' }); i++; continue; }
      if (trimmed === '#') { blocks.push({ kind: 'heading1', text: '', checked: false, language: '' }); i++; continue; }

      const todo = parseTodo(trimmed);
      if (todo) { blocks.push(todo); i++; continue; }

      const bullet = stripBullet(trimmed);
      if (bullet !== null) {
        blocks.push({ kind: 'bullet', text: bullet, checked: false, language: '' });
        i++;
        continue;
      }

      const numbered = stripNumbered(trimmed);
      if (numbered !== null) {
        blocks.push({ kind: 'numbered', text: numbered, checked: false, language: '' });
        i++;
        continue;
      }

      if (trimmed.startsWith('>')) {
        const quoteLines = [];
        while (i < lines.length) {
          const qt = lines[i].trim();
          if (qt.startsWith('> ')) { quoteLines.push(qt.slice(2)); i++; }
          else if (qt === '>') { quoteLines.push(''); i++; }
          else if (qt.startsWith('>')) { quoteLines.push(qt.slice(1)); i++; }
          else break;
        }
        const callout = parseCallout(quoteLines);
        if (callout !== null) {
          blocks.push({ kind: 'callout', text: callout, checked: false, language: '' });
        } else {
          blocks.push({ kind: 'quote', text: quoteLines.join('\n'), checked: false, language: '' });
        }
        continue;
      }

      const para = [line];
      i++;
      while (i < lines.length) {
        const nt = lines[i].trim();
        if (!nt || isStarter(nt)) break;
        para.push(lines[i]);
        i++;
      }
      blocks.push({ kind: 'paragraph', text: para.join('\n'), checked: false, language: '' });
    }
    return blocks;
  };

  const renderMarkdown = blocks => {
    const parts = [];
    let num = 0;
    for (const b of blocks) {
      if (b.kind === 'numbered') num++; else num = 0;
      let text = '';
      switch (b.kind) {
        case 'paragraph':
          if (!b.text.trim()) continue;
          text = b.text;
          break;
        case 'heading1': text = b.text ? '# ' + b.text : '#'; break;
        case 'heading2': text = b.text ? '## ' + b.text : '##'; break;
        case 'heading3': text = b.text ? '### ' + b.text : '###'; break;
        case 'todo': {
          const p = b.checked ? '- [x]' : '- [ ]';
          text = b.text ? `${p} ${b.text}` : p;
          break;
        }
        case 'bullet': text = b.text ? '- ' + b.text : '-'; break;
        case 'numbered': text = b.text ? `${num}. ${b.text}` : `${num}.`; break;
        case 'quote': text = b.text.split('\n').map(l => (l ? '> ' + l : '>')).join('\n'); break;
        case 'callout':
          text = b.text ? '> [!NOTE]\n' + b.text.split('\n').map(l => (l ? '> ' + l : '>')).join('\n') : '> [!NOTE]';
          break;
        case 'code': {
          const fence = codeFence(b.text);
          const open = b.language ? fence + b.language : fence;
          text = b.text ? `${open}\n${b.text}\n${fence}` : `${open}\n${fence}`;
          break;
        }
        case 'divider': text = '---'; break;
        default:
          if (!b.text.trim()) continue;
          text = b.text;
          break;
      }
      parts.push({ kind: b.kind, text });
    }
    let out = '';
    for (let i = 0; i < parts.length; i++) {
      if (i > 0) {
        const prev = parts[i - 1].kind;
        out += LIST_KINDS.has(prev) && prev === parts[i].kind ? '\n' : '\n\n';
      }
      out += parts[i].text;
    }
    return out.trim();
  };

  const parsePayload = snapshot => {
    if (!snapshot || typeof snapshot.payload !== 'string') throw new Error('Invalid blockeditor component.');
    const doc = JSON.parse(snapshot.payload);
    if (!doc || typeof doc !== 'object' || Array.isArray(doc) || !isSafeToken(doc.id)) {
      throw new Error('Invalid blockeditor document.');
    }
    const markdown = typeof doc.markdown === 'string' ? doc.markdown : '';
    if (new TextEncoder().encode(markdown).length > MAX_MARKDOWN_BYTES) {
      throw new Error('Oversized blockeditor markdown.');
    }
    if (markdown && parseMarkdown(markdown, MAX_BLOCKS + 1).length > MAX_BLOCKS) {
      throw new Error('Oversized blockeditor block count.');
    }
    let saveSession = '';
    if (doc.saveSession !== undefined && doc.saveSession !== null && doc.saveSession !== '') {
      if (!isValidSaveSession(doc.saveSession)) {
        throw new Error('Invalid blockeditor saveSession.');
      }
      saveSession = doc.saveSession;
    }
    return {
      id: doc.id,
      title: typeof doc.title === 'string' ? doc.title : '',
      subtitle: typeof doc.subtitle === 'string' ? doc.subtitle : '',
      badge: typeof doc.badge === 'string' ? doc.badge : '',
      markdown,
      readOnly: Boolean(doc.readOnly),
      placeholder: typeof doc.placeholder === 'string' ? doc.placeholder : '',
      saveSession,
    };
  };

  const mount = (container, component) => {
    let disposed = false;
    let generation = 0;
    let doc = parsePayload(component);
    let currentTitle = doc.title;
    let savedTitle = doc.title;
    let blocks = parseMarkdown(doc.markdown);
    if (!doc.readOnly && blocks.length === 0) blocks.push({ kind: 'paragraph', text: '', checked: false, language: '' });
    let savedMarkdown = renderMarkdown(blocks);
    let saving = false;
    let activeSaveSession = '';
    let slashTargetIndex = -1;
    let activeAbort = null;
    let blockInputs = [];

    const root = el('section', '', { 'data-gfw-blockeditor': '', 'aria-label': 'Block editor' });
    const style = el('style', stylesheet);
    const header = el('div', '', { class: 'gfw-be-header' });
    const badgeEl = el('span', '', { class: 'gfw-be-badge' });
    const spacer = el('span', '', { class: 'gfw-be-spacer' });
    const statusEl = el('span', '', {
      class: 'gfw-be-status',
      role: 'status',
      'aria-live': 'polite',
      'data-gfw-be-status': '',
    });
    const saveBtn = el('button', 'Save', {
      type: 'button',
      class: 'gfw-be-save',
      'aria-label': 'Save document',
      'data-gfw-be-save': '',
    });
    header.append(badgeEl, spacer, statusEl, saveBtn);

    const titleInput = el('input', '', {
      type: 'text',
      class: 'gfw-be-title',
      placeholder: 'Untitled',
      'aria-label': 'Document title',
      'data-gfw-be-title': '',
    });
    const subtitleEl = el('p', '', { class: 'gfw-be-subtitle' });
    const rule = el('hr', '', { class: 'gfw-be-rule' });
    const blocksEl = el('div', '', { class: 'gfw-be-blocks', 'data-gfw-be-blocks': '' });
    const slashMenu = el('div', '', {
      class: 'gfw-be-slash',
      role: 'menu',
      'aria-label': 'Insert or turn into block type',
      hidden: '',
    });
    const toolbar = el('div', '', {
      class: 'gfw-be-toolbar',
      role: 'toolbar',
      'aria-label': 'Insert block toolbar',
      'data-gfw-be-toolbar': '',
    });

    root.append(style, header, titleInput, subtitleEl, rule, blocksEl, slashMenu, toolbar);

    const isDirty = () => currentTitle.trim() !== savedTitle.trim() || renderMarkdown(blocks) !== savedMarkdown;
    const canSave = () => !doc.readOnly && Boolean(doc.saveSession);

    const updateStatus = (customText = '') => {
      if (customText) { statusEl.textContent = customText; return; }
      if (saving) { statusEl.textContent = 'Saving\u2026'; return; }
      if (doc.readOnly) { statusEl.textContent = 'Read only'; return; }
      if (!doc.saveSession) { statusEl.textContent = isDirty() ? 'Unsaved draft' : 'Draft'; return; }
      statusEl.textContent = isDirty() ? 'Unsaved changes' : 'Saved';
    };

    const applyChrome = () => {
      badgeEl.textContent = doc.badge;
      badgeEl.hidden = !doc.badge;
      subtitleEl.textContent = doc.subtitle;
      subtitleEl.hidden = !doc.subtitle;
      titleInput.disabled = doc.readOnly;
      saveBtn.hidden = !canSave();
      saveBtn.disabled = !canSave() || saving;
      toolbar.hidden = doc.readOnly;
      updateStatus();
    };

    const focusBlockInput = (index, cursor = null) => {
      if (index < 0 || index >= blockInputs.length) return;
      const target = blockInputs[index];
      if (!target || target.disabled) return;
      if (typeof target.focus === 'function') target.focus();
      if (typeof target.setSelectionRange === 'function') {
        const len = typeof target.value === 'string' ? target.value.length : 0;
        const pos = typeof cursor === 'number' ? Math.max(0, Math.min(cursor, len)) : len;
        target.setSelectionRange(pos, pos);
      }
    };

    const closeSlash = (restoreFocus = false) => {
      const target = slashTargetIndex;
      slashTargetIndex = -1;
      slashMenu.hidden = true;
      if (restoreFocus && target >= 0) {
        focusBlockInput(target);
      }
    };

    const openSlash = index => {
      if (doc.readOnly) return;
      slashTargetIndex = index;
      slashMenu.hidden = false;
    };

    const cancelInFlightSave = () => {
      generation++;
      if (activeAbort) {
        activeAbort.abort();
        activeAbort = null;
      }
      const sessionToCancel = activeSaveSession;
      activeSaveSession = '';
      saving = false;
      saveBtn.disabled = !canSave();
      if (sessionToCancel && typeof fetch === 'function') {
        try {
          const req = fetch(SAVE_PATH, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ session: sessionToCancel, cancel: true }),
            credentials: 'same-origin',
            redirect: 'manual',
            keepalive: true,
          });
          if (req && typeof req.catch === 'function') req.catch(() => {});
        } catch {
          // Ignore transport errors when notifying Go of cancellation.
        }
      }
    };

    root.addEventListener('keydown', e => {
      if (e && e.key === 'Escape' && slashTargetIndex >= 0) {
        if (typeof e.preventDefault === 'function') e.preventDefault();
        closeSlash(true);
      }
    });

    for (const spec of KINDS) {
      const slashBtn = el('button', `${spec.shortcut} ${spec.label}`, {
        type: 'button',
        class: 'gfw-be-btn',
        'aria-label': `Turn into ${spec.label}`,
        'data-slash-kind': spec.kind,
      });
      slashBtn.addEventListener('click', () => {
        if (slashTargetIndex >= 0 && slashTargetIndex < blocks.length) {
          const targetIdx = slashTargetIndex;
          const b = blocks[targetIdx];
          if (b.text === '/') b.text = '';
          let focusIdx = targetIdx;
          if (spec.kind === 'divider') {
            b.kind = 'divider';
            b.text = '';
            if (blocks.length < MAX_BLOCKS) {
              blocks.splice(targetIdx + 1, 0, { kind: 'paragraph', text: '', checked: false, language: '' });
              focusIdx = targetIdx + 1;
            }
          } else {
            b.kind = spec.kind;
            b.checked = false;
          }
          closeSlash();
          renderBlocks({ index: focusIdx, cursor: b.text.length });
          updateStatus();
        }
      });
      slashMenu.append(slashBtn);

      const addBtn = el('button', `+ ${spec.label}`, {
        type: 'button',
        class: 'gfw-be-btn',
        'aria-label': `Add ${spec.label}`,
        'data-insert-kind': spec.kind,
      });
      addBtn.addEventListener('click', () => {
        if (doc.readOnly || blocks.length >= MAX_BLOCKS) return;
        blocks.push({ kind: spec.kind, text: '', checked: false, language: '' });
        if (spec.kind === 'divider' && blocks.length < MAX_BLOCKS) {
          blocks.push({ kind: 'paragraph', text: '', checked: false, language: '' });
        }
        closeSlash();
        renderBlocks({ index: blocks.length - 1, cursor: 0 });
        updateStatus();
      });
      toolbar.append(addBtn);
    }

    const slashCancelBtn = el('button', 'Cancel', {
      type: 'button',
      class: 'gfw-be-btn',
      'data-slash-cancel': '',
      'aria-label': 'Close block menu',
    });
    slashCancelBtn.addEventListener('click', () => {
      closeSlash(true);
    });
    slashMenu.append(slashCancelBtn);

    const splitBlockOnEnter = (idx, before, after) => {
      const block = blocks[idx];
      if (!before && !after && block.kind !== 'paragraph') {
        block.kind = 'paragraph';
        block.text = '';
        block.checked = false;
        closeSlash();
        renderBlocks({ index: idx, cursor: 0 });
        updateStatus();
        return;
      }
      if (blocks.length < MAX_BLOCKS) {
        block.text = before;
        const nextKind = LIST_KINDS.has(block.kind) ? block.kind : 'paragraph';
        blocks.splice(idx + 1, 0, { kind: nextKind, text: after, checked: false, language: '' });
        closeSlash();
        renderBlocks({ index: idx + 1, cursor: 0 });
      } else {
        block.text = after ? `${before} ${after}` : before;
        closeSlash();
        renderBlocks({ index: idx, cursor: before.length });
      }
      updateStatus();
    };

    const applyShortcut = (idx, value) => {
      const shortcuts = [
        ['### ', 'heading3', false],
        ['## ', 'heading2', false],
        ['# ', 'heading1', false],
        ['- [x] ', 'todo', true],
        ['- [X] ', 'todo', true],
        ['- [ ] ', 'todo', false],
        ['[] ', 'todo', false],
        ['- ', 'bullet', false],
        ['* ', 'bullet', false],
        ['1. ', 'numbered', false],
        ['!> ', 'callout', false],
        ['> ', 'quote', false],
      ];
      for (const [prefix, kind, checked] of shortcuts) {
        if (value.startsWith(prefix)) {
          blocks[idx].kind = kind;
          blocks[idx].text = value.slice(prefix.length);
          blocks[idx].checked = checked;
          closeSlash();
          renderBlocks({ index: idx, cursor: blocks[idx].text.length });
          updateStatus();
          return true;
        }
      }
      const trimmed = value.trim();
      if (trimmed === '---') {
        blocks[idx].kind = 'divider';
        blocks[idx].text = '';
        closeSlash();
        if (blocks.length < MAX_BLOCKS) {
          blocks.splice(idx + 1, 0, { kind: 'paragraph', text: '', checked: false, language: '' });
          renderBlocks({ index: idx + 1, cursor: 0 });
        } else {
          renderBlocks();
        }
        updateStatus();
        return true;
      }
      if (trimmed === '```') {
        blocks[idx].kind = 'code';
        blocks[idx].text = '';
        closeSlash();
        renderBlocks({ index: idx, cursor: 0 });
        updateStatus();
        return true;
      }
      return false;
    };

    const renderBlocks = (focusOptions = null) => {
      const rows = [];
      blockInputs = [];
      let num = 0;
      for (let i = 0; i < blocks.length; i++) {
        const block = blocks[i];
        if (block.kind === 'numbered') num++; else num = 0;

        const rowAttrs = { class: 'gfw-be-row', 'data-kind': block.kind };
        if (HEADING_LEVELS[block.kind]) {
          rowAttrs.role = 'heading';
          rowAttrs['aria-level'] = HEADING_LEVELS[block.kind];
        }
        const row = el('div', '', rowAttrs);
        const body = el('div', '', { class: 'gfw-be-body' });

        if (block.kind === 'divider') {
          body.append(el('hr', '', { class: 'gfw-be-rule' }));
          blockInputs.push(null);
        } else {
          if (block.kind === 'todo') {
            const cb = el('input', '', { type: 'checkbox', 'aria-label': 'Toggle checklist item' });
            cb.checked = Boolean(block.checked);
            cb.disabled = doc.readOnly;
            cb.addEventListener('change', () => {
              block.checked = Boolean(cb.checked);
              renderBlocks();
              updateStatus();
            });
            body.append(cb);
          } else if (block.kind === 'bullet') {
            body.append(el('span', '\u2022', { 'aria-hidden': 'true' }));
          } else if (block.kind === 'numbered') {
            body.append(el('span', `${num}.`, { 'aria-hidden': 'true' }));
          } else if (block.kind === 'callout') {
            body.append(el('span', 'NOTE', { class: 'gfw-be-badge' }));
          } else if (block.kind === 'code') {
            body.append(el('span', block.language ? block.language.toUpperCase() : 'CODE', { class: 'gfw-be-badge' }));
          }

          const input = el('textarea', '', {
            class: 'gfw-be-input' + (block.kind === 'todo' && block.checked ? ' gfw-be-checked' : ''),
            rows: block.kind === 'code' ? '3' : '1',
            'aria-label': KIND_ARIA_LABELS[block.kind] || 'Block content',
            placeholder: block.kind === 'paragraph' && doc.placeholder ? doc.placeholder : `Type ${block.kind}\u2026`,
          });
          input.value = block.text;
          input.disabled = doc.readOnly;
          input.addEventListener('keydown', e => {
            if (!e) return;
            if (e.key === 'Escape' && slashTargetIndex >= 0) {
              if (typeof e.preventDefault === 'function') e.preventDefault();
              closeSlash(true);
              return;
            }
            if (e.key === 'Enter' && !e.shiftKey && !e.isComposing && block.kind !== 'code') {
              if (typeof e.preventDefault === 'function') e.preventDefault();
              const raw = input.value;
              const start = typeof input.selectionStart === 'number' ? input.selectionStart : raw.length;
              const end = typeof input.selectionEnd === 'number' ? input.selectionEnd : start;
              splitBlockOnEnter(i, raw.slice(0, start), raw.slice(end));
            }
          });
          input.addEventListener('input', () => {
            if (SINGLE_LINE_KINDS.has(block.kind) && input.value.includes('\n')) {
              const nl = input.value.indexOf('\n');
              splitBlockOnEnter(i, input.value.slice(0, nl), input.value.slice(nl + 1).replace(/\n/g, ' '));
              return;
            }
            block.text = input.value;
            if (block.text === '/' && block.kind !== 'code') {
              openSlash(i);
              updateStatus();
              return;
            }
            if (slashTargetIndex >= 0 && (slashTargetIndex !== i || block.text !== '/')) {
              closeSlash();
            }
            if (block.kind !== 'code' && applyShortcut(i, block.text)) return;
            updateStatus();
          });
          body.append(input);
          blockInputs.push(input);
        }

        row.append(body);
        if (!doc.readOnly) {
          const controls = el('div', '', { class: 'gfw-be-controls' });
          if (i > 0) {
            const up = el('button', '\u2191', { type: 'button', class: 'gfw-be-btn', 'aria-label': 'Move block up' });
            up.addEventListener('click', () => {
              [blocks[i - 1], blocks[i]] = [blocks[i], blocks[i - 1]];
              closeSlash();
              renderBlocks({ index: i - 1 });
              updateStatus();
            });
            controls.append(up);
          }
          if (i < blocks.length - 1) {
            const down = el('button', '\u2193', { type: 'button', class: 'gfw-be-btn', 'aria-label': 'Move block down' });
            down.addEventListener('click', () => {
              [blocks[i + 1], blocks[i]] = [blocks[i], blocks[i + 1]];
              closeSlash();
              renderBlocks({ index: i + 1 });
              updateStatus();
            });
            controls.append(down);
          }
          const del = el('button', '\u00d7', { type: 'button', class: 'gfw-be-btn', 'aria-label': 'Delete block' });
          del.addEventListener('click', () => {
            blocks.splice(i, 1);
            if (!blocks.length) blocks.push({ kind: 'paragraph', text: '', checked: false, language: '' });
            closeSlash();
            renderBlocks({ index: Math.min(i, blocks.length - 1) });
            updateStatus();
          });
          controls.append(del);
          row.append(controls);
        }
        rows.push(row);
      }
      blocksEl.replaceChildren(...rows);
      if (focusOptions && typeof focusOptions.index === 'number') {
        focusBlockInput(focusOptions.index, focusOptions.cursor);
      }
    };

    titleInput.addEventListener('keydown', e => {
      if (!e || e.key !== 'Enter' || e.isComposing) return;
      if (typeof e.preventDefault === 'function') e.preventDefault();
      if (!blocks.length || blocks[0].kind === 'divider') {
        if (blocks.length < MAX_BLOCKS) {
          blocks.splice(0, 0, { kind: 'paragraph', text: '', checked: false, language: '' });
          renderBlocks({ index: 0, cursor: 0 });
          updateStatus();
        }
      } else {
        focusBlockInput(0, 0);
      }
    });

    titleInput.addEventListener('input', () => {
      currentTitle = titleInput.value;
      closeSlash();
      updateStatus();
    });

    const triggerSave = async () => {
      if (disposed || !canSave() || saving) return;
      const session = doc.saveSession;
      if (!isValidSaveSession(session)) {
        updateStatus('Save failed');
        return;
      }
      const titleSnapshot = currentTitle;
      const rendered = renderMarkdown(blocks);
      const currentGen = generation;

      saving = true;
      activeSaveSession = session;
      saveBtn.disabled = true;
      updateStatus();

      if (activeAbort) activeAbort.abort();
      activeAbort = typeof AbortController === 'function' ? new AbortController() : null;
      const currentAbort = activeAbort;
      try {
        const resp = await fetch(SAVE_PATH, {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({
            session,
            title: titleSnapshot,
            markdown: rendered,
          }),
          redirect: 'manual',
          credentials: 'same-origin',
          ...(currentAbort ? { signal: currentAbort.signal } : {}),
        });
        if (disposed || generation !== currentGen) return;
        let result = null;
        if (resp && resp.type !== 'opaqueredirect' && resp.ok && resp.status >= 200 && resp.status <= 299) {
          if (typeof resp.json === 'function') {
            try { result = await resp.json(); } catch { result = null; }
          }
        }
        if (disposed || generation !== currentGen) return;
        if (activeAbort === currentAbort) activeAbort = null;
        activeSaveSession = '';
        saving = false;
        saveBtn.disabled = !canSave();
        if (result && result.ok === true) {
          savedTitle = titleSnapshot;
          savedMarkdown = rendered;
          updateStatus();
        } else {
          updateStatus('Save failed');
        }
      } catch {
        if (disposed || generation !== currentGen) return;
        if (activeAbort === currentAbort) activeAbort = null;
        activeSaveSession = '';
        saving = false;
        saveBtn.disabled = !canSave();
        updateStatus('Save failed');
      }
    };
    saveBtn.addEventListener('click', () => { void triggerSave(); });

    titleInput.value = currentTitle;
    applyChrome();
    renderBlocks();
    container.replaceChildren(root);

    return {
      update(next) {
        const parsed = parsePayload(next);
        const sameDoc = parsed.id === doc.id;
        const modeChanged = parsed.readOnly !== doc.readOnly;
        const sessionChanged = saving && activeSaveSession && parsed.saveSession !== activeSaveSession;
        const hasFocus = typeof document.activeElement === 'object' && document.activeElement !== null &&
          typeof root.contains === 'function' && root.contains(document.activeElement);
        const dirty = isDirty();

        doc = parsed;
        if (sessionChanged) {
          cancelInFlightSave();
        }
        applyChrome();

        if (sameDoc && !modeChanged && !parsed.readOnly && (dirty || hasFocus || saving)) {
          return;
        }
        const nextBlocks = parseMarkdown(parsed.markdown);
        if (!parsed.readOnly && nextBlocks.length === 0) {
          nextBlocks.push({ kind: 'paragraph', text: '', checked: false, language: '' });
        }
        const nextMarkdown = renderMarkdown(nextBlocks);
        if (sameDoc && !modeChanged && parsed.title === savedTitle && nextMarkdown === savedMarkdown) {
          return;
        }
        cancelInFlightSave();
        currentTitle = parsed.title;
        savedTitle = parsed.title;
        savedMarkdown = nextMarkdown;
        blocks = nextBlocks;
        titleInput.value = currentTitle;
        closeSlash();
        renderBlocks();
        updateStatus();
      },
      dispose() {
        disposed = true;
        cancelInFlightSave();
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
