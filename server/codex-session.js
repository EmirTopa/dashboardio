'use strict';

const fs = require('node:fs');
const path = require('node:path');

function readFolder(file) {
  const chunks = [];
  const fd = fs.openSync(file, 'r');
  try {
    const buffer = Buffer.allocUnsafe(8192);
    for (;;) {
      const count = fs.readSync(fd, buffer, 0, buffer.length, null);
      if (!count) break;
      const bytes = buffer.subarray(0, count);
      const newline = bytes.indexOf(10);
      chunks.push(Buffer.from(newline < 0 ? bytes : bytes.subarray(0, newline)));
      if (newline >= 0) break;
    }
  } finally {
    fs.closeSync(fd);
  }
  try {
    const cwd = JSON.parse(Buffer.concat(chunks).toString('utf8')).payload?.cwd;
    return typeof cwd === 'string' ? path.basename(cwd) : '';
  } catch {
    return '';
  }
}

// Only derived display fields survive a poll. Idle and approval timers are evaluated by the caller.
function sessionSnapshot(file, stat, previous, readTail) {
  if (previous && previous.size === stat.size && previous.mtimeMs === stat.mtimeMs &&
      previous.ctimeMs === stat.ctimeMs && previous.ino === stat.ino) return previous;

  const title = readFolder(file) || 'session';
  let kind = 'working';
  for (const record of readTail(file, 256 * 1024)) {
    if (record?.type !== 'event_msg') continue;
    switch (record.payload?.type) {
      case 'task_complete':
      case 'turn_aborted': kind = 'done'; break;
      case 'task_started': kind = 'tool'; break;
    }
  }
  return { title, kind, size: stat.size, mtimeMs: stat.mtimeMs, ctimeMs: stat.ctimeMs, ino: stat.ino };
}

module.exports = { sessionSnapshot };
