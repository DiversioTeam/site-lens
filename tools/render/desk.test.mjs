// Opt-in UI parity test. The synthetic origin is stopped before opening
// any files. The saved CLI receipt supplies all expected control counts.
import assert from 'node:assert/strict';
import test from 'node:test';
import { execFile } from 'node:child_process';
import { mkdtemp, readFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { promisify } from 'node:util';
import { chromium } from 'playwright';

const root = fileURLToPath(new URL('../../', import.meta.url));
const run = promisify(execFile);
test('release desk works offline with only the keyboard', { timeout: 120000 }, async (t) => {
  const dir = await mkdtemp(join(tmpdir(), 'desk-flow-'));
  t.after(() => rm(dir, { recursive: true, force: true }));
  const cli = join(dir, 'site-lens');
  const demo = join(dir, 'sample');
  await run('go', ['build', '-o', cli, './cmd/site-lens'], {
    cwd: root, env: { ...process.env, GOPROXY: 'off', CGO_ENABLED: '0' },
  });
  await run('python3', ['scripts/desk-demo.py', cli, '--out', demo], { cwd: root });
  const data = JSON.parse(await readFile(join(demo, 'latest/review.json'), 'utf8'));
  const browser = await chromium.launch({ chromiumSandbox: true, headless: true });
  t.after(() => browser.close());
  const page = await browser.newPage({ offline: true });
  const requests = [], errors = [];
  page.on('request', (r) => { if (/^https?:/.test(r.url())) requests.push(r.url()); });
  page.on('pageerror', (e) => errors.push(e.message));
  for (const name of ['latest/review.html', 'summary/index.html']) {
    await page.goto(pathToFileURL(join(demo, name)).href);
    for (const width of [320, 390, 720, 1440]) {
      await page.setViewportSize({ width, height: 844 });
      assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
    }
    if (name === 'latest/review.html') {
      await page.keyboard.press('Tab');
      assert.equal(await page.evaluate(() => document.activeElement.getAttribute('href')), '#timeline');
      await page.keyboard.press('Enter');
      const focused = () => page.locator('#all').evaluate((n) => document.activeElement === n);
      for (let i = 0; i < 12 && !(await focused()); i++) await page.keyboard.press('Tab');
      assert(await focused());
      for (const mode of ['attention', 'waived', 'verified', 'all']) {
        await page.keyboard.press('ArrowRight');
        assert(await page.locator('#' + mode).isChecked());
        const expected = data.controls.filter((item) => mode === 'all' || (mode === 'attention'
          ? ['open', 'unverified'].includes(item.state) : item.state === mode));
        assert.deepEqual(await page.locator('details.control:visible').evaluateAll(
          (nodes) => nodes.map((n) => n.id)), expected.map((item) => item.control_id));
      }
      await page.keyboard.press('Tab');
      await page.keyboard.press('Enter');
      const first = page.locator('details.control').first();
      assert(await first.evaluate((n) => n.open));
      assert((await first.innerText()).includes(data.controls[0].control_id));
      await page.keyboard.press('Tab');
      await page.keyboard.press('Space');
      assert((await first.innerText()).includes('site-lens desk explain'));
    }
    if (process.env.SITE_LENS_TEST_AXE === '1') {
      const { collectAxe } = await import('../experience/axe.mjs');
      const scan = await collectAxe(page, 'desk');
      assert.deepEqual(scan.findings.filter((item) => item.result === 'violation'), []);
    }
  }
  assert.deepEqual(requests, []);
  assert.deepEqual(errors, []);
});
