// Optional UI logic checks: node --test web_test.cjs (no package installation).
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
class Element {
 constructor(tag = 'div') { this.tag = tag; this.children = []; this.attributes = {}; this.style = { setProperty() {} }; this.clientWidth = 1200; this.clientHeight = 350; this.textContent = ''; }
 append(...items) { this.children.push(...items); }
 replaceChildren(...items) { this.children = items; }
 setAttribute(key, value) { this.attributes[key] = value; this[key] = value; }
 getAttribute(key) { return this.attributes[key] ?? null; }
 set innerHTML(_) { throw new Error('unsafe HTML insertion'); }
}
function setup(options = {}) {
 const elements = new Map(), all = [];
 const get = id => { if (!elements.has(id)) { const n = new Element(); elements.set(id, n); all.push(n); } return elements.get(id); };
 const html = fs.readFileSync(`${__dirname}/web/index.html`, 'utf8');
 for (const match of html.matchAll(/<([a-z][a-z0-9-]*)([^>]*)>/gi)) {
  const node = new Element(match[1]);
  for (const attr of match[2].matchAll(/([\w:-]+)(?:="([^"]*)")?/g)) node.setAttribute(attr[1], attr[2] ?? '');
  all.push(node); if (node.attributes.id) elements.set(node.attributes.id, node);
 }
 const saved = new Map(Object.entries(options.storage || {})); let fetchCalls = 0;
 const ctx = vm.createContext({
  document: { documentElement: new Element('html'), getElementById: get, createElement: tag => new Element(tag), querySelectorAll: selector => all.filter(n => n.attributes[selector.slice(1,-1)] !== undefined) },
  navigator: { languages: options.languages || ['ja-JP'], language: 'en-US' },
  localStorage: { getItem(key) { if (options.failRead) throw new Error('storage denied'); return saved.get(key) ?? null; }, setItem(key, value) { if (options.failWrite) throw new Error('storage denied'); saved.set(key, value); } },
  fetch(...args) { fetchCalls++; if (options.fetch) return options.fetch(...args); throw new Error('unexpected network request'); },
  location: { hash: '' }, ResizeObserver: class { observe() {} }, URLSearchParams, setTimeout, clearTimeout, console
 });
 Object.defineProperty(ctx.document, 'cookie', { get() { if (options.failRead) throw new Error('cookie denied'); return Array.from(saved, ([key,value]) => `${key}=${value}`).join('; '); }, set(value) { if (options.failWrite) throw new Error('cookie denied'); const [key, selected] = value.split(';')[0].split('='); saved.set(key, selected); } });
 vm.runInContext(fs.readFileSync(`${__dirname}/web/i18n.js`, 'utf8'), ctx);
 vm.runInContext(fs.readFileSync(`${__dirname}/web/app.js`, 'utf8') + '\n globalThis.apiTest = { partition, renderNode, renderActivity, renderStatus, ui, t, translations, setLanguage, initialLanguage, error, api, poll };', ctx);
 return { get, saved, all, fetchCalls: () => fetchCalls, ...ctx.apiTest };
}
test('treemap preserves area without overlap, including skewed sizes', () => {
 const { partition } = setup();
 for (const weights of [[1], [1, 1], [1000000, 1, 1, 1], Array.from({ length: 81 }, (_, i) => (81 - i) ** 2)]) {
  const items = weights.map((weight, id) => ({ weight, id })); const output = []; partition(items, 0, 0, 1200, 350, output); const total = weights.reduce((a, b) => a + b, 0);
  assert.equal(output.length, items.length);
  for (const r of output) { assert.ok(Math.abs(r.w * r.h / (1200 * 350) - r.item.weight / total) < 1e-10); assert.ok(r.x >= -1e-9 && r.y >= -1e-9 && r.x + r.w <= 1200 + 1e-9 && r.y + r.h <= 350 + 1e-9); }
  for (let i = 0; i < output.length; i++) for (let j = i + 1; j < output.length; j++) { const a = output[i], b = output[j]; const overlap = Math.max(0, Math.min(a.x + a.w, b.x + b.w) - Math.max(a.x, b.x)) * Math.max(0, Math.min(a.y + a.h, b.y + b.h) - Math.max(a.y, b.y)); assert.ok(overlap < 1e-6); }
 }
});
test('blocked operations show the actual full path and elapsed time, not the previous path', () => {
 const { renderActivity, get } = setup();
 const s = { state: 'running', activity: { operation: 'lstat', path: '/Users/日本語/Info.plist', lastCompletedOperation: 'read-dir', lastCompletedPath: '/previous-directory' }, operationSeconds: 125, lastCompletedSeconds: 126, notificationSeconds: 0.1, waiting: true, notificationStale: false };
 renderActivity(s);
 assert.equal(get('current').textContent, '対象パス: /Users/日本語/Info.plist'); assert.equal(get('operation').textContent, 'ファイル属性の取得'); assert.equal(get('operation-time').textContent, '2分5秒'); assert.equal(get('status').textContent, '長時間待機中'); assert.equal(get('wait-warning').hidden, false); assert.match(get('last-operation').textContent, /previous-directory/);
 renderActivity({ ...s, state: 'stopping', notificationStale: true, notificationSeconds: 8 }); assert.match(get('wait-warning').textContent, /最後に受信した状態/); assert.equal(get('status').textContent, '中止要求済み・待機中');
 renderActivity({ ...s, state: 'done', activity: { lastCompletedOperation: 'lstat', lastCompletedPath: '/last-file' }, waiting: false }); assert.equal(get('wait-warning').hidden, true); assert.equal(get('operation').textContent, '実行中の操作はありません');
});
test('markup-like names render as text; excluded items remain visible', () => {
 const { ui, renderNode, get } = setup();
 const root = { id: 0, parent: 0, name: '内蔵SSD', path: '', kind: 'dir', allocated: 1234, logical: 4321, issues: 0 };
 const child = { id: 1, parent: 0, name: '日本語 <script>alert(1)</script>', path: '/fixture', kind: 'file', state: 'done', allocated: 1234, logical: 4321 };
 const excluded = { id: 2, parent: 0, name: '外付け', path: '/Volumes/external', kind: 'dir', state: 'excluded', allocated: 0, logical: 0 };
 const data = { node: root, children: [child, excluded], top: [child, excluded], crumbs: [root], total: 2, allChildren: 2, offset: 0, remainder: 0 }; ui.data = data; renderNode(data);
 assert.equal(get('rows').children.length, 2); assert.equal(get('rows').children[0].children[0].children[0].children[1].textContent, child.name);
 assert.equal(get('rows').children[1].children[1].textContent, '—'); assert.equal(get('map').children.length, 1); assert.equal(get('map').children[0].children[0].textContent, child.name);
});
test('file details show both sizes and the full path', () => {
 const { ui, renderNode, get } = setup(); const n = { id: 1, parent: 0, name: 'file', path: '/Users/example/file', kind: 'file', state: 'done', allocated: 4096, logical: 123, issues: 0 };
 const data = { node: n, children: [], top: [], crumbs: [n], total: 0, allChildren: 0, offset: 0, remainder: 0 }; ui.data = data; renderNode(data);
 assert.equal(get('map').hidden, true); assert.equal(get('file-detail').hidden, false); assert.ok(get('file-detail').children[0].children.some(x => x.textContent === n.path)); assert.equal(get('copy').hidden, false);
});

test('both dictionaries cover static, dynamic and backend messages with matching placeholders', () => {
 const { translations, all } = setup();
 const keys = Object.keys(translations.en).sort(); assert.deepEqual(keys, Object.keys(translations.ja).sort());
 const placeholders = value => Array.from(value.matchAll(/\{(\w+)\}/g), m => m[1]).sort();
 for (const key of keys) { assert.ok(translations.en[key].length && translations.ja[key].length, key); assert.deepEqual(placeholders(translations.en[key]), placeholders(translations.ja[key]), key); }
 for (const node of all) for (const [attr, key] of Object.entries(node.attributes)) if (attr.startsWith('data-i18n')) assert.ok(translations.en[key], `HTML key ${key}`);
 const app = fs.readFileSync(`${__dirname}/web/app.js`, 'utf8');
 for (const match of app.matchAll(/\bt\('([^']+)'/g)) assert.ok(translations.en[match[1]], `JS key ${match[1]}`);
 for (const file of ['main.go', 'disk_darwin.go', 'scan.go']) {
  const source = fs.readFileSync(`${__dirname}/${file}`, 'utf8');
  for (const match of source.matchAll(/coded\("([^"]+)"\)/g)) assert.ok(translations.en[`error.${match[1]}`] || translations.en[`note.${match[1]}`], `backend key ${match[1]}`);
  for (const match of source.matchAll(/n\.Note = "([^"]+)"/g)) assert.ok(translations.en[`note.${match[1]}`], `note key ${match[1]}`);
 }
});

test('initial language follows a valid saved setting, then Japanese browser preference, then English', () => {
 assert.equal(setup({ languages: ['en-US'] }).initialLanguage(), 'en');
 assert.equal(setup({ languages: ['en-US', 'ja-JP'] }).initialLanguage(), 'ja');
 assert.equal(setup({ languages: ['fr-FR'] }).initialLanguage(), 'en');
 assert.equal(setup({ languages: ['ja'], storage: { 'mac-gc-lens.language': 'en' } }).initialLanguage(), 'en');
 assert.equal(setup({ languages: ['en'], storage: { 'mac-gc-lens.language': 'ja' } }).initialLanguage(), 'ja');
 assert.equal(setup({ languages: ['ja'], storage: { 'mac-gc-lens.language': 'invalid' } }).initialLanguage(), 'ja');
});

test('language switching preserves navigation, search, pagination, raw names and running scan without requests', () => {
 const { ui, get, setLanguage, saved, fetchCalls, error } = setup(); error(null);
 const n = { id: 42, parent: 1, name: '日本語 <script>', path: '/fixture/日本語 <script>', kind: 'dir', state: 'scanning', allocated: 8192, logical: 100, issues: 1, note: 'os-error', detail: 'Permission denied' };
 const child = { id: 43, parent: 42, name: 'ファイル.txt', path: n.path + '/ファイル.txt', kind: 'file', state: 'done', allocated: 4096, logical: 10 };
 Object.assign(ui, { id: 42, offset: 100, q: 'ファイル', metric: 'logical', runID: 9, issueOffset: 100, data: { node: n, children: [child], top: [child], crumbs: [n], total: 205, allChildren: 205, offset: 100, remainder: 0 }, status: { state: 'running', runID: 9, count: 1234, bytes: 8192, elapsed: 125, issues: 1, activity: { operation: 'read-dir', path: n.path }, report: { containers: [], targets: [], notices: [] } }, issues: [{ id:42, path:n.path, code:'os-error', detail:'Permission denied' }] });
 get('search').value = ui.q; get('metric').value = 'logical';
 setLanguage('en'); assert.equal(saved.get('mac-gc-lens.language'), 'en'); assert.equal(get('folder-name').textContent, n.name); assert.equal(get('search').value, 'ファイル'); assert.equal(get('scan').hidden, true); assert.equal(get('stop').hidden, false); assert.equal(get('page-info').textContent, '101–200 of 205 items'); assert.equal(get('operation').textContent, 'Reading a directory listing (up to 256 entries)'); assert.match(get('node-note').textContent, /Permission denied/); assert.equal(get('metric').value, 'logical');
 setLanguage('ja'); assert.equal(ui.id,42); assert.equal(ui.offset,100); assert.equal(ui.q,'ファイル'); assert.equal(ui.metric,'logical'); assert.equal(ui.runID,9); assert.equal(ui.issueOffset,100); assert.equal(get('folder-name').textContent,n.name); assert.equal(get('page-info').textContent,'101–200 / 205 項目'); assert.match(get('node-note').textContent,/Permission denied/); assert.equal(fetchCalls(),0);
});

test('storage failures do not prevent language selection', () => {
 const { setLanguage, get, initialLanguage, fetchCalls } = setup({ failRead:true, failWrite:true, languages:['en-US'] });
 assert.equal(initialLanguage(),'en'); setLanguage('ja'); assert.equal(get('language').value,'ja'); assert.equal(get('language-note').hidden,false); assert.match(get('language-note').textContent,/保存できません/); assert.equal(fetchCalls(),0);
});

test('every scan state renders in both languages and untranslated OS details remain identifiable', () => {
 const { setLanguage, ui, get, renderStatus } = setup();
 for (const lang of ['en','ja']) {
  setLanguage(lang);
  for (const state of ['idle','running','stopping','done','cancelled','error']) {
   const s={state,bytes:0,count:0,issues:0,elapsed:0,report:{containers:[],targets:[],notices:[{code:'unmounted-volume',name:'Recovery 日本語',device:'disk1s4'}]}};
   ui.status=s;renderStatus(s);assert.ok(get('status').textContent);assert.ok(!get('status').textContent.startsWith('state.'));assert.match(get('notices').children[0].textContent,/Recovery 日本語/);
  }
  renderStatus({...ui.status,state:'error',messageCode:'worker-failed',message:'sudo: a password is required'}); assert.match(get('alert').textContent,/sudo: a password is required/); assert.ok(!get('alert').textContent.startsWith('error.'));
 }
});


test('polling keeps structured API errors translatable', async () => {
 const { poll, ui, get, setLanguage } = setup({ fetch: async () => ({ ok:false, text:async () => JSON.stringify({code:'unauthorized', detail:''}) }) });
 await poll(); assert.equal(ui.alert.code,'unauthorized');
 setLanguage('en'); assert.match(get('alert').textContent,/complete URL/);
 setLanguage('ja'); assert.match(get('alert').textContent,/URLを開いてください/);
});

test('physical usage and snapshots stay visible independently of file coverage in both languages', () => {
 const { renderStatus, setLanguage, get } = setup();
 const status={state:'running',count:1,bytes:50,issues:2,report:{physical:[{capacity:1200}],containers:[{name:'disk3',capacity:1000,free:100}],measuredAt:'2026-10-18T00:00:00Z'},accounting:{containers:[{name:'disk3',capacity:1000,free:100,difference:25,complete:true}],volumes:[
 {name:'Data <b>',device:'disk3s1',container:'disk3',path:'/data',used:650,usedKnown:true,scanned:700,difference:-50,state:'partial',issues:2,nodeID:1,snapshotState:'done',snapshots:[{name:'com.apple.TimeMachine.example',purgeable:true}]},
 {name:'Locked',device:'disk3s2',container:'disk3',path:'',used:25,usedKnown:true,scanned:0,difference:25,state:'unmounted',snapshotState:'unavailable',snapshotError:'permission denied'},
 {name:'Pending',device:'disk3s3',container:'disk3',path:'/next',used:225,usedKnown:true,scanned:0,difference:225,state:'pending',snapshotState:'done',snapshots:[]}
 ]}};
 const text=node=>[node.textContent,...node.children.map(text)].join(' ');
 for (const lang of ['en','ja']) {
 setLanguage(lang,false); renderStatus(status);
 assert.equal(get('used').textContent,'900 B'); assert.equal(get('volume-accounting').children.length,3);
 assert.equal(get('volume-accounting').children[0].children[3].textContent,'−50 B');
 assert.match(text(get('snapshot-accounting')),/com.apple.TimeMachine.example/);
 assert.match(text(get('snapshot-accounting')),lang==='ja'?/サイズ未取得/:/Size unavailable/);
 assert.match(text(get('snapshot-accounting')),lang==='ja'?/0件とは判断できません/:/does not mean there are no snapshots/);
 assert.match(text(get('volume-accounting')),lang==='ja'?/未走査/:/Not scanned yet/);
 assert.ok(!text(get('volume-accounting')).includes('undefined'));
 }
});

test('private size distinguishes unmeasured files from zero and links to clone locations', () => {
 const { ui, get, renderNode } = setup({ languages: ['en'] });
 ui.metric = 'private';
 const root = { id: 0, kind: 'dir', private: 4096, privateMissing: 1 };
 const known = { id: 1, kind: 'file', name: 'ordinary copy', private: 4096, allocated: 4096, logical: 4096 };
 const cloned = { id: 2, kind: 'file', name: 'clone', private: 0, allocated: 4096, logical: 4096, cloneRefs: 2 };
 const unknown = { id: 3, kind: 'file', name: 'unknown', private: 0, privateMissing: 1 };
 const children = [known, cloned, unknown];
 const data = { node: root, children, top: children, crumbs: [root], total: 3, allChildren: 3, offset: 0, remainder: 0 };
 ui.data = data; renderNode(data);
 assert.equal(get('folder-size').textContent, '4.1 KB (partial)');
 assert.equal(get('map').children.length, 1);
 assert.equal(get('rows').children[1].children[1].textContent, '0 B');
 assert.equal(get('rows').children[2].children[1].textContent, 'Not measured');
 renderNode({ ...data, node: cloned, crumbs: [root, cloned], children: [], top: [],
   clones: { locations: [{ id: 4, path: '/example/clone <b>' }], total: 1, offset: 0 } });
 assert.equal(get('file-detail').children[2].textContent, '/example/clone <b>');
 assert.equal(typeof get('file-detail').children[2].onclick, 'function');
});
