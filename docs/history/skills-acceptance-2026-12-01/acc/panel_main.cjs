const { chromium } = require("playwright");
(async () => {
  const b = await chromium.launch();
  const p = await b.newPage({ viewport: { width: 1280, height: 900 }, colorScheme: "dark" });
  await p.goto("http://127.0.0.1:9280/#/set/main", { waitUntil: "networkidle" });
  await p.waitForFunction(() => document.querySelectorAll("#tabs button[data-tab]").length >= 6, null, { timeout: 8000 });
  await p.click('#tabs button[data-tab="skills"]');
  await p.waitForTimeout(700);
  const info = await p.evaluate(() => ({
    rows: [...document.querySelectorAll("#skills-body tr")].map(tr => tr.innerText.replace(/\s+/g," ").trim()),
    toggle: document.querySelector("#skills-enabled")?.checked,
    warn: document.querySelector("#skills-warn")?.textContent,
    lock: [...document.querySelectorAll("#skills-lock-body tr")].map(tr => tr.innerText.replace(/\s+/g," ").trim()),
  }));
  console.log(JSON.stringify(info));
  await p.screenshot({ path: "/tmp/opencode/skills-accept/logs/panel-skills-main.png", fullPage: true });
  await b.close();
})().catch(e => { console.error(e); process.exit(1); });
