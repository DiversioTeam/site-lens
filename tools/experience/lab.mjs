import { execFile } from 'node:child_process';
import { promisify } from 'node:util';
import { fileURLToPath } from 'node:url';
import { join, resolve } from 'node:path';
import { mkdir, mkdtemp, readFile, readdir, writeFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { chromium } from 'playwright';
import { fixture } from './fixture.mjs';
import { collectAxe } from './axe.mjs';

const run = promisify(execFile);
const destination = resolve(process.argv[2] || 'results');
const chrome = process.env.CHROME_PATH;
if (!chrome)
  throw new Error('Set CHROME_PATH to the absolute path of the pinned Chromium headless shell');
await mkdir(destination, { mode: 0o700 });
const work = await mkdtemp(join(tmpdir(), 'site-lens-lab-'));
const { server, origin, routes } = await fixture();

function diagnosticData(lhr) {
  const diagnostics = [];
  const audits = lhr.audits;
  const warn = (ids, label) => {
    if (ids.some((id) => typeof audits[id]?.score === 'number' && audits[id].score < 1))
      diagnostics.push(label);
  };
  warn(['unsized-images', 'image-delivery-insight'], 'images');
  warn(['bootup-time', 'unused-javascript', 'mainthread-work-breakdown'], 'scripts');
  warn(['cls-culprits-insight', 'layout-shifts'], 'layout_shift');
  warn(['render-blocking-insight', 'render-blocking-resources'], 'blocking_resources');
  return diagnostics;
}

try {
  const version = (await run(chrome, ['--version'])).stdout.trim().match(/\d+\.\d+\.\d+\.\d+/)?.[0];
  if (version !== '160.0.8195.19') throw new Error('Expected Playwright Chromium 160.0.8195.19');
  const evidence = { version: 1, collected_at: new Date().toISOString(), lab: [], axe: [] };
  // Optional capture binds synthetic observations to their own fresh database.
  if (process.argv[3]) {
    await run(
      resolve(process.argv[3]),
      [
        '--db',
        join(destination, 'fixture.db'),
        'crawl',
        'run',
        origin + routes[0],
        '--max-urls',
        '2',
        '--depth',
        '1',
        '--delay',
        '0',
      ],
      { timeout: 30000 },
    );
  }
  const browser = await chromium.launch({ headless: true, executablePath: chrome });
  try {
    const page = await browser.newPage({ serviceWorkers: 'block' });
    await page.route('**/*', (route) =>
      new URL(route.request().url()).origin === origin ? route.continue() : route.abort(),
    );
    for (const path of routes) {
      const url = origin + path;
      await page.goto(url);
      evidence.axe.push({ url, ...(await collectAxe(page)) });
      await page.locator('#open').click();
      evidence.axe.push({ url, ...(await collectAxe(page, 'modal-open')) });
    }
  } finally {
    await browser.close();
  }

  const flags = [
    '--disable-background-networking',
    '--disable-sync',
    '--disable-component-update',
    '--no-first-run',
    '--proxy-server=http://127.0.0.1:9',
    '--proxy-bypass-list=127.0.0.1',
  ].join(' ');
  const config = {
    ci: {
      collect: {
        method: 'node',
        chromePath: chrome,
        url: routes.map((path) => origin + path),
        numberOfRuns: 3,
        settings: {
          onlyCategories: ['performance'],
          chromeFlags: flags,
          saveAssets: true,
          enableErrorReporting: false,
        },
      },
    },
  };
  const cfg = join(work, 'config.json');
  await writeFile(cfg, JSON.stringify(config));
  const cli = fileURLToPath(new URL('node_modules/@lhci/cli/src/cli.js', import.meta.url));
  const { stdout } = await run(process.execPath, [cli, 'collect', '--config=' + cfg], {
    cwd: work,
    env: { PATH: process.env.PATH, HOME: work, TMPDIR: work, CHROME_PATH: chrome, CI: '1' },
    timeout: 360000,
  });
  console.log(stdout);
  const dir = join(work, '.lighthouseci');
  const names = (await readdir(dir)).filter((f) => /^lhr-.*\.json$/.test(f)).sort();
  const reports = await Promise.all(
    names.map(async (f) => JSON.parse(await readFile(join(dir, f), 'utf8'))),
  );
  for (const path of routes) {
    const url = origin + path;
    const samples = reports.filter((r) => r.finalDisplayedUrl === url || r.finalUrl === url);
    if (samples.length !== 3 || samples.some((r) => r.runtimeError))
      throw new Error('Expected three successful local navigations per page');
    const values = samples.map((r) => {
      const read = (id) => {
        const n = r.audits[id]?.numericValue;
        if (!Number.isFinite(n)) throw new Error('Missing lab metric ' + id);
        return n;
      };
      return {
        lcp_ms: read('largest-contentful-paint'),
        tbt_ms: read('total-blocking-time'),
        cls: read('cumulative-layout-shift'),
      };
    });
    const resources = new Map();
    for (const report of samples) {
      for (const item of report.audits['network-requests']?.details?.items ?? []) {
        const target = new URL(item.url);
        const kind = { '/app.js': 'script', '/blocking.css': 'stylesheet', '/chart.svg': 'image' }[
          target.pathname
        ];
        if (target.origin !== origin || !kind || !Number.isInteger(item.transferSize)) continue;
        const key = target.origin + target.pathname;
        const previous = resources.get(key)?.max_bytes ?? 0;
        resources.set(key, { url: key, kind, max_bytes: Math.max(previous, item.transferSize) });
      }
    }
    evidence.lab.push({
      url,
      template: path.slice(1, -1),
      form_factor: samples[0].configSettings.formFactor,
      resources: [...resources.values()].sort((a, b) => a.url.localeCompare(b.url)),
      lighthouse_version: samples[0].lighthouseVersion,
      browser_version: version,
      budgets: { lcp_ms: 2500, tbt_ms: 200, cls: 0.1 },
      runs: values,
      diagnostics: [...new Set(samples.flatMap(diagnosticData))].sort(),
    });
  }
  await writeFile(join(destination, 'experience.json'), JSON.stringify(evidence, null, 2) + '\n', {
    flag: 'wx',
    mode: 0o600,
  });
  console.log('Saved local observations in', destination);
} finally {
  server.close();
  await rm(work, { recursive: true, force: true });
}
