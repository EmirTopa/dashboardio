'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { sessionSnapshot } = require('../server/codex-session');

test('polling caches unchanged sessions and refreshes partial or replaced transcripts', (t) => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'dashboard-session-'));
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  const file = path.join(dir, 'session.jsonl');
  const header = JSON.stringify({ padding: 'x'.repeat(9000), payload: { cwd: '/work/café' } });
  let kind = 'task_started';
  let tailReads = 0;
  function poll(previous) {
    return sessionSnapshot(file, fs.statSync(file), previous, () => {
      tailReads++;
      return [{ type: 'event_msg', payload: { type: kind } }];
    });
  }
  fs.writeFileSync(file, header.slice(0, 200));
  let result = poll();
  assert.equal(result.title, 'session');
  fs.appendFileSync(file, header.slice(200) + '\n');
  result = poll(result);
  assert.equal(result.title, 'café');
  assert.equal(result.kind, 'tool');
  assert.equal(poll(result), result);
  assert.equal(tailReads, 2);
  fs.writeFileSync(file, JSON.stringify({ payload: { cwd: '/work/replacement' } }) + '\n');
  kind = 'turn_aborted';
  result = poll(result);
  assert.equal(result.title, 'replacement');
  assert.equal(result.kind, 'done');
});
