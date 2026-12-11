// PC stats dashboard server.
// Serves public/index.html and /api/stats, which merges:
//   - hardware sensors from LibreHardwareMonitor's local web server (falls back to os/nvidia-smi)
//   - Claude Code usage: limits from Anthropic's OAuth usage endpoint + token totals from local transcripts
//   - Codex usage: rate limits + token totals from local rollout logs
// Secrets never leave this process: only derived numbers are returned to clients.
'use strict';

const http = require('http');
const fs = require('fs');
const path = require('path');
const os = require('os');
const net = require('net');
const { execFile } = require('child_process');

const PORT = Number(process.env.PORT || 8787);
// Localhost only by default: the API exposes session titles and folder names. Set HOST=0.0.0.0 to share on your LAN.
const HOST = process.env.HOST || '127.0.0.1';
const LHM_URL = process.env.LHM_URL || 'http://127.0.0.1:8085/data.json';
const HOME = os.homedir();
// Claude Code's usage endpoint is unofficial; override the User-Agent if it ever starts rejecting this one.
const CLAUDE_UA = process.env.CLAUDE_USER_AGENT || 'claude-code/2.1.34';
const CLAUDE_DIR = path.join(HOME, '.claude');
const CODEX_DIR = path.join(HOME, '.codex');
const PUBLIC_DIR = path.join(__dirname, 'public');
const INDEX_FILE = path.join(PUBLIC_DIR, 'index.html');
// Dashboard layout (card order, hidden cards/stats), shared by the desktop strip and any browser view.
const LAYOUT_FILE = process.env.LAYOUT_FILE ||
  path.join(process.env.LOCALAPPDATA || path.join(HOME, '.config'), 'PcDashboard', 'layout.json');
const CARD_IDS = ['cpu', 'gpu', 'ram', 'net', 'cool', 'claude', 'codex', 'sessions'];
// Network adapter to show, as a regex on its LHM name. Empty = the adapter that moved the most data.
const NIC_RE = process.env.NIC ? new RegExp(process.env.NIC, 'i') : null;

// ---------------------------------------------------------------- helpers
function getJson(url, headers, timeoutMs) {
  return new Promise((resolve, reject) => {
    const mod = url.startsWith('https:') ? require('https') : http;
    const req = mod.get(url, { headers: headers || {}, timeout: timeoutMs || 3000 }, (res) => {
      let body = '';
      res.setEncoding('utf8');
      res.on('data', (c) => { body += c; });
      res.on('end', () => {
        if (res.statusCode < 200 || res.statusCode >= 300) {
          const e = new Error('HTTP ' + res.statusCode); e.status = res.statusCode; return reject(e);
        }
        try { resolve(JSON.parse(body)); } catch (e) { reject(e); }
      });
    });
    req.on('timeout', () => req.destroy(new Error('timeout')));
    req.on('error', reject);
  });
}

function num(v) {
  if (v === null || v === undefined) return null;
  if (typeof v === 'number') return isFinite(v) ? v : null;
  const m = String(v).replace(',', '.').match(/-?\d+(\.\d+)?/);
  return m ? parseFloat(m[0]) : null;
}

function startOfLocalDay(t) { const d = new Date(t); d.setHours(0, 0, 0, 0); return d.getTime(); }

function walkFiles(dir, filter, out) {
  out = out || [];
  let entries;
  try { entries = fs.readdirSync(dir, { withFileTypes: true }); } catch (e) { return out; }
  for (const e of entries) {
    const p = path.join(dir, e.name);
    if (e.isDirectory()) walkFiles(p, filter, out);
    else if (filter(p)) out.push(p);
  }
  return out;
}

