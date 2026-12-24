// A loopback recipe registry for the CLI tests: serves an index.json built
// around one pack fixture plus the fixture archive itself.
//
// Usage: node mock-registry.mjs <pack-zip-path>
// Prints "READY <port>" on stdout once listening; serves until killed.
//
// It runs as its own process because the tests drive facet with spawnSync,
// which blocks this process's event loop — a server in the test process
// could never answer while a facet call is running.
import http from 'node:http';
import fs from 'node:fs';
import crypto from 'node:crypto';

const [zipPath] = process.argv.slice(2);
if (!zipPath) {
  console.error('usage: node mock-registry.mjs <pack-zip-path>');
  process.exit(2);
}
const archive = fs.readFileSync(zipPath);
const sha256 = crypto.createHash('sha256').update(archive).digest('hex');

const server = http.createServer((req, res) => {
  if (req.url === '/index.json') {
    const base = `http://127.0.0.1:${server.address().port}`;
    res.writeHead(200, { 'Content-Type': 'application/json' });
    res.end(JSON.stringify({
      schema_version: 1,
      packs: [{
        id: 'launch-kinetic', version: '0.2.0', title: 'Launch Kinetic',
        summary: 'Kinetic typography for launch reels.', license: 'Apache-2.0',
        archive_url: `${base}/packs/launch-kinetic.zip`, sha256, size_bytes: archive.length,
        recipes: [{
          id: 'kinetic-title', pack: 'launch-kinetic', version: '0.2.0',
          title: 'Kinetic Title', summary: 'Big type that punches in.',
          contract: 'hyperframes', tags: ['kinetic', 'title'], shapes: ['hero_title'],
          default_fps: 30, license: 'Apache-2.0',
        }],
      }],
    }));
  } else if (req.url === '/packs/launch-kinetic.zip') {
    res.writeHead(200, { 'Content-Type': 'application/zip' });
    res.end(archive);
  } else {
    res.writeHead(404);
    res.end();
  }
});
server.listen(0, '127.0.0.1', () => {
  process.stdout.write(`READY ${server.address().port}\n`);
});
