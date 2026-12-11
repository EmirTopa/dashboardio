'use strict';

const { test } = require('node:test');
const assert = require('node:assert/strict');
const { spawn } = require('node:child_process');
const { once } = require('node:events');
const fs = require('node:fs/promises');
const http = require('node:http');
const os = require('node:os');
const path = require('node:path');
const { createInterface } = require('node:readline');

test('dashboard routes enforce the host, page allowlist and layout origin', { timeout: 20000 }, async (t) => {
  const home = await fs.mkdtemp(path.join(os.tmpdir(), 'dashboard-http-'));
  const layout = path.join(home, 'layout.json');
  const child = spawn(process.execPath, [path.join(__dirname, '../server/server.js')], {
    windowsHide: true,
    env: { ...process.env, HOME: home, USERPROFILE: home, LAYOUT_FILE: layout, HOST: '127.0.0.1', PORT: '0' },
    stdio: ['ignore', 'pipe', 'inherit'],
  });
  const closed = once(child, 'close');
  t.after(async () => {
    child.kill();
    await closed;
    await fs.rm(home, { recursive: true, force: true });
  });
  const lines = createInterface({ input: child.stdout });
  const [startup] = await Promise.race([
    once(lines, 'line'),
    closed.then(() => { throw new Error('Dashboard exited before listening'); }),
  ]);
  const endpoint = new URL(startup.replace('pc-dashboard on ', ''));
  async function request(method, route, headers = {}, body = '') {
    return new Promise((resolve, reject) => {
      const req = http.request(new URL(route, endpoint), { method, headers }, (res) => {
        res.resume();
        res.on('end', () => resolve(res.statusCode));
        res.on('error', reject);
      });
      req.on('error', reject);
      req.end(body);
    });
  }
  for (const route of ['/', '/index.html', '/api/layout', '/api/stats', '/unknown']) {
    assert.equal(await request('GET', route, { Host: 'unlisted.invalid' }), 403, route);
  }
  for (const route of ['/?embed=1', '/index.html', '/api/layout']) {
    assert.equal(await request('GET', route), 200, route);
  }
  assert.equal(await request('GET', '/server.js'), 404);
  assert.equal(await request('POST', '/api/stats'), 405);

  const json = { 'Content-Type': 'application/json' };
  for (const headers of [{}, { Origin: 'null' }, { Origin: 'http://unlisted.invalid' },
    { Origin: endpoint.origin, 'Sec-Fetch-Site': 'cross-site' }]) {
    assert.equal(await request('POST', '/api/layout', { ...json, ...headers }, '{}'), 403);
  }
  await assert.rejects(fs.access(layout), { code: 'ENOENT' });
  const attributes = { ...json, Origin: endpoint.origin, 'Sec-Fetch-Site': 'same-origin' };
  assert.equal(await request('POST', '/api/layout', attributes, '{"hidden":["gpu"]}'), 200);
  assert.deepEqual(JSON.parse(await fs.readFile(layout, 'utf8')).hidden, ['gpu']);
});
