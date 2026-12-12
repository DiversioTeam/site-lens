import { createHash } from 'node:crypto';
import axe from 'axe-core';

// Keep user-controlled markup and selector text out of the result. Use
// axe's installed metadata to identify criteria instead of trusting page text.
const criteria = new Map(
  axe.getRules().map(({ ruleId, tags }) => [
    ruleId,
    tags
      .flatMap((tag) => {
        const match = /^wcag([1-4])([1-5])(\d{1,2})$/.exec(tag);
        return match ? [match.slice(1).join('.')] : [];
      })
      .sort(),
  ]),
);

export async function collectAxe(page, state = 'initial') {
  if (!/^[a-z][a-z0-9_-]{0,39}$/.test(state)) throw new Error('Invalid accessibility state');
  await page.evaluate(axe.source);
  const result = await page.evaluate(async () => {
    const scan = await globalThis.axe.run(document, {
      runOnly: {
        type: 'tag',
        values: ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22a', 'wcag22aa'],
      },
      iframes: false,
      resultTypes: ['violations', 'incomplete'],
    });
    const rows = [];
    for (const [list, outcome] of [
      [scan.violations, 'violation'],
      [scan.incomplete, 'needs_review'],
    ]) {
      for (const rule of list) {
        for (const node of rule.nodes) {
          if (rows.length >= 2000) throw new Error('Too many accessibility nodes');
          rows.push({
            id: rule.id,
            impact: node.impact,
            outcome,
            target: JSON.stringify(node.target).slice(0, 4096),
          });
        }
      }
    }
    return { rows, passed: scan.passes.length };
  });
  const groups = new Map();
  for (const { id, impact, outcome, target } of result.rows) {
    if (!criteria.has(id)) throw new Error('Unknown axe rule');
    const component = createHash('sha256').update(target).digest('hex').slice(0, 24);
    const key = [id, component, outcome].join('/');
    const finding = groups.get(key) || {
      rule: id,
      component,
      criteria: criteria.get(id),
      impact: ['minor', 'moderate', 'serious', 'critical'].includes(impact) ? impact : 'unknown',
      result: outcome,
      nodes: 0,
    };
    finding.nodes++;
    groups.set(key, finding);
  }
  return {
    state,
    version: axe.version,
    passed_rules: result.passed,
    findings: [...groups.keys()].sort().map((key) => groups.get(key)),
  };
}