// Incrementally reads appended lines of a file (append-only logs).
const tails = new Map(); // file -> { offset, partial }
function readNewLines(file, onLine) {
  let st;
  try { st = fs.statSync(file); } catch (e) { tails.delete(file); return; }
  let t = tails.get(file);
  if (!t || st.size < t.offset) { t = { offset: 0, partial: '' }; tails.set(file, t); }
  if (st.size === t.offset) return;
  const fd = fs.openSync(file, 'r');
  try {
    const CHUNK = 4 * 1024 * 1024;
    while (t.offset < st.size) {
      const len = Math.min(CHUNK, st.size - t.offset);
      const buf = Buffer.alloc(len);
      fs.readSync(fd, buf, 0, len, t.offset);
      t.offset += len;
      const text = t.partial + buf.toString('utf8');
      const lines = text.split('\n');
      t.partial = lines.pop();
      for (const l of lines) if (l) onLine(l);
    }
  } finally { fs.closeSync(fd); }
}

// ---------------------------------------------------------------- hardware
let cpuPrev = null;
function osCpuLoad() {
  const cpus = os.cpus();
  let idle = 0, total = 0;
  for (const c of cpus) { for (const k in c.times) total += c.times[k]; idle += c.times.idle; }
  let load = null;
  if (cpuPrev) { const dt = total - cpuPrev.total; if (dt > 0) load = 100 * (1 - (idle - cpuPrev.idle) / dt); }
  cpuPrev = { idle, total };
  return load;
}

function nvidiaSmi() {
  return new Promise((resolve) => {
    execFile('nvidia-smi', ['--query-gpu=name,utilization.gpu,temperature.gpu,memory.used,memory.total,power.draw,fan.speed,clocks.gr',
      '--format=csv,noheader,nounits'], { timeout: 3000, windowsHide: true }, (err, out) => {
      if (err || !out) return resolve(null);
      const f = out.split('\n')[0].split(',').map((s) => s.trim());
      resolve({ name: f[0], load: num(f[1]), temp: num(f[2]), memUsed: num(f[3]), memTotal: num(f[4]),
        power: num(f[5]), fan: num(f[6]), clock: num(f[7]), hotspot: null });
    });
  });
}

// Flatten LHM's tree into sensors keyed by SensorId, e.g. /amdcpu/0/temperature/2.
function flattenLhm(root) {
  const sensors = [];
  (function walk(n, hwName) {
    const kids = n.Children || [];
    if (!kids.length) {
      if (n.SensorId) {
        const parts = n.SensorId.split('/'); // ['', hwType, idx..., sensorType, n]
        const type = (n.Type || parts[parts.length - 2] || '').toLowerCase();
        // Value is display text with a scaled unit ("504 KB/s", "3.1 MB/s"); RawValue is always B/s.
        const value = type === 'throughput' && n.RawValue != null ? num(n.RawValue) : num(n.Value);
        sensors.push({ id: n.SensorId, hwKey: parts.slice(0, parts.length - 2).join('/'), hw: hwName, type, name: n.Text, value });
      }
      return;
    }
    const isHw = /\/(cpu|nvidia|ati|amd|intel|ram|hdd|nic|mainboard|chip|nvme|ssd)[^/]*\.png$/i.test(n.ImageURL || '') && !/computer\.png$/i.test(n.ImageURL || '');
    for (const k of kids) walk(k, isHw ? n.Text : hwName);
  })(root, null);
  return sensors;
}

function find(list, type, names) {
  for (const nm of names) {
    const s = list.find((x) => x.type === type && x.value !== null && (nm instanceof RegExp ? nm.test(x.name) : x.name === nm));
    if (s) return s.value;
  }
  return null;
}

// One adapter, not a sum: VPN and virtual adapters (WSL, Hyper-V) carry the same traffic again.
function readNet(nicS) {
  const keys = Array.from(new Set(nicS.map((s) => s.hwKey)));
  const nics = keys.map((k) => {
    const d = nicS.filter((s) => s.hwKey === k);
    return { name: d[0].hw, down: find(d, 'throughput', ['Download Speed']), up: find(d, 'throughput', ['Upload Speed']),
      moved: (find(d, 'data', ['Data Downloaded']) || 0) + (find(d, 'data', ['Data Uploaded']) || 0) };
  }).filter((n) => n.down !== null || n.up !== null);
  if (!nics.length) return null;
  const pick = (NIC_RE && nics.find((n) => NIC_RE.test(n.name || ''))) || nics.reduce((a, n) => (n.moved > a.moved ? n : a));
  return { name: pick.name, down: pick.down, up: pick.up };
}

