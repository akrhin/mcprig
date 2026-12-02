// Panel Skills tab: data-dir table + toggle + downstream quarantine table and
// the approve button. Takes a screenshot before and after approve.
const { chromium } = require("playwright");
const BASE = "http://127.0.0.1:9280";
const OUT = "/tmp/opencode/skills-accept/logs";

(async () => {
  const browser = await chromium.launch();
  const page = await browser.newPage({ viewport: { width: 1280, height: 900 }, colorScheme: "dark" });
  const errors = [];
  page.on("pageerror", e => errors.push(String(e)));

  await page.goto(BASE + "/#/set/quar", { waitUntil: "networkidle" });
  await page.waitForFunction(() => document.querySelectorAll("#tabs button[data-tab]").length >= 6, null, { timeout: 8000 });
  await page.click('#tabs button[data-tab="skills"]');
  await page.waitForTimeout(600);
  await page.screenshot({ path: OUT + "/panel-skills-before.png", fullPage: true });

  const before = await page.evaluate(() => ({
    title: document.querySelector("#skills-h")?.textContent,
    rows: [...document.querySelectorAll("#skills-lock-body tr")].map(tr => tr.innerText.replace(/\s+/g, " ").trim()),
    warn: document.querySelector("#skills-warn")?.textContent,
    approve: [...document.querySelectorAll("[data-approve-skill]")].map(b => b.dataset.approveSkill),
  }));
  console.log("BEFORE", JSON.stringify(before));

  const btn = await page.$('[data-skill-approve]:not([hidden])');
  if (!btn) {
    console.log("NO APPROVE BUTTON");
  } else {
    await btn.click();
    await page.waitForTimeout(1200);
    await page.screenshot({ path: OUT + "/panel-skills-after.png", fullPage: true });
    const after = await page.evaluate(() => ({
      rows: [...document.querySelectorAll("#skills-lock-body tr")].map(tr => tr.innerText.replace(/\s+/g, " ").trim()),
      approve: [...document.querySelectorAll("[data-approve-skill]")].map(b => b.dataset.approveSkill),
      msg: document.querySelector("#skills-msg")?.textContent,
    }));
    console.log("AFTER", JSON.stringify(after));
  }
  console.log("PAGE ERRORS", JSON.stringify(errors));
  await browser.close();
})().catch(e => { console.error(e); process.exit(1); });
