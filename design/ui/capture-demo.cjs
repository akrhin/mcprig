#!/usr/bin/env node
// Records design/ui/demo.gif from a running panel.
//
// Prerequisites:
//   - a panel built from the current tree, English UI, one running set in the rail;
//   - Playwright with Chromium (local node_modules or `npm root -g`);
//   - ffmpeg on PATH.
//
// Usage:
//   MCPRIG_BASE=http://127.0.0.1:9099/ node design/ui/capture-demo.cjs
//
// The script opens the first set, walks Overview -> Servers -> Tools (scrolled)
// -> Calls, and encodes the result at 1280x780. It records no secrets: the panel
// shows key prefixes only, and the script never opens the Keys tab.

const fs = require('fs');
const path = require('path');
const { execFileSync } = require('child_process');

function loadPlaywright() {
  try { return require('playwright'); } catch {
    const root = execFileSync('npm', ['root', '-g']).toString().trim();
    return require(path.join(root, 'playwright'));
  }
}

(async () => {
  const { chromium } = loadPlaywright();
  const base = process.env.MCPRIG_BASE || 'http://127.0.0.1:9099/';
  const outDir = process.env.OUT_DIR || '.tmp/demo';
  const gifPath = process.env.GIF_PATH || 'design/ui/demo.gif';
  fs.mkdirSync(outDir, { recursive: true });

  const browser = await chromium.launch();
  const context = await browser.newContext({
    viewport: { width: 1280, height: 780 },
    deviceScaleFactor: 1,
    locale: 'en-US',
    recordVideo: { dir: outDir, size: { width: 1280, height: 780 } },
  });
  const page = await context.newPage();
  await page.addInitScript(() => {
    localStorage.setItem('mcprig.lang', 'en');
    localStorage.setItem('mcprig.theme', 'default');
    localStorage.setItem('mcprig.palette', 'dark');
  });
  const video = page.video();

  await page.goto(base + '#/', { waitUntil: 'networkidle' });
  // A visible pointer, so the walkthrough reads as a person using the panel.
  await page.evaluate(() => {
    const dot = document.createElement('div');
    dot.id = 'demo-cursor';
    Object.assign(dot.style, {
      position: 'fixed', zIndex: 2147483647, width: '14px', height: '14px',
      margin: '-7px 0 0 -7px', borderRadius: '50%',
      background: 'rgba(255,255,255,.85)', border: '2px solid rgba(0,0,0,.55)',
      boxShadow: '0 0 0 2px rgba(255,255,255,.35)', pointerEvents: 'none',
    });
    document.body.appendChild(dot);
    document.addEventListener('mousemove', (e) => {
      dot.style.left = e.clientX + 'px';
      dot.style.top = e.clientY + 'px';
    }, { passive: true });
  });

  const click = async (sel) => {
    const box = await page.locator(sel).first().boundingBox();
    if (!box) throw new Error('not visible: ' + sel);
    await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2, { steps: 18 });
    await page.waitForTimeout(250);
    await page.locator(sel).first().click();
  };
  const hold = (ms) => page.waitForTimeout(ms);

  await hold(2600);                 // host overview: sets, servers, real calls
  await click('.set-item');         // open the first set
  await hold(2400);                 // set overview: servers, tools, schema size
  await click('#tabbtn-servers');
  await hold(2800);                 // real servers, health, transports, tools
  await click('#tabbtn-tools');
  await hold(900);
  await page.mouse.wheel(0, 430);   // walk down the real tool catalogue
  await hold(2600);
  await click('#tabbtn-calls');
  await hold(3200);                 // real calls with statuses

  await context.close();
  await browser.close();
  const file = await video.path();

  execFileSync('ffmpeg', [
    '-v', 'warning', '-y', '-i', file,
    '-vf', 'fps=10,scale=1280:-1:flags=lanczos,split[a][b];' +
           '[a]palettegen=max_colors=256:stats_mode=diff[p];' +
           '[b][p]paletteuse=dither=bayer:bayer_scale=5:diff_mode=rectangle',
    gifPath,
  ], { stdio: 'inherit' });
  console.log(`${gifPath}: ${(fs.statSync(gifPath).size / 1e6).toFixed(1)} MB`);
})().catch((err) => { console.error(err); process.exit(1); });
