import test from 'node:test';
import { axisMax, durationLabel, percentLabel, reasonLabel } from '../src/lib/presentation.ts';
import assert from 'node:assert/strict';
import { filterServers } from '../src/lib/catalog.ts';
import { address, httpURL, serverState } from '../src/lib/presentation.ts';

import { compactHistory, withIconURL } from '../src/lib/server/compact.ts';

const now = Date.UTC(2026,9,27,10);
const server = (id,name,count,age=0,online=true) => ({id,name,ip:'play.'+id+'.example.org',port:'25565',statuses:[{date:new Date(now-age).toISOString(),isOnline:online,onlineCount:count,version:'Paper 1.21'}]});
const servers=[server(1,'Брама',12),server(2,'Атлас',28),server(3,'Старий',1000,60*60000),server(4,'Офлайн',null,0,false)];

test('search matches name, address and version without mutating source',()=>{
  assert.deepEqual(filterServers(servers,' АТЛАС ','all','players-desc',now).map(s=>s.id),[2]);
  assert.deepEqual(filterServers(servers,'play.1','all','name-asc',now).map(s=>s.id),[1]);
  assert.equal(filterServers(servers,'1.21','all','name-asc',now).length,4);
  assert.deepEqual(servers.map(s=>s.id),[1,2,3,4]);
});
test('filters distinguish stale, unknown, online and offline; stale count does not win ranking',()=>{
  assert.deepEqual(filterServers(servers,'','online','players-desc',now).map(s=>s.id),[2,1]);
  assert.deepEqual(filterServers(servers,'','stale','players-desc',now).map(s=>s.id),[3]);
  assert.deepEqual(filterServers(servers,'','offline','players-desc',now).map(s=>s.id),[4]);
  assert.deepEqual(filterServers(servers,'','all','players-desc',now).map(s=>s.id),[2,1,3,4]);
  assert.equal(serverState(undefined,now),'unknown');
});
test('addresses and external URLs remain safe',()=>{
  assert.equal(address({ip:'2001:db8::1',port:'25565'}),'[2001:db8::1]');
  assert.equal(address({ip:'2001:db8::1',port:'25566'}),'[2001:db8::1]:25566');
  assert.equal(httpURL('javascript:alert(1)'),null);
  assert.equal(httpURL('https://user:pass@example.org'),null);
  assert.equal(httpURL('https://example.org'),'https://example.org/');
});

test('stale threshold follows the polling interval',()=>{
  const status={date:new Date(now-3600000).toISOString(),isOnline:true,onlineCount:1,maxOnline:2,version:null};
  assert.equal(serverState(status,now),'stale');
  assert.equal(serverState({...status,staleAfterSeconds:7200},now),'online');
});
test('list payload keeps the peak and replaces icon data with a URL',()=>{
  const points=Array.from({length:144},(_,i)=>({date:new Date(now-i*600000).toISOString(),isOnline:true,onlineCount:i===77?500:i%9}));
  const compact=compactHistory(points);
  assert.ok(compact.length<=48);
  assert.equal(Math.max(...compact.map(p=>p.onlineCount)),500);
  const icon='data:image/png;base64,iVBORw0KGgo=';
  assert.match(withIconURL({id:7,icon}).icon,/^\/icons\/7\?v=[a-f0-9]{16}$/);
  assert.notEqual(withIconURL({id:7,icon}).icon,withIconURL({id:7,icon:icon+'x'}).icon);
  assert.equal(withIconURL({id:7,icon:null}).icon,null);
});

test('history labels stay honest and the axis fits the peak', () => {
  assert.equal(percentLabel(100), '100%');
  assert.equal(percentLabel(99.999), '99,99%');
  assert.deepEqual([10, 1200, 7500, 180000].map(durationLabel), ['менше хвилини', '20 хв', '2 год 5 хв', '2 дн 2 год']);
  assert.equal(reasonLabel('toString'), reasonLabel('unknown'));
  for (const peak of [0, 1, 7, 10, 11, 115, 999, 1001]) {
    const max = axisMax(peak);
    assert.ok(max >= peak && max <= Math.max(2, peak * 2) && Number.isInteger(max / 2), String(peak));
  }
});
