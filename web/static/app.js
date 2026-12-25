(() => {
  const $ = (s, r = document) => r.querySelector(s), $$ = (s, r = document) => [...r.querySelectorAll(s)];
  $$('[data-toggle]').forEach(b => b.onclick = () => document.getElementById(b.dataset.toggle).classList.toggle('open'));
  $$('[data-submit]').forEach(s => s.onchange = () => s.form.submit());
  $$('[data-print]').forEach(b => b.onclick = () => print());
  document.addEventListener('submit', e => { const b = e.submitter; if (b && b.dataset.confirm && !confirm(b.dataset.confirm)) e.preventDefault(); });
  const links = $$('aside nav a').filter(a => location.pathname === a.pathname || (!['/app', '/admin'].includes(a.pathname) && location.pathname.startsWith(a.pathname + '/')));
  if (links.length) links.at(-1).classList.add('on');
  if (document.body.classList.contains('app')) {
    const es = new EventSource('/app/live'); window.live = es;
    addEventListener('pagehide', () => es.close()); addEventListener('pageshow', e => { if (e.persisted) location.reload(); });
    es.addEventListener('notification', e => {
      const d = JSON.parse(e.data), u = $('#unread'); u.hidden = false; u.textContent = +(u.textContent || 0) + 1;
      const t = document.createElement('a'); t.className = 'toast'; t.textContent = d.title; t.href = d.href || '/app/notifications'; document.body.append(t); setTimeout(() => t.remove(), 6000);
    });
  }
})();
(() => {
  const $ = (s, r = document) => r.querySelector(s), $$ = (s, r = document) => [...r.querySelectorAll(s)];
  document.documentElement.classList.add('js');
  const post = (url, data) => fetch(url, { method: 'POST', headers: { Accept: 'application/json' }, body: data instanceof FormData ? new URLSearchParams([...data]) : new URLSearchParams(data) });
  const el = (tag, cls, text) => { const e = document.createElement(tag); if (cls) e.className = cls; if (text !== undefined) e.textContent = text; return e; };
  const toast = (text, bad) => { $$('.toast.note').forEach(t => t.remove()); const t = el('div', 'toast note' + (bad ? ' bad' : ''), text); t.setAttribute('role', 'status'); document.body.append(t); setTimeout(() => t.remove(), bad ? 8000 : 2500); };
  $$('[data-copy]').forEach(b => b.onclick = async () => { try { await navigator.clipboard.writeText(b.dataset.copy); b.textContent = 'Copied'; } catch { b.textContent = 'Select and copy'; } });
  $$('[data-select]').forEach(i => i.onfocus = () => i.select());
  $$('[data-enter]').forEach(t => t.onkeydown = e => { if (e.key === 'Enter' && !e.shiftKey && !e.isComposing && t.value.trim()) { e.preventDefault(); t.form.requestSubmit(); } });
  $$('.newtext').forEach(f => { const show = () => { const w = f.elements.from.value; $$('[data-way]', f).forEach(d => d.hidden = d.dataset.way !== w); }; $$('[name=from]', f).forEach(r => r.onchange = show); show(); });

  // ---- working page ----
  const bench = $('#bench'), states = { approved: ['Approved', 't-active'], edited: ['Written', 's-edited'], draft: ['Draft', 't-pending'], empty: ['Empty', ''] };
  const size = t => { t.style.height = 'auto'; t.style.height = t.scrollHeight + 2 + 'px'; };
  if (bench) {
    const areas = $$('textarea', bench), rowOf = n => n.closest('.pas'), me = bench.dataset.me;
    areas.forEach(t => { t._saved = t.value; });
    const grow = () => areas.forEach(size); grow(); addEventListener('resize', grow); document.fonts?.ready.then(grow);
    const paint = (row, d) => {
      const f = $('form.w', row); if (f) f.elements.rev.value = d.rev;
      $$('.ok [name=rev]', row).forEach(i => i.value = d.rev);
      const [name, cls] = states[d.state], tag = el('span', 'tag ' + cls, name); $('.stt', row).replaceChildren(tag);
      row.classList.toggle('is-approved', d.state === 'approved');
      let ok = $('.ok', row); if (d.state === 'approved' || d.state === 'empty') ok && (ok.hidden = true); else if (ok) ok.hidden = false; else if (f) { ok = el('form', 'ok'); ok.method = 'post'; ok.action = f.action + '/approve'; const i = el('input'); i.type = 'hidden'; i.name = 'rev'; i.value = d.rev; const b = el('button', 'tick'); b.title = 'Approve'; b.setAttribute('aria-label', 'Approve this passage'); b.innerHTML = '<svg class="i" viewBox="0 0 24 24" aria-hidden="true"><path d="M4 12l5 5L20 6"/></svg>'; ok.append(i, b); $('.stt', row).after(ok); }
      if (d.finds) { $$('.find', row).forEach(p => p.remove()); d.finds.forEach(x => $('.dst', row).append(el('p', 'find ' + x.level, x.text))); }
      if (d.progress) { for (const k of ['approved', 'edited', 'draft', 'empty']) { const n = $(`#progress [data-n=${k}]`); if (n) n.textContent = d.progress[k]; } const bar = $$('#progress .prog i'); ['approved', 'edited', 'draft', 'empty'].forEach((k, i) => bar[i].style.flexGrow = d.progress[k]); }
    };
    const clash = (row, d) => {
      $('.clash', row)?.remove(); const t = $('textarea', row), box = el('div', 'clash');
      box.append(el('p', '', (d.who || 'Somebody') + ' saved another text here while you were writing:'), Object.assign(el('p', 'pre theirs', d.body || '(empty)'), { dir: t.dir }));
      const a = el('button', 'btn small', 'Keep mine'), b = el('button', 'btn small ghost', 'Take theirs'), r = el('div', 'row'); a.type = b.type = 'button'; r.append(a, b); box.append(r); $('.dst', row).append(box);
      a.onclick = () => { $('form.w', row).elements.rev.value = d.rev; box.remove(); t._saved = null; save(t); };
      b.onclick = () => { t.value = t._saved = d.body; size(t); box.remove(); paint(row, d); };
    };
    const save = async t => {
      if (t.value === t._saved || t._busy) return true;
      const row = rowOf(t), sent = t.value; t._busy = true; row.classList.add('saving');
      try {
        const r = await post(t.form.action, { rev: t.form.elements.rev.value, seen: t.form.elements.seen.value, body: sent });
        if (r.status === 409) { clash(row, await r.json()); return false; }
        if (!r.ok || !r.headers.get('content-type')?.includes('json')) throw new Error();
        const d = await r.json(); t._saved = sent; paint(row, d); refresh(row); return true;
      } catch { toast('This passage could not be saved. Your text is still here. Try again.', true); return false; } finally { t._busy = false; row.classList.remove('saving'); if (t.value !== sent && document.activeElement !== t) save(t); }
    };
    addEventListener('beforeunload', e => { if (areas.some(t => t.value !== t._saved)) e.preventDefault(); });
    const approve = async row => {
      const t = $('textarea', row); if (t && !await save(t)) return;
      const r = await post(`/app/cells/${row.dataset.cell}/approve`, { rev: $('form.w', row).elements.rev.value });
      if (r.redirected || !r.headers.get('content-type')?.includes('json')) { const why = (await r.text()).match(/class="flash bad"[^>]*>([^<]*)</)?.[1]; const d = el('textarea'); d.innerHTML = why || 'This passage cannot be approved yet.'; toast(d.value, true); return; }
      paint(row, await r.json()); refresh(row);
    };
    const refresh = async row => { const p = $('.panel', row); if (p) await panel(row, true); };
    const panel = async (row, stay) => {
      const old = $('.drawer', row); if (old && !stay) { old.remove(); return; }
      const r = await fetch(`/app/cells/${row.dataset.cell}?part=1`); if (!r.ok) return;
      const box = old || el('div', 'drawer'); box.innerHTML = await r.text(); if (!old) row.append(box); wire(box, row);
    };
    const wire = (box, row) => {
      const t = $('textarea', row);
      $$('[data-act]', box).forEach(f => f.onsubmit = async e => {
        e.preventDefault(); const restore = f.action.endsWith('/restore'), r = await post(f.action, new FormData(f));
        if (!r.headers.get('content-type')?.includes('json')) return toast('That did not work. Reload the page and try again.', true);
        const d = await r.json(); if (restore) return location.reload(); paint(row, d); await panel(row, true);
      });
      $$('[data-use]', box).forEach(f => f.onsubmit = e => { e.preventDefault(); t.value = f.elements.body.value; size(t); save(t); });
      $$('[data-suggest]', box).forEach(f => f.onsubmit = async e => {
        e.preventDefault(); const out = $('.proposal', box); out.hidden = false; out.replaceChildren(el('p', 'working', 'The model is writing.'));
        $$('button', f).forEach(b => b.disabled = true);
        try {
          const r = await post(f.action, { how: e.submitter?.value || 'own', wish: f.elements.wish.value, body: t.value }), d = await r.json();
          if (d.error) { out.replaceChildren(el('p', 'find stop', d.error)); return; }
          const p = Object.assign(el('p', 'pre', d.text), { dir: t.dir, lang: t.lang }), a = el('button', 'btn small', 'Use it'), b = el('button', 'btn small ghost', 'Leave it'), rr = el('div', 'row'); a.type = b.type = 'button'; rr.append(a, b); out.replaceChildren(p, rr);
          a.onclick = () => { t.value = d.text; size(t); out.hidden = true; save(t); }; b.onclick = () => out.hidden = true;
        } catch { out.replaceChildren(el('p', 'find stop', 'No answer arrived.')); } finally { $$('button', f).forEach(b => b.disabled = false); }
      });
    };
    areas.forEach(t => { t.oninput = () => size(t); t.onblur = () => save(t); t.form.onsubmit = e => { e.preventDefault(); save(t); }; });
    bench.addEventListener('submit', e => { if (e.target.matches('.ok')) { e.preventDefault(); approve(rowOf(e.target)); } });
    bench.addEventListener('click', e => { const a = e.target.closest('.no, .talkn'); if (a && !e.metaKey && !e.ctrlKey) { e.preventDefault(); panel(rowOf(a)); } });
    bench.addEventListener('keydown', e => {
      const row = e.target.closest('.pas'); if (!row || !e.altKey) return; const rows = $$('.pas', bench), i = rows.indexOf(row);
      if (e.key === 'ArrowDown' || e.key === 'ArrowUp') { e.preventDefault(); $('textarea', rows[i + (e.key === 'ArrowDown' ? 1 : -1)] || row)?.focus(); }
      else if (e.key === 'Enter') { e.preventDefault(); approve(row).then(() => $('textarea', rows[i + 1] || row)?.focus()); }
      else if (e.code === 'KeyD') { e.preventDefault(); panel(row); }
    });
    window.live?.addEventListener('cell', e => {
      const d = JSON.parse(e.data); if (String(d.sheet) !== bench.dataset.sheet || String(d.by) === me) return;
      const row = $(`.pas[data-cell="${d.id}"]`, bench); if (!row) return; const f = $('form.w', row);
      if (f && +f.elements.rev.value >= d.rev) return;
      if ($('.newer', row)) return; const b = el('button', 'btn small ghost newer', (d.who || 'The model') + ' changed this. Show it'); b.type = 'button'; b.onclick = () => { location.hash = row.id; location.reload(); }; $('.side', row).append(b);
    });
    window.live?.addEventListener('sheet', e => { if (String(JSON.parse(e.data).id) === bench.dataset.sheet && !areas.some(t => t.value !== t._saved || t === document.activeElement)) location.reload(); });
    const at = new URLSearchParams(location.search).get('at'); if (at && !location.hash) $('#p' + CSS.escape(at))?.scrollIntoView({ block: 'center' });
  }
  $$('.plainform textarea').forEach(size);

  // ---- reading ----
  const pages = $('.reader #pages');
  if (pages) {
    const b = document.body, rows = $$('.rl', pages); let store = {}; try { store = JSON.parse(localStorage.getItem('read') || '{}'); } catch { }
    const keep = () => { try { localStorage.setItem('read', JSON.stringify(store)); } catch { } };
    const set = n => { store.size = Math.min(6, Math.max(1, n)); b.dataset.size = store.size; keep(); }; set(store.size || 2);
    $$('[data-size-by]').forEach(x => x.onclick = () => set(store.size + +x.dataset.sizeBy));
    const cover = $('[data-cover]'), cov = on => { b.classList.toggle('covered', on); cover.setAttribute('aria-pressed', on); cover.textContent = on ? 'Uncover all' : 'Cover the second column'; $$('.seen', pages).forEach(r => r.classList.remove('seen')); };
    cover.onclick = () => cov(!b.classList.contains('covered'));
    pages.addEventListener('click', e => { const r = e.target.closest('.r'); if (r && b.classList.contains('covered')) r.parentNode.classList.toggle('seen'); });
    let at = Math.max(0, rows.findIndex(r => '#' + r.id === location.hash)); const go = n => { rows[at]?.classList.remove('here'); at = Math.min(rows.length - 1, Math.max(0, n)); const r = rows[at]; r.classList.add('here'); r.focus({ preventScroll: true }); r.scrollIntoView({ block: 'center', behavior: matchMedia('(prefers-reduced-motion:reduce)').matches ? 'auto' : 'smooth' }); };
    const dlg = $('#marker'), form = $('#markform'); let cur;
    const mark = r => { cur = r; const c = [...r.classList].find(x => x.startsWith('m-'))?.slice(2); form.elements.colour.value = c || 'amber'; form.elements.note.value = $('.mnote', r)?.textContent || ''; $('#askhere').href = $('#askhere').href.split('?')[0] + '?passage=' + r.id.slice(1); dlg.showModal(); };
    $('[data-close]').onclick = () => dlg.close();
    pages.addEventListener('click', e => { const m = e.target.closest('[data-mark]'); if (m) mark(m.closest('.rl')); });
    form.onsubmit = async e => {
      e.preventDefault(); const r = await post(`/app/passages/${cur.dataset.passage}/mark`, new FormData(form)); if (!r.headers.get('content-type')?.includes('json')) return toast('The mark could not be saved.', true);
      const d = await r.json(); [...cur.classList].filter(x => x.startsWith('m-')).forEach(x => cur.classList.remove(x)); $('.mnote', cur)?.remove(); if (d.colour && d.colour !== 'none') { cur.classList.add('m-' + d.colour); if (d.note) cur.append(el('p', 'mnote', d.note)); } dlg.close();
    };
    addEventListener('keydown', e => {
      if (dlg.open || e.altKey || e.ctrlKey || e.metaKey || /INPUT|TEXTAREA|SELECT/.test(e.target.tagName)) return;
      if (e.key === 'j' || e.key === 'ArrowDown') { e.preventDefault(); go(rows[at].classList.contains('here') ? at + 1 : at); } else if (e.key === 'k' || e.key === 'ArrowUp') { e.preventDefault(); go(at - 1); }
      else if (e.key === ' ' && b.classList.contains('covered') && !e.target.closest('button,a')) { e.preventDefault(); rows[at].classList.toggle('seen'); } else if (e.key === 'm') mark(rows[at]);
    });
    if (location.hash) go(at);
  }

  // ---- waiting for the model ----
  const reload = () => location.reload(); let soon;
  if ($('[data-live]')) { window.live?.addEventListener('run', e => { if (String(JSON.parse(e.data).id) === $('#run').dataset.run) { clearTimeout(soon); soon = setTimeout(reload, 400); } }); setTimeout(reload, 20000); }
  if ($('[data-wait]')) { window.live?.addEventListener('ask', reload); setTimeout(reload, 15000); }
})();