// Motherboard / AIO fans and board temperatures. Names come from LHM, so renaming a sensor there renames it here.
// A header that has never spun is empty; one that spun before and reads 0 now is a stopped fan or pump, so keep showing it.
const fansSeen = new Set();
function readCooling(sensors) {
  const key = (s) => s.id.replace(/[^a-z0-9]/gi, '').toLowerCase().slice(0, 40);
  const fans = sensors.filter((s) => s.type === 'fan' && !/^\/gpu-/.test(s.id) && s.value !== null)
    .filter((s) => { if (s.value > 0) fansSeen.add(s.id); return fansSeen.has(s.id); })
    .map((s) => ({ key: key(s), name: s.name, rpm: s.value }));
  const temps = sensors.filter((s) => s.type === 'temperature' && /^\/(lpc|mainboard|motherboard)\//.test(s.id) && s.value !== null && s.value > 0 && s.value < 150)
    .map((s) => ({ key: key(s), name: s.name, temp: s.value }));
  return fans.length || temps.length ? { fans, temps } : null;
}

let lhmFailUntil = 0;
async function readHardware() {
  const out = { source: 'os', cpu: {}, gpu: {}, ram: {}, drives: [], net: null, cooling: null };
  const fallbackLoad = osCpuLoad();
  let sensors = null;
  if (Date.now() > lhmFailUntil) {
    try { sensors = flattenLhm(await getJson(LHM_URL, null, 4000)); out.source = 'lhm'; }
    catch (e) { out.lhmError = e.message; lhmFailUntil = Date.now() + 10000; }
  }

  if (sensors) {
    const cpuS = sensors.filter((s) => /^\/(amdcpu|intelcpu)\//.test(s.id));
    const gpuS = sensors.filter((s) => /^\/gpu-(nvidia|amd|intel)\/0\//.test(s.id));
    const ramS = sensors.filter((s) => /^\/ram\//.test(s.id));
    const diskS = sensors.filter((s) => /^\/(hdd|nvme|ssd)\//.test(s.id));
    const clocks = cpuS.filter((s) => s.type === 'clock' && /^Core #\d+ \(Effective\)$/.test(s.name) && s.value);
    out.cpu = {
      name: cpuS.length ? cpuS[0].hw : null,
      load: find(cpuS, 'load', ['CPU Total']),
      temp: find(cpuS, 'temperature', ['Core (Tctl/Tdie)', 'CPU Package', 'Core (Tdie)', 'Core (Tctl)', /./]),
      power: find(cpuS, 'power', ['Package', 'CPU Package']),
      clock: clocks.length ? clocks.reduce((a, s) => a + s.value, 0) / clocks.length : find(cpuS, 'clock', [/^Core #/]),
    };
    out.gpu = {
      name: gpuS.length ? gpuS[0].hw : null,
      load: find(gpuS, 'load', ['GPU Core']),
      temp: find(gpuS, 'temperature', ['GPU Core']),
      hotspot: find(gpuS, 'temperature', ['GPU Hot Spot']),
      memUsed: find(gpuS, 'smalldata', ['GPU Memory Used']),
      memTotal: find(gpuS, 'smalldata', ['GPU Memory Total']),
      power: find(gpuS, 'power', ['GPU Package', 'GPU Power']),
      fan: find(gpuS, 'control', [/fan/i]),
      clock: find(gpuS, 'clock', ['GPU Core']),
    };
    out.ram = {
      load: find(ramS, 'load', ['Memory']),
      used: find(ramS, 'data', ['Memory Used']),
      avail: find(ramS, 'data', ['Memory Available']),
    };
    const keys = Array.from(new Set(diskS.map((s) => s.hwKey)));
    out.drives = keys.map((k) => {
      const d = diskS.filter((s) => s.hwKey === k);
      return { name: d[0].hw, temp: find(d, 'temperature', ['Temperature', 'Composite Temperature', /./]), used: find(d, 'load', ['Used Space']),
        read: find(d, 'throughput', ['Read Rate']), write: find(d, 'throughput', ['Write Rate']) };
    }).filter((d) => d.temp !== null);
    out.net = readNet(sensors.filter((s) => /^\/nic\//.test(s.id)));
    out.cooling = readCooling(sensors);
  }
  if (out.cpu.load == null) out.cpu.load = fallbackLoad;
  if (!out.cpu.name) out.cpu.name = os.cpus()[0].model.trim();
  if (out.ram.used == null) {
    out.ram.used = (os.totalmem() - os.freemem()) / 1073741824;
    out.ram.avail = os.freemem() / 1073741824;
  }
  out.ram.total = os.totalmem() / 1073741824;
  if (out.ram.load == null) out.ram.load = 100 * out.ram.used / out.ram.total;
  if (out.gpu.load == null || out.gpu.temp == null) {
    const smi = await nvidiaSmi();
    if (smi) for (const k in smi) if (out.gpu[k] == null) out.gpu[k] = smi[k];
  }
  return out;
}

// ---------------------------------------------------------------- Claude Code
// Token totals from transcripts (deduplicated: a message is logged once per content block with the same usage).
const claudeSeen = new Map(); // key -> { t, tokens, out, model }
function scanClaudeTranscripts() {
  const cutoff = Date.now() - 8 * 86400000;
  const files = walkFiles(path.join(CLAUDE_DIR, 'projects'), (p) => {
    if (!p.endsWith('.jsonl')) return false;
    try { return fs.statSync(p).mtimeMs > cutoff; } catch (e) { return false; }
  });
  for (const f of files) {
    readNewLines(f, (line) => {
      if (line.indexOf('"usage"') < 0) return;
      let o; try { o = JSON.parse(line); } catch (e) { return; }
      const m = o.message; if (!m || !m.usage || o.type !== 'assistant') return;
      const key = (m.id || '') + ':' + (o.requestId || '');
      const u = m.usage;
      const t = Date.parse(o.timestamp);
      if (!isFinite(t)) return;
      claudeSeen.set(key, {
        t, model: m.model || '?',
        input: (u.input_tokens || 0), output: (u.output_tokens || 0),
        cacheW: (u.cache_creation_input_tokens || 0), cacheR: (u.cache_read_input_tokens || 0),
      });
    });
  }
  const old = Date.now() - 8 * 86400000;
  for (const [k, v] of claudeSeen) if (v.t < old) claudeSeen.delete(k);
}

function sumClaude(since) {
  const s = { input: 0, output: 0, cacheW: 0, cacheR: 0, messages: 0 };
  for (const v of claudeSeen.values()) if (v.t >= since) {
    s.input += v.input; s.output += v.output; s.cacheW += v.cacheW; s.cacheR += v.cacheR; s.messages++;
  }
  s.total = s.input + s.output + s.cacheW + s.cacheR;
  return s;
}

// Limits from Anthropic's OAuth usage endpoint. Token is read fresh, never refreshed or forwarded.
let claudeLimits = { at: 0, data: null, error: null };
function readClaudeToken() {
  try {
    const c = JSON.parse(fs.readFileSync(path.join(CLAUDE_DIR, '.credentials.json'), 'utf8'));
    const o = c.claudeAiOauth || {};
    if (!o.accessToken) return { error: 'no token' };
    if (o.expiresAt && Number(o.expiresAt) < Date.now()) return { error: 'limits: login stale, run `claude` in a terminal' };
    return { token: o.accessToken };
  } catch (e) { return { error: 'no credentials file' }; }
}

async function refreshClaudeLimits() {
  if (Date.now() - claudeLimits.at < 60000) return;
  claudeLimits.at = Date.now();
  const tk = readClaudeToken();
  if (tk.error) { claudeLimits.error = tk.error; return; }
  try {
    const r = await getJson('https://api.anthropic.com/api/oauth/usage', {
      Accept: 'application/json',
      Authorization: 'Bearer ' + tk.token,
      'anthropic-beta': 'oauth-2025-04-20',
      'User-Agent': CLAUDE_UA,
    }, 10000);
    const win = (w) => (w && w.utilization != null) ? { pct: Number(w.utilization), resetsAt: w.resets_at ? Date.parse(w.resets_at) : null } : null;
    claudeLimits.data = {
      fiveHour: win(r.five_hour), sevenDay: win(r.seven_day),
      sevenDayOpus: win(r.seven_day_opus), sevenDaySonnet: win(r.seven_day_sonnet),
      extra: r.extra_usage && r.extra_usage.is_enabled ? { pct: num(r.extra_usage.utilization) } : null,
      fetchedAt: Date.now(),
    };
    claudeLimits.error = null;
  } catch (e) {
    claudeLimits.error = e.status === 401 ? 'limits: login stale, run `claude` in a terminal' : ('limits unavailable: ' + e.message);
  }
}

// ---------------------------------------------------------------- Codex
const codexFiles = new Map(); // file -> { lastTotal, events: [{t, tokens}], limits, limitsAt }
function scanCodex() {
  const cutoff = Date.now() - 8 * 86400000;
  const files = walkFiles(path.join(CODEX_DIR, 'sessions'), (p) => {
    if (!/rollout-.*\.jsonl$/.test(p)) return false;
    try { return fs.statSync(p).mtimeMs > cutoff; } catch (e) { return false; }
  });
  for (const f of files) {
    let st = codexFiles.get(f);
    if (!st) { st = { lastTotal: 0, events: [], limits: null, limitsAt: 0 }; codexFiles.set(f, st); }
    readNewLines(f, (line) => {
      if (line.indexOf('"token_count"') < 0) return;
      let o; try { o = JSON.parse(line); } catch (e) { return; }
      const p = o.payload; if (!p || p.type !== 'token_count') return;
      const t = Date.parse(o.timestamp);
      if (p.info && p.info.total_token_usage) {
        const tot = p.info.total_token_usage.total_tokens || 0;
        if (tot > st.lastTotal) { st.events.push({ t, tokens: tot - st.lastTotal }); st.lastTotal = tot; }
      }
      const limits = p.rate_limits;
      if (limits && (!limits.limit_id || limits.limit_id === 'codex') &&
          (limits.plan_type || limits.primary || limits.secondary) && t >= st.limitsAt) {
        st.limits = limits;
        st.limitsAt = t;
      }
    });
  }
  for (const f of Array.from(codexFiles.keys())) if (!files.includes(f)) codexFiles.delete(f);
}

function codexSummary() {
  const now = Date.now(), today = startOfLocalDay(now), five = now - 5 * 3600000;
  let latest = null, latestAt = 0, tokToday = 0, tok5h = 0, tokWeek = 0;
  for (const st of codexFiles.values()) {
    if (st.limits && st.limitsAt > latestAt) { latest = st.limits; latestAt = st.limitsAt; }
    for (const e of st.events) {
      if (e.t >= today) tokToday += e.tokens;
      if (e.t >= five) tok5h += e.tokens;
      if (e.t >= now - 7 * 86400000) tokWeek += e.tokens;
    }
  }
  const win = (w) => {
    if (!w || !Number.isFinite(w.used_percent)) return null;
    const resetsAt = w.resets_at ? w.resets_at * 1000 : null;
    const expired = resetsAt !== null && resetsAt < now;
    return { pct: expired ? null : w.used_percent, resetsAt, windowMinutes: w.window_minutes, reset: expired };
  };
  const windows = latest ? [win(latest.primary), win(latest.secondary)].filter(Boolean) : [];
  return {
    windows,
    fiveHour: windows.find(w => w.windowMinutes === 300) || null,
    weekly: windows.find(w => w.windowMinutes === 10080) || null,
    plan: latest?.plan_type || null,
    limitsAt: latestAt || null,
    tokens: { today: tokToday, fiveHour: tok5h, week: tokWeek },
  };
}

// ---------------------------------------------------------------- active sessions
// Reads only the tail of recently modified transcripts; reports titles, folder names and turn state, never message text.
const ACTIVE_MS = 60 * 60000;   // show sessions touched within the last hour
const STALL_MS = 90000;         // tool call pending this long → probably waiting on an approval
function readTail(file, bytes) {
  const st = fs.statSync(file);
  const len = Math.min(bytes, st.size);
  const buf = Buffer.alloc(len);
  const fd = fs.openSync(file, 'r');
  try { fs.readSync(fd, buf, 0, len, st.size - len); } finally { fs.closeSync(fd); }
  const lines = buf.toString('utf8').split('\n');
  if (len < st.size) lines.shift(); // drop partial first line
  const out = [];
  for (const l of lines) { if (!l) continue; try { out.push(JSON.parse(l)); } catch (e) { /* partial */ } }
  return out;
}
function recentFiles(dir, re, maxDepth) {
  const out = [], cutoff = Date.now() - ACTIVE_MS;
  (function walk(d, depth) {
    let ents; try { ents = fs.readdirSync(d, { withFileTypes: true }); } catch (e) { return; }
    for (const e of ents) {
      const p = path.join(d, e.name);
      if (e.isDirectory()) { if (depth < maxDepth) walk(p, depth + 1); }
      else if (re.test(e.name)) { try { const st = fs.statSync(p); if (st.mtimeMs > cutoff) out.push({ p, st }); } catch (e2) { /* gone */ } }
    }
  })(dir, 0);
  return out;
}
function sessionState(lastKind, idle) {
  if (lastKind === 'done') return 'yours';
  if (idle > 10 * 60000) return 'idle';
  if (lastKind === 'tool' && idle > STALL_MS) return 'blocked';
  return 'working';
}
const codexMeta = new Map(); // file -> cwd
function scanSessions() {
  const now = Date.now(), list = [];
  // Claude Code: ~/.claude/projects/<project>/<session>.jsonl (subagents live one level deeper)
  for (const { p, st } of recentFiles(path.join(CLAUDE_DIR, 'projects'), /\.jsonl$/, 1)) {
    let recs; try { recs = readTail(p, 512 * 1024); } catch (e) { continue; }
    let title = null, cwd = null, slug = null, last = null;
    for (const o of recs) {
      if (o.type === 'custom-title' && o.customTitle) title = o.customTitle;
      if (o.cwd) cwd = o.cwd;
      if (o.slug) slug = o.slug;
      if ((o.type === 'user' || o.type === 'assistant') && !o.isSidechain && o.message) last = o;
    }
    if (!last) continue;
    let kind = 'working';
    if (last.type === 'assistant') {
      const c = Array.isArray(last.message.content) ? last.message.content : [];
      kind = c.some((x) => x.type === 'tool_use') ? 'tool' : (last.message.stop_reason ? 'done' : 'working');
    }
    const sub = path.join(p.slice(0, -6), 'subagents');
    let agents = 0;
    try { for (const f of fs.readdirSync(sub)) { try { if (now - fs.statSync(path.join(sub, f)).mtimeMs < 60000) agents++; } catch (e) { /* gone */ } } } catch (e) { /* none */ }
    const idle = now - st.mtimeMs;
    list.push({ tool: 'claude', title: title || slug || 'session', folder: cwd ? path.basename(cwd) : '', state: sessionState(kind, idle),
      since: st.birthtimeMs || null, lastAt: st.mtimeMs, agents });
  }
  // Codex: ~/.codex/sessions/YYYY/MM/DD/rollout-*.jsonl
  for (const { p, st } of recentFiles(path.join(CODEX_DIR, 'sessions'), /^rollout-.*\.jsonl$/, 3)) {
    if (!codexMeta.has(p)) {
      let cwd = '';
      try { const head = fs.readFileSync(p, 'utf8').split('\n', 1)[0]; const o = JSON.parse(head); if (o.payload && o.payload.cwd) cwd = o.payload.cwd; } catch (e) { /* ignore */ }
      codexMeta.set(p, cwd);
    }
    let recs; try { recs = readTail(p, 256 * 1024); } catch (e) { continue; }
    let kind = 'working';
    for (const o of recs) {
      if (o.type !== 'event_msg' || !o.payload) continue;
      const t = o.payload.type;
      if (t === 'task_complete' || t === 'turn_aborted') kind = 'done';
      else if (t === 'task_started') kind = 'tool';
    }
    const cwd = codexMeta.get(p);
    const m = /rollout-(\d{4}-\d\d-\d\dT\d\d-\d\d-\d\d)/.exec(path.basename(p));
    const since = m ? Date.parse(m[1].replace(/T(\d\d)-(\d\d)-(\d\d)/, 'T$1:$2:$3')) : null;
    list.push({ tool: 'codex', title: cwd ? path.basename(cwd) : 'session', folder: '', state: sessionState(kind, now - st.mtimeMs),
      since, lastAt: st.mtimeMs, agents: 0 });
  }
  for (const k of Array.from(codexMeta.keys())) if (!fs.existsSync(k)) codexMeta.delete(k);
  const order = { blocked: 0, yours: 1, working: 2, idle: 3 };
  list.sort((a, b) => (order[a.state] - order[b.state]) || (b.lastAt - a.lastAt));
  return list;
}

// ---------------------------------------------------------------- aggregation
let usageCache = { at: 0, claude: null, codex: null };
let sessionsCache = { at: 0, list: [] };
async function readUsage() {
  if (Date.now() - usageCache.at > 15000) {
    usageCache.at = Date.now();
    try { scanClaudeTranscripts(); } catch (e) { /* keep last */ }
    try { scanCodex(); } catch (e) { /* keep last */ }
    const now = Date.now();
    usageCache.claude = {
      tokens: { today: sumClaude(startOfLocalDay(now)), fiveHour: sumClaude(now - 5 * 3600000), week: sumClaude(now - 7 * 86400000) },
    };
    usageCache.codex = codexSummary();
  }
  refreshClaudeLimits().catch(() => {});
  if (Date.now() - sessionsCache.at > 5000) {
    sessionsCache.at = Date.now();
    try { sessionsCache.list = scanSessions(); } catch (e) { /* keep last */ }
  }
  return {
    sessions: sessionsCache.list,
    claude: Object.assign({}, usageCache.claude, { limits: claudeLimits.data, limitsError: claudeLimits.error }),
    codex: usageCache.codex,
  };
}

async function stats() {
  const [hw, usage] = await Promise.all([readHardware(), readUsage()]);
  let ui = 0;
  try { ui = Math.round(fs.statSync(INDEX_FILE).mtimeMs); } catch (e) { /* missing */ }
  return Object.assign({ time: Date.now(), host: os.hostname(), uptime: os.uptime(), ui, layoutRev: layoutRev() }, { hw }, usage);
}

// ---------------------------------------------------------------- layout
function readLayout() {
  try { return JSON.parse(fs.readFileSync(LAYOUT_FILE, 'utf8')); } catch (e) { return {}; }
}
function layoutRev() { try { return Math.round(fs.statSync(LAYOUT_FILE).mtimeMs); } catch (e) { return 0; } }
function cleanLayout(o) {
  const ids = (a, ok) => (Array.isArray(a) ? a : []).filter((x) => typeof x === 'string' && ok(x)).slice(0, 64);
  const order = ids(o.order, (x) => CARD_IDS.includes(x)).filter((x, i, a) => a.indexOf(x) === i);
  return {
    order,
    hidden: ids(o.hidden, (x) => CARD_IDS.includes(x)),
    hiddenItems: ids(o.hiddenItems, (x) => /^[a-z]+\.[a-z0-9]+$/.test(x)),
  };
}
function writeAllowed(req, authority) {
  const origins = req.headersDistinct.origin;
  const origin = `http://${authority}`;
  const json = /^application\/json\s*(?:;|$)/i.test(req.headers['content-type'] || '');
  return json && origins?.length === 1 && origins[0].toLowerCase() === origin &&
    (!req.headers['sec-fetch-site'] || req.headers['sec-fetch-site'] === 'same-origin');
}
function saveLayout(req, res, authority) {
  if (!writeAllowed(req, authority)) { res.writeHead(403); return res.end(); }
  let body = '';
  req.setEncoding('utf8');
  req.on('data', (c) => { body += c; if (body.length > 8192) req.destroy(); });
  req.on('end', () => {
    let o;
    try { o = cleanLayout(JSON.parse(body)); } catch (e) { res.writeHead(400); return res.end(); }
    try {
      fs.mkdirSync(path.dirname(LAYOUT_FILE), { recursive: true });
      fs.writeFileSync(LAYOUT_FILE, JSON.stringify(o, null, 2));
    } catch (e) { res.writeHead(500); return res.end(JSON.stringify({ error: e.message })); }
    res.writeHead(200, { 'Content-Type': 'application/json', 'Cache-Control': 'no-store' });
    res.end(JSON.stringify({ rev: layoutRev(), layout: o }));
  });
}

// ---------------------------------------------------------------- http
const LOOPBACK_HOSTS = ['localhost', '127.0.0.1', '[::1]'];
const bindHost = HOST.toLowerCase();
const wildcard = bindHost === '0.0.0.0' || bindHost === '::';
const asHost = (name) => net.isIPv6(name) ? `[${name}]` : name;
const configuredHosts = new Set(LOOPBACK_HOSTS);
if (!wildcard) configuredHosts.add(asHost(bindHost));
if (!LOOPBACK_HOSTS.includes(asHost(bindHost))) {
  for (const name of (process.env.ALLOWED_HOSTS || '').split(',').map((entry) => entry.trim().toLowerCase())) {
    if (name && !/^(?:[a-z0-9](?:[a-z0-9.-]*[a-z0-9])?|\[[a-f0-9:]+\])$/.test(name)) {
      throw new Error('ALLOWED_HOSTS must contain hostnames or IP addresses without ports');
    }
    if (name) configuredHosts.add(name);
  }
}
function requestAuthority(req) {
  const hosts = req.headersDistinct.host;
  if (hosts?.length !== 1) return null;
  const authority = hosts[0].toLowerCase();
  const port = req.socket.localPort;
  const socketHost = asHost(req.socket.localAddress || '');
  const mappedHost = socketHost.startsWith('[::ffff:') ? socketHost.slice(8, -1) : '';
  // On a wildcard bind only admit the local interface that actually accepted this request.
  const allowed = wildcard ? [...configuredHosts, socketHost, mappedHost] : configuredHosts;
  for (const host of allowed) {
    if (host && (authority === `${host}:${port}` || (port === 80 && authority === host))) {
      return port === 80 ? host : authority;
    }
  }
  return null;
}

http.createServer(async (req, res) => {
  const authority = requestAuthority(req);
  if (!authority) { res.writeHead(403); return res.end(); }
  const url = req.url.split('?')[0];
  if (req.method === 'POST' && url === '/api/layout') return saveLayout(req, res, authority);
  if (req.method !== 'GET' && req.method !== 'HEAD') {
    res.writeHead(405, { Allow: url === '/api/layout' ? 'GET, HEAD, POST' : 'GET, HEAD' });
    return res.end();
  }
  if (url === '/api/layout') {
    res.writeHead(200, { 'Content-Type': 'application/json', 'Cache-Control': 'no-store' });
    return res.end(JSON.stringify({ rev: layoutRev(), layout: cleanLayout(readLayout()) }));
  }
  if (url === '/api/stats') {
    try {
      const body = JSON.stringify(await stats());
      res.writeHead(200, { 'Content-Type': 'application/json', 'Cache-Control': 'no-store' });
      return res.end(body);
    } catch (e) {
      res.writeHead(500, { 'Content-Type': 'application/json' });
      return res.end(JSON.stringify({ error: e.message }));
    }
  }
  if (url !== '/' && url !== '/index.html') { res.writeHead(404); return res.end('not found'); }
  let page;
  try {
    const expected = path.join(await fs.promises.realpath(__dirname), 'public', 'index.html');
    const resolved = await fs.promises.realpath(INDEX_FILE);
    if (resolved !== expected || !(await fs.promises.lstat(INDEX_FILE)).isFile()) {
      res.writeHead(404); return res.end('not found');
    }
    page = await fs.promises.readFile(resolved);
  } catch (e) { res.writeHead(404); return res.end('not found'); }
  res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8', 'Cache-Control': 'no-cache' });
  res.end(page);
}).listen(PORT, HOST, function () {
  console.log('pc-dashboard on http://' + asHost(HOST) + ':' + this.address().port);
});
