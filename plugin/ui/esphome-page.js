// @ts-nocheck -- plain browser JS served as-is by the core
// esphome-page: the ESPHome devices of this system (state, key, remove) and,
// inside the "Gerät hinzufügen" dialog, the search for devices on the network
// (esphome-add-page). The plugin validates everything again. DOM is built
// with createElement/textContent only.
const PLUGIN_ID = 'esphome';
const REFRESH_MS = 5000;

// --- texts ---------------------------------------------------------------------
// Inside the sandbox frame of market plugins the page has an opaque origin: it
// cannot fetch /api and cannot submit forms. Texts therefore come from
// window.smarthome.t (the bridge knows the plugin's translations); only
// outside the sandbox the config-schema endpoint is the fallback.

let texts = {};

async function loadTexts() {
  if (window.origin === 'null') return; // sandboxed: no fetch of /api possible
  try {
    const res = await fetch(`/api/v1/admin/plugins/${PLUGIN_ID}/config-schema`, { credentials: 'same-origin' });
    if (!res.ok) return;
    const tr = (await res.json()).translations || {};
    const lang = (document.documentElement.lang || 'de').slice(0, 2);
    texts = { ...(tr.de || {}), ...(tr[lang] || {}) };
  } catch {
    texts = {};
  }
}

/** The text for key, or undefined if neither the bridge nor the fallback knows it. */
function lookup(key) {
  const t = window.smarthome && window.smarthome.t;
  if (typeof t === 'function') {
    const v = t(key);
    if (typeof v === 'string' && v !== '' && v !== key) return v;
  }
  return texts[key];
}

function tr(key, params) {
  let msg = lookup(key);
  if (msg === undefined) msg = key;
  if (params) msg = msg.replace(/\{(\w+)\}/g, (whole, name) => (name in params ? String(params[name]) : whole));
  return msg;
}

const call = (action, payload) => window.smarthome.pluginAction(PLUGIN_ID, action, payload || {});

/** The plugin's own error code ("plugin_duplicate" -> "duplicate"). */
function errorCode(e) {
  const code = e && e.code ? String(e.code) : '';
  return code.startsWith('plugin_') ? code.slice('plugin_'.length) : code;
}

function errorText(e) {
  const code = errorCode(e);
  const known = code ? lookup(`esphome.err.${code}`) : undefined;
  if (known !== undefined) return known;
  return e && e.message ? e.message : String(e);
}

// --- DOM -----------------------------------------------------------------------

function el(tag, props = {}, ...children) {
  const node = document.createElement(tag);
  Object.assign(node, props);
  node.append(...children);
  return node;
}

function button(label, onClick, className = '') {
  const b = el('button', { type: 'button', textContent: label, className });
  b.addEventListener('click', onClick);
  return b;
}

const style = `
  :host { display: block; padding: 1rem; font-family: inherit; }
  h2 { margin: 0 0 .75rem; font-size: 1.25rem; }
  h3 { margin: 1rem 0 .5rem; font-size: 1rem; }

  section { border: 1px solid var(--color-border, #8884); border-radius: .5rem; padding: .75rem; margin-block: .75rem; }
  .row { display: flex; flex-wrap: wrap; gap: .5rem; align-items: center; }
  .meta { color: var(--color-text-muted, #888); font-size: .85rem; }
  .error { color: var(--color-problem, #c00); }
  .ok { color: var(--color-accent, #080); }
  .notice { border: 1px solid var(--color-warn, #b80); border-radius: .5rem; padding: .6rem .75rem; background: color-mix(in srgb, var(--color-warn, #b80) 15%, transparent); }
  .table-wrap { overflow-x: auto; }
  table { border-collapse: collapse; width: 100%; }
  th, td { text-align: left; padding: .35rem .6rem; border-bottom: 1px solid var(--color-border, #8883); white-space: nowrap; }
  td.actions { display: flex; gap: .5rem; align-items: center; }
  details { margin-block: .75rem; }
  summary { cursor: pointer; font-weight: 600; margin-bottom: .5rem; }
  label.field { display: grid; gap: .35rem; margin-block: .6rem; max-width: 28rem; }
  .badge { border: 1px solid var(--color-border, #8886); border-radius: 1rem; padding: 0 .5rem; font-size: .8rem; }
  /* Same look as the app's controls: the theme tokens reach into the shadow DOM. */
  input, select {
    font: inherit; padding: var(--space-2, .5rem) var(--space-3, .75rem); min-height: var(--control-height, 2.5rem); box-sizing: border-box;
    border-radius: var(--radius-m, .625rem); border: 1px solid var(--color-border, #8884);
    background: var(--color-surface-raised, #fff); color: var(--color-text, inherit); max-width: 100%;
  }
  input[aria-invalid="true"] { border-color: var(--color-problem, #c00); }
  input:focus-visible, select:focus-visible { outline: 2px solid var(--color-accent, #0c625c); outline-offset: 1px; }
  button {
    font: inherit; font-weight: 600; cursor: pointer; padding: var(--space-1, .25rem) var(--space-3, .75rem); min-height: 2rem;
    border-radius: var(--radius-m, .625rem); border: 1px solid var(--color-border, #8884);
    background: var(--color-surface-raised, #fff); color: var(--color-text, inherit);
  }
  button:hover:not(:disabled) { border-color: color-mix(in srgb, var(--color-text, #000) 30%, var(--color-border, #8884)); }
  button:focus-visible { outline: 2px solid var(--color-accent, #0c625c); outline-offset: 2px; }
  button:disabled { opacity: .55; cursor: default; }
  button.primary, button.danger { min-height: var(--control-height, 2.5rem); padding-inline: var(--space-4, 1rem); border-color: transparent; }
  button.primary { background: var(--color-accent, #0c625c); color: var(--color-accent-text, #fff); }
  button.danger { background: var(--color-problem, #c0392b); color: #fff; }
`;


