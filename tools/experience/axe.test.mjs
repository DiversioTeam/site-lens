import { test } from 'node:test';
import assert from 'node:assert/strict';
import { chromium } from 'playwright';
import { collectAxe } from './axe.mjs';
import { fixture } from './fixture.mjs';

test('initial and modal accessibility stay separate and selector text is not exported', async (t) => {
  const { server, origin } = await fixture();
  t.after(() => server.close());
  const browser = await chromium.launch({ headless: true });
  t.after(() => browser.close());
  const page = await browser.newPage();
  await page.route('**/*', (route) =>
    new URL(route.request().url()).origin === origin ? route.continue() : route.abort(),
  );
  await page.goto(origin + '/shifted/');
  const initial = await collectAxe(page);
  const labels = initial.findings.filter((item) => item.rule === 'label');
  assert.ok(labels.length && labels[0].criteria.includes('4.1.2'));
  assert.ok(initial.findings.some((item) => item.rule === 'image-alt'));
  assert.ok(!initial.findings.some((item) => item.rule === 'button-name'));
  await page.locator('#open').click();
  const modal = await collectAxe(page, 'modal-open');
  assert.ok(modal.findings.some((item) => item.rule === 'button-name'));
  assert.doesNotMatch(
    JSON.stringify([initial, modal]),
    /#contact|#close|Contact email|127\.0\.0\.1|<input/i,
  );
  await page.goto(origin + '/control/');
  const control = await collectAxe(page);
  assert.ok(!control.findings.some((item) => item.rule === 'label' || item.rule === 'image-alt'));
});
