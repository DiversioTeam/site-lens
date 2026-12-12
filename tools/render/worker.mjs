// One process, one fresh browser, one page. Only the Go broker performs GETs.
// stdout is exclusively the versioned newline-delimited protocol.
import readline from 'node:readline';
import { createRequire } from 'node:module';
import { once } from 'node:events';

const version = 1;
const send = record => process.stdout.write(JSON.stringify({ version, ...record }) + '\n');
const input = readline.createInterface({ input: process.stdin, terminal: false });
const pending = new Map();
let started = false;
let finished = false;
let browser;

input.on('line', line => {
  const message = JSON.parse(line);
  if (!started) {
    started = true;
    void run(message);
    return;
  }
  const deliver = pending.get(message.id);
  if (deliver) {
    pending.delete(message.id);
    deliver(message);
  }
});
input.on('close', async () => {
  if (!finished) {
    if (browser) await browser.close().catch(() => {});
    process.exit(1);
  }
});

async function run(job) {
  let response = { kind: 'error', reason: 'worker_unavailable' };
  try {
    const { chromium } = await import('playwright');
    const playwright = createRequire(import.meta.url)('playwright/package.json').version;
    if (job.version !== version || playwright !== '1.66.0') {
      response.reason = 'version_mismatch';
      return;
    }
    const p = job.plan;
    browser = await chromium.launch({
      chromiumSandbox: true, headless: true, timeout: p.timeout_ms,
      args: ['--disable-background-networking', '--disable-extensions', '--disable-quic',
        '--host-resolver-rules=MAP * ~NOTFOUND', '--force-webrtc-ip-handling-policy=disable_non_proxied_udp'],
    });
    if (browser.version() !== '160.0.8195.19') {
      response.reason = 'version_mismatch';
      return;
    }
    response.reason = 'worker_failure';
    const context = await browser.newContext({
      offline: true, acceptDownloads: false, serviceWorkers: 'block',
      permissions: [], locale:p.locale, timezoneId:'UTC',
      viewport: {width:p.width, height:p.height}, reducedMotion:'reduce',
    });
    const page = await context.newPage();
    const diagnostics = new Set();
    let resources = 0;
    let initial = true;
    const origin = new URL(job.url).origin;
    let takingSnapshot = false;
    context.on('page', popup => {
      if (popup !== page) {
        diagnostics.add('blocked_action');
        void popup.close().catch(() => {});
      }
    });
    await context.routeWebSocket('**/*', ws => {
      diagnostics.add('blocked_action');
      void ws.close().catch(() => {});
    });
    page.on('dialog', dialog => void dialog.dismiss().catch(() => {}));
    page.on('download', download => void download.cancel().catch(() => {}));
    const hydration = /hydrat(?:e|ed|ing|ion).{0,120}(?:fail|mismatch|error|did not match|didn't match)|minified react error #(?:418|423|425)/i;
    page.on('pageerror', error => diagnostics.add(hydration.test(error.message) ? 'hydration_error' : 'script_error'));
    page.on('console', event => {
      if (['error','warning'].includes(event.type()) && hydration.test(event.text())) diagnostics.add('hydration_error');
      if (event.type() === 'error' && /refused to (?:execute|load|apply)|strict MIME type checking|violates the following Content Security Policy/i.test(event.text())) {
        diagnostics.add('dependency_unavailable');
      }
    });
    page.on('requestfailed', req => {
      if (['script','stylesheet','fetch','xhr'].includes(req.resourceType())) diagnostics.add('dependency_unavailable');
    });
    await context.route('**/*', async route => {
      const req = route.request();
      try {
        if (initial && req.isNavigationRequest() && req.frame() === page.mainFrame() && req.method() === 'GET') {
          initial = false;
          // Additional restrictions do not relax the original response CSP.
          const csp = [...(job.csp || []), "object-src 'none'; frame-src 'none'; worker-src 'none'; form-action 'none'"];
          return await route.fulfill({status:200, body:Buffer.from(job.source,'base64'),
            headers:{'content-type':job.content_type || 'text/html; charset=utf-8','content-security-policy':csp.join(', ')}});
        }
        const resource = req.resourceType();
        if (req.isNavigationRequest() && req.frame() === page.mainFrame()) diagnostics.add('navigation_blocked');
        const critical = ['script','stylesheet','fetch','xhr'].includes(resource);
        const block = async reason => {
          diagnostics.add(reason);
          if (critical) diagnostics.add('dependency_unavailable');
          await route.abort('blockedbyclient');
        };
        if (takingSnapshot || req.isNavigationRequest() || req.method() !== 'GET' ||
            new URL(req.url()).origin !== origin || req.url().length > 8192 ||
            !['script','stylesheet','image','font','media','fetch','xhr'].includes(resource)) {
          return await block('blocked_action');
        }
        if (resources >= p.max_resources) return await block('resource_limit');
        const id = ++resources;
        const result = new Promise(resolve => pending.set(id, resolve));
        send({kind:'asset', id, resource, url:req.url()});
        const reply = await result;
        if (!reply.allowed) return await block(reply.limited ? 'resource_limit' : 'blocked_action');
        await route.fulfill({status:200, contentType:reply.content_type || 'application/octet-stream',
          headers:reply.nosniff ? {'x-content-type-options':'nosniff'} : {},
          body:Buffer.from(reply.body || '','base64')});
      } catch {
        if (!takingSnapshot) diagnostics.add('dependency_unavailable');
        await route.abort().catch(() => {});
      }
    });
    page.setDefaultTimeout(p.timeout_ms);
    await page.goto(job.url, {waitUntil:'domcontentloaded'});
    if (p.ready_selector) await page.locator(p.ready_selector).first().waitFor({state:'visible'});
    if (p.settle_ms) await page.waitForTimeout(p.settle_ms);
    takingSnapshot = true;
    if (pending.size) diagnostics.add('dependency_unavailable');
    const final = new URL(page.url());
    if (final.origin !== origin || final.pathname !== new URL(job.url).pathname || final.search !== new URL(job.url).search) {
      response.reason = 'navigation_blocked';
      return;
    }
    const overlay = await page.locator('dialog[open], [role="dialog"], [aria-modal="true"]').evaluateAll(nodes =>
      nodes.some(n => n.getClientRects().length && /cookie|consent|privacy preferences/i.test(n.innerText || '')));
    if (overlay) diagnostics.add('consent_overlay');
    // Reject oversized snapshots before crossing the browser protocol.
    // The Go side independently checks the byte bound on the result.
    const dom = await page.evaluate(() => {
      const html = document.documentElement.outerHTML;
      const cap = 4 * 1024 * 1024;
      return typeof html === 'string' && html.length <= cap && new TextEncoder().encode(html).length <= cap ? html : null;
    });
    if (!dom || Buffer.byteLength(dom) > 4*1024*1024) {
      response.reason = 'document_limit';
      return;
    }
    let axe;
    if (p.axe) {
      try {
        const {collectAxe} = await import('../experience/axe.mjs');
        axe = await collectAxe(page,'initial');
      } catch {diagnostics.add('axe_unavailable');}
    }
    response = {kind:'result', browser:browser.version(), playwright, diagnostics:[...diagnostics].sort(), axe,
      dom:Buffer.from(dom).toString('base64')};
  } catch (err) {
    if (err.name === 'TimeoutError') response.reason = 'timeout';
  } finally {
    if (browser) await browser.close().catch(() => {});
    finished = true;
    if (!send(response)) await once(process.stdout,'drain');
    input.close();
    process.stdin.unref();
  }
}
