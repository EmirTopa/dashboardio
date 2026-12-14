'use strict';

const assert = require('node:assert/strict');
const { execFile } = require('node:child_process');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { test } = require('node:test');
const { pathToFileURL } = require('node:url');
const { promisify } = require('node:util');

function findBrowser() {
  const names = process.platform === 'win32'
    ? ['chrome.exe', 'msedge.exe'] : ['chromium', 'chromium-browser', 'google-chrome', 'microsoft-edge'];
  const candidates = (process.env.PATH || '').split(path.delimiter).filter(Boolean)
    .flatMap(dir => names.map(name => path.join(dir, name)));
  for (const dir of [process.env.ProgramFiles, process.env['ProgramFiles(x86)'], process.env.LOCALAPPDATA]) {
    if (!dir) continue;
    candidates.push(path.join(dir, 'Google/Chrome/Application/chrome.exe'));
    candidates.push(path.join(dir, 'Microsoft/Edge/Application/msedge.exe'));
  }
  return candidates.find(candidate => fs.existsSync(candidate));
}

function mockDashboard() {
  const fixture = window.dashboardFixture = {
    stats: { hw: { source: 'lhm', cooling: { fans: [{ key: 'pump', name: 'Pump', rpm: 800 }], temps: [] } } },
  };
  window.matchMedia = () => ({ matches: false });
  window.requestAnimationFrame = callback => { fixture.frame = callback; return 1; };
  window.cancelAnimationFrame = () => { fixture.frame = null; };
  const setTimeout = window.setTimeout;
  window.setTimeout = (callback, delay) => {
    if (delay === 2000) fixture.poll = callback;
    else if (delay === 250) fixture.save = callback;
    else return setTimeout(callback, delay);
  };
  window.XMLHttpRequest = class {
    open(method, route) { this.method = method; this.route = route; }
    setRequestHeader() {}
    send(body) {
      if (this.method === 'POST') fixture.layout = JSON.parse(body);
      this.status = 200;
      this.responseText = JSON.stringify(this.route === '/api/stats' ? fixture.stats : { rev: 1 });
      this.onload();
    }
  };
}

function checkBrowserLayout() {
  const fixture = window.dashboardFixture;
  const select = selector => document.querySelector(selector);
  const check = (value, message) => { if (!value) throw new Error(message); };
  try {
    select('#gear').click();
    check(document.body.classList.contains('editing'), 'The gear did not open the layout editor');

    const selector = 'b[data-item="cool.pump"]';
    const reading = select(selector);
    check(reading.textContent === '800 rpm', 'The fixture did not render the pump');
    reading.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true }));
    fixture.stats.hw.cooling.fans[0].rpm = 1200;
    fixture.poll();
    fixture.frame(performance.now() + 250);
    const rpm = parseInt(reading.textContent, 10);
    check(reading === select(selector), 'The animation replaced the active cooling reading');
    check(rpm > 800 && rpm < 1200, 'The pump did not display an interpolated reading');
    reading.dispatchEvent(new PointerEvent('pointerup', { bubbles: true }));
    reading.click();
    fixture.save();
    check(reading.classList.contains('item-hidden') && fixture.layout.hiddenItems.includes('cool.pump'), 'The cooling click was not saved');
    fixture.frame(performance.now() + 600);
    check(reading.textContent === '1200 rpm' && reading.classList.contains('item-hidden'), 'The next frame lost the edit');

    check(!select('#sizegrp, #edgegrp, #mongrp'), 'A desktop-only control remains in the browser');
    select('#ram .cvis').click();
    check(select('#ram').classList.contains('is-hidden'), 'The hide-card control did not work');
    const target = select('#gpu').getBoundingClientRect();
    const destination = { clientX: target.right - 5, clientY: target.bottom - 5, bubbles: true };
    select('#cpu .handle').dispatchEvent(new PointerEvent('pointerdown', { bubbles: true }));
    window.dispatchEvent(new PointerEvent('pointerup', destination));
    fixture.save();
    check(fixture.layout.order[0] === 'gpu' && fixture.layout.hidden.includes('ram'), 'The card edits were not saved');

    select('#reset').click();
    fixture.save();
    check(fixture.layout.order[0] === 'cpu' && !fixture.layout.hidden.length && !fixture.layout.hiddenItems.length, 'Reset did not restore the layout');
    select('#done').click();
    check(!document.body.classList.contains('editing'), 'Done did not close the layout editor');
    document.body.dataset.dashboardTest = 'passed';
  } catch (error) {
    document.body.dataset.dashboardTest = error.message;
  }
}

test('browser layout edits work while cooling readings animate', { timeout: 30000 }, async t => {
  const browser = findBrowser();
  if (!browser) return t.skip('Chromium browser unavailable');
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'dashboard-browser-'));
  t.after(() => fs.rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 }));
  const source = fs.readFileSync(path.join(__dirname, '../server/public/index.html'), 'utf8');
  const fixture = source.replace('<script>', `<script>(${mockDashboard})();</script>\n<script>`)
    .replace('</body>', `<script>(${checkBrowserLayout})();</script>\n</body>`);
  const page = path.join(dir, 'index.html');
  fs.writeFileSync(page, fixture);
  const { stdout } = await promisify(execFile)(browser, [
    '--headless', '--disable-background-networking', '--disable-gpu', '--no-first-run', '--window-size=1280,900',
    `--user-data-dir=${path.join(dir, 'profile')}`, '--dump-dom', pathToFileURL(page).href,
  ], { timeout: 20000, windowsHide: true });
  const result = stdout.match(/data-dashboard-test="([^"]+)"/);
  assert.equal(result?.[1], 'passed', result?.[1] || 'The browser fixture did not complete');
});
