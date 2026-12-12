import { createServer } from 'node:http';
import { once } from 'node:events';

// A fixed local fixture, never a proxy. There are no external resources,
// forms that submit, user-provided URLs, analytics beacons or live services.
export async function fixture() {
  const routes = new Set(['/control/', '/shifted/']);
  const server = createServer((req, res) => {
    res.setHeader('Cache-Control', 'no-store');
    res.setHeader(
      'Content-Security-Policy',
      "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; form-action 'none'; frame-src 'none'; connect-src 'none'",
    );
    function reply(type, body) {
      res.setHeader('Content-Type', type);
      res.end(body);
    }
    if (req.url === '/robots.txt') return reply('text/plain', 'User-agent: *\nAllow: /\n');
    if (req.url === '/llms.txt') return reply('text/plain', '# Local test');
    if (req.url === '/chart.svg') {
      return setTimeout(
        () =>
          reply(
            'image/svg+xml',
            '<svg xmlns="http://www.w3.org/2000/svg" width="300" height="220"><rect width="100%" height="100%" fill="navy"/></svg>',
          ),
        300,
      );
    }
    if (req.url === '/blocking.css')
      return setTimeout(() => reply('text/css', 'main{color:#15242e;}'), 180);
    if (req.url === '/app.js')
      return reply(
        'application/javascript',
        `
      document.querySelector('#open').addEventListener('click', () => document.querySelector('dialog').showModal());
      document.querySelector('#close').addEventListener('click', () => document.querySelector('dialog').close());
    `,
      );
    if (!routes.has(req.url)) {
      res.statusCode = 404;
      return res.end();
    }
    const bad = req.url === '/shifted/';
    reply(
      'text/html; charset=utf-8',
      `<!doctype html><html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Experience fixture</title>
<style>body{font:20px/1.5 sans-serif;margin:12px;background:white;color:#202020}
main{max-width:550px;margin:auto}img{display:block}button,input{min-height:44px;min-width:44px}
dialog{max-width:280px}h1{font-size:26px}h2{font-size:22px}</style>
${bad ? '<link rel="stylesheet" href="/blocking.css">' : ''}
<script src="/app.js" defer></script></head><body><main>
<h1>Local appointment booking</h1>
<div id="notice"></div>
<img src="/chart.svg" ${bad ? '' : 'width="300" height="220" alt="Number of appointments"'} >
<h2>Choose an appointment</h2>
<p>Check availability, select a date and confirm your contact details.</p>
${bad ? '<label hidden>Contact email</label>' : '<label for="contact">Contact email</label>'}
<input type="email" id="contact">
<button type="button" id="open">Continue</button>
<dialog aria-labelledby="confirm"><h2 id="confirm">Confirm details</h2>
<button id="close" ${bad ? '' : 'aria-label="Close"'}></button></dialog>
<nav><a href="/control/">Control</a> <a href="/shifted/">Shifted</a></nav>
${bad ? '<script>setTimeout(()=>{document.querySelector("#notice").style.height="180px"},600)</script>' : ''}
</main></body></html>`,
    );
  });
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  return { server, origin: 'http://127.0.0.1:' + server.address().port, routes: [...routes] };
}
