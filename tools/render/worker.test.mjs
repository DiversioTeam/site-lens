// Opt-in browser integration exercise. All pages, assets and error paths are
// synthetic and hosted on loopback. The ordinary Go suite needs no browser.
import test from 'node:test';
import assert from 'node:assert/strict';
import { createServer } from 'node:http';
import { once } from 'node:events';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { execFile } from 'node:child_process';
import { promisify } from 'node:util';
import { mkdtemp, readFile, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { chromium } from 'playwright';

const run = promisify(execFile);
const root = fileURLToPath(new URL('../../',import.meta.url));
const worker = fileURLToPath(new URL('worker.mjs',import.meta.url));
const axe = process.env.SITE_LENS_TEST_AXE === '1';

async function serve(t, handler) {
  const server = createServer(handler);
  server.listen(0, '127.0.0.1');
  await once(server,'listening');
  t.after(() => server.close());
  return 'http://127.0.0.1:' + server.address().port;
}

test('browser parity, isolated requests, optional worker and replay', {timeout:120000}, async t => {
  const dir = await mkdtemp(join(tmpdir(),'lens-render-'));
  t.after(() => rm(dir,{recursive:true,force:true}));
  let outside = 0;
  const other = await serve(t,(_,res)=>{outside++;res.end('out of scope');});
  const requests = [];
  const paths = ['/ssr','/client','/empty','/consent','/hydration','/blocked','/navigation','/reduction',
    '/enhancement','/download','/nosniff','/limit'];
  const origin = await serve(t,(req,res)=>{
    requests.push([req.method,req.url,req.headers.cookie]);
    function send(type,content) {
      res.writeHead(200,{'Content-Type':type,'Set-Cookie':'private=session-fixture'});
      res.end(content);
    }
    if (req.url==='/robots.txt') return send('text/plain','User-agent: *\nDisallow: /denied.js\n');
    if (req.url==='/llms.txt') return send('text/plain','# Example');
    if (req.url==='/data/public/message') return send('text/plain','A useful addition.');
    if (req.url==='/mistyped.js') {
      res.setHeader('X-Content-Type-Options','nosniff');
      return send('text/plain','document.title="This code must never run"');
    }
    if (req.url==='/download') {
      res.setHeader('Content-Disposition','attachment; filename="example.html"');
      return send('text/html','<script src="/never"></script>');
    }
    if (req.url==='/heavy.png') return send('image/png','x'.repeat(4097));
    if (req.url==='/app.js') return send('application/javascript',`
      document.title = 'Rendered page';
      document.querySelector('link[rel=canonical]').href='/client';
      document.querySelector('meta[name=robots]').content='noindex';
      document.querySelector('main').innerHTML='<p>JavaScript-only checkout example</p><a href="/new">New</a><img src="data:image/gif;base64,R0lGODlhAQABAIAAAAUEBA==">';
      const block = document.createElement('script');
      block.type='application/ld+json';block.textContent='{"@type":"Article"}'; document.head.appendChild(block);
    `);
    const content={
      '/':paths.map(p=>'<a href="'+p+'">Page</a>').join(''),
      '/ssr':'<h1>Server document</h1><p>Same content.</p><button></button>',
      '/client':'<script src="/app.js" defer></script>',
      '/empty':'<div id="root"></div>',
      '/consent':'<dialog open>Manage cookie consent</dialog>',
      '/hydration':'<h1>Before</h1><script>console.error("Hydration failed for private-fixture")</script>',
      '/blocked':'<script src="/denied.js"></script><script src="/excluded.js"></script><script src="'+other+'/external.js"></script><script>fetch("/never",{method:"POST"}).catch(()=>{});fetch("/data/private").catch(()=>{});</script>',
      '/enhancement':'<p>Server message</p><script>fetch("/data/public/message").then(r=>r.text()).then(text=>{document.querySelector("main").append(text)})</script>',
      '/nosniff':'<p>Content</p><script src="/mistyped.js"></script>',
      '/limit':'<p>With image</p><img src="/heavy.png">',
      '/navigation':'<p>Navigation</p><script>history.replaceState(null,"","/unrequested")</script>',
      '/reduction':'<p id="old">Server-only material</p><script>document.querySelector("#old").remove()</script>',
    }[req.url];
    if (content===undefined) {res.writeHead(404);res.end();return;}
    send('text/html; charset=utf-8','<!doctype html><html lang="en"><head><title>Example page</title><meta name="robots" content="index"><link rel="canonical" href="/"></head><body><main>'+content+'</main></body></html>');
  });
  const bin = join(dir,'lens');
  await run('go',['build','-o',bin,'./cmd/site-lens'],{cwd:root,env:{...process.env,GOPROXY:'off'}});
  const db = join(dir,'crawl.db');
  const siteLens = async (...args) => (await run(bin,['--db',db,...args],{cwd:dir,maxBuffer:8*1024*1024})).stdout;
  const plan = join(dir,'render.json');
  const config=join(dir,'settings.json');
  await writeFile(config,JSON.stringify({crawl:{filters:{exclude:[{type:'path',pattern:'/excluded.js'}]}}}));
  await writeFile(plan,JSON.stringify({version:1,path_prefixes:paths,data_prefixes:['/data/public'],max_pages:paths.length,max_bytes:4096,settle_ms:250,axe}));
  await siteLens('--config',config,'crawl','run',origin+'/','--render-plan',plan,'--render-worker',worker,'--max-urls',String(paths.length+1),'--depth','1','--delay','0');
  const query=async id=>JSON.parse(await siteLens('query','--run',id,'--render','--read-only','--format','json')).rendering;
  const first=await query('1');
  const rows=Object.fromEntries(first.pages.map(p=>[new URL(p.url).pathname,p]));
  assert.equal(first.pages.length,paths.length);
  const reasons=Object.fromEntries(Object.entries(rows).map(([key,r])=>[key,r.reason]));
  console.log('Fixture decisions',reasons);
  assert.equal(reasons['/ssr'],'unchanged');
  assert.equal(reasons['/empty'],'empty_shell');
  assert.equal(reasons['/consent'],'consent_overlay');
  assert.equal(reasons['/hydration'],'hydration_error');
  assert.equal(reasons['/blocked'],'dependency_unavailable');
  assert.equal(reasons['/navigation'],'navigation_blocked');
  assert.equal(reasons['/reduction'],'empty_shell');
  assert.equal(reasons['/enhancement'],'enhanced');
  assert.equal(reasons['/download'],'attachment');
  assert.equal(reasons['/limit'],'resource_limit');
  assert.equal(reasons['/nosniff'],'dependency_unavailable');
  assert.equal(rows['/nosniff'].source.title_hash,rows['/nosniff'].dom.title_hash);
  assert.equal(requests.filter(r=>r[1]==='/data/public/message').length,1);
  const csr=rows['/client'];
  assert.equal(csr.status,'observed');
  assert.equal(csr.source.noindex,false);
  assert.equal(csr.dom.noindex,true);
  assert.deepEqual(csr.changes,['title','canonical','meta_robots','main_text','links','media','structured_data']);
  assert.equal(requests.filter(r=>r[1]==='/app.js').length,1);
  assert.equal(requests.filter(r=>r[1]==='/client').length,1);
  assert.equal(outside,0);
  assert(!requests.some(r=>r[0]!=='GET'||r[2]!==undefined||['/new','/never','/denied.js','/excluded.js','/data/private'].includes(r[1])));
  assert(!/session-fixture|private-fixture|JavaScript-only checkout example/.test(JSON.stringify(first)));
  const report=JSON.parse(await siteLens('report','generate','--run','1','--format','json','--read-only','--re-eval'));
  assert.deepEqual(report.rendering,first);
  assert.equal(report.coverage.noindex_pages,0);
  if (axe) {
    assert(rows['/ssr'].axe.findings.some(f=>f.rule==='button-name'));
    assert.equal(report.experience.axe_states.length,first.pages.filter(p=>p.status==='observed' && p.axe).length);
  }
  await writeFile(plan,JSON.stringify({version:1,path_prefixes:['/ssr'],timeout_ms:1800,ready_selector:'#never'}));
  for (const script of [worker,join(dir,'absent.mjs')]) {
    await siteLens('crawl','run',origin+'/ssr','--render-plan',plan,'--render-worker',script,'--max-urls','1','--delay','0');
  }
  assert.equal((await query('2')).pages[0].reason,'timeout');
  assert.equal((await query('3')).pages[0].reason,'worker_unavailable');
  await siteLens('crawl','run',origin+'/ssr','--max-urls','1','--delay','0');
  const old=JSON.parse(await siteLens('report','generate','--run','4','--format','json','--read-only'));
  assert(!old.rendering);
  assert.equal(old.coverage.saved_html_pages,1);
  await rm(plan);
  const count=requests.length;
  await siteLens('report','generate','--run','1','--out',join(dir,'bundle'),'--read-only');
  const technical=await readFile(join(dir,'bundle','technical.html'),'utf8');
  assert(technical.includes('Source and browser comparison'));
  const browser = await chromium.launch({headless:true,chromiumSandbox:true});
  try {
    const page = await browser.newPage({offline:true});
    const network=[],errors=[];
    page.on('request', request => { if (/^https?:/.test(request.url())) network.push(request.url()); });
    page.on('pageerror', err => errors.push(err.message));
    for (const name of ['stakeholder.html','technical.html']) {
      await page.goto(pathToFileURL(join(dir,'bundle',name)).href);
      if (name === 'technical.html') {
        assert.equal(await page.locator('#rendering tbody tr').count(), paths.length);
        assert.equal(await page.locator('#experience').count(), axe ? 1 : 0);
      }
      for (const width of [320,390,720,1440]) {
        await page.setViewportSize({width,height:844});
        assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), name+' overflows at '+width);
      }
      if (axe) {
        const {collectAxe} = await import('../experience/axe.mjs');
        const scan = await collectAxe(page,'report');
        assert.deepEqual(scan.findings.filter(f=>f.result==='violation').map(f=>f.rule), [],name);
      }
    }
    assert.deepEqual(network,[]);
    assert.deepEqual(errors,[]);
  } finally {
    await browser.close();
  }
  assert.equal(requests.length,count);
});
