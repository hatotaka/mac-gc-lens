'use strict';
const $ = id => document.getElementById(id);
const token = location.hash.slice(1);
const ui = { id: 0, offset: 0, metric: 'allocated', cloneOffset: 0, q: '', data: null, runID: null, status: null, request: 0, issueOffset: 0, busy: false, issues: [], alert: null };
const colors = ['#315fbc', '#3f7ea1', '#548f88', '#6b79b4', '#4c7397', '#739aaf', '#568792', '#7e8fbb', '#397c9c', '#7c9e96'];
function stateName(value) { return t(`state.${value}`); }
function kindName(value) { return t(`kind.${value}`); }
function operationName(value) { return t(`op.${value}`); }
function displayName(node) { return node.id === 0 ? t('root') : node.name; }
function noteText(node) { return [node.note ? t(`note.${node.note}`) : '', node.detail ? t('detail', { detail: node.detail }) : ''].filter(Boolean).join('\n'); }
function duration(seconds) { const s = Math.max(0, Math.floor(seconds || 0)); return s < 60 ? t('seconds', { s: number(s) }) : t('minutes', { m: number(Math.floor(s / 60)), s: number(s % 60) }); }
function renderActivity(s) {
 const active = s.state === 'running' || s.state === 'stopping'; const a = s.activity || {};
 $('activity-details').hidden = !active && !a.lastCompletedOperation;
 $('operation').textContent = a.operation ? operationName(a.operation) : t(active ? 'activity.switching' : 'activity.none');
 $('operation-time').textContent = a.operation ? duration(s.operationSeconds) : '—';
 $('last-operation').textContent = a.lastCompletedOperation ? `${operationName(a.lastCompletedOperation)} · ${a.lastCompletedPath}\n${t('activity.returned', { time: duration(s.lastCompletedSeconds) })}` : t('activity.no-last');
 $('notification-time').textContent = t('activity.received', { time: duration(s.notificationSeconds) });
 $('current').textContent = a.operation ? t('current.path', { path: a.path }) : t(s.state === 'idle' ? 'current.idle' : active ? 'current.switching' : 'current.done');
 $('wait-warning').hidden = !s.notificationStale && !s.waiting;
 $('wait-warning').textContent = s.notificationStale ? t('wait.stale', { time: duration(s.notificationSeconds) }) : s.waiting ? [t('wait.operation', { time: duration(s.operationSeconds) }), s.state === 'stopping' ? t('wait.stop') : ''].filter(Boolean).join(' ') : '';
 if (s.notificationStale || s.waiting) { $('status').textContent = t(s.state === 'stopping' ? 'wait.stopping' : s.notificationStale ? 'wait.notification' : 'wait.long'); $('status-dot').className = 'status-dot waiting'; }
}
function el(tag, cls, text) { const n = document.createElement(tag); if (cls) n.className = cls; if (text !== undefined) n.textContent = text; return n; }
function bytes(n) { if (!Number.isFinite(n)) return '—'; if (n === 0) return '0 B'; const units = ['B', 'KB', 'MB', 'GB', 'TB', 'PB']; const k = Math.min(Math.floor(Math.log10(Math.max(n, 1)) / 3), units.length - 1); return `${number(n / 1000 ** k, { maximumFractionDigits: k ? 2 : 0 })} ${units[k]}`; }
function exact(n) { return `${number(n)} bytes`; }
function value(n) {
 if (ui.metric === 'private' && n.kind !== 'dir' && n.privateMissing) return null;
 return n[ui.metric];
}
function displayedSize(n) {
 if (n.state === 'excluded') return '—';
 const size = value(n);
 if (n.kind === 'unknown' || !Number.isFinite(size)) return t('unmeasured');
 if (ui.metric === 'private' && n.kind === 'dir' && n.privateMissing) return t('private.partial', { size: bytes(size) });
 return bytes(size);
}
function renderError() {
 const e = ui.alert; $('alert').hidden = !e;
 $('alert').textContent = e ? [t(`error.${e.code}`), e.detail ? t('detail', { detail: e.detail }) : ''].filter(Boolean).join('\n') : '';
}
function error(e) { ui.alert = e ? { code: e.code || 'network', detail: e.detail ?? e.message ?? String(e) } : null; renderError(); }
class RequestError extends Error { constructor(code, detail = '') { super(detail); this.code = code; this.detail = detail; } }
async function api(path, method = 'GET') {
 const r = await fetch(`/api/${path}`, { method, headers: { Authorization: `Bearer ${token}` }, cache: 'no-store' });
 if (!r.ok) { const raw = await r.text(); let data; try { data = JSON.parse(raw); } catch { data = {}; } throw new RequestError(data.code || 'scan-failed', data.detail ?? raw); }
 return r.json();
}
async function navigate(id) { ui.id = id; ui.offset = 0; ui.cloneOffset = 0; ui.q = ''; $('search').value = ''; await loadNode(); }
async function loadNode() {
 const seq = ++ui.request;
 try {
  const params = new URLSearchParams({ id: ui.id, offset: ui.offset, metric: ui.metric, q: ui.q, cloneOffset: ui.cloneOffset });
  const data = await api(`node?${params}`);
  if (seq !== ui.request) return;
  if (ui.runID !== null && data.runID !== ui.runID) return;
  ui.data = data; renderNode(data);
 } catch (e) { if (seq === ui.request) error(e); }
}
function renderNode(data) {
 const n = data.node;
 $('folder-name').textContent = displayName(n);
 $('folder-size').textContent = n.state === 'excluded' ? stateName('excluded') : displayedSize(n);
 $('private-note').hidden = ui.metric !== 'private' || n.kind !== 'dir';
 $('private-note').textContent = [t('private.folder'), n.privateMissing ? t('private.missing', { n: number(n.privateMissing) }) : ''].filter(Boolean).join(' ');
 $('copy').hidden = !n.path; $('copy').textContent = `${n.path}  ⧉`;
 $('up').hidden = n.id === 0;
 $('node-note').hidden = !(n.note || n.issues || n.state === 'cancelled');
 $('node-note').textContent = [noteText(n), n.issues ? t('issues.folder', { n: number(n.issues) }) : '', n.state === 'cancelled' ? t('cancelled.folder') : ''].filter(Boolean).join('\n');
 const crumbs = $('crumbs'); crumbs.replaceChildren();
 data.crumbs.forEach((c, i) => { if (i) crumbs.append(el('span', '', '›')); const b = el('button', '', displayName(c)); b.title = c.path || t('root.all'); b.onclick = () => navigate(c.id); crumbs.append(b); });
 $('item-count').textContent = t('items', { n: number(data.allChildren) });
 const rows = $('rows'); rows.replaceChildren();
 for (const child of data.children) {
  const tr = el('tr'); const name = el('td'); const button = el('button', 'row-button'); button.title = child.path;
  button.append(el('span', 'file-icon', child.kind === 'dir' ? '▰' : child.kind === 'link' ? '↗' : '▯'), el('span', 'row-name', displayName(child)), el('span', 'chevron', child.kind === 'dir' ? '›' : '·'));
  button.onclick = () => navigate(child.id); name.append(button);
  const childSize = value(child);
  const size = el('td', 'size', displayedSize(child));
  if (child.state !== 'excluded' && child.kind !== 'unknown' && Number.isFinite(childSize)) size.title = exact(childSize);
  const shareTD = el('td'); const share = el('div', 'share'); const bar = el('span', 'bar'); const fill = el('i');
  const percent = value(n) && Number.isFinite(childSize) ? childSize / value(n) * 100 : 0;
  fill.style.width = `${Math.min(percent, 100)}%`; bar.append(fill); share.append(bar, el('span', '', Number.isFinite(childSize) ? `${number(percent, {minimumFractionDigits:1, maximumFractionDigits:1})}%` : '—')); shareTD.append(share);
  const state = el('td'); const label = child.state === 'done' ? kindName(child.kind) : stateName(child.state);
  const badge = el('span', `badge ${child.state}`, label); badge.title = noteText(child); state.append(badge);
  tr.append(name, size, shareTD, state); rows.append(tr);
 }
 if (!data.children.length) { const tr = el('tr'); const td = el('td', 'muted', t(ui.q ? 'no-matches' : n.kind === 'dir' ? 'no-children' : 'showing-file')); td.colSpan = 4; tr.append(td); rows.append(tr); }
 $('page-info').textContent = data.total ? t('page', { first: number(data.offset + 1), last: number(Math.min(data.offset + 100, data.total)), total: number(data.total) }) : t('items', { n: number(0) });
 $('prev').disabled = data.offset === 0; $('next').disabled = data.offset + 100 >= data.total;
 $('file-detail').hidden = n.kind === 'dir'; $('map').hidden = n.kind !== 'dir';
 if (n.kind !== 'dir') renderFileDetail(n, data.clones);
 else drawMap();
}
function renderFileDetail(n, clones) {
 const rows = [
  [t('kind'), kindName(n.kind)], [t('path'), n.path],
  [t('allocated'), n.kind === 'unknown' ? t('unmeasured') : `${bytes(n.allocated)} (${exact(n.allocated)})`],
  [t('logical'), n.kind === 'unknown' ? t('unmeasured') : `${bytes(n.logical)} (${exact(n.logical)})`],
  [t('state'), n.kind === 'unknown' ? kindName('unknown') : stateName(n.state)]
 ];
 if (n.kind === 'file') {
  rows.splice(4, 0,
   [t('private'), n.privateMissing || !Number.isFinite(n.private) ? t('unmeasured') : `${bytes(n.private)} (${exact(n.private)})`],
   [t('private.references'), n.cloneRefs ? number(n.cloneRefs) : t('unmeasured')]);
 }
 const dl = el('dl');
 for (const [label, text] of rows) dl.append(el('dt', '', label), el('dd', '', text));
 const detail = $('file-detail');
 detail.replaceChildren(dl);
 if (!clones) return;
 detail.append(el('h3', 'clone-heading', t('private.locations', { n: number(clones.total) })));
 for (const { id, path } of clones.locations) {
  const button = el('button', 'path-button', path);
  button.onclick = () => navigate(id);
  detail.append(button);
 }
 const end = clones.offset + clones.locations.length;
 if (clones.offset || end < clones.total) {
  const paging = el('div', 'pagination');
  const prev = el('button', '', t('prev'));
  prev.disabled = clones.offset === 0;
  prev.onclick = () => { ui.cloneOffset = Math.max(0, clones.offset - 100); loadNode(); };
  const next = el('button', '', t('next'));
  next.disabled = end >= clones.total;
  next.onclick = () => { ui.cloneOffset = end; loadNode(); };
  paging.append(prev, next);
  detail.append(paging);
 }
}
// Split a sorted set near half its weight. Each rectangle keeps the exact area ratio.
function partition(items, x, y, w, h, output) {
 if (!items.length) return;
 if (items.length === 1) { output.push({ item: items[0], x, y, w, h }); return; }
 const sum = items.reduce((s, n) => s + n.weight, 0); let left = 0, cut = 1;
 for (let i = 0; i < items.length - 1; i++) { left += items[i].weight; cut = i + 1; if (left >= sum / 2) { if (i > 0 && Math.abs(left - items[i].weight - sum / 2) < Math.abs(left - sum / 2)) { left -= items[i].weight; cut--; } break; } }
 const ratio = left / sum;
 if (w >= h) { partition(items.slice(0, cut), x, y, w * ratio, h, output); partition(items.slice(cut), x + w * ratio, y, w * (1 - ratio), h, output); }
 else { partition(items.slice(0, cut), x, y, w, h * ratio, output); partition(items.slice(cut), x, y + h * ratio, w, h * (1 - ratio), output); }
}
function drawMap() {
 if (!ui.data || ui.data.node.kind !== 'dir') return;
 const map = $('map'); map.replaceChildren(); const data = ui.data;
 const items = data.top.filter(n => value(n) > 0).map((n, i) => ({ ...n, name: displayName(n), weight: value(n), color: colors[i % colors.length] }));
 if (data.remainder > 0) items.push({ id: -1, name: t('map.other', { n: number(Math.max(0, data.allChildren - 80)) }), weight: data.remainder, color: '#94a0b3' });
 if (!items.length) {
  const message = ui.status?.state === 'idle' ? 'map.empty' : ui.metric === 'private' &&
   data.allChildren && !data.node.privateMissing ? 'private.empty' : 'map.unmeasured';
  map.append(el('div', 'empty', t(message)));
  return;
 }
 const rects = []; partition(items, 0, 0, map.clientWidth, map.clientHeight, rects);
 for (const { item, x, y, w, h } of rects) {
  const b = el('button', `tile${w < 125 || h < 85 ? ' small' : ''}${w < 45 || h < 36 ? ' tiny' : ''}`);
  Object.assign(b.style, { left: `${x}px`, top: `${y}px`, width: `${w}px`, height: `${h}px`, backgroundColor: item.color }); b.style.setProperty('--tile-color', item.color);
  const action = t(item.id === -1 ? 'map.list' : item.kind === 'dir' ? 'map.folder' : 'map.file');
  b.title = `${item.name}\n${bytes(item.weight)}\n${action}`; b.setAttribute('aria-label', `${item.name}, ${bytes(item.weight)}, ${action}`);
  b.append(el('span', 'tile-name', item.name)); const bottom = el('div'); bottom.append(el('div', 'tile-size', bytes(item.weight)), el('div', 'tile-hint', action)); b.append(bottom);
  b.onclick = () => { if (item.id === -1) { ui.offset = Math.floor(80 / 100) * 100; ui.q = ''; $('search').value = ''; loadNode(); $('search').focus(); $('search').scrollIntoView({ behavior: 'smooth', block: 'center' }); } else navigate(item.id); };
  map.append(b);
 }
}
function signedBytes(n) { return n < 0 ? `−${bytes(-n)}` : bytes(n); }
function renderAccounting(s) {
 const report = s.report || {}, data = s.accounting || { volumes: [], containers: [] };
 const physical = report.physical || [], containers = report.containers || [];
 const total = physical.reduce((n, d) => n + d.capacity, 0), apfs = containers.reduce((n, c) => n + c.capacity, 0);
 $('accounting-scope').textContent = total ? t('accounting.scope', { physical: bytes(total), apfs: bytes(apfs), other: signedBytes(total-apfs), time: report.measuredAt ? new Date(report.measuredAt).toLocaleString(language === 'ja' ? 'ja-JP' : 'en-US') : '—' }) : t('capacity.before');
 const groups = $('container-accounting'); groups.replaceChildren();
 for (const c of data.containers || []) {
  const box = el('div', 'accounting-container');
  box.append(el('strong', '', c.name), el('p', '', t('accounting.container', { used: bytes(c.capacity-c.free), free: bytes(c.free), gap: c.complete ? signedBytes(c.difference) : t('unmeasured') })));
  const meter = el('div', 'meter'); const fill = el('i'); fill.style.width = `${c.capacity ? Math.max(0, Math.min(100, (c.capacity-c.free)/c.capacity*100)) : 0}%`; meter.append(fill); box.append(meter); groups.append(box);
 }
 const rows = $('volume-accounting'); rows.replaceChildren();
 const snapshots = $('snapshot-accounting'); snapshots.replaceChildren();
 for (const v of data.volumes || []) {
  const row = el('tr'), name = el('td');
  if (v.nodeID) { const b = el('button', 'path-button', `${v.name} (${v.device})`); b.onclick = () => navigate(v.nodeID); name.append(b); }
  else name.append(el('span', '', `${v.name} (${v.device})`));
  name.append(el('div', 'muted', `${v.container} · ${v.path || t('accounting.unmounted')}`));
  row.append(name, el('td', '', v.usedKnown ? bytes(v.used) : t('unmeasured')), el('td', '', v.nodeID ? bytes(v.scanned) : '—'), el('td', '', v.usedKnown ? signedBytes(v.difference) : t('unmeasured')), el('td', '', t(`accounting.state.${v.state}`) + (v.issues ? ` · ${t('issues.count', { n: number(v.issues) })}` : '')));
  rows.append(row);
  const section = el('div', 'accounting-container'); section.append(el('strong', '', `${v.name} (${v.device})`));
  if (v.snapshotState === 'done') {
   if (!(v.snapshots || []).length) section.append(el('p', 'muted', t('accounting.noSnapshots')));
   for (const snap of v.snapshots || []) {
    const kind = snap.name.startsWith('com.apple.TimeMachine.') ? 'accounting.timeMachine' : snap.name.startsWith('com.apple.os.update-') ? 'accounting.osUpdate' : 'accounting.otherSnapshot';
    section.append(el('p', 'snapshot-name', snap.name), el('p', 'muted', `${t(kind)} · ${t('accounting.snapshotSize')} · ${t(snap.purgeable ? 'accounting.purgeable' : 'accounting.notPurgeable')}`));
   }
  } else { section.append(el('p', 'muted', t(v.snapshotState === 'pending' ? 'accounting.snapshotPending' : 'accounting.snapshotFailed'))); if (v.snapshotError) section.append(el('p', 'node-note', v.snapshotError)); }
  snapshots.append(section);
 }
}
function renderStatus(s) {
 renderAccounting(s);
  const active = s.state === 'running' || s.state === 'stopping';
  $('scan').hidden = active; $('stop').hidden = !active; $('stop').disabled = s.state === 'stopping'; $('scan').textContent = t(s.state === 'idle' ? 'start' : 'rescan');
  $('status').textContent = stateName(s.state); $('status-dot').className = `status-dot ${s.state}`;
  $('progress-track').hidden = !active;
  $('elapsed').textContent = s.elapsed ? duration(s.elapsed) : '';
  renderActivity(s);
  $('scanned').textContent = s.state === 'idle' ? '—' : bytes(s.bytes); $('count').textContent = t('count', { n: number(s.count) }) + (active ? t('partial-count') : '');
  const containers = s.report.containers || []; const capacity = containers.reduce((n, c) => n + c.capacity, 0), free = containers.reduce((n, c) => n + c.free, 0);
  $('used').textContent = capacity ? bytes(capacity - free) : '—'; $('free').textContent = capacity ? bytes(free) : '—'; $('capacity').textContent = capacity ? t('capacity', { size: bytes(capacity), percent: number((capacity-free)/capacity*100, {minimumFractionDigits:1, maximumFractionDigits:1}) }) : t('capacity.before'); $('used-meter').style.width = capacity ? `${(capacity - free) / capacity * 100}%` : '0';
  $('issue-count').textContent = t('issues.count', { n: number(s.issues) });
  const notices = $('notices'); notices.replaceChildren(); for (const notice of s.report.notices || []) notices.append(el('p', 'node-note', t(`notice.${notice.code}`, notice)));
  if (s.report.targets?.length) { notices.append(el('p', 'muted', t('targets', { targets: s.report.targets.map(target => `${target.name} (${target.path})`).join(' / ') }))); }
  if (s.messageCode || s.message) error({ code: s.messageCode || 'scan-failed', detail: s.message || '' });
}
async function poll() {
 try {
  const previous = ui.status; const s = await api('status'); ui.status = s;
  if (ui.runID !== s.runID) { ui.runID = s.runID; ui.id = 0; ui.offset = 0; ui.cloneOffset = 0; ui.q = ''; ui.issueOffset = 0; ui.issues = []; $('search').value = ''; $('issues').replaceChildren(); }
  const active = s.state === 'running' || s.state === 'stopping';
  renderStatus(s);
  if (!previous || active || previous.state !== s.state || previous.runID !== s.runID) await loadNode();
  if ($('issues-panel').open && previous?.issues !== s.issues && ui.issueOffset <= 100) await loadIssues(true);
 } catch (e) { error(e); }
}
function renderIssues() {
 $('issues').replaceChildren();
 for (const issue of ui.issues) {
  const row = el('div', 'issue'); const b = el('button', '', issue.path);
  b.onclick = () => { navigate(issue.id); $('folder-name').scrollIntoView({ behavior: 'smooth', block: 'start' }); };
  row.append(b, el('span', '', noteText({ note: issue.code, detail: issue.detail }))); $('issues').append(row);
 }
}
async function loadIssues(reset = false) {
 try {
  const data = await api(`issues?offset=${reset ? 0 : ui.issueOffset}`);
  if (reset) ui.issues = []; ui.issues.push(...data.issues); renderIssues();
  ui.issueOffset = data.offset + data.issues.length; $('more-issues').hidden = ui.issueOffset >= data.stored;
 } catch (e) { error(e); }
}
function rerenderLanguage() {
 if (ui.status) renderStatus(ui.status);
 if (ui.data) renderNode(ui.data);
 renderIssues(); renderError();
}
$('scan').onclick = async () => { if (ui.busy) return; ui.busy = true; $('scan').disabled = true; error(''); try { await api('start', 'POST'); await poll(); } catch (e) { error(e); } finally { ui.busy = false; $('scan').disabled = false; } };
$('stop').onclick = async () => { try { await api('stop', 'POST'); await poll(); } catch (e) { error(e); } };
$('up').onclick = () => { if (ui.data) navigate(ui.data.node.parent); };
$('copy').onclick = async () => { try { await navigator.clipboard.writeText(ui.data.node.path); $('copy').textContent = t('copied'); } catch (e) { error({ code: 'copy', detail: e.message }); } };
$('metric').onchange = () => { ui.metric = $('metric').value; ui.offset = 0; loadNode(); };
let searchTimer; $('search').oninput = () => { clearTimeout(searchTimer); searchTimer = setTimeout(() => { ui.q = $('search').value; ui.offset = 0; loadNode(); }, 180); };
$('prev').onclick = () => { ui.offset = Math.max(0, ui.offset - 100); loadNode(); };
$('next').onclick = () => { ui.offset += 100; loadNode(); };
$('issues-panel').ontoggle = () => { if ($('issues-panel').open) loadIssues(true); };
$('more-issues').onclick = () => loadIssues();
$('language').onchange = () => setLanguage($('language').value);
new ResizeObserver(drawMap).observe($('map'));
async function loop() { await poll(); setTimeout(loop, ui.status?.state === 'running' || ui.status?.state === 'stopping' ? 1500 : 5000); }
language = initialLanguage(); applyTranslations();
if (!token) error({ code: 'unauthorized', detail: '' }); else loop();
