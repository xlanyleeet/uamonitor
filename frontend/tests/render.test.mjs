import assert from 'node:assert/strict';
import { createServer } from 'node:http';
import { once } from 'node:events';
import test from 'node:test';

test('SSR uses bulk API, handles embed IDs and backend failures', async t => {
  const seen = [];
  let fail = false;
  const servers = [7, 8].map(id => ({
    id, name: 'Fixture ' + id, ip: 'mc.example.org', port: '25565',
    description: '<img src=x onerror="window.auditXSS=1"> **Safe description**',
    icon: id === 7 ? 'data:image/png;base64,iVBORw0KGgo=' : null, link: 'https://example.org', telegram: null, discord: null,
    youtube: 'https://www.youtube.com/@fixture',
    uptime: { days: 30, percent: id === 7 ? 99.8 : null, coverage: id === 7 ? 75 : 0 },
    statuses: [{ date: new Date().toISOString(), isOnline: true, onlineCount: id, maxOnline: 50, version: 'Test' }]
  }));
  const graphs = servers.map(s => ({ id: s.id, data: [{ date: new Date().toISOString(), isOnline: true, onlineCount: s.id }] }));
  const histories = servers.map(s => {
    const start = Date.now() - 2 * 3600e3;
    const period = { percent: 99.998, coverage: 75, outages: 1, downSeconds: 5400 };
    return { id: s.id, week: { days: 7, ...period }, month: { days: 30, ...period },
      hours: Array.from({ length: 168 }, (_, i) => ({ start: new Date(Date.now() - (167 - i) * 3600e3).toISOString(), checked: i > 160, peak: i > 160 ? 12 : null, average: i > 160 ? 10.5 : null })),
      days: Array.from({ length: 30 }, (_, i) => ({ date: new Date(Date.now() - (29 - i) * 864e5).toISOString().slice(0, 10), percent: i > 20 ? 100 : null, downSeconds: 0, peak: i > 20 ? 12 : null, average: i > 20 ? 10.5 : null })),
      outages: [{ reason: 'refused', startedAt: new Date(start).toISOString(), endedAt: new Date(start + 5400e3).toISOString() }] };
  });
  let failHistory = false;
  const api = createServer((req, res) => {
    seen.push(req.url);
    res.setHeader('Content-Type', 'application/json');
    if (fail) { res.writeHead(503).end('{"message":"database secret"}'); return; }
    if (req.url === '/api/servers') { res.end(JSON.stringify(servers)); return; }
    if (req.url === '/api/graph') { res.end(JSON.stringify(graphs)); return; }
    if (failHistory && req.url.startsWith('/api/history/')) { res.writeHead(503).end('{}'); return; }
    const [, resource, id] = req.url.match(/^\/api\/(servers|graph|history)\/(\d+)$/) || [];
    const item = ({ servers, graph: graphs, history: histories })[resource]?.find(x => x.id === Number(id));
    if (item) res.end(JSON.stringify(item)); else res.writeHead(404).end('{}');
  });
  api.listen(0, '127.0.0.1'); await once(api, 'listening');
  process.env.API_BASE_URL = 'http://127.0.0.1:' + api.address().port;
  const { handler } = await import('../build/handler.js');
  const app = createServer((req, res) => handler(req, res));
  app.listen(0, '127.0.0.1'); await once(app, 'listening');
  t.after(async () => { app.closeAllConnections(); api.closeAllConnections(); await Promise.all([new Promise(r => app.close(r)), new Promise(r => api.close(r))]); });
  const base = 'http://127.0.0.1:' + app.address().port;
  const response = await fetch(base);
  assert.equal(response.status, 200);
  const html = await response.text();
  const csp = response.headers.get('content-security-policy');
  const nonce = csp.match(/'nonce-([^']+)'/)[1];
  assert.ok(!/script-src[^;]*unsafe-inline/.test(csp));
  assert.ok([...html.matchAll(/<script\b[^>]*>/g)].every(([tag]) => tag.includes('nonce="' + nonce + '"')), 'every inline script needs the nonce');
  assert.equal(response.headers.get('x-frame-options'), 'DENY');
  assert.match(html, /\/icons\/7\?v=/);
  assert.ok(!html.includes('base64,iVBOR'), 'icon data must not be embedded in the page');
  assert.match(html, /Fixture 7/);
  assert.match(html, /Fixture 8/);
  assert.match(html, /Аптайм за 30 днів/);
  assert.match(html, /99,8%/);
  assert.match(html, /Немає даних/);
  assert.deepEqual([...seen].sort(), ['/api/graph', '/api/servers']);
  assert.ok(!html.includes('<img src=x onerror='), 'description must never be emitted as raw HTML');
  seen.length = 0;
  const embed = await fetch(base + '/s/7?theme=dark');
  assert.equal(embed.status, 200);
  assert.equal(embed.headers.get('x-frame-options'), null);
  assert.match(await embed.text(), /Fixture 7/);
  assert.deepEqual([...seen].sort(), ['/api/graph/7', '/api/servers/7']);
  seen.length = 0;
  const profile = await fetch(base + '/server/7');
  assert.equal(profile.status,200);
  const profileHTML = await profile.text();
  assert.match(profileHTML,/Активність гравців/);
  assert.match(profileHTML,/Доступність сервера/);
  assert.match(profileHTML,/75% періоду/);
  assert.match(profileHTML,/https:\/\/www.youtube.com\/@fixture/);
  assert.match(profileHTML,/99,99%/,'an imperfect uptime must not be rounded to 100%');
  assert.match(profileHTML,/З’єднання відхилено/);
  assert.match(profileHTML,/1 год 30 хв/);
  assert.deepEqual([...seen].sort(),['/api/graph/7','/api/history/7','/api/servers/7']);
  failHistory = true;
  const partial = await fetch(base + '/server/7');
  assert.equal(partial.status,200);
  assert.match(await partial.text(),/Не вдалося завантажити історію/);
  failHistory = false;
  assert.equal((await fetch(base + '/server/999')).status,404);
  assert.equal((await fetch(base + '/server/12junk')).status,400);
  const random = await fetch(base + '/random',{redirect:'manual'});
  assert.equal(random.status,303);
  assert.match(random.headers.get('location'),/^\/server\/(7|8)$/);
  assert.equal((await fetch(base + '/s/999')).status, 404);
  assert.equal((await fetch(base + '/s/12junk')).status, 400);
  // Private pages never render account data on the server.
  seen.length = 0;
  for (const path of ['/account', '/admin']) {
    const page = await fetch(base + path);
    assert.equal(page.status, 200);
    assert.match(await page.text(), /noindex/);
  }
  assert.deepEqual(seen, []);
  fail = true;
  const failed = await fetch(base);
  assert.equal(failed.status, 503);
  assert.ok(!(await failed.text()).includes('database secret'));
});
