// <tsuri-search> drop-in custom element (TSURI-012). Requires TsuriBootstrap on globalThis.
(() => {
  'use strict';
  if (typeof customElements === 'undefined' || customElements.get('tsuri-search')) return;

  const STYLE_ID = 'tsuri-search-styles';
  const CSS = `
tsuri-search {
  --tsuri-ui-bg: #ffffff;
  --tsuri-ui-fg: #18181b;
  --tsuri-ui-muted: #71717a;
  --tsuri-ui-border: #e4e4e7;
  --tsuri-ui-card: #f8fafc;
  --tsuri-ui-hover: #f1f5f9;
  --tsuri-ui-accent: #2563eb;
  --tsuri-ui-accent-soft: rgba(37, 99, 235, 0.12);
  --tsuri-ui-mark-bg: #fef08a;
  --tsuri-ui-mark-fg: #18181b;
  --tsuri-ui-radius: 8px;
  --tsuri-ui-font: system-ui, -apple-system, sans-serif;
  display: block;
  color: var(--tsuri-ui-fg);
  font: 15px/1.55 var(--tsuri-ui-font);
}
@media (prefers-color-scheme: dark) {
  tsuri-search {
    --tsuri-ui-bg: #0f1117;
    --tsuri-ui-fg: #f4f4f5;
    --tsuri-ui-muted: #a1a1aa;
    --tsuri-ui-border: #27272a;
    --tsuri-ui-card: #181b24;
    --tsuri-ui-hover: #222634;
    --tsuri-ui-accent: #60a5fa;
    --tsuri-ui-accent-soft: rgba(96, 165, 250, 0.16);
    --tsuri-ui-mark-bg: #854d0e;
    --tsuri-ui-mark-fg: #fef9c3;
  }
}
tsuri-search *, tsuri-search *::before, tsuri-search *::after { box-sizing: border-box; }
.tsuri-ui-trigger {
  display: inline-flex; align-items: center; gap: .6rem; font: inherit; font-size: .9rem;
  padding: .45rem .75rem; border-radius: var(--tsuri-ui-radius); border: 1px solid var(--tsuri-ui-border);
  background: var(--tsuri-ui-card); color: var(--tsuri-ui-muted); cursor: pointer;
}
.tsuri-ui-trigger:hover { border-color: var(--tsuri-ui-accent); color: var(--tsuri-ui-fg); }
.tsuri-ui-kbd {
  font-size: .75rem; padding: .08rem .38rem; border-radius: 4px;
  border: 1px solid var(--tsuri-ui-border); background: var(--tsuri-ui-bg);
}
.tsuri-ui-dialog {
  width: min(44rem, calc(100vw - 2rem)); max-height: min(80vh, 42rem); margin: 8vh auto auto;
  padding: 1rem; border-radius: calc(var(--tsuri-ui-radius) + 4px);
  border: 1px solid var(--tsuri-ui-border); background: var(--tsuri-ui-bg); color: var(--tsuri-ui-fg);
  box-shadow: 0 20px 50px rgba(0, 0, 0, 0.3); overflow-y: auto;
}
.tsuri-ui-dialog::backdrop { background: rgba(0, 0, 0, 0.45); }
.tsuri-ui-form { display: flex; flex-wrap: wrap; gap: .5rem; align-items: center; }
.tsuri-ui-input {
  flex: 1 1 220px; font: inherit; font-size: 1rem; padding: .55rem .8rem;
  border-radius: var(--tsuri-ui-radius); border: 1px solid var(--tsuri-ui-border);
  background: var(--tsuri-ui-card); color: var(--tsuri-ui-fg); outline: none;
}
.tsuri-ui-input:focus { border-color: var(--tsuri-ui-accent); box-shadow: 0 0 0 2px var(--tsuri-ui-accent-soft); }
.tsuri-ui-select {
  font: inherit; font-size: .9rem; padding: .52rem .65rem; border-radius: var(--tsuri-ui-radius);
  border: 1px solid var(--tsuri-ui-border); background: var(--tsuri-ui-card); color: var(--tsuri-ui-fg);
}
.tsuri-ui-facets { display: flex; flex-wrap: wrap; gap: .38rem; margin-top: .65rem; }
.tsuri-ui-facets:empty { display: none; }
.tsuri-ui-chip {
  font: inherit; font-size: .78rem; padding: .18rem .55rem; border-radius: 999px;
  border: 1px solid var(--tsuri-ui-border); background: var(--tsuri-ui-card); color: var(--tsuri-ui-fg); cursor: pointer;
}
.tsuri-ui-chip:hover { background: var(--tsuri-ui-hover); }
.tsuri-ui-chip[aria-pressed="true"] {
  background: var(--tsuri-ui-accent-soft); border-color: var(--tsuri-ui-accent); color: var(--tsuri-ui-accent); font-weight: 600;
}
.tsuri-ui-status { color: var(--tsuri-ui-muted); font-size: .85rem; min-height: 1.4em; margin: .55rem 0; }
.tsuri-ui-results { list-style: none; padding: 0; margin: 0; display: flex; flex-direction: column; gap: .7rem; }
.tsuri-ui-results > li {
  padding: .75rem .9rem; border-radius: var(--tsuri-ui-radius);
  border: 1px solid var(--tsuri-ui-border); background: var(--tsuri-ui-card);
}
.tsuri-ui-results > li.tsuri-ui-active {
  border-color: var(--tsuri-ui-accent); box-shadow: 0 0 0 2px var(--tsuri-ui-accent-soft);
}
.tsuri-ui-results > li > a { font-weight: 600; color: var(--tsuri-ui-accent); text-decoration: none; }
.tsuri-ui-results > li > a:hover { text-decoration: underline; }
.tsuri-ui-results p { margin: .3rem 0 0; font-size: .92rem; }
.tsuri-ui-field {
  display: inline-block; font-size: .72rem; padding: .04rem .36rem; margin-right: .35rem;
  border-radius: 4px; border: 1px solid var(--tsuri-ui-border); color: var(--tsuri-ui-muted);
}
.tsuri-ui-subs {
  list-style: none; padding: .4rem 0 0 .75rem; margin: .45rem 0 0;
  border-left: 2px solid var(--tsuri-ui-border); font-size: .88rem; display: flex; flex-direction: column; gap: .3rem;
}
.tsuri-ui-subs a { color: var(--tsuri-ui-accent); text-decoration: none; font-weight: 500; }
.tsuri-ui-subs a:hover { text-decoration: underline; }
.tsuri-ui-subs p { font-size: .84rem; color: var(--tsuri-ui-muted); margin: .1rem 0 0; }
.tsuri-ui-more {
  margin-top: .85rem; width: 100%; padding: .55rem; font: inherit; font-weight: 600;
  border-radius: var(--tsuri-ui-radius); border: 1px solid var(--tsuri-ui-border);
  background: var(--tsuri-ui-card); color: var(--tsuri-ui-fg); cursor: pointer;
}
.tsuri-ui-more:hover { background: var(--tsuri-ui-hover); }
tsuri-search mark { background: var(--tsuri-ui-mark-bg); color: var(--tsuri-ui-mark-fg); border-radius: 3px; padding: 0 .12em; }
`;

  function ensureStyles() {
    if (typeof document === 'undefined' || document.getElementById(STYLE_ID)) return;
    const style = document.createElement('style');
    style.id = STYLE_ID;
    style.textContent = CSS;
    document.head.appendChild(style);
  }

  function safeLink(url, text) {
    const a = document.createElement('a');
    try {
      const target = new URL(url, location.href);
      if (target.protocol === 'http:' || target.protocol === 'https:') a.href = url;
    } catch (_) { /* Keep non-HTTP targets inert. */ }
    a.textContent = text || url;
    return a;
  }

  class TsuriSearchElement extends HTMLElement {
    constructor() {
      super();
      this._client = null;
      this._loading = null;
      this._profiles = [];
      this._seq = 0;
      this._timer = 0;
      this._current = null;
      this._shown = 0;
      this._activeIdx = -1;
      this._filters = {};
      this._onGlobalKey = this._handleGlobalKey.bind(this);
    }

    connectedCallback() {
      if (this._mounted) return;
      this._mounted = true;
      ensureStyles();

      const isModal = this.hasAttribute('modal');
      const shortcut = (this.getAttribute('shortcut') || '').toLowerCase();
      const placeholder = this.getAttribute('placeholder') || 'Search…';
      const inputId = this.getAttribute('input-id') || '';
      const resultsId = this.getAttribute('results-id') || '';

      const form = document.createElement('form');
      form.className = 'tsuri-ui-form';
      form.setAttribute('role', 'search');
      form.onsubmit = ev => ev.preventDefault();

      const input = document.createElement('input');
      input.className = 'tsuri-ui-input';
      input.type = 'search';
      input.autocomplete = 'off';
      input.placeholder = placeholder;
      input.setAttribute('aria-label', placeholder);
      input.disabled = !isModal;
      if (inputId) input.id = inputId;

      const select = document.createElement('select');
      select.className = 'tsuri-ui-select';
      select.setAttribute('aria-label', 'Language');
      select.hidden = true;

      form.append(input, select);

      const facets = document.createElement('div');
      facets.className = 'tsuri-ui-facets';

      const status = document.createElement('div');
      status.className = 'tsuri-ui-status';
      status.setAttribute('role', 'status');
      status.textContent = isModal ? '' : 'Loading the search client…';

      const list = document.createElement('ul');
      list.className = 'tsuri-ui-results';
      list.setAttribute('role', 'listbox');
      list.dataset.state = 'idle';
      if (resultsId) list.id = resultsId;

      const more = document.createElement('button');
      more.className = 'tsuri-ui-more';
      more.type = 'button';
      more.hidden = true;
      more.textContent = 'Load more';

      this._input = input;
      this._select = select;
      this._facets = facets;
      this._status = status;
      this._list = list;
      this._more = more;

      if (isModal) {
        const trigger = document.createElement('button');
        trigger.type = 'button';
        trigger.className = 'tsuri-ui-trigger';
        const lbl = document.createElement('span');
        lbl.textContent = placeholder;
        trigger.append(lbl);
        if (shortcut) {
          const kbd = document.createElement('kbd');
          kbd.className = 'tsuri-ui-kbd';
          const isMac = /Mac|iPhone|iPad/.test(globalThis.navigator?.platform || '');
          kbd.textContent = (isMac ? '⌘' : 'Ctrl+') + shortcut.toUpperCase();
          trigger.append(kbd);
        }
        const dialog = document.createElement('dialog');
        dialog.className = 'tsuri-ui-dialog';
        dialog.append(form, facets, status, list, more);
        dialog.addEventListener('click', ev => {
          if (ev.target === dialog) dialog.close();
        });
        trigger.addEventListener('mouseenter', () => this._ensureClient(), { once: true });
        trigger.addEventListener('focus', () => this._ensureClient(), { once: true });
        trigger.addEventListener('click', () => this.open());
        this._dialog = dialog;
        this._trigger = trigger;
        this.append(trigger, dialog);
      } else {
        this.append(form, facets, status, list, more);
      }

      input.addEventListener('input', () => {
        clearTimeout(this._timer);
        const delay = Number(this.getAttribute('debounce')) || 100;
        this._timer = setTimeout(() => this._run(), delay);
      });
      input.addEventListener('keydown', ev => this._handleInputKey(ev));
      select.addEventListener('change', () => this._run());
      more.addEventListener('click', () => {
        if (this._current && !more.disabled) this._showNext(this._seq);
      });

      if (shortcut && typeof window !== 'undefined') {
        window.addEventListener('keydown', this._onGlobalKey);
      }
      if (!isModal) {
        this._ensureClient();
      }
    }

    disconnectedCallback() {
      if (typeof window !== 'undefined') {
        window.removeEventListener('keydown', this._onGlobalKey);
      }
      clearTimeout(this._timer);
      if (this._client) {
        this._client.close();
        this._client = null;
      }
    }

    async open() {
      if (this._dialog && !this._dialog.open) {
        this._dialog.showModal();
      }
      await this._ensureClient();
      this._input.focus();
    }

    close() {
      if (this._dialog && this._dialog.open) {
        this._dialog.close();
      }
    }

    _handleGlobalKey(ev) {
      const shortcut = (this.getAttribute('shortcut') || '').toLowerCase();
      if (!shortcut) return;
      if ((ev.metaKey || ev.ctrlKey) && ev.key.toLowerCase() === shortcut) {
        ev.preventDefault();
        if (this._dialog) {
          if (this._dialog.open) this.close();
          else this.open();
        } else {
          this._input.focus();
          this._input.select();
        }
      }
    }

    _handleInputKey(ev) {
      const items = Array.from(this._list.querySelectorAll(':scope > li'));
      if (ev.key === 'ArrowDown') {
        if (!items.length) return;
        ev.preventDefault();
        this._setActive(Math.min(this._activeIdx + 1, items.length - 1), items);
      } else if (ev.key === 'ArrowUp') {
        if (!items.length) return;
        ev.preventDefault();
        this._setActive(Math.max(this._activeIdx - 1, 0), items);
      } else if (ev.key === 'Enter') {
        if (this._activeIdx >= 0 && this._activeIdx < items.length) {
          const link = items[this._activeIdx].querySelector(':scope > a');
          if (link && link.href) {
            ev.preventDefault();
            link.click();
          }
        }
      } else if (ev.key === 'Escape') {
        if (this._input.value) {
          ev.preventDefault();
          this._input.value = '';
          this._filters = {};
          this._run();
        } else if (this._dialog && this._dialog.open) {
          ev.preventDefault();
          this.close();
        }
      }
    }

    _setActive(idx, items) {
      items.forEach((el, i) => {
        el.classList.toggle('tsuri-ui-active', i === idx);
        el.setAttribute('aria-selected', i === idx ? 'true' : 'false');
      });
      this._activeIdx = idx;
      if (idx >= 0 && items[idx]) {
        if (!items[idx].id) items[idx].id = 'tsuri-hit-' + idx;
        this._input.setAttribute('aria-activedescendant', items[idx].id);
        items[idx].scrollIntoView({ block: 'nearest' });
      } else {
        this._input.removeAttribute('aria-activedescendant');
      }
    }

    _setState(state, message) {
      this._list.dataset.state = state;
      this._status.textContent = message || '';
    }

    async _ensureClient() {
      if (this._client) return this._client;
      if (this._loading) return this._loading;
      const headAttr = this.getAttribute('head') || '/search/head.json';
      const headURL = new URL(headAttr, location.href);
      const origin = this.getAttribute('origin') || location.origin;
      const prefix = this.getAttribute('prefix') || new URL('client/', headURL).pathname;
      const requestedProfile = this.getAttribute('profile') || '';

      this._loading = globalThis.TsuriBootstrap.load({
        head: headURL.href,
        trustedOrigin: origin,
        trustedPrefix: prefix,
        profile: requestedProfile && requestedProfile !== 'all' ? requestedProfile : undefined,
      }).then(async client => {
        this._client = client;
        const profiles = await client.profiles();
        this._profiles = profiles;
        this._select.replaceChildren();
        if (profiles.length > 1) {
          const allOpt = document.createElement('option');
          allOpt.value = 'all';
          allOpt.textContent = 'All (' + profiles.join(' + ') + ')';
          this._select.append(allOpt);
        }
        for (const p of profiles) {
          const o = document.createElement('option');
          o.value = o.textContent = p;
          this._select.append(o);
        }
        if (requestedProfile && (requestedProfile === 'all' || profiles.includes(requestedProfile))) {
          this._select.value = requestedProfile;
        } else if (profiles.length > 1) {
          this._select.value = 'all';
        } else if (profiles.length === 1) {
          this._select.value = profiles[0];
        }
        this._select.hidden = profiles.length < 2;
        this._input.disabled = false;
        this._status.textContent = '';
        if (this._input.value.trim()) this._run();
        if (this.hasAttribute('autofocus') && !this._dialog) this._input.focus();
        return client;
      }, err => {
        this._loading = null;
        this._setState('error', 'The search client did not load: ' + (err.code ? err.code + ': ' : '') + err.message);
        throw err;
      });
      return this._loading;
    }

    _renderFacets(facets) {
      if (!this.hasAttribute('facets')) return;
      this._facets.replaceChildren();
      if (!facets) return;
      for (const [field, counts] of Object.entries(facets)) {
        const entries = Object.entries(counts).filter(([, c]) => c > 0).sort((a, b) => b[1] - a[1]);
        for (const [val, cnt] of entries.slice(0, 10)) {
          const active = this._filters[field] === val;
          const btn = document.createElement('button');
          btn.type = 'button';
          btn.className = 'tsuri-ui-chip';
          btn.setAttribute('aria-pressed', active ? 'true' : 'false');
          btn.textContent = val + ' (' + cnt + ')';
          btn.onclick = () => {
            if (active) delete this._filters[field];
            else this._filters[field] = val;
            this._run();
          };
          this._facets.append(btn);
        }
      }
    }

    async _showNext(mine) {
      const response = this._current;
      const start = this._shown;
      const pageSize = Math.max(1, Number(this.getAttribute('page-size')) || 8);
      this._more.disabled = true;
      try {
        const slice = response.results.slice(start, start + pageSize);
        const datas = await Promise.all(slice.map(x => x.data()));
        if (mine !== this._seq || response !== this._current) return;

        const items = slice.map((_, idx) => {
          const d = datas[idx];
          const li = document.createElement('li');
          li.setAttribute('role', 'option');
          li.setAttribute('aria-selected', 'false');
          li.append(safeLink(d.url, d.title || d.url));

          const makeExcerpt = (text, highlights) => {
            const p = document.createElement('p');
            p.innerHTML = this._client.highlightHTML(text, highlights);
            return p;
          };

          if (d.fields && d.fields.length) {
            for (const f of d.fields) {
              const p = makeExcerpt(f.excerpt, f.highlights);
              const badge = document.createElement('span');
              badge.className = 'tsuri-ui-field';
              badge.textContent = f.field;
              p.prepend(badge);
              li.append(p);
            }
          } else if (d.excerpt) {
            li.append(makeExcerpt(d.excerpt, d.highlights));
          }

          if (d.subResults && d.subResults.length) {
            const ul = document.createElement('ul');
            ul.className = 'tsuri-ui-subs';
            for (const s of d.subResults.slice(0, 3)) {
              const sub = document.createElement('li');
              sub.append(safeLink(s.url, s.title || s.url), makeExcerpt(s.excerpt, s.highlights));
              ul.append(sub);
            }
            li.append(ul);
          }
          return li;
        });

        this._list.append(...items);
        this._shown += items.length;
        this._more.hidden = this._shown >= response.results.length;
        const n = response.total;
        this._setState('done', n === 0 ? 'No results.' : n + (n === 1 ? ' result' : ' results') + (this._shown < n ? ', showing ' + this._shown : '') + '.');
      } catch (err) {
        if (mine !== this._seq || response !== this._current) return;
        this._more.hidden = this._shown >= response.results.length;
        this._setState('error', 'Result data failed: ' + (err.code ? err.code + ': ' : '') + err.message);
      } finally {
        if (mine === this._seq) this._more.disabled = false;
      }
    }

    async _run() {
      const mine = ++this._seq;
      const text = this._input.value.trim();
      const filterEntries = Object.entries(this._filters);
      this._current = null;
      this._shown = 0;
      this._activeIdx = -1;
      this._input.removeAttribute('aria-activedescendant');
      this._more.hidden = true;
      this._list.replaceChildren();

      if (!this._client) {
        try { await this._ensureClient(); } catch (_) { return; }
        if (mine !== this._seq) return;
      }
      if (!text && !filterEntries.length) {
        this._facets.replaceChildren();
        return this._setState('idle', '');
      }

      this._setState('loading', 'Searching…');
      const maxResults = Math.min(1000, Math.max(20, Number(this.getAttribute('max-results')) || 50));
      const opts = {
        prefix: this.getAttribute('prefix-mode') || 'auto',
        facets: this.hasAttribute('facets'),
        page: { limit: maxResults },
      };
      const selVal = this._select.value;
      if (selVal === 'all' && this._profiles.length > 1) opts.profiles = this._profiles;
      else if (selVal) opts.profile = selVal;
      if (filterEntries.length) {
        opts.filters = filterEntries.map(([field, val]) => ({ field, any: [val] }));
      }

      try {
        const r = await this._client.search(text, opts);
        if (mine !== this._seq) return;
        this._current = r;
        this._renderFacets(r.facets);
        await this._showNext(mine);
      } catch (err) {
        if (mine !== this._seq) return;
        this._list.replaceChildren();
        this._setState('error', 'Search failed: ' + (err.code ? err.code + ': ' : '') + err.message);
      }
    }
  }

  customElements.define('tsuri-search', TsuriSearchElement);
})();
