// A tiny static file server for website/public, for the checks only.
// It gzips text files, like GitHub Pages does, so the sizes the checks see are
// the sizes a visitor downloads. It only listens on 127.0.0.1.
import http from 'node:http';
import fs from 'node:fs';
import path from 'node:path';
import zlib from 'node:zlib';

const TYPES = {
  '.html': 'text/html; charset=utf-8', '.css': 'text/css; charset=utf-8',
  '.js': 'text/javascript; charset=utf-8', '.svg': 'image/svg+xml', '.json': 'application/json',
  '.xml': 'application/xml', '.txt': 'text/plain; charset=utf-8',
  '.webp': 'image/webp', '.avif': 'image/avif', '.png': 'image/png', '.jpg': 'image/jpeg',
  '.woff2': 'font/woff2', '.mp4': 'video/mp4', '.webm': 'video/webm', '.ico': 'image/x-icon',
};
const COMPRESS = new Set(['.html', '.css', '.js', '.svg', '.json', '.xml', '.txt']);

// opts.lighthouseCsp: Lighthouse reads robots.txt with a fetch() from inside the page, which the page's own
// Content-Security-Policy (connect-src 'none') blocks, so its robots.txt audit always fails. For the Lighthouse
// run only, the served copy of the page says connect-src 'self'. Nothing else in the page changes, and the
// robots.txt file itself is checked separately in run.mjs.
export function serve(dir, opts = {}) {
  const root = path.resolve(dir);
  const log = []; // every request path, so a check can look at what loaded
  const server = http.createServer((req, res) => {
    let p;
    try { p = decodeURIComponent(new URL(req.url, 'http://x').pathname); } catch { p = '/'; }
    log.push(p);
    if (p.endsWith('/')) p += 'index.html';
    const file = path.join(root, p);
    if (file !== root && !file.startsWith(root + path.sep)) { res.writeHead(403).end(); return; }
    fs.readFile(file, (err, buf) => {
      if (err) {
        const nf = path.join(root, '404.html');
        const body = fs.existsSync(nf) ? fs.readFileSync(nf) : Buffer.from('not found');
        res.writeHead(404, { 'content-type': 'text/html; charset=utf-8' }).end(body);
        return;
      }
      const ext = path.extname(file).toLowerCase();
      const headers = { 'content-type': TYPES[ext] || 'application/octet-stream', 'cache-control': 'max-age=600' };
      if (opts.lighthouseCsp && ext === '.html') {
        buf = Buffer.from(buf.toString('utf8').replace("connect-src 'none'", "connect-src 'self'"));
      }
      if (COMPRESS.has(ext) && /\bgzip\b/.test(req.headers['accept-encoding'] || '')) {
        buf = zlib.gzipSync(buf, { level: 9 });
        headers['content-encoding'] = 'gzip';
      }
      headers['content-length'] = buf.length;
      res.writeHead(200, headers).end(buf);
    });
  });
  return new Promise((resolve) => {
    server.listen(0, '127.0.0.1', () => {
      const { port } = server.address();
      resolve({ url: `http://127.0.0.1:${port}/`, origin: `http://127.0.0.1:${port}`, log, close: () => new Promise((r) => server.close(r)) });
    });
  });
}