/** Devices sorted by name (case-insensitive, natural numbers), then host. */
function sortedByName(list, nameOf) {
  const collator = new Intl.Collator(undefined, { sensitivity: 'base', numeric: true });
  return [...list].sort((a, b) => collator.compare(nameOf(a), nameOf(b)) || collator.compare(a.host, b.host));
}

function messageNodes(message) {
  if (!message) return [];
  return [el('p', { className: message.kind, role: message.kind === 'error' ? 'alert' : 'status', textContent: message.text })];
}

const keyField = (value, onInput, onEnter, placeholder) => {
  const input = el('input', { type: 'password', value, autocomplete: 'off', spellcheck: false, placeholder });
  input.addEventListener('input', () => onInput(input.value));
  input.addEventListener('keydown', (ev) => { if (ev.key === 'Enter') { ev.preventDefault(); onEnter(); } });
  return input;
};

class EsphomePage extends HTMLElement {
  data = null; // {devices}
  message = null; // {kind: 'error' | 'ok', text}
  confirmId = null; // device waiting for the removal confirmation
  keyId = null; // device whose key is being changed
  keyValue = '';
  busy = false;

  async connectedCallback() {
    this.attachShadow({ mode: 'open' });
    await loadTexts();
    await this.refresh();
    this.timer = setInterval(() => { if (this.keyId === null) this.refresh(true); }, REFRESH_MS);
  }

  disconnectedCallback() {
    clearInterval(this.timer);
  }

  async refresh(quiet = false) {
    try {
      this.data = await call('list');
      if (!quiet) this.message = this.message && this.message.kind === 'ok' ? this.message : null;
    } catch (e) {
      if (!quiet) this.message = { kind: 'error', text: `${tr('esphome.ui.error')}: ${errorText(e)}` };
    }
    this.render();
  }

  render() {
    const parts = [el('style', { textContent: style }), ...messageNodes(this.message)];
    if (this.data) parts.push(this.table(sortedByName(this.data.devices, (d) => d.name)));
    parts.push(el('p', {}, button(tr('esphome.ui.refresh'), () => this.refresh())));
    this.shadowRoot.replaceChildren(...parts);
  }

  statusText(d) {
    if (d.status === 'online') return tr('esphome.ui.status.online');
    if (d.status === 'connecting') return tr('esphome.ui.status.connecting');
    const why = d.error ? lookup(`esphome.err.${d.error}`) : undefined;
    return `${tr('esphome.ui.status.offline')}${why ? `: ${why}` : ''}`;
  }

