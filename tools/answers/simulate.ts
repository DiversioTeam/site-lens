// Optional local simulation process. Go produces the retrieval artifact
// before this job and checks the citations again after it exits.
import { createHash } from 'node:crypto';
import { open, mkdir, writeFile, readFile } from 'node:fs/promises';
import { request } from 'node:http';
import { join } from 'node:path';
import { parseArgs } from 'node:util';
import type { Draft } from './baml_client/types';

const sha = (data: Buffer | string) => createHash('sha256').update(data).digest('hex');
const control = new AbortController();
for (const name of ['SIGINT', 'SIGTERM'] as const) process.on(name, () => control.abort());
class Failure extends Error {}
function requireThat(ok: unknown, reason = 'invalid_response'): asserts ok {
  if (!ok) throw new Failure(reason);
}
async function input(file: string): Promise<Buffer> {
  const f = await open(file, 'r');
  try {
    const info = await f.stat();
    requireThat(info.isFile() && info.size > 0 && info.size <= 16 * 1024 * 1024, 'invalid_input');
    const bytes = Buffer.alloc(info.size);
    let offset = 0;
    while (offset < bytes.length) {
      const part = await f.read(bytes, offset, bytes.length - offset, null);
      requireThat(part.bytesRead > 0, 'invalid_input');
      offset += part.bytesRead;
    }
    return bytes;
  } finally {
    await f.close();
  }
}
function numberOption(
  value: string | undefined,
  defaultValue: number,
  min: number,
  max: number,
): number {
  const n = value === undefined ? defaultValue : Number(value);
  requireThat(Number.isSafeInteger(n) && n >= min && n <= max, 'invalid_options');
  return n;
}
const sensitive =
  /https?:\/\/\S+|(?:^|\s)\/\/\S+|\b[\w.+-]+@[\w.-]+\.[a-z]{2,}\b|(?:\b(?:bearer|api[_-]?key|password|token|secret|session|signature|authorization)\s*[:= ]+[^\s,]+)|(?:\+?\d[ \d().-]{8,}\d)|[?&#;][^\s=?&;#]+=[^\s&#;]*/gi;
const scrub = (text: string) => text.replace(sensitive, '[redacted]');
function safeText(s: unknown, limit: number): s is string {
  return (
    typeof s === 'string' &&
    !!s.trim() &&
    Buffer.byteLength(s) <= limit &&
    !/[\x00-\x08\x0b\x0c\x0e-\x1f\x7f]/.test(s) &&
    scrub(s) === s
  );
}
type Passage = { url: string; text: string };
type Job = { id: string; query: string; locale: string; available: boolean; sources: Passage[] };
function jobsFrom(panel: any, report: any, split: string, repeats: number): Job[] {
  requireThat(
    panel.version === 1 && Array.isArray(panel.questions) && Array.isArray(report.results),
    'invalid_input',
  );
  const [group, ...duplicates] = report.results.filter(
    (v: any) => v.method === 'bm25' && v.split === split,
  );
  requireThat(
    group &&
      !duplicates.length &&
      Array.isArray(group.trials) &&
      group.trials.length * repeats <= 500,
    'invalid_benchmark',
  );
  const expected = new Set<string>();
  for (const q of panel.questions) {
    if (q.split !== split) continue;
    requireThat(
      /^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$/.test(q.id) &&
        /^[A-Za-z]{2,8}(?:-[A-Za-z0-9]{1,8})*$/.test(q.locale),
      'invalid_panel',
    );
    for (const text of [q.query, ...(q.paraphrases || [])]) {
      requireThat(safeText(text, 1024), 'unsafe_question');
      expected.add(JSON.stringify([q.id, q.locale, text]));
    }
  }
  const jobs: Job[] = [];
  for (const row of group.trials) {
    requireThat(
      expected.delete(JSON.stringify([row.id, row.locale, row.query])) &&
        typeof row.available === 'boolean',
      'panel_mismatch',
    );
    const sources: Passage[] = [];
    for (const hit of row.top || []) {
      if (sources.length === 3) break;
      const p = hit.passage;
      if (!p || p.excluded || typeof p.text !== 'string') continue;
      requireThat(
        sha(p.text) === p.sha256 && (p.locale || 'und').toLowerCase() === row.locale.toLowerCase(),
        'invalid_evidence',
      );
      const url = new URL(hit.url);
      // Only retain query-free references in this first local worker.
      if (
        !['http:', 'https:'].includes(url.protocol) ||
        url.username ||
        url.password ||
        url.search ||
        url.hash ||
        hit.url.includes('?') ||
        hit.url.includes('#') ||
        Buffer.byteLength(hit.url) > 4096
      )
        continue;
      const text = scrub(p.text);
      if (text.trim() && Buffer.byteLength(text) <= 4096) sources.push({ url: hit.url, text });
    }
    jobs.push({
      id: row.id,
      query: row.query,
      locale: row.locale,
      available: row.available,
      sources,
    });
  }
  requireThat(jobs.length > 0 && expected.size === 0, 'panel_mismatch');
  return jobs;
}

// BAML builds and parses the typed exchange. This transport never follows
// redirects or takes a host, path, headers or tool instructions from input.
function exchange(port: number, body: string, signal: AbortSignal): Promise<string> {
  return new Promise((resolve, reject) => {
    const req = request(
      {
        hostname: '127.0.0.1',
        port,
        path: '/v1/chat/completions',
        method: 'POST',
        agent: false,
        signal,
        headers: { 'content-type': 'application/json', 'content-length': Buffer.byteLength(body) },
      },
      (res) => {
        if (res.statusCode !== 200) {
          res.destroy();
          reject(new Failure((res.statusCode || 0) >= 500 ? 'outage' : 'invalid_response'));
          return;
        }
        const chunks: Buffer[] = [];
        let bytes = 0;
        res.on('data', (buf: Buffer) => {
          bytes += buf.length;
          if (bytes > 65536) {
            reject(new Failure('invalid_response'));
            res.destroy();
            return;
          }
          chunks.push(buf);
        });
        res.on('error', () => reject(new Failure('outage')));
        res.on('end', () => resolve(Buffer.concat(chunks).toString('utf8')));
      },
    );
    req.on('error', () => reject(new Failure('outage')));
    req.end(body);
  });
}

function toTrial(d: Draft, job: Job) {
  requireThat(
    typeof d.abstain === 'boolean' && Array.isArray(d.citations) && typeof d.answer === 'string',
  );
  if (d.abstain) {
    requireThat(!d.answer.trim() && !d.citations.length);
    return { status: 'abstained' };
  }
  requireThat(safeText(d.answer, 4096) && d.citations.length >= 1 && d.citations.length <= 3);
  const seen = new Set<string>();
  const citations = d.citations.map((c) => {
    const p = job.sources[c.index - 1];
    requireThat(
      Number.isSafeInteger(c.index) &&
        p &&
        safeText(c.claim, 1024) &&
        d.answer.includes(c.claim) &&
        safeText(c.span, 2048) &&
        p.text.includes(c.span) &&
        !c.span.includes('[redacted]'),
    );
    const item = { url: p.url, claim: c.claim, span: c.span };
    const key = JSON.stringify(item);
    requireThat(!seen.has(key));
    seen.add(key);
    return item;
  });
  return { status: 'answered', answer: d.answer, citations };
}

async function main() {
  const options = Object.fromEntries(
    [
      'questions',
      'benchmark',
      'out',
      'port',
      'model',
      'split',
      'repeat',
      'timeout-ms',
      'duration-ms',
      'max-calls',
      'max-bytes',
      'retries',
    ].map((k) => [k, { type: 'string', multiple: true }]),
  );
  const parsed = parseArgs({ options: options as any, strict: true, allowPositionals: false })
    .values as Record<string, string[]>;
  const arg: Record<string, string> = {};
  for (const [key, list] of Object.entries(parsed)) {
    requireThat(list.length === 1, 'duplicate_option');
    arg[key] = list[0];
  }
  const { questions, benchmark, out, model } = arg;
  const split = arg.split ?? 'holdout';
  requireThat(
    questions &&
      benchmark &&
      out &&
      model &&
      /^[A-Za-z0-9][A-Za-z0-9._:/+-]{0,127}$/.test(model) &&
      !model.includes('://') &&
      !model.includes('..') &&
      ['holdout', 'development'].includes(split),
    'invalid_options',
  );
  const port = numberOption(arg.port, 0, 1024, 65535);
  const repeats = numberOption(arg.repeat, 2, 1, 10);
  const timeout = numberOption(arg['timeout-ms'], 15000, 50, 60000);
  const duration = numberOption(arg['duration-ms'], 120000, 100, 900000);
  const maxCalls = numberOption(arg['max-calls'], 30, 1, 500);
  const maxBytes = numberOption(arg['max-bytes'], 512 * 1024, 1, 4 * 1024 * 1024);
  const retries = numberOption(arg.retries, 0, 0, 2);
  const panel = await input(questions),
    reportBytes = await input(benchmark);
  const report = JSON.parse(reportBytes.toString());
  requireThat(
    sha(panel) === report.panel_sha256 && Number.isSafeInteger(report.run_id) && report.run_id > 0,
    'panel_mismatch',
  );
  const jobs = jobsFrom(JSON.parse(panel.toString()), report, split, repeats);

  // Never pass provider credentials, tracer credentials or application
  // configuration to the generated runtime. BAML logging is disabled.
  for (const name of Object.keys(process.env)) {
    if (!['PATH', 'HOME', 'TMPDIR', 'SystemRoot'].includes(name)) delete process.env[name];
  }
  process.env.BAML_LOG = 'off';
  process.env.SITE_LENS_ENDPOINT = 'http://127.0.0.1:' + port + '/v1';
  process.env.SITE_LENS_MODEL = model;
  const prompt = await readFile(new URL('baml_src/answer.baml', import.meta.url));
  const { getBamlFiles } = await import('./baml_client/inlinedbaml.ts');
  const files = getBamlFiles();
  requireThat(
    Object.keys(files).length === 1 && files['answer.baml'] === prompt.toString(),
    'regenerate_client',
  );
  const { b, version } = await import('./baml_client/index.ts');
  requireThat(version === '0.226.3', 'regenerate_client');
  await mkdir(out, { mode: 0o700 });
  const deadline = AbortSignal.timeout(duration);
  let calls = 0,
    spent = 0;
  const log: object[] = [],
    trials: object[] = [];
  for (const job of jobs) {
    const numbered = job.sources.map(({ text }, i) => ({ index: i + 1, text }));
    const req = await b.request.AnswerQuestion(job.query, job.locale, JSON.stringify(numbered));
    const data = req.body.json();
    requireThat(
      data.model === model &&
        Array.isArray(data.messages) &&
        data.messages.length === 2 &&
        data.messages.every(
          (m: any, i: number) =>
            m.role === (i ? 'user' : 'system') && typeof m.content === 'string',
        ),
      'unexpected_prompt',
    );
    const wire = JSON.stringify({
      model,
      temperature: 0,
      max_tokens: 480,
      messages: data.messages.map((m: any) => ({ role: m.role, content: m.content })),
    });
    const bytes = Buffer.byteLength(wire);
    for (let repeat = 1; repeat <= repeats; repeat++) {
      const base = {
        id: job.id,
        query: job.query,
        locale: job.locale,
        intent: job.id,
        kind: 'simulated',
        source: 'baml-local',
        provider: 'local',
        surface: 'local-answer',
        mode: 'bm25',
        model,
        mention: 'unknown',
        repeat,
        recorded_at: new Date().toISOString(),
      };
      let outcome: any;
      for (let attempt = 1; attempt <= retries + 1; attempt++) {
        const started = performance.now();
        let sent = false;
        const timer = AbortSignal.timeout(timeout);
        try {
          if (control.signal.aborted) throw new Failure('cancelled');
          if (!job.available) throw new Failure('unavailable');
          if (deadline.aborted || calls >= maxCalls || spent + bytes > maxBytes)
            throw new Failure('budget_exhausted');
          calls++;
          spent += bytes;
          sent = true;
          const response = await exchange(
            port,
            wire,
            AbortSignal.any([timer, deadline, control.signal]),
          );
          const parsed = JSON.parse(response);
          const message = parsed.choices?.[0]?.message;
          requireThat(
            (!('model' in parsed) || parsed.model === model) &&
              (!('finish_reason' in parsed.choices[0]) ||
                parsed.choices[0].finish_reason === 'stop') &&
              parsed.choices.length === 1 &&
              message?.role === 'assistant' &&
              !message.tool_calls &&
              !message.function_call &&
              typeof message.content === 'string',
          );
          const strict = JSON.parse(message.content);
          const typed = b.parse.AnswerQuestion(message.content);
          requireThat(
            typeof strict.abstain === 'boolean' &&
              typeof strict.answer === 'string' &&
              Array.isArray(strict.citations),
          );
          outcome = toTrial(typed, job);
        } catch (err) {
          const failure = control.signal.aborted
            ? 'cancelled'
            : deadline.aborted
              ? 'budget_exhausted'
              : timer.aborted
                ? 'timeout'
                : err instanceof Failure
                  ? err.message
                  : 'invalid_response';
          outcome = { status: 'failed', failure };
        }
        log.push({
          id: job.id,
          wording_sha256: sha(job.query),
          repeat,
          attempt,
          status: outcome.status,
          failure: outcome.failure,
          elapsed_ms: Math.round(performance.now() - started),
          request_bytes: sent ? bytes : 0,
        });
        if (!['timeout', 'outage'].includes(outcome.failure)) break;
      }
      trials.push({ ...base, ...outcome });
    }
  }
  const encoded =
    JSON.stringify({
      version: 1,
      engine: 'baml',
      engine_version: version,
      function: 'AnswerQuestion',
      model,
      split,
      panel_sha256: sha(panel),
      benchmark_sha256: sha(reportBytes),
      prompt_sha256: sha(prompt),
      budget: {
        max_calls: maxCalls,
        max_bytes: maxBytes,
        timeout_ms: timeout,
        duration_ms: duration,
        retries,
      },
      calls,
      request_bytes: spent,
      attempts: log,
    }) + '\n';
  const recording =
    JSON.stringify({
      version: 1,
      run_id: report.run_id,
      panel_sha256: sha(panel),
      worker: { version: '1.0.0', prompt_sha256: sha(prompt), log_sha256: sha(encoded) },
      trials,
    }) + '\n';
  requireThat(Buffer.byteLength(recording) <= 16 * 1024 * 1024, 'recording_too_large');
  await writeFile(join(out, 'attempts.json'), encoded, { flag: 'wx', mode: 0o600 });
  await writeFile(join(out, 'answers.json'), recording, { flag: 'wx', mode: 0o600 });
  console.log(
    'Simulation complete · ' +
      trials.length +
      ' trials · ' +
      calls +
      ' local calls · ' +
      spent +
      ' request bytes',
  );
  if (control.signal.aborted) process.exitCode = 130;
}
main().catch((err) => {
  console.error(
    'Simulation failed · ' +
      (err instanceof Failure
        ? err.message
        : 'check local files, generated client, options and new output directory'),
  );
  process.exitCode = 1;
});
