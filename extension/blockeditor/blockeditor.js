(() => {
  'use strict';
  const name = 'gofastr.blockeditor/v1';
  const SAVE_PATH = '/_blockeditor/save';
  const AUTO_SAVE_MS = 1000;
  const MAX_MARKDOWN_BYTES = 1024 * 1024;
  const MAX_BLOCKS = 2000;
  const MAX_TRIGGERS = 8;
  const MAX_TRIGGER_ITEMS = 250;
  const MAX_TOTAL_TRIGGER_ITEMS = 500;
  const MAX_INSERT_TEXT_BYTES = 1024;
  const MAX_TOKEN_LABEL_BYTES = 96;
  const MAX_TOOLBAR_ACTIONS = 8;
  const MAX_TOOLBAR_ACTION_LABEL_BYTES = 32;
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
    [data-gfw-blockeditor] .gfw-be-action-btn { border: 1px solid color-mix(in srgb, var(--color-primary, #2563eb) 35%, transparent); border-radius: 999px; background: color-mix(in srgb, var(--color-primary, #2563eb) 12%, transparent); color: var(--color-primary, #2563eb); font: 600 .75rem/1.2 inherit; padding: .3rem .65rem; cursor: pointer; }
    [data-gfw-blockeditor] .gfw-be-toolbar { display: flex; gap: .35rem; flex-wrap: wrap; align-items: center; }
    [data-gfw-blockeditor] .gfw-be-slash { display: flex; gap: .35rem; flex-wrap: wrap; padding: .5rem; border-radius: .65rem; border: 1px solid var(--color-border, rgba(127,127,127,.25)); background: var(--color-surface, inherit); }
    [data-gfw-blockeditor] .gfw-be-input-col { flex: 1 1 auto; min-width: 0; display: grid; gap: .25rem; }
    [data-gfw-blockeditor] .gfw-be-tokens { display: flex; gap: .35rem; flex-wrap: wrap; }
    [data-gfw-blockeditor] .gfw-be-token { display: inline-flex; align-items: center; gap: .25rem; padding: .15rem .45rem; border-radius: 999px; font: 600 .75rem/1.2 inherit; color: var(--gfw-token-tint, var(--color-primary, #2563eb)); background: color-mix(in srgb, var(--gfw-token-tint, var(--color-primary, #2563eb)) 15%, transparent); }
    [data-gfw-blockeditor] .gfw-be-token-remove { border: 0; background: transparent; color: inherit; font: 700 .8rem/1 inherit; padding: 0 .1rem; cursor: pointer; opacity: .75; }
    [data-gfw-blockeditor] .gfw-be-trigger-popover { display: grid; gap: .35rem; padding: .5rem; border-radius: .75rem; border: 1px solid var(--color-border, rgba(127,127,127,.25)); background: var(--color-surface, #fff); box-shadow: 0 8px 24px rgba(0,0,0,.12); }
    [data-gfw-blockeditor] .gfw-be-trigger-header { display: flex; align-items: center; justify-content: space-between; gap: .5rem; font: 600 .75rem/1.2 inherit; color: var(--color-text-muted, inherit); }
    [data-gfw-blockeditor] .gfw-be-trigger-list { display: grid; gap: .25rem; max-height: 220px; overflow-y: auto; }
    [data-gfw-blockeditor] .gfw-be-trigger-item { display: flex; align-items: center; gap: .55rem; width: 100%; text-align: left; border: 1px solid transparent; border-radius: .55rem; padding: .4rem .55rem; background: var(--color-surface-soft, rgba(127,127,127,.08)); color: inherit; cursor: pointer; }
    [data-gfw-blockeditor] .gfw-be-trigger-item[aria-selected="true"] { border-color: var(--color-primary, #2563eb); background: color-mix(in srgb, var(--color-primary, #2563eb) 14%, transparent); }
    [data-gfw-blockeditor] .gfw-be-trigger-dot { width: 8px; height: 8px; border-radius: 999px; flex: 0 0 auto; background: var(--gfw-token-tint, var(--color-primary, #2563eb)); }
    [data-gfw-blockeditor] .gfw-be-trigger-meta { flex: 1 1 auto; min-width: 0; display: grid; gap: .1rem; }
    [data-gfw-blockeditor] .gfw-be-trigger-label { font: 600 .85rem/1.25 inherit; }
    [data-gfw-blockeditor] .gfw-be-trigger-sub { font-size: .75rem; color: var(--color-text-muted, inherit); }
    [data-gfw-blockeditor] .gfw-be-trigger-badge { font: 600 .7rem/1.2 ui-monospace, monospace; padding: .15rem .4rem; border-radius: .4rem; background: color-mix(in srgb, var(--gfw-token-tint, var(--color-primary, #2563eb)) 15%, transparent); color: var(--gfw-token-tint, var(--color-primary, #2563eb)); }
    [data-gfw-blockeditor] .gfw-be-trigger-sheet-backdrop { position: fixed; inset: 0; z-index: 999; display: flex; align-items: flex-end; justify-content: center; background: rgba(0,0,0,.35); padding: .75rem; }
    [data-gfw-blockeditor] .gfw-be-trigger-sheet { width: min(520px, 100%); max-height: 75vh; display: grid; gap: .55rem; padding: .85rem; border-radius: 1rem; border: 1px solid var(--color-border, rgba(127,127,127,.25)); background: var(--color-surface, #fff); color: var(--color-text, inherit); }
    [data-gfw-blockeditor] .gfw-be-trigger-sheet-search { width: 100%; box-sizing: border-box; padding: .45rem .65rem; border-radius: .55rem; border: 1px solid var(--color-border, rgba(127,127,127,.3)); background: transparent; color: inherit; font: 400 .9rem/1.3 inherit; }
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

  const utf8ByteLen = value => new TextEncoder().encode(typeof value === 'string' ? value : '').length;

  const isValidTriggerPrefix = prefix => {
    if (typeof prefix !== 'string' || prefix.length < 1 || prefix.length > 2) return false;
    for (let i = 0; i < prefix.length; i++) {
      const c = prefix.charCodeAt(i);
      if (c < 0x21 || c > 0x7e) return false;
    }
    return true;
  };

  const isValidHexColorRGB = hex => typeof hex === 'string' && /^#[0-9a-fA-F]{6}$/.test(hex);

  const isWS = ch => ch === ' ' || ch === '\t' || ch === '\n' || ch === '\r';

  const toolbarIconGlyph = icon => {
    if (typeof icon !== 'string' || !icon) return '';
    switch (icon.toLowerCase()) {
      case 'at': case 'mention': return '@';
      case 'hash': case 'tag': case 'channel': return '#';
      case 'doc': case 'document': case 'page': case 'note': return '\u00a7';
      case 'quote': case 'citation': case 'cite': return '\u201c';
      case 'plus': case 'add': return '+';
      case 'link': return '\u2197';
      default: return '';
    }
  };

  const setCSSVar = (node, prop, val) => {
    if (!node) return;
    if (!node.style) node.style = {};
    if (typeof node.style.setProperty === 'function') node.style.setProperty(prop, val);
    else node.style[prop] = val;
  };

  const serializeBlockText = block => {
    const raw = typeof block.displayText === 'string' ? block.displayText : (typeof block.text === 'string' ? block.text : '');
    const tokens = Array.isArray(block.tokens) ? block.tokens : [];
    if (!tokens.length) return raw;
    const sorted = [...tokens].sort((a, b) => a.start - b.start);
    let out = '';
    let pos = 0;
    for (const tok of sorted) {
      if (typeof tok.start !== 'number' || typeof tok.end !== 'number') continue;
      if (tok.start < pos || tok.end > raw.length || tok.end <= tok.start) continue;
      if (raw.slice(tok.start, tok.end) !== tok.label) continue;
      if (tok.start > pos) out += raw.slice(pos, tok.start);
      out += tok.wire;
      pos = tok.end;
    }
    if (pos < raw.length) out += raw.slice(pos);
    return out;
  };

  // Shows each known link of a stored text as its label.
  const tokenize = (text, known) => {
    let displayText = '';
    const tokens = [];
    // Where each token is next, so no part of the text is searched twice.
    const next = known.map(token => text.indexOf(token.text));
    for (let pos = 0; pos < text.length;) {
      let at = -1;
      let found = null;
      for (let n = 0; n < known.length; n++) {
        const token = known[n];
        if (next[n] >= 0 && next[n] < pos) next[n] = text.indexOf(token.text, pos);
        const i = next[n];
        if (i >= 0 && (at < 0 || i < at || (i === at && token.text.length > found.text.length))) { at = i; found = token; }
      }
      if (!found) { displayText += text.slice(pos); break; }
      displayText += text.slice(pos, at);
      tokens.push({ start: displayText.length, end: displayText.length + found.label.length, label: found.label, wire: found.text, tint: found.tint });
      displayText += found.label;
      pos = at + found.text.length;
    }
    return { displayText, tokens };
  };

  // Where an offset in the stored text is on screen. Inside a link it is after its label.
  const shownOffset = (block, offset) => {
    let shift = 0;
    for (const token of block.tokens) {
      const start = token.start + shift;
      if (offset <= start) break;
      if (offset < start + token.wire.length) return token.end;
      shift += token.wire.length - token.label.length;
    }
    return offset - shift;
  };

  // A range that would cut a label takes all of it. A cursor inside one goes behind it.
  const wholeLabels = (tokens, start, end) => {
    for (const token of tokens || []) {
      if (start === end) {
        if (token.start < start && start < token.end) return [token.end, token.end];
      } else if (token.start < end && start < token.end) {
        start = Math.min(start, token.start);
        end = Math.max(end, token.end);
      }
    }
    return [start, end];
  };

  // The links in the text last copied, cut or dragged from an editor. The
  // clipboard's HTML carries only their random ID, so equal text from elsewhere
  // stays plain and no other page can add a link.
  let copied = null;
  const linksIn = data => (copied && data && data.getData('text/html').includes(`data-gfw-links="${copied.id}"`) ? copied : null);

  // What an edit replaced: prev from start to oldEnd became next from start to
  // newEnd. The text alone cannot tell where a repeated letter was typed, so
  // this goes by the cursor after the edit and, when known, before it.
  const editedRange = (prev, next, caret, before, tokens) => {
    const shared = Math.min(prev.length, next.length);
    let start = 0;
    while (start < shared && prev[start] === next[start]) start++;
    let tail = 0;
    while (tail < shared - start && prev[prev.length - 1 - tail] === next[next.length - 1 - tail]) tail++;
    const oldEnd = prev.length - tail;
    const newEnd = next.length - tail;
    const fits = (from, by) => from >= 0 && from <= oldEnd - by && from <= newEnd - by &&
      prev.slice(0, from) + next.slice(from, newEnd - by) + prev.slice(oldEnd - by) === next;
    if (typeof caret === 'number') {
      const by = newEnd - caret;
      if (before !== null && fits(Math.min(before, caret), by)) return [Math.min(before, caret), oldEnd - by, caret];
      if (fits(start - by, by)) return [start - by, oldEnd - by, caret];
    }
    // The same edit may also have been made before a label that starts alike.
    for (const token of tokens) {
      const by = start - token.start;
      if (by > 0 && start < token.end && fits(token.start, by)) return [token.start, oldEnd - by, newEnd - by];
    }
    return [start, oldEnd, newEnd];
  };

  // Moves the labels of a block with an edit of its text. An edit that cuts a
  // label removes the whole label, and text typed inside one goes behind it.
  const syncBlockTokensOnEdit = (block, input, history, inputType, before, pasted) => {
    const next = typeof input.value === 'string' ? input.value : '';
    const prev = typeof block.displayText === 'string' ? block.displayText : block.text;
    const previousTokens = block.tokens;
    const current = history.states[history.index];
    if (current && (current.text !== prev || current.tokens !== previousTokens)) {
      // Toolbar actions can replace the input value outside the browser's edit history.
      history.states.length = 0;
      history.index = -1;
    }
    const direction = inputType === 'historyUndo' ? -1 : inputType === 'historyRedo' ? 1 : 0;
    if (direction && history.index >= 0) {
      // The browser can undo a group of edits at once. Look in its direction
      // from the current state so equal labels can have distinct destinations.
      for (let i = history.index + direction; i >= 0 && i < history.states.length; i += direction) {
        const state = history.states[i];
        if (state.text !== next) continue;
        history.index = i;
        block.tokens = state.tokens;
        block.displayText = next;
        block.text = serializeBlockText(block);
        return block.tokens !== previousTokens;
      }
      if (next === prev) return false;
    }
    // A link pasted over one with the same label changes no text.
    if ((next === prev && !pasted) || (!previousTokens.length && history.index < 0 && !pasted)) {
      block.displayText = next;
      block.text = serializeBlockText(block);
      return false;
    }
    const tokens = [...previousTokens].sort((a, b) => a.start - b.start);
    const [start, oldEnd, newEnd] = editedRange(prev, next, input.selectionEnd, before, tokens);
    const inserted = next.slice(start, newEnd);
    const [from, to] = wholeLabels(tokens, start, oldEnd);
    const delta = inserted.length - (to - from);
    const move = (token, by) => ({ ...token, start: token.start + by, end: token.end + by });
    block.tokens = [
      ...tokens.filter(token => token.end <= from),
      ...(pasted && pasted.text === inserted ? pasted.tokens.map(token => move(token, from)) : []),
      ...tokens.filter(token => token.start >= to && token.end > from).map(token => move(token, delta)),
    ];
    block.displayText = prev.slice(0, from) + inserted + prev.slice(to);
    if (block.displayText !== next) {
      input.value = block.displayText;
      const at = from + inserted.length;
      if (typeof input.setSelectionRange === 'function') input.setSelectionRange(at, at);
    }
    block.text = serializeBlockText(block);
    const state = { text: block.displayText, tokens: block.tokens };
    if (direction && history.index >= 0) {
      // A text from before the first link. The states around it stay in reach.
      if (direction > 0) history.index++;
      history.states.splice(history.index, 0, state);
      return JSON.stringify(block.tokens) !== JSON.stringify(tokens);
    }
    history.states.length = history.index + 1;
    if (!history.states.length) history.states.push({ text: prev, tokens: previousTokens });
    history.states.push(state);
    if (history.states.length > 200) history.states.shift();
    history.index = history.states.length - 1;
    return JSON.stringify(block.tokens) !== JSON.stringify(tokens);
  };

  const detectTrigger = (triggers, text, cursor, tokens) => {
    if (!Array.isArray(triggers) || !triggers.length || typeof text !== 'string') return null;
    const cur = Math.max(0, Math.min(typeof cursor === 'number' ? cursor : text.length, text.length));
    let lineStart = cur;
    while (lineStart > 0 && text[lineStart - 1] !== '\n' && text[lineStart - 1] !== '\r') lineStart--;
    let wordStart = cur;
    while (wordStart > lineStart && !isWS(text[wordStart - 1])) wordStart--;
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
          const boundaryOk = idx === lineStart || isWS(text[idx - 1]);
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

  const filterTriggerItems = (trigger, query) => {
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

  // A block's text without the spaces that reading it back would drop.
  const storedText = b => {
    if (b.kind === 'code') return b.text;
    if (b.kind === 'quote' || b.kind === 'callout') return b.text.split('\n').map(l => l.trimEnd()).join('\n');
    return b.text.trim();
  };
  const quoted = text => text.split('\n').map(l => (l ? '> ' + l : '>')).join('\n');

  const renderMarkdown = blocks => {
    const parts = [];
    let num = 0;
    for (const b of blocks) {
      if (b.kind === 'numbered') num++; else num = 0;
      const own = storedText(b);
      let text = '';
      switch (b.kind) {
        case 'paragraph':
          if (!own) continue;
          text = own;
          break;
        case 'heading1': text = own ? '# ' + own : '#'; break;
        case 'heading2': text = own ? '## ' + own : '##'; break;
        case 'heading3': text = own ? '### ' + own : '###'; break;
        case 'todo': {
          const p = b.checked ? '- [x]' : '- [ ]';
          text = own ? `${p} ${own}` : p;
          break;
        }
        case 'bullet': text = own ? '- ' + own : '-'; break;
        case 'numbered': text = own ? `${num}. ${own}` : `${num}.`; break;
        case 'quote': text = quoted(own); break;
        case 'callout':
          text = own ? '> [!NOTE]\n' + quoted(own) : '> [!NOTE]';
          break;
        case 'code': {
          const fence = codeFence(b.text);
          const open = b.language ? fence + b.language : fence;
          text = b.text ? `${open}\n${b.text}\n${fence}` : `${open}\n${fence}`;
          break;
        }
        case 'divider': text = '---'; break;
        default:
          if (!own) continue;
          text = own;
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
    const checkedMarkdown = raw => {
      const markdown = typeof raw === 'string' ? raw : '';
      if (new TextEncoder().encode(markdown).length > MAX_MARKDOWN_BYTES) {
        throw new Error('Oversized blockeditor markdown.');
      }
      if (markdown && parseMarkdown(markdown, MAX_BLOCKS + 1).length > MAX_BLOCKS) {
        throw new Error('Oversized blockeditor block count.');
      }
      return markdown;
    };
    const markdown = checkedMarkdown(doc.markdown);
    const tokens = (Array.isArray(doc.tokens) ? doc.tokens : []).map(token => {
      if (!token || typeof token.label !== 'string' || !token.label.trim() || typeof token.text !== 'string' || !token.text.trim()) {
        throw new Error('Invalid blockeditor token.');
      }
      return { label: token.label, text: token.text, tint: isValidHexColorRGB(token.tint) ? token.tint : '' };
    });
    const draft = doc.draft && typeof doc.draft === 'object'
      ? { title: typeof doc.draft.title === 'string' ? doc.draft.title : '', markdown: checkedMarkdown(doc.draft.markdown) }
      : null;
    let saveSession = '';
    if (doc.saveSession !== undefined && doc.saveSession !== null && doc.saveSession !== '') {
      if (!isValidSaveSession(doc.saveSession)) {
        throw new Error('Invalid blockeditor saveSession.');
      }
      saveSession = doc.saveSession;
    }
    const revision = typeof doc.revision === 'string' ? doc.revision : '';
    if (revision && !isSafeToken(revision)) throw new Error('Invalid blockeditor revision.');
    const triggers = [];
    const declaredPrefixes = new Set();
    if (doc.triggers !== undefined && doc.triggers !== null) {
      if (!Array.isArray(doc.triggers) || doc.triggers.length > MAX_TRIGGERS) {
        throw new Error('Invalid blockeditor triggers.');
      }
      let totalItems = 0;
      for (const rawTrig of doc.triggers) {
        if (!rawTrig || typeof rawTrig !== 'object' || Array.isArray(rawTrig)) {
          throw new Error('Invalid blockeditor trigger entry.');
        }
        if (!isValidTriggerPrefix(rawTrig.prefix) || declaredPrefixes.has(rawTrig.prefix)) {
          throw new Error('Invalid or duplicate blockeditor trigger prefix.');
        }
        declaredPrefixes.add(rawTrig.prefix);
        const label = typeof rawTrig.label === 'string' ? rawTrig.label : '';
        if (utf8ByteLen(label) > 64) throw new Error('Invalid blockeditor trigger label.');
        const pres = typeof rawTrig.presentation === 'string' && rawTrig.presentation ? rawTrig.presentation : 'popover';
        if (pres !== 'popover' && pres !== 'sheet' && pres !== 'action') {
          throw new Error('Unsupported blockeditor trigger presentation.');
        }
        const event = typeof rawTrig.event === 'string' ? rawTrig.event : '';
        if (event && !isSafeToken(event)) throw new Error('Invalid blockeditor trigger event.');
        if (pres === 'action' && !event) throw new Error('Action trigger requires event.');
        const items = [];
        if (rawTrig.items !== undefined && rawTrig.items !== null) {
          if (!Array.isArray(rawTrig.items) || rawTrig.items.length > MAX_TRIGGER_ITEMS) {
            throw new Error('Invalid blockeditor trigger items.');
          }
          totalItems += rawTrig.items.length;
          if (totalItems > MAX_TOTAL_TRIGGER_ITEMS) {
            throw new Error('Too many blockeditor trigger items.');
          }
          const seenItems = new Set();
          for (const rawItem of rawTrig.items) {
            if (!rawItem || typeof rawItem !== 'object' || Array.isArray(rawItem)) {
              throw new Error('Invalid blockeditor trigger item.');
            }
            if (!isSafeToken(rawItem.id) || seenItems.has(rawItem.id)) {
              throw new Error('Invalid or duplicate trigger item id.');
            }
            seenItems.add(rawItem.id);
            const itemLabel = typeof rawItem.label === 'string' ? rawItem.label : '';
            if (!itemLabel.trim() || utf8ByteLen(itemLabel) > 128) {
              throw new Error('Invalid trigger item label.');
            }
            const subtitle = typeof rawItem.subtitle === 'string' ? rawItem.subtitle : '';
            const badge = typeof rawItem.badge === 'string' ? rawItem.badge : '';
            const tint = typeof rawItem.tint === 'string' ? rawItem.tint : '';
            const keywords = typeof rawItem.keywords === 'string' ? rawItem.keywords : '';
            const insertText = typeof rawItem.insertText === 'string' ? rawItem.insertText : '';
            const tokenLabel = typeof rawItem.tokenLabel === 'string' ? rawItem.tokenLabel : '';
            const itemEvent = typeof rawItem.event === 'string' ? rawItem.event : '';
            if (utf8ByteLen(subtitle) > 160 || utf8ByteLen(badge) > 32 || utf8ByteLen(keywords) > 160 ||
                utf8ByteLen(insertText) > MAX_INSERT_TEXT_BYTES) {
              throw new Error('Oversized trigger item field.');
            }
            if (tint && !isValidHexColorRGB(tint)) throw new Error('Invalid trigger item tint.');
            if (tokenLabel && (!tokenLabel.trim() || utf8ByteLen(tokenLabel) > MAX_TOKEN_LABEL_BYTES)) {
              throw new Error('Invalid trigger item tokenLabel.');
            }
            if (itemEvent && !isSafeToken(itemEvent)) throw new Error('Invalid trigger item event.');
            items.push({ id: rawItem.id, label: itemLabel, subtitle, badge, tint, keywords, insertText, tokenLabel, event: itemEvent });
          }
        }
        triggers.push({ prefix: rawTrig.prefix, label, presentation: pres, event, items });
      }
    }
    const toolbarActions = [];
    if (doc.toolbarActions !== undefined && doc.toolbarActions !== null) {
      if (!Array.isArray(doc.toolbarActions) || doc.toolbarActions.length > MAX_TOOLBAR_ACTIONS) {
        throw new Error('Invalid blockeditor toolbarActions.');
      }
      const seenActionIDs = new Set();
      for (const rawAct of doc.toolbarActions) {
        if (!rawAct || typeof rawAct !== 'object' || Array.isArray(rawAct)) {
          throw new Error('Invalid blockeditor toolbarAction.');
        }
        if (!isSafeToken(rawAct.id) || seenActionIDs.has(rawAct.id)) {
          throw new Error('Invalid or duplicate toolbarAction id.');
        }
        seenActionIDs.add(rawAct.id);
        const actLabel = typeof rawAct.label === 'string' ? rawAct.label : '';
        if (!actLabel.trim() || utf8ByteLen(actLabel) > MAX_TOOLBAR_ACTION_LABEL_BYTES) {
          throw new Error('Invalid toolbarAction label.');
        }
        const icon = typeof rawAct.icon === 'string' ? rawAct.icon : '';
        if (icon && (!isSafeToken(icon) || utf8ByteLen(icon) > 64)) throw new Error('Invalid toolbarAction icon.');
        const triggerPrefix = typeof rawAct.triggerPrefix === 'string' ? rawAct.triggerPrefix : '';
        if (triggerPrefix && !declaredPrefixes.has(triggerPrefix)) {
          throw new Error('toolbarAction references undeclared triggerPrefix.');
        }
        const insertText = typeof rawAct.insertText === 'string' ? rawAct.insertText : '';
        if (utf8ByteLen(insertText) > MAX_INSERT_TEXT_BYTES) throw new Error('Oversized toolbarAction insertText.');
        const actEvent = typeof rawAct.event === 'string' ? rawAct.event : '';
        if (actEvent && !isSafeToken(actEvent)) throw new Error('Invalid toolbarAction event.');
        toolbarActions.push({ id: rawAct.id, label: actLabel, icon, triggerPrefix, insertText, event: actEvent });
      }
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
      revision,
      autoSave: Boolean(doc.autoSave),
      tokens,
      draft,
      triggers,
      toolbarActions,
    };
  };

  // What the editors of a document leave behind when they close, by save session.
  const memories = new Map();
  const memoryKey = doc => `${doc.saveSession} ${doc.id}`;
  const memoryOf = key => {
    let memory = memories.get(key);
    if (!memory) {
      memory = { past: new Set(), latest: null, base: '', number: 0, savedAt: 0, left: null };
      memories.set(key, memory);
      if (memories.size > 64) memories.delete(memories.keys().next().value);
    }
    return memory;
  };
  // Records that a save replaced the text of revision from. The answer to an
  // earlier save can arrive after that of a later one, which stays the latest.
  // Go stores the saves of one base in order, so the earlier text is older then.
  const rememberSaved = (memory, base, number, from, latest) => {
    if (!latest.revision || !from || latest.revision === from) return;
    if (number < memory.number) {
      memory.past.add(from);
      if (base === memory.base) memory.past.add(latest.revision);
      memory.past.delete(memory.latest.revision);
      return;
    }
    memory.past.add(from);
    if (memory.latest) memory.past.add(memory.latest.revision);
    memory.past.delete(latest.revision);
    memory.latest = latest;
    memory.base = base;
    memory.number = number;
    memory.savedAt = Date.now();
  };
  // A document the app read before the last save is shown as that save left it.
  // An open editor gets such a document only shortly after the save.
  const withLatestSave = (doc, opening) => {
    const memory = memories.get(memoryKey(doc));
    if (!memory || !memory.latest || doc.draft || !memory.past.has(doc.revision)) return doc;
    return opening || Date.now() - memory.savedAt < 10000 ? { ...doc, ...memory.latest } : doc;
  };
  const retryDelay = failures => Math.min(5000 * 2 ** (Math.min(failures, 5) - 1), 60000);
  // Counts the saves of all editors, so that Go can refuse one that arrives late.
  let saves = 0;
  const newID = () => Date.now().toString(36) + Math.random().toString(36).slice(2);

  const mount = (container, component, context = {}) => {
    let disposed = false;
    let generation = 0;
    let doc = withLatestSave(parsePayload(component), true);
    let componentActions = (component && component.actions && typeof component.actions === 'object') ? component.actions : {};
    let componentDestinations = (component && component.destinations && typeof component.destinations === 'object') ? component.destinations : {};
    const open = context && typeof context.open === 'function' ? context.open : null;
    let currentTitle = doc.title;
    let savedTitle = doc.title;
    let savedRevision = doc.revision;
    // Names this editor and savedRevision to Go, which knows what became of the saves from there.
    let base = newID();
    // The revision before the last save, and texts whose save had no good answer.
    let olderRevision = null;
    let tried = [];
    // The last save failed, but its text may have been stored.
    let unsure = false;
    // A draft may start from an older text than the one the app sends with it.
    let restored = false;
    // AutoSave was turned off before the text was saved.
    let owesSave = false;
    // The revision of newer text the editor has not shown.
    let waiting = '';
    // The revision the app last sent during this save, or null.
    let sent = null;
    const initBlock = b => ({
      kind: b.kind,
      text: b.text || '',
      checked: Boolean(b.checked),
      language: b.language || '',
      ...(b.kind === 'code' ? { displayText: b.text || '', tokens: [] } : tokenize(b.text || '', doc.tokens)),
    });
    let blocks = parseMarkdown(doc.markdown).map(initBlock);
    if (!doc.readOnly && blocks.length === 0) blocks.push(initBlock({ kind: 'paragraph', text: '' }));
    let savedMarkdown = renderMarkdown(blocks);
    let saving = false;
    let activeSaveSession = '';
    let slashTargetIndex = -1;
    let activeBlockIndex = -1;
    let activeAbort = null;
    // Resolves with what the last save stored, or null.
    let inFlight = null;
    let blockInputs = [];
    let blockTokenBars = [];
    let activeTriggerMatch = null;
    let activeTriggerBlockIndex = -1;
    let activeTriggerItems = [];
    let activeTriggerSelection = 0;
    let activeTriggerSheet = null;
    let dismissedTriggerKey = '';
    let lastActionTriggerKey = '';
    const builtInToolbarButtons = [];

    let autoSaveTimer = 0;
    // The text the last timer was started for.
    let autoSaveText = null;
    let saveError = false;
    // Saves that failed since the last one that worked or the last press of Save.
    let failures = 0;
    const showDraft = () => {
      restored = false;
      if (doc.readOnly) return;
      let draft = doc.draft;
      const memory = memories.get(memoryKey(doc));
      if (memory && memory.left) {
        // The last text of an earlier editor that Go has not answered for. It
        // was typed onto the draft, if there is one.
        draft = memory.left;
        base = draft.base;
        savedRevision = draft.revision;
        waiting = doc.revision !== draft.revision ? doc.revision : '';
        tried = [draft];
        unsure = true;
      }
      if (memory) memory.left = null;
      if (!draft) return;
      restored = true;
      currentTitle = draft.title;
      // The last text of an earlier editor may be over the limit.
      blocks = parseMarkdown(draft.markdown, Infinity).map(initBlock);
      if (blocks.length === 0) blocks.push(initBlock({ kind: 'paragraph', text: '' }));
    };
    showDraft();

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
    const triggerPopover = el('div', '', {
      class: 'gfw-be-trigger-popover',
      role: 'listbox',
      'aria-label': 'Suggestions',
      'data-gfw-be-trigger-popover': '',
      hidden: '',
    });
    const sheetHost = el('div', '', { 'data-gfw-be-sheet-host': '', hidden: '' });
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

    root.append(style, header, titleInput, subtitleEl, rule, blocksEl, triggerPopover, slashMenu, toolbar, sheetHost);

    const isDirty = () => (unsure && !waiting) || currentTitle.trim() !== savedTitle.trim() || renderMarkdown(blocks) !== savedMarkdown;
    const canSave = () => !doc.readOnly && Boolean(doc.saveSession);
    const savesItself = () => (doc.autoSave || owesSave) && canSave();
    // Starts from another revision, one that no save of this editor has used.
    const startFrom = revision => {
      if (revision === savedRevision) return;
      olderRevision = savedRevision;
      savedRevision = revision;
      base = newID();
      tried = [];
      unsure = false;
    };

    const scheduleAutoSave = () => {
      if (disposed || saving) return;
      if (!isDirty()) owesSave = false;
      if (!savesItself() || !isDirty()) {
        clearTimeout(autoSaveTimer);
        autoSaveText = null;
        return;
      }
      const text = JSON.stringify([currentTitle, renderMarkdown(blocks)]);
      if (text === autoSaveText || (saveError && waiting)) return;
      autoSaveText = text;
      startAutoSaveTimer(AUTO_SAVE_MS);
    };
    // Refused text waits for the person while newer text is there to see.
    const startAutoSaveTimer = delay => {
      clearTimeout(autoSaveTimer);
      autoSaveTimer = setTimeout(() => { if (savesItself() && isDirty() && !(saveError && waiting)) void triggerSave(); }, delay);
    };

    // Resolves with Go's answer, or null when there is none.
    const postSave = async (body, options = {}) => {
      const json = JSON.stringify(body);
      const resp = await fetch(SAVE_PATH, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: json,
        redirect: 'manual',
        credentials: 'same-origin',
        // Lets a small save end after the page has closed. Browsers allow 64 KiB.
        ...(json.length < 20000 ? { keepalive: true } : {}),
        ...options,
      });
      if (!resp || resp.type === 'opaqueredirect' || typeof resp.json !== 'function') return null;
      // Something in front of the save route answered, and Go never got the text.
      if (!resp.headers || !resp.headers.get('Gofastr-Block-Editor')) return null;
      if (!resp.ok && !(resp.status >= 400 && resp.status < 500)) return null;
      try {
        const result = await resp.json();
        return result && typeof result === 'object' ? { ...result, ok: resp.ok && result.ok === true } : null;
      } catch {
        return null;
      }
    };
    const storedRevision = result => (result && typeof result.revision === 'string' && isSafeToken(result.revision) ? result.revision : '');

    // Hands unsaved text to Go when this editor stops showing its document. A
    // save in flight finishes first, and this one starts from its revision.
    const leaveText = () => {
      clearTimeout(autoSaveTimer);
      autoSaveText = null;
      if (disposed || !savesItself() || !(saving || isDirty())) return;
      const number = ++saves;
      const text = { session: doc.saveSession, base: `${base}.${number}`, revision: savedRevision, title: currentTitle, markdown: renderMarkdown(blocks), leave: true };
      const memory = memoryOf(memoryKey(doc));
      const from = base;
      const left = { base, revision: savedRevision, title: text.title, markdown: text.markdown };
      memory.left = left;
      owesSave = false;
      const before = saving ? inFlight : null;
      generation++;
      saving = false;
      activeAbort = null;
      activeSaveSession = '';
      void (async () => {
        const settled = () => { if (memory.left === left) memory.left = null; };
        const done = await before;
        if (done && done.ok) {
          if (done.title === text.title && done.markdown === text.markdown) return settled();
          if (done.revision) text.revision = done.revision;
        }
        if (!text.revision) delete text.revision;
        // An editor that opens for the session takes the text over.
        for (let tries = 1; memory.left === left; tries++) {
          let result = null;
          try { result = await postSave(text); } catch { /* the app cannot be reached */ }
          if (result && result.ok) rememberSaved(memory, from, number, text.revision, { title: text.title, markdown: text.markdown, revision: storedRevision(result) });
          if (result && !result.unhandled) return settled();
          if (result) return;
          await new Promise(resolve => setTimeout(resolve, retryDelay(tries)));
        }
      })();
    };

    const emitEvent = eventKey => {
      if (disposed || !eventKey || typeof open !== 'function') return;
      const hasBinding =
        (Object.prototype.hasOwnProperty.call(componentActions, eventKey) && componentActions[eventKey]) ||
        (Object.prototype.hasOwnProperty.call(componentDestinations, eventKey) && componentDestinations[eventKey]);
      if (hasBinding) {
        open(eventKey);
      }
    };

    const updateStatus = (customText = '') => {
      scheduleAutoSave();
      // Saves that follow every pause would interrupt a screen reader.
      const quiet = customText ? failures > 1 : saving || !waiting;
      statusEl.setAttribute('aria-live', savesItself() && quiet ? 'off' : 'polite');
      if (customText) { statusEl.textContent = customText; return; }
      if (saving) { statusEl.textContent = 'Saving\u2026'; return; }
      if (doc.readOnly) { statusEl.textContent = 'Read only'; return; }
      if (!doc.saveSession) { statusEl.textContent = isDirty() ? 'Unsaved draft' : 'Draft'; return; }
      if (waiting) {
        statusEl.textContent = 'Newer version available';
        showWaitingText();
        return;
      }
      statusEl.textContent = isDirty() ? 'Unsaved changes' : 'Saved';
    };

    const rebuildToolbar = () => {
      const customBtns = [];
      if (!doc.readOnly && Array.isArray(doc.toolbarActions)) {
        for (const act of doc.toolbarActions) {
          const glyph = toolbarIconGlyph(act.icon);
          const text = glyph ? `${glyph} ${act.label}` : act.label;
          const btn = el('button', text, {
            type: 'button',
            class: 'gfw-be-action-btn',
            'aria-label': act.label,
            'data-gfw-be-action': act.id,
          });
          btn.addEventListener('click', () => handleCustomToolbarAction(act));
          customBtns.push(btn);
        }
      }
      toolbar.replaceChildren(...customBtns, ...builtInToolbarButtons);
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
      rebuildToolbar();
      if (doc.readOnly) closeTriggerUI(false);
      updateStatus();
    };

    const focusBlockInput = (index, cursor = null, end = cursor, options = undefined) => {
      if (index < 0 || index >= blockInputs.length) return;
      const target = blockInputs[index];
      if (!target || target.disabled) return;
      activeBlockIndex = index;
      if (typeof target.focus === 'function') target.focus(options);
      if (typeof target.setSelectionRange === 'function') {
        const len = typeof target.value === 'string' ? target.value.length : 0;
        const pos = typeof cursor === 'number' ? Math.max(0, Math.min(cursor, len)) : len;
        target.setSelectionRange(pos, typeof end === 'number' ? Math.max(pos, Math.min(end, len)) : pos);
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

    const closeTriggerSheet = (restoreFocus = false) => {
      const prevIdx = activeTriggerSheet ? activeTriggerSheet.blockIndex : -1;
      activeTriggerSheet = null;
      sheetHost.replaceChildren();
      sheetHost.hidden = true;
      if (restoreFocus && prevIdx >= 0) {
        focusBlockInput(prevIdx);
      }
      showWaitingText();
    };

    const closeTriggerUI = (rememberDismissed = false, restoreFocus = false) => {
      if (rememberDismissed && activeTriggerMatch && activeTriggerBlockIndex >= 0) {
        dismissedTriggerKey = `${activeTriggerBlockIndex}:${activeTriggerMatch.prefix}@${activeTriggerMatch.start}`;
      }
      const prevIdx = activeTriggerBlockIndex;
      activeTriggerMatch = null;
      activeTriggerBlockIndex = -1;
      activeTriggerItems = [];
      activeTriggerSelection = 0;
      triggerPopover.replaceChildren();
      triggerPopover.hidden = true;
      closeTriggerSheet(false);
      if (restoreFocus && prevIdx >= 0) {
        focusBlockInput(prevIdx);
      }
    };

    const renderBlockTokenBar = idx => {
      const bar = blockTokenBars[idx];
      const block = blocks[idx];
      const input = blockInputs[idx];
      if (!bar || !block) return;
      const tokens = Array.isArray(block.tokens) ? block.tokens : [];
      if (!tokens.length) {
        bar.replaceChildren();
        bar.hidden = true;
        return;
      }
      const pills = tokens.map((tok, tokIdx) => {
        const chip = el('span', '', {
          class: 'gfw-be-token',
          'data-gfw-be-token': tok.wire,
        });
        if (isValidHexColorRGB(tok.tint)) {
          setCSSVar(chip, '--gfw-token-tint', tok.tint);
        }
        chip.append(el('span', tok.label));
        if (!doc.readOnly) {
          const rm = el('button', '\u00d7', {
            type: 'button',
            class: 'gfw-be-token-remove',
            'aria-label': `Remove ${tok.label}`,
          });
          rm.addEventListener('click', e => {
            if (e && typeof e.preventDefault === 'function') e.preventDefault();
            if (doc.readOnly || !input) return;
            const liveTokens = Array.isArray(block.tokens) ? block.tokens : [];
            const liveTok = liveTokens[tokIdx];
            if (!liveTok) return;
            const cur = typeof input.value === 'string' ? input.value : '';
            const s = liveTok.start;
            let end = liveTok.end;
            if (end < cur.length && cur[end] === ' ') end++;
            const nextVal = cur.slice(0, s) + cur.slice(end);
            const delta = -(end - s);
            block.tokens = liveTokens
              .filter((_, j) => j !== tokIdx)
              .map(t => (t.start >= end ? { ...t, start: t.start + delta, end: t.end + delta } : t));
            input.value = nextVal;
            block.displayText = nextVal;
            block.text = serializeBlockText(block);
            renderBlockTokenBar(idx);
            updateStatus();
            focusBlockInput(idx, s);
          });
          chip.append(rm);
        }
        return chip;
      });
      bar.replaceChildren(...pills);
      bar.hidden = false;
    };

    const applyTriggerItem = (item, match, blockIndex) => {
      closeTriggerUI(false, false);
      dismissedTriggerKey = '';
      lastActionTriggerKey = '';

      if (blockIndex >= 0 && blockIndex < blocks.length) {
        const block = blocks[blockIndex];
        const input = blockInputs[blockIndex];
        if (input && block && block.kind !== 'divider') {
          const cur = typeof input.value === 'string' ? input.value : '';
          const at = Math.max(0, Math.min(match.start, cur.length));
          const [start, end] = wholeLabels(block.tokens, at, Math.max(at, Math.min(match.end, cur.length)));
          const removedLen = end - start;
          let inserted = '';
          let newToken = null;
          if (item.insertText && item.tokenLabel) {
            const endsWithSpace = item.insertText.endsWith(' ');
            const wire = endsWithSpace ? item.insertText.slice(0, -1) : item.insertText;
            const nextIsWs = end < cur.length && isWS(cur[end]);
            const padSpace = endsWithSpace || (!item.insertText.endsWith('\n') && !nextIsWs);
            inserted = item.tokenLabel + (padSpace ? ' ' : '');
            newToken = {
              start,
              end: start + item.tokenLabel.length,
              label: item.tokenLabel,
              wire,
              tint: item.tint || '',
            };
          } else if (item.insertText) {
            inserted = item.insertText;
          }
          const delta = inserted.length - removedLen;
          const nextVal = cur.slice(0, start) + inserted + cur.slice(end);
          const shifted = (block.tokens || [])
            .filter(t => t.end <= start || t.start >= end)
            .map(t => (t.start >= end ? { ...t, start: t.start + delta, end: t.end + delta } : t));
          if (newToken) shifted.push(newToken);
          shifted.sort((a, b) => a.start - b.start);
          block.tokens = shifted;
          input.value = nextVal;
          block.displayText = nextVal;
          block.text = serializeBlockText(block);
          renderBlockTokenBar(blockIndex);
          updateStatus();
          focusBlockInput(blockIndex, start + inserted.length);
        }
      }

      if (item && item.event) {
        emitEvent(item.event);
      }
    };

    const makeTriggerItemButton = (item, selected, onPick) => {
      const btn = el('button', '', {
        type: 'button',
        class: 'gfw-be-trigger-item',
        role: 'option',
        'aria-selected': selected ? 'true' : 'false',
        'data-gfw-be-trigger-item': item.id,
      });
      if (isValidHexColorRGB(item.tint)) {
        setCSSVar(btn, '--gfw-token-tint', item.tint);
      }
      const dot = el('span', '', { class: 'gfw-be-trigger-dot', 'aria-hidden': 'true' });
      const meta = el('span', '', { class: 'gfw-be-trigger-meta' });
      meta.append(el('span', item.label, { class: 'gfw-be-trigger-label' }));
      if (item.subtitle) meta.append(el('span', item.subtitle, { class: 'gfw-be-trigger-sub' }));
      btn.append(dot, meta);
      if (item.badge) btn.append(el('span', item.badge, { class: 'gfw-be-trigger-badge' }));
      btn.addEventListener('click', e => {
        if (e && typeof e.preventDefault === 'function') e.preventDefault();
        onPick(item);
      });
      return btn;
    };

    const renderTriggerPopover = () => {
      if (!activeTriggerMatch || activeTriggerBlockIndex < 0) {
        triggerPopover.replaceChildren();
        triggerPopover.hidden = true;
        return;
      }
      const trig = activeTriggerMatch.trigger;
      const items = activeTriggerItems;
      if (activeTriggerSelection < 0 || activeTriggerSelection >= items.length) {
        activeTriggerSelection = 0;
      }
      const hdr = el('div', '', { class: 'gfw-be-trigger-header' });
      hdr.append(el('span', trig.label || `Suggestions (${trig.prefix})`));
      const closeBtn = el('button', '\u00d7', {
        type: 'button',
        class: 'gfw-be-btn',
        'aria-label': 'Dismiss suggestions',
        'data-gfw-be-trigger-dismiss': '',
      });
      closeBtn.addEventListener('click', () => closeTriggerUI(true, true));
      hdr.append(closeBtn);

      const list = el('div', '', { class: 'gfw-be-trigger-list' });
      if (!items.length) {
        list.append(el('span', 'No matching items', { class: 'gfw-be-trigger-sub' }));
      } else {
        const currentMatch = activeTriggerMatch;
        const currentBlockIdx = activeTriggerBlockIndex;
        items.slice(0, 50).forEach((item, idx) => {
          list.append(makeTriggerItemButton(item, idx === activeTriggerSelection, picked => {
            applyTriggerItem(picked, currentMatch, currentBlockIdx);
          }));
        });
      }
      triggerPopover.replaceChildren(hdr, list);
      triggerPopover.hidden = false;
    };

    const openTriggerSheet = (match, blockIndex) => {
      triggerPopover.replaceChildren();
      triggerPopover.hidden = true;
      let query = match.query || '';
      let selection = 0;
      let filtered = filterTriggerItems(match.trigger, query);

      const backdrop = el('div', '', { class: 'gfw-be-trigger-sheet-backdrop' });
      const dialog = el('div', '', {
        class: 'gfw-be-trigger-sheet',
        role: 'dialog',
        'aria-modal': 'true',
        'aria-label': match.trigger.label || `Insert ${match.prefix}`,
        'data-gfw-be-trigger-sheet': '',
      });
      const hdr = el('div', '', { class: 'gfw-be-trigger-header' });
      hdr.append(el('span', match.trigger.label || `Insert ${match.prefix}`));
      const closeBtn = el('button', '\u00d7', {
        type: 'button',
        class: 'gfw-be-btn',
        'aria-label': 'Close picker',
        'data-gfw-be-trigger-sheet-close': '',
      });
      closeBtn.addEventListener('click', () => closeTriggerUI(true, true));
      hdr.append(closeBtn);

      const search = el('input', '', {
        type: 'text',
        class: 'gfw-be-trigger-sheet-search',
        placeholder: 'Search\u2026',
        'aria-label': 'Search suggestions',
        'data-gfw-be-trigger-sheet-search': '',
      });
      search.value = query;

      const list = el('div', '', { class: 'gfw-be-trigger-list', role: 'listbox' });

      const renderSheetList = () => {
        const latestTrig = doc.triggers.find(t => t.prefix === match.prefix) || match.trigger;
        filtered = filterTriggerItems(latestTrig, query);
        if (selection < 0 || selection >= filtered.length) selection = 0;
        if (!filtered.length) {
          list.replaceChildren(el('span', 'No matching items', { class: 'gfw-be-trigger-sub' }));
          return;
        }
        const nodes = filtered.slice(0, 100).map((item, idx) => (
          makeTriggerItemButton(item, idx === selection, picked => {
            applyTriggerItem(picked, match, blockIndex);
          })
        ));
        list.replaceChildren(...nodes);
      };

      search.addEventListener('input', () => {
        query = search.value;
        selection = 0;
        renderSheetList();
      });
      search.addEventListener('keydown', e => {
        if (!e) return;
        if (e.key === 'Escape') {
          if (typeof e.preventDefault === 'function') e.preventDefault();
          closeTriggerUI(true, true);
        } else if (e.key === 'ArrowDown' && filtered.length) {
          if (typeof e.preventDefault === 'function') e.preventDefault();
          selection = (selection + 1) % filtered.length;
          renderSheetList();
        } else if (e.key === 'ArrowUp' && filtered.length) {
          if (typeof e.preventDefault === 'function') e.preventDefault();
          selection = (selection - 1 + filtered.length) % filtered.length;
          renderSheetList();
        } else if (e.key === 'Enter' && filtered.length) {
          if (typeof e.preventDefault === 'function') e.preventDefault();
          applyTriggerItem(filtered[selection] || filtered[0], match, blockIndex);
        }
      });

      dialog.append(hdr, search, list);
      backdrop.append(dialog);
      sheetHost.replaceChildren(backdrop);
      sheetHost.hidden = false;
      activeTriggerSheet = { prefix: match.prefix, blockIndex, refresh: renderSheetList };
      renderSheetList();
      if (typeof search.focus === 'function') search.focus();
    };

    const evaluateTriggers = (idx, input, allowSideEffects) => {
      if (disposed || doc.readOnly || !doc.triggers.length) {
        closeTriggerUI(false, false);
        return;
      }
      const block = blocks[idx];
      if (!block || !input) {
        closeTriggerUI(false, false);
        return;
      }
      const raw = typeof input.value === 'string' ? input.value : '';
      const cursor = typeof input.selectionStart === 'number' ? input.selectionStart : raw.length;
      const match = detectTrigger(doc.triggers, raw, cursor, block.tokens);
      if (!match) {
        dismissedTriggerKey = '';
        lastActionTriggerKey = '';
        closeTriggerUI(false, false);
        return;
      }
      const spanKey = `${idx}:${match.prefix}@${match.start}`;
      if (dismissedTriggerKey === spanKey) {
        activeTriggerMatch = null;
        activeTriggerBlockIndex = -1;
        triggerPopover.replaceChildren();
        triggerPopover.hidden = true;
        return;
      }
      activeTriggerMatch = match;
      activeTriggerBlockIndex = idx;

      if (match.trigger.presentation === 'action') {
        triggerPopover.replaceChildren();
        triggerPopover.hidden = true;
        if (allowSideEffects && lastActionTriggerKey !== spanKey && match.trigger.event) {
          lastActionTriggerKey = spanKey;
          try {
            const nextVal = raw.slice(0, match.start) + raw.slice(match.end);
            const delta = -(match.end - match.start);
            block.tokens = (block.tokens || [])
              .filter(t => t.end <= match.start || t.start >= match.end)
              .map(t => (t.start >= match.end ? { ...t, start: t.start + delta, end: t.end + delta } : t));
            input.value = nextVal;
            block.displayText = nextVal;
            block.text = serializeBlockText(block);
            if (typeof input.setSelectionRange === 'function') input.setSelectionRange(match.start, match.start);
            renderBlockTokenBar(idx);
            activeTriggerMatch = null;
            activeTriggerBlockIndex = -1;
            updateStatus();
            emitEvent(match.trigger.event);
          } finally {
            lastActionTriggerKey = '';
          }
        }
      } else if (match.trigger.presentation === 'sheet') {
        triggerPopover.replaceChildren();
        triggerPopover.hidden = true;
        if (allowSideEffects) {
          openTriggerSheet(match, idx);
        }
      } else {
        activeTriggerItems = filterTriggerItems(match.trigger, match.query);
        activeTriggerSelection = 0;
        renderTriggerPopover();
      }
    };

    const ensureActiveBlock = () => {
      if (activeBlockIndex >= 0 && activeBlockIndex < blocks.length && blockInputs[activeBlockIndex]) {
        return activeBlockIndex;
      }
      for (let i = blocks.length - 1; i >= 0; i--) {
        if (blocks[i].kind !== 'divider' && blockInputs[i]) {
          focusBlockInput(i);
          return i;
        }
      }
      if (blocks.length < MAX_BLOCKS) {
        blocks.push(initBlock({ kind: 'paragraph', text: '' }));
        renderBlocks({ index: blocks.length - 1, cursor: 0 });
        return blocks.length - 1;
      }
      return -1;
    };

    const insertPlainAtCaret = (idx, text) => {
      const block = blocks[idx];
      const input = blockInputs[idx];
      if (!block || !input) return;
      const cur = typeof input.value === 'string' ? input.value : '';
      const at = typeof input.selectionStart === 'number' ? Math.max(0, Math.min(input.selectionStart, cur.length)) : cur.length;
      const [start, end] = wholeLabels(block.tokens, at,
        typeof input.selectionEnd === 'number' ? Math.max(at, Math.min(input.selectionEnd, cur.length)) : at);
      const nextVal = cur.slice(0, start) + text + cur.slice(end);
      const delta = text.length - (end - start);
      block.tokens = (block.tokens || [])
        .filter(t => t.end <= start || t.start >= end)
        .map(t => (t.start >= end ? { ...t, start: t.start + delta, end: t.end + delta } : t));
      input.value = nextVal;
      block.displayText = nextVal;
      block.text = serializeBlockText(block);
      renderBlockTokenBar(idx);
      focusBlockInput(idx, start + text.length);
      updateStatus();
    };

    const handleCustomToolbarAction = act => {
      if (disposed || doc.readOnly || !act) return;
      if (act.triggerPrefix) {
        const trigger = doc.triggers.find(t => t.prefix === act.triggerPrefix);
        if (trigger) {
          const idx = ensureActiveBlock();
          if (idx >= 0) {
            const input = blockInputs[idx];
            if (trigger.presentation === 'action') {
              if (trigger.event) emitEvent(trigger.event);
            } else if (trigger.presentation === 'sheet') {
              const cur = typeof input.value === 'string' ? input.value : '';
              const start = typeof input.selectionStart === 'number' ? Math.max(0, Math.min(input.selectionStart, cur.length)) : cur.length;
              const end = typeof input.selectionEnd === 'number' ? Math.max(start, Math.min(input.selectionEnd, cur.length)) : start;
              const match = { trigger, prefix: trigger.prefix, query: '', start, end };
              activeTriggerMatch = match;
              activeTriggerBlockIndex = idx;
              openTriggerSheet(match, idx);
            } else {
              const cur = typeof input.value === 'string' ? input.value : '';
              const start = typeof input.selectionStart === 'number' ? Math.max(0, Math.min(input.selectionStart, cur.length)) : cur.length;
              const needsSpace = start > 0 && !isWS(cur[start - 1]);
              insertPlainAtCaret(idx, (needsSpace ? ' ' : '') + trigger.prefix);
              dismissedTriggerKey = '';
              evaluateTriggers(idx, input, true);
            }
          }
        }
      }
      if (act.insertText) {
        const idx = ensureActiveBlock();
        if (idx >= 0) insertPlainAtCaret(idx, act.insertText);
      }
      if (act.event) {
        emitEvent(act.event);
      }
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
      autoSaveText = null;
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
      if (!e || e.key !== 'Escape') return;
      if (activeTriggerSheet || (!triggerPopover.hidden && activeTriggerMatch)) {
        if (typeof e.preventDefault === 'function') e.preventDefault();
        closeTriggerUI(true, true);
        return;
      }
      if (slashTargetIndex >= 0) {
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
          if (b.text === '/') { b.text = ''; b.displayText = ''; }
          let focusIdx = targetIdx;
          if (spec.kind === 'divider') {
            b.kind = 'divider';
            b.text = '';
            b.displayText = '';
            b.tokens = [];
            if (blocks.length < MAX_BLOCKS) {
              blocks.splice(targetIdx + 1, 0, initBlock({ kind: 'paragraph', text: '' }));
              focusIdx = targetIdx + 1;
            }
          } else {
            b.kind = spec.kind;
            b.checked = false;
          }
          closeSlash();
          renderBlocks({ index: focusIdx, cursor: b.displayText.length });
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
        blocks.push(initBlock({ kind: spec.kind, text: '' }));
        if (spec.kind === 'divider' && blocks.length < MAX_BLOCKS) {
          blocks.push(initBlock({ kind: 'paragraph', text: '' }));
        }
        closeSlash();
        closeTriggerUI(false, false);
        renderBlocks({ index: blocks.length - 1, cursor: 0 });
        updateStatus();
      });
      builtInToolbarButtons.push(addBtn);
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

    const splitBlockOnEnter = (idx, before, after, selStart = before.length, selEnd = before.length) => {
      const block = blocks[idx];
      closeTriggerUI(false, false);
      if (!before && !after && block.kind !== 'paragraph') {
        block.kind = 'paragraph';
        block.text = '';
        block.displayText = '';
        block.tokens = [];
        block.checked = false;
        closeSlash();
        renderBlocks({ index: idx, cursor: 0 });
        updateStatus();
        return;
      }
      const origTokens = Array.isArray(block.tokens) ? block.tokens : [];
      const beforeTokens = origTokens.filter(t => t.end <= selStart);
      const tokensBehind = shift => origTokens
        .filter(t => t.start >= selEnd)
        .map(t => ({ ...t, start: t.start + shift, end: t.end + shift }));
      if (blocks.length < MAX_BLOCKS) {
        const afterTokens = tokensBehind(-selEnd);
        block.displayText = before;
        block.tokens = beforeTokens;
        block.text = serializeBlockText(block);
        const nextKind = LIST_KINDS.has(block.kind) ? block.kind : 'paragraph';
        const nextBlock = { kind: nextKind, displayText: after, tokens: afterTokens, text: '', checked: false, language: '' };
        nextBlock.text = serializeBlockText(nextBlock);
        blocks.splice(idx + 1, 0, nextBlock);
        closeSlash();
        renderBlocks({ index: idx + 1, cursor: 0 });
      } else {
        const joined = after ? `${before} ${after}` : before;
        block.displayText = joined;
        block.tokens = [...beforeTokens, ...tokensBehind(before.length + 1 - selEnd)];
        block.text = serializeBlockText(block);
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
          blocks[idx].displayText = value.slice(prefix.length);
          blocks[idx].text = blocks[idx].displayText;
          blocks[idx].tokens = [];
          blocks[idx].checked = checked;
          closeSlash();
          closeTriggerUI(false, false);
          renderBlocks({ index: idx, cursor: blocks[idx].displayText.length });
          updateStatus();
          return true;
        }
      }
      const trimmed = value.trim();
      if (trimmed === '---') {
        blocks[idx].kind = 'divider';
        blocks[idx].text = '';
        blocks[idx].displayText = '';
        blocks[idx].tokens = [];
        closeSlash();
        closeTriggerUI(false, false);
        if (blocks.length < MAX_BLOCKS) {
          blocks.splice(idx + 1, 0, initBlock({ kind: 'paragraph', text: '' }));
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
        blocks[idx].displayText = '';
        blocks[idx].tokens = [];
        closeSlash();
        closeTriggerUI(false, false);
        renderBlocks({ index: idx, cursor: 0 });
        updateStatus();
        return true;
      }
      return false;
    };

    const renderBlocks = (focusOptions = null) => {
      const rows = [];
      blockInputs = [];
      blockTokenBars = [];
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
          blockTokenBars.push(null);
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

          const inputCol = el('div', '', { class: 'gfw-be-input-col' });
          const input = el('textarea', '', {
            class: 'gfw-be-input' + (block.kind === 'todo' && block.checked ? ' gfw-be-checked' : ''),
            rows: block.kind === 'code' ? '3' : '1',
            'aria-label': KIND_ARIA_LABELS[block.kind] || 'Block content',
            placeholder: block.kind === 'paragraph' && doc.placeholder ? doc.placeholder : `Type ${block.kind}\u2026`,
          });
          input.value = typeof block.displayText === 'string' ? block.displayText : block.text;
          input.disabled = doc.readOnly;
          const tokenBar = el('div', '', {
            class: 'gfw-be-tokens',
            'data-gfw-be-tokens': '',
            hidden: '',
          });
          input.addEventListener('focus', () => {
            if (activeBlockIndex !== i && activeTriggerBlockIndex !== i) {
              closeTriggerUI(false, false);
            }
            activeBlockIndex = i;
          });
          input.addEventListener('keydown', e => {
            if (!e) return;
            if (!triggerPopover.hidden && activeTriggerMatch && activeTriggerBlockIndex === i) {
              if (e.key === 'ArrowDown' && activeTriggerItems.length) {
                if (typeof e.preventDefault === 'function') e.preventDefault();
                activeTriggerSelection = (activeTriggerSelection + 1) % activeTriggerItems.length;
                renderTriggerPopover();
                return;
              }
              if (e.key === 'ArrowUp' && activeTriggerItems.length) {
                if (typeof e.preventDefault === 'function') e.preventDefault();
                activeTriggerSelection = (activeTriggerSelection - 1 + activeTriggerItems.length) % activeTriggerItems.length;
                renderTriggerPopover();
                return;
              }
              if (e.key === 'Enter' && !e.isComposing && activeTriggerItems.length) {
                if (typeof e.preventDefault === 'function') e.preventDefault();
                applyTriggerItem(activeTriggerItems[activeTriggerSelection] || activeTriggerItems[0], activeTriggerMatch, i);
                return;
              }
              if (e.key === 'Escape') {
                if (typeof e.preventDefault === 'function') e.preventDefault();
                closeTriggerUI(true, true);
                return;
              }
            }
            if (e.key === 'Escape' && slashTargetIndex >= 0) {
              if (typeof e.preventDefault === 'function') e.preventDefault();
              closeSlash(true);
              return;
            }
            if (e.key === 'Enter' && !e.shiftKey && !e.isComposing && block.kind !== 'code') {
              if (typeof e.preventDefault === 'function') e.preventDefault();
              const raw = input.value;
              const at = typeof input.selectionStart === 'number' ? input.selectionStart : raw.length;
              const [start, end] = wholeLabels(block.tokens, at, typeof input.selectionEnd === 'number' ? input.selectionEnd : at);
              splitBlockOnEnter(i, raw.slice(0, start), raw.slice(end), start, end);
            }
          });
          let cursorBefore = null;
          input.addEventListener('beforeinput', e => {
            const at = input.selectionStart;
            cursorBefore = at;
            if (!e.cancelable || at !== input.selectionEnd) return;
            const label = (block.tokens || []).find(token => (e.inputType === 'deleteContentBackward' && token.start < at && at <= token.end) ||
              (e.inputType === 'deleteContentForward' && token.start <= at && at < token.end));
            if (!label) return;
            // The browser deletes the label itself, so it can be undone.
            input.setSelectionRange(label.start, label.end);
            cursorBefore = label.start;
            if (typeof document.execCommand === 'function' && document.execCommand('delete')) e.preventDefault();
            else input.setSelectionRange(at, at);
          });
          let pasted = null;
          const copyLinks = data => {
            const start = input.selectionStart;
            const end = input.selectionEnd;
            const tokens = (block.tokens || []).filter(token => token.start >= start && token.end <= end);
            if (!data || !tokens.length) return false;
            copied = {
              id: newID(),
              text: input.value.slice(start, end),
              tokens: tokens.map(token => ({ ...token, start: token.start - start, end: token.end - start })),
            };
            const html = copied.text.replace(/[&<>]/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;' })[c]);
            data.setData('text/plain', copied.text);
            data.setData('text/html', `<span data-gfw-links="${copied.id}">${html}</span>`);
            return true;
          };
          input.addEventListener('dragstart', e => copyLinks(e.dataTransfer));
          input.addEventListener('copy', e => {
            if (copyLinks(e.clipboardData)) e.preventDefault();
          });
          input.addEventListener('cut', e => {
            input.setSelectionRange(...wholeLabels(block.tokens, input.selectionStart, input.selectionEnd));
            cursorBefore = input.selectionStart;
            if (typeof document.execCommand !== 'function' || !copyLinks(e.clipboardData)) return;
            e.preventDefault();
            document.execCommand('delete');
          });
          input.addEventListener('paste', e => { pasted = block.kind === 'code' ? null : linksIn(e.clipboardData); });
          input.addEventListener('drop', e => { pasted = block.kind === 'code' ? null : linksIn(e.dataTransfer); });
          const tokenHistory = { states: [], index: -1 };
          input.addEventListener('input', e => {
            activeBlockIndex = i;
            const inputType = e?.inputType || '';
            const tokensChanged = syncBlockTokensOnEdit(block, input, tokenHistory, inputType, cursorBefore,
              /^insertFrom(Paste|Drop)$/.test(inputType) ? pasted : null);
            pasted = null;
            cursorBefore = null;
            if (SINGLE_LINE_KINDS.has(block.kind) && input.value.includes('\n')) {
              const nl = input.value.indexOf('\n');
              splitBlockOnEnter(i, input.value.slice(0, nl), input.value.slice(nl + 1).replace(/\n/g, ' '), nl, nl + 1);
              return;
            }
            if (tokensChanged) renderBlockTokenBar(i);
            const hasTokens = Array.isArray(block.tokens) && block.tokens.length > 0;
            const hasCustomSlash = doc.triggers.some(t => t.prefix === '/');
            if (!hasTokens && !hasCustomSlash && block.displayText === '/' && block.kind !== 'code') {
              closeTriggerUI(false, false);
              openSlash(i);
              updateStatus();
              return;
            }
            if (slashTargetIndex >= 0 && (slashTargetIndex !== i || block.displayText !== '/')) {
              closeSlash();
            }
            if (!hasTokens && block.kind !== 'code' && applyShortcut(i, block.displayText)) return;
            evaluateTriggers(i, input, true);
            updateStatus();
          });
          inputCol.append(input, tokenBar);
          body.append(inputCol);
          blockInputs.push(input);
          blockTokenBars.push(tokenBar);
          if (block.tokens && block.tokens.length) {
            renderBlockTokenBar(i);
          }
        }

        row.append(body);
        if (!doc.readOnly) {
          const controls = el('div', '', { class: 'gfw-be-controls' });
          if (i > 0) {
            const up = el('button', '\u2191', { type: 'button', class: 'gfw-be-btn', 'aria-label': 'Move block up' });
            up.addEventListener('click', () => {
              [blocks[i - 1], blocks[i]] = [blocks[i], blocks[i - 1]];
              closeSlash();
              closeTriggerUI(false, false);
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
              closeTriggerUI(false, false);
              renderBlocks({ index: i + 1 });
              updateStatus();
            });
            controls.append(down);
          }
          const del = el('button', '\u00d7', { type: 'button', class: 'gfw-be-btn', 'aria-label': 'Delete block' });
          del.addEventListener('click', () => {
            blocks.splice(i, 1);
            if (!blocks.length) blocks.push(initBlock({ kind: 'paragraph', text: '' }));
            closeSlash();
            closeTriggerUI(false, false);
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
          blocks.splice(0, 0, initBlock({ kind: 'paragraph', text: '' }));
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
      closeTriggerUI(false, false);
      updateStatus();
    });

    const saveFailed = () => {
      unsure = true;
      if (sent !== null) {
        showText(false);
        // The text the app sent was the text being saved.
        if (!isDirty()) return;
      }
      failures++;
      if (savesItself() && !waiting) startAutoSaveTimer(retryDelay(failures));
      updateStatus('Save failed');
      showWaitingText();
    };

    const triggerSave = async () => {
      if (disposed || !canSave() || saving) return;
      const session = doc.saveSession;
      if (!isValidSaveSession(session)) {
        updateStatus('Save failed');
        return;
      }
      const titleSnapshot = currentTitle;
      const rendered = renderMarkdown(blocks);
      const revision = savedRevision;
      const from = base;
      const number = ++saves;
      const memory = memoryOf(memoryKey(doc));
      const wasWaiting = waiting;
      const currentGen = generation;
      if (!tried.some(text => text.title === titleSnapshot && text.markdown === rendered)) {
        tried = [...tried.slice(-7), { title: titleSnapshot, markdown: rendered }];
      }

      saving = true;
      sent = null;
      let settle = () => {};
      inFlight = new Promise(resolve => { settle = resolve; });
      activeSaveSession = session;
      saveBtn.disabled = true;
      updateStatus();

      if (activeAbort) activeAbort.abort();
      activeAbort = typeof AbortController === 'function' ? new AbortController() : null;
      const currentAbort = activeAbort;
      try {
        const result = await postSave({
          session,
          base: `${from}.${number}`,
          ...(revision ? { revision } : {}),
          title: titleSnapshot,
          markdown: rendered,
        }, currentAbort ? { signal: currentAbort.signal } : {});
        const stored = storedRevision(result);
        const ok = Boolean(result) && result.ok;
        settle({ ok, revision: stored, title: titleSnapshot, markdown: rendered });
        if (ok) rememberSaved(memory, from, number, revision, { title: titleSnapshot, markdown: rendered, revision: stored });
        if (disposed || generation !== currentGen) return;
        if (activeAbort === currentAbort) activeAbort = null;
        activeSaveSession = '';
        saving = false;
        saveBtn.disabled = !canSave();
        saveError = !ok;
        if (!saveError) {
          failures = 0;
          // Text that was already waiting when the save started is replaced by it.
          const again = sent && sent !== revision && sent !== wasWaiting;
          savedTitle = titleSnapshot;
          savedMarkdown = rendered;
          restored = false;
          tried = [];
          unsure = false;
          if (stored) startFrom(stored);
          waiting = '';
          if (again) showText(false);
          updateStatus();
        } else {
          saveFailed();
        }
      } catch {
        settle(null);
        if (disposed || generation !== currentGen) return;
        saveError = true;
        if (activeAbort === currentAbort) activeAbort = null;
        activeSaveSession = '';
        saving = false;
        saveBtn.disabled = !canSave();
        saveFailed();
      }
    };
    saveBtn.addEventListener('click', () => {
      if (!saving) failures = 0;
      void triggerSave();
    });

    const suggested = () => (triggerPopover.hidden ? undefined : activeTriggerItems[activeTriggerSelection]?.id);

    // Shows the suggestions at the cursor again, with the same one selected.
    const suggestAgain = (index, selected) => {
      evaluateTriggers(index, blockInputs[index], false);
      const at = triggerPopover.hidden ? -1 : activeTriggerItems.findIndex(item => item.id === selected);
      if (at > 0) {
        activeTriggerSelection = at;
        renderTriggerPopover();
      }
    };

    const refreshOpenTriggers = () => {
      if (activeTriggerSheet) activeTriggerSheet.refresh();
      if (!triggerPopover.hidden && activeTriggerBlockIndex >= 0 && blockInputs[activeTriggerBlockIndex]) {
        suggestAgain(activeTriggerBlockIndex, suggested());
      }
    };

    const isEditing = () => typeof document.activeElement === 'object' && document.activeElement !== null &&
      typeof root.contains === 'function' && root.contains(document.activeElement);


    // The blocks an editor shows for Markdown.
    const blocksFor = markdown => {
      const out = parseMarkdown(markdown).map(initBlock);
      if (!doc.readOnly && out.length === 0) out.push(initBlock({ kind: 'paragraph', text: '' }));
      return out;
    };

    // An open sheet acts on a block of the text it was opened for.
    const sheetOpen = () => Boolean(doc.revision) && activeTriggerSheet !== null;

    const keepsText = () => !doc.readOnly &&
      (saving || isDirty() || sheetOpen() || (isEditing() && !doc.revision));

    const showWaitingText = () => {
      if (!waiting) return;
      setTimeout(() => { if (!disposed && waiting && !keepsText()) showText(false); }, 0);
    };
    root.addEventListener('focusout', showWaitingText);

    // Returns next with every block that is stored the same way replaced by the one already shown.
    const keepBlocks = (old, next) => {
      const stored = b => JSON.stringify([b.kind, storedText(b), Boolean(b.checked), b.language || '']);
      const oldStored = old.map(stored);
      const nextStored = next.map(stored);
      const out = next.slice();
      let start = 0;
      let oldEnd = old.length;
      let end = next.length;
      while (start < oldEnd && start < end && oldStored[start] === nextStored[start]) {
        out[start] = old[start];
        start++;
      }
      while (oldEnd > start && end > start && oldStored[oldEnd - 1] === nextStored[end - 1]) out[--end] = old[--oldEnd];
      for (let i = start, from = start; i < end; i++) {
        for (let j = from; j < oldEnd; j++) {
          if (oldStored[j] !== nextStored[i]) continue;
          out[i] = old[j];
          from = j + 1;
          break;
        }
      }
      return out;
    };

    // Where a is in b, when b is a with whole words added on both sides, or -1.
    // Also -1 when that is a guess: a is there twice, or is a small part of b.
    // Any letter outside ASCII counts as part of a word.
    const placeIn = (b, a) => {
      const at = a && 3 * a.length >= b.length ? b.indexOf(a) : -1;
      const joins = c => /[A-Za-z0-9_'\u0080-\uffff]/.test(c || '');
      return at < 0 || b.indexOf(a, at + 1) >= 0 || joins(b[at - 1]) || joins(b[at + a.length]) ? -1 : at;
    };

    // How many characters two texts share at their start and end, or 0 when that is too few to be the same text.
    const sharedEnds = (a, b) => {
      const shared = Math.min(a.length, b.length);
      let start = 0;
      while (start < shared && a[start] === b[start]) start++;
      let end = 0;
      while (end < shared - start && a[a.length - 1 - end] === b[b.length - 1 - end]) end++;
      return 2 * (start + end) >= shared ? start + end : 0;
    };
    const likeness = (a, b) =>
      sharedEnds(a, b) || (placeIn(b, a) >= 0 || placeIn(a, b) >= 0 ? Math.min(a.length, b.length) : 0);

    // The new block whose text is most like the one at index, or -1.
    const changedBlock = (index, old, next) => {
      let best = 0;
      let found = -1;
      next.forEach((block, at) => {
        if (block.kind === 'divider' || old.includes(block)) return;
        const like = likeness(storedText(old[index]), storedText(block));
        if (like > best || (like === best && like > 0 && Math.abs(at - index) < Math.abs(found - index))) {
          best = like;
          found = at;
        }
      });
      return found;
    };

    // Where the block at index went, or the closest block that takes text, or -1.
    const followBlock = (index, old, next) => {
      if (index < 0 || index >= old.length) return -1;
      if (!next.includes(old[index])) {
        const changed = changedBlock(index, old, next);
        if (changed >= 0) return changed;
        const own = next.findIndex(block => isEmptyParagraph(block) && !old.includes(block));
        if (own >= 0) return own;
      }
      let target = index;
      for (let i = index; i >= 0; i--) {
        const at = next.indexOf(old[i]);
        if (at >= 0) { target = at + index - i; break; }
      }
      target = Math.min(target, next.length - 1);
      for (let d = 0; d < next.length; d++) {
        for (const at of [target - d, target + d]) {
          if (next[at] && next[at].kind !== 'divider') return at;
        }
      }
      return -1;
    };

    const isEmptyParagraph = block => block.kind === 'paragraph' && !block.text.trim();
    // Puts the spaces and line breaks around mine around text, unless it has its own.
    const withOuterSpaces = (text, mine) => {
      const words = mine.trim();
      if (!words || !text.trim()) return text;
      const at = mine.indexOf(words);
      return (/^\s/.test(text) ? '' : mine.slice(0, at)) + text + (/\s$/.test(text) ? '' : mine.slice(at + words.length));
    };

    // Puts the spaces a save drops from mine back into text. A quote drops them at the end of every line.
    const withTypedSpaces = (text, mine) => {
      if (mine.kind !== 'quote' && mine.kind !== 'callout') return withOuterSpaces(text, mine.text);
      const old = storedText(mine);
      if (old === mine.text) return text;
      const stored = old.split('\n');
      const lines = text.split('\n');
      const follow = follower(old, text);
      // Where each line ends in the old text and in the new one.
      let end = -1;
      let at = 0;
      let lineEnd = lines[0].length;
      mine.text.split('\n').forEach((line, i) => {
        end += stored[i].length + 1;
        if (line === stored[i]) return;
        const to = follow(end);
        while (lineEnd < to) lineEnd += lines[++at].length + 1;
        if (!stored[i] === !lines[at] && !/\s$/.test(lines[at])) lines[at] += line.slice(stored[i].length);
      });
      return lines.join('\n');
    };

    // Where an old block goes in next, below what was above it and above what was below it.
    const placeBelow = (index, old, next) => {
      if (index === 0) return 0;
      const above = next.indexOf(old[index - 1]);
      if (above >= 0) return above + 1;
      const low = Math.max(0, ...old.slice(0, index).map(b => next.indexOf(b) + 1));
      const high = Math.min(next.length, ...old.slice(index + 1).map(b => next.indexOf(b)).filter(at => at >= 0));
      return Math.min(high, Math.max(low, followBlock(index - 1, old, next) + 1));
    };

    // Puts an empty paragraph at an index of blocks, or below it where that would change the stored text.
    const withEmpty = (blocks, at, empty) => {
      if (blocks.length >= MAX_BLOCKS) return blocks;
      const stored = renderMarkdown(blocks);
      for (; at <= blocks.length; at++) {
        const out = [...blocks.slice(0, at), empty, ...blocks.slice(at)];
        if (renderMarkdown(out) === stored) return out;
      }
      return blocks;
    };

    // Also keeps what a save drops from the block someone types in: the spaces
    // and line breaks around its text, or that the paragraph is still empty.
    // It is dropped after all where it would change the stored text. When the
    // block is gone, an empty paragraph takes what is typed next.
    const keepTyping = (old, next, typing) => {
      const out = keepWhatIsTyped(old, next, typing);
      return renderMarkdown(out) === renderMarkdown(next) ? out : keepBlocks(old, next);
    };
    const keepWhatIsTyped = (old, next, typing) => {
      const mine = old[typing];
      const out = keepBlocks(old, next);
      if (!mine || out.includes(mine)) return out;
      if (isEmptyParagraph(mine)) {
        return old.length > 1 ? withEmpty(out, placeBelow(typing, old, out), mine) : out;
      }
      const to = changedBlock(typing, old, out);
      if (to < 0 && mine.text.trim()) return withEmpty(out, placeBelow(typing, old, out), initBlock({ kind: 'paragraph' }));
      if (to >= 0 && mine.kind !== 'code' && out[to].kind !== 'code') {
        out[to] = initBlock({ ...out[to], text: withTypedSpaces(out[to].text, mine) });
      }
      return out;
    };

    // Whether at is between the two halves of a character such as an emoji.
    const splits = (text, at) => /[\uD800-\uDBFF]/.test(text[at - 1] || '') && /[\uDC00-\uDFFF]/.test(text[at] || '');

    // Tells where offsets in a text are after the text around them changed.
    const follower = (old, next) => {
      const was = old.trim();
      const now = next.trim();
      if (!sharedEnds(was, now)) {
        const added = placeIn(now, was);
        const removed = added < 0 ? placeIn(was, now) : -1;
        if (added >= 0 || removed >= 0) {
          const from = old.indexOf(was) + Math.max(0, removed);
          const to = next.indexOf(now) + Math.max(0, added);
          const length = Math.min(was.length, now.length);
          return offset => {
            const at = to + Math.max(0, Math.min(offset - from, length));
            return offset - from > length && /\s/.test(next[at] || '') ? at + 1 : at;
          };
        }
      }
      const shared = Math.min(old.length, next.length);
      let start = 0;
      while (start < shared && old[start] === next[start]) start++;
      if (splits(old, start) || splits(next, start)) start--;
      let end = 0;
      while (end < shared - start && old[old.length - 1 - end] === next[next.length - 1 - end]) end++;
      if (splits(old, old.length - end) || splits(next, next.length - end)) end--;
      return offset => {
        if (offset <= start) return offset;
        const at = offset >= old.length - end ? Math.max(0, offset + next.length - old.length) : Math.min(offset, next.length - end);
        return splits(next, at) ? at - 1 : at;
      };
    };
    const followOffset = (offset, old, next) => follower(old, next)(offset);

    // Shows the document's text unless the reader is changing the current one.
    const showText = replacing => {
      if (!replacing && saving) {
        // Judged once the save has ended.
        sent = doc.revision;
        refreshOpenTriggers();
        updateStatus();
        return;
      }
      const nextBlocks = blocksFor(doc.markdown);
      const nextMarkdown = renderMarkdown(nextBlocks);
      const has = (title, markdown) => doc.title.trim() === title.trim() && nextMarkdown === markdown;
      const known = (doc.title === savedTitle && nextMarkdown === savedMarkdown && !(restored && isDirty())) ||
        (doc.title === currentTitle && nextMarkdown === renderMarkdown(blocks)) ||
        tried.some(text => has(text.title, text.markdown));
      if (!replacing && !known && keepsText()) {
        waiting = doc.revision !== savedRevision ? doc.revision : '';
        if (!waiting && !has(savedTitle, savedMarkdown)) {
          if (doc.revision && olderRevision !== null) {
            // The app stored something else than the text it confirmed. Go back
            // to the revision before, so the next save cannot replace it.
            waiting = doc.revision;
            startFrom(olderRevision);
          } else if (!doc.revision && failures) {
            waiting = 'newer';
          }
        }
        refreshOpenTriggers();
        updateStatus();
        return;
      }
      const current = has(currentTitle, renderMarkdown(blocks));
      if (replacing || !known || (current && !has(savedTitle, savedMarkdown))) unsure = false;
      savedTitle = doc.title;
      savedMarkdown = nextMarkdown;
      startFrom(doc.revision);
      restored = false;
      if (replacing) tried = [];
      olderRevision = null;
      waiting = '';
      if (!replacing && known) {
        refreshOpenTriggers();
        updateStatus();
        return;
      }
      cancelInFlightSave();
      const focused = replacing || doc.readOnly ? -1 : blockInputs.findIndex(input => input && input === document.activeElement);
      const shown = replacing ? nextBlocks : keepTyping(blocks, nextBlocks, focused);
      const target = followBlock(focused, blocks, shown);
      let start = null;
      let end = null;
      if (focused >= 0) {
        const block = blocks[focused];
        start = blockInputs[focused].selectionStart;
        end = blockInputs[focused].selectionEnd;
        if (shown[target] !== block) {
          start = serializeBlockText({ ...block, displayText: blockInputs[focused].value.slice(0, start) }).length;
          if (shown[target]) start = shownOffset(shown[target], followOffset(start, block.text, shown[target].text));
          end = start;
        }
      }
      currentTitle = doc.title;
      if (!replacing && !doc.readOnly && titleInput === document.activeElement) {
        currentTitle = withOuterSpaces(currentTitle, titleInput.value);
      }
      blocks = shown;
      if (replacing) showDraft();
      activeBlockIndex = -1;
      if (titleInput.value !== currentTitle) {
        const from = titleInput.selectionStart;
        const to = titleInput.selectionEnd;
        const old = titleInput.value;
        titleInput.value = currentTitle;
        if (titleInput === document.activeElement && typeof titleInput.setSelectionRange === 'function') {
          titleInput.setSelectionRange(followOffset(from, old, currentTitle), followOffset(to, old, currentTitle));
        }
      }
      const suggesting = !triggerPopover.hidden;
      const selected = suggested();
      closeSlash();
      closeTriggerUI(false, false);
      renderBlocks();
      focusBlockInput(target, start, end, { preventScroll: true });
      // Suggestions stay open while the cursor is still behind their prefix.
      if (suggesting && target >= 0) suggestAgain(target, selected);
      updateStatus();
    };

    const saveWhenHidden = () => {
      if (document.visibilityState === 'hidden' && savesItself() && isDirty()) void triggerSave();
    };
    document.addEventListener('visibilitychange', saveWhenHidden);

    titleInput.value = currentTitle;
    applyChrome();
    renderBlocks();
    container.replaceChildren(root);

    return {
      update(next) {
        const received = parsePayload(next);
        const parsed = withLatestSave(received, received.id !== doc.id);
        componentActions = (next && next.actions && typeof next.actions === 'object') ? next.actions : {};
        componentDestinations = (next && next.destinations && typeof next.destinations === 'object') ? next.destinations : {};
        const sameDoc = parsed.id === doc.id;
        const modeChanged = parsed.readOnly !== doc.readOnly;
        const sessionChanged = saving && activeSaveSession && parsed.saveSession !== activeSaveSession;

        if (!sameDoc || modeChanged || !parsed.saveSession) leaveText();
        else if (savesItself() && !parsed.autoSave && (saving || isDirty())) owesSave = true;
        if (saveError) autoSaveText = null;
        doc = parsed;
        if (sessionChanged && saving) {
          cancelInFlightSave();
        }
        applyChrome();

        showText(!sameDoc || modeChanged);
      },
      dispose() {
        leaveText();
        disposed = true;
        document.removeEventListener('visibilitychange', saveWhenHidden);
        cancelInFlightSave();
        closeTriggerUI(false, false);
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