  table(list) {
    if (list.length === 0) return el('p', { className: 'meta', textContent: tr('esphome.ui.empty') });
    const th = (k) => el('th', { textContent: tr(k) });
    const rows = list.map((d) => el('tr', {}, el('td', { textContent: d.name }), el('td', { textContent: d.host }),
      el('td', { textContent: [d.model, d.version].filter(Boolean).join(' · ') }),
      el('td', { textContent: d.encrypted ? tr('esphome.ui.encrypted_yes') : tr('esphome.ui.encrypted_no') }),
      el('td', { className: d.status === 'online' ? 'ok' : d.status === 'offline' ? 'error' : 'meta', textContent: this.statusText(d) }),
      el('td', { textContent: String(d.entities) }),
      el('td', { className: 'actions' }, ...this.actionsOf(d))));
    return el('div', { className: 'table-wrap' }, el('table', {},
      el('thead', {}, el('tr', {}, th('esphome.ui.col.name'), th('esphome.ui.col.host'), th('esphome.ui.col.model'),
        th('esphome.ui.col.encryption'), th('esphome.ui.col.status'), th('esphome.ui.col.entities'), el('th'))),
      el('tbody', {}, ...rows)));
  }

  actionsOf(d) {
    if (this.confirmId === d.id) {
      return [el('span', { textContent: tr('esphome.ui.remove_confirm', { name: d.name }) }),
        button(tr('esphome.ui.remove_yes'), () => this.remove(d), 'danger'),
        button(tr('esphome.ui.remove_no'), () => { this.confirmId = null; this.render(); })];
    }
    if (this.keyId === d.id) {
      return [keyField(this.keyValue, (v) => { this.keyValue = v; }, () => this.setKey(d), tr('esphome.ui.key_placeholder')),
        button(tr('esphome.ui.key_save'), () => this.setKey(d), 'primary'),
        button(tr('esphome.ui.remove_no'), () => { this.keyId = null; this.render(); })];
    }
    return [button(tr('esphome.ui.change_key'), () => { this.keyId = d.id; this.keyValue = ''; this.render(); }),
      button(tr('esphome.ui.remove'), () => { this.confirmId = d.id; this.render(); })];
  }

  async setKey(d) {
    if (this.busy) return;
    this.busy = true;
    this.message = null;
    try {
      await call('set_key', { id: d.id, key: this.keyValue });
      this.message = { kind: 'ok', text: tr('esphome.ui.key_saved', { name: d.name }) };
      this.keyId = null;
      this.keyValue = '';
    } catch (e) {
      this.message = { kind: 'error', text: errorText(e) };
    }
    this.busy = false;
    await this.refresh(true);
  }

  async remove(d) {
    this.confirmId = null;
    this.message = null;
    try {
      await call('remove', { id: d.id });
      this.message = { kind: 'ok', text: tr('esphome.ui.removed', { name: d.name }) };
    } catch (e) {
      this.message = { kind: 'error', text: errorText(e) };
    }
    await this.refresh(true);
  }
}

if (!customElements.get('esphome-page')) customElements.define('esphome-page', EsphomePage);

/**
 * The "Gerät hinzufügen" dialog: devices found on the network with one
 * button each; only encrypted devices ask for their key. The manual entry is
 * optional. No <form>: the sandbox frame does not allow submitting.
 */
class EsphomeAddPage extends HTMLElement {
  found = null; // null: searching
  searchError = null;
  keys = {}; // host:port -> key typed for a found device
  needKey = {}; // host:port -> true after the device asked for a key
  rowMessage = {}; // host:port -> {kind, text}
  message = null;
  manual = { host: '', port: '', key: '', password: '' };
  detailsOpen = false;
  busy = false;

  async connectedCallback() {
    this.attachShadow({ mode: 'open' });
    await loadTexts();
    this.render();
    await this.search();
  }

  async search() {
    this.found = null;
    this.searchError = null;
    this.render();
    try {
      this.found = (await call('discover')).devices;
    } catch (e) {
      this.found = [];
      this.searchError = errorText(e);
    }
    this.render();
  }

  idOf(f) { return `${f.host}:${f.port}`; }

  render() {
    const parts = [el('style', { textContent: style }), ...messageNodes(this.message),
      el('p', { className: 'meta', textContent: tr('esphome.add.intro') })];
    if (this.found === null) parts.push(el('p', { className: 'meta', textContent: tr('esphome.add.searching') }));
    else {
      if (this.searchError) parts.push(el('p', { className: 'error', role: 'alert', textContent: this.searchError }));
      const todo = sortedByName(this.found.filter((f) => !f.added), (f) => f.friendly_name || f.name);
      if (todo.length === 0 && !this.searchError) parts.push(el('p', { className: 'meta', textContent: tr('esphome.add.none') }));
      for (const f of todo) parts.push(this.row(f));
    }
    parts.push(el('p', {}, button(tr('esphome.add.search_again'), () => this.search())));
    parts.push(this.manualSection());
    this.shadowRoot.replaceChildren(...parts);
  }

  row(f) {
    const id = this.idOf(f);
    const needsKey = f.encrypted || this.needKey[id];
    const kids = [el('strong', { textContent: f.friendly_name || f.name }),
      el('span', { className: 'meta', textContent: [f.host, f.board, f.version].filter(Boolean).join(' · ') })];
    if (f.encrypted) kids.push(el('span', { className: 'badge', textContent: tr('esphome.add.encrypted') }));
    const actions = [];
    if (needsKey) {
      actions.push(keyField(this.keys[id] || '', (v) => { this.keys[id] = v; }, () => this.addFound(f), tr('esphome.add.key_placeholder')));
    }
    const add = button(tr('esphome.add.submit'), () => this.addFound(f), 'primary');
    add.disabled = this.busy;
    actions.push(add);
    const msg = this.rowMessage[id];
    return el('section', {}, el('div', { className: 'row' }, ...kids), el('div', { className: 'row' }, ...actions),
      ...(msg ? [el('p', { className: msg.kind, role: msg.kind === 'error' ? 'alert' : 'status', textContent: msg.text })] : []));
  }

  async addFound(f) {
    if (this.busy) return;
    const id = this.idOf(f);
    this.busy = true;
    this.rowMessage[id] = { kind: 'meta', text: tr('esphome.add.busy') };
    this.render();
    try {
      const r = await call('add', { host: f.host, port: f.port, key: (this.keys[id] || '').trim() });
      this.keys[id] = '';
      this.message = { kind: 'ok', text: tr('esphome.add.success', { name: r.name }) };
      delete this.rowMessage[id];
      this.busy = false;
      await this.search();
      return;
    } catch (e) {
      const code = errorCode(e);
      if (code === 'needs_key' || code === 'invalid_key') this.needKey[id] = true;
      this.rowMessage[id] = { kind: 'error', text: errorText(e) };
    }
    this.busy = false;
    this.render();
  }

  manualSection() {
    const field = (name, labelKey, props = {}) => {
      const input = el('input', { type: props.type || 'text', value: this.manual[name], autocomplete: 'off', spellcheck: false, ...props });
      input.addEventListener('input', () => { this.manual[name] = input.value; });
      input.addEventListener('keydown', (ev) => { if (ev.key === 'Enter') { ev.preventDefault(); this.addManual(); } });
      return el('label', { className: 'field' }, el('span', { className: 'meta', textContent: tr(labelKey) }), input);
    };
    const details = el('details', { open: this.detailsOpen },
      el('summary', { textContent: tr('esphome.add.more') }),
      field('host', 'esphome.add.host', { placeholder: 'esp32.local' }),
      field('port', 'esphome.add.port', { placeholder: '6053', inputMode: 'numeric' }),
      field('key', 'esphome.add.key', { type: 'password' }),
      field('password', 'esphome.add.password', { type: 'password' }),
      el('div', { className: 'row' }, button(tr('esphome.add.submit'), () => this.addManual(), 'primary')));
    details.addEventListener('toggle', () => { this.detailsOpen = details.open; });
    return details;
  }

  async addManual() {
    if (this.busy) return;
    const m = this.manual;
    const host = m.host.trim();
    const port = m.port.trim();
    if (host === '' || (port !== '' && (!/^\d+$/.test(port) || Number(port) < 1 || Number(port) > 65535))) {
      this.message = { kind: 'error', text: tr(host === '' ? 'esphome.val.host' : 'esphome.val.port') };
      this.detailsOpen = true;
      this.render();
      return;
    }
    this.busy = true;
    this.message = null;
    try {
      const r = await call('add', { host, port: port === '' ? 0 : Number(port), key: m.key.trim(), password: m.password });
      this.message = { kind: 'ok', text: tr('esphome.add.success', { name: r.name }) };
      this.manual = { host: '', port: '', key: '', password: '' };
    } catch (e) {
      this.message = { kind: 'error', text: errorText(e) };
      this.detailsOpen = true;
    }
    this.busy = false;
    this.render();
  }
}

if (!customElements.get('esphome-add-page')) customElements.define('esphome-add-page', EsphomeAddPage);
