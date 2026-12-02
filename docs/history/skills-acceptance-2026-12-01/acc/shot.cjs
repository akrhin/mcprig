const { chromium } = require("playwright");
const BASE = "http://127.0.0.1:9271";
const OUT = "/tmp/opencode/skills-accept/logs/panel-skills.png";
(async () => {
  const browser = await chromium.launch();
  const context = await browser.newContext({ viewport: { width: 1280, height: 900 } });
  await context.addInitScript(() => {
    try {
      localStorage.setItem("mcprig.theme", "default");
      localStorage.setItem("mcprig.palette", "dark");
      localStorage.setItem("mcprig.lang", "en");
    } catch (e) {}
  });
  const page = await context.newPage();
  const consoleErrors = [];
  page.on("console", m => { if (m.type() === "error") consoleErrors.push(m.text()); });
  page.on("pageerror", e => consoleErrors.push(String(e)));
  await page.goto(BASE + "/#/set/shot/skills", { waitUntil: "networkidle" });
  await page.waitForFunction(() => document.querySelectorAll("#tabs button[data-tab]").length >= 8, null, { timeout: 15000 });
  const tabVisible = await page.locator("#tabbtn-skills").isVisible();
  if (tabVisible) await page.locator("#tabbtn-skills").click();
  await page.waitForSelector("#tab-skills:not([hidden])", { timeout: 15000 }).catch(() => {});
  await page.waitForFunction(() => {
    const rows = document.querySelectorAll("#skills-lock-body tr");
    const empty = document.getElementById("skills-lock-empty");
    return rows.length > 0 || (empty && !empty.hidden);
  }, null, { timeout: 15000 }).catch(() => {});
  await page.waitForTimeout(700);
  await page.evaluate(() => {
    const tr = document.querySelector("#skills-lock-body tr");
    if (!tr) return;
    const b = tr.getBoundingClientRect();
    if (b.bottom > window.innerHeight) tr.scrollIntoView({ block: "end" });
  });
  await page.waitForTimeout(300);
  const info = await page.evaluate(() => {
    const txt = id => { const e = document.getElementById(id); return e ? (e.textContent || "").trim() : null; };
    const vis = id => { const e = document.getElementById(id); return e ? !e.hidden : null; };
    return {
      hash: location.hash,
      theme: document.documentElement.getAttribute("data-theme"),
      palette: document.documentElement.getAttribute("data-palette"),
      lang: document.documentElement.getAttribute("lang"),
      tabs: Array.from(document.querySelectorAll("#tabs .tab")).map(e => e.dataset.tab + (e.getAttribute("aria-selected") === "true" ? "*" : "")),
      skillsSectionVisible: vis("tab-skills"),
      enabled: document.getElementById("skills-enabled").checked,
      count: txt("skills-count"),
      lockCount: txt("skills-lock-count"),
      warnVisible: vis("skills-warn"), warn: txt("skills-warn"),
      errVisible: vis("skills-err"), err: txt("skills-err"),
      emptyVisible: vis("skills-empty"),
      lockEmptyVisible: vis("skills-lock-empty"),
      rows: Array.from(document.querySelectorAll("#skills-body tr")).map(tr => Array.from(tr.children).map(td => (td.textContent || "").trim())),
      lock: Array.from(document.querySelectorAll("#skills-lock-body tr")).map(tr => Array.from(tr.children).map(td => (td.textContent || "").trim())),
      lockRowInView: (() => { const tr = document.querySelector("#skills-lock-body tr"); if (!tr) return null; const b = tr.getBoundingClientRect(); return b.top >= 0 && b.bottom <= window.innerHeight; })()
    };
  });
  info.consoleErrors = consoleErrors;
  await page.screenshot({ path: OUT });
  console.log(JSON.stringify(info, null, 1));
  await browser.close();
  process.exit(tabVisible && info.skillsSectionVisible ? 0 : 1);
})().catch(e => { console.error("SHOT FAIL " + (e && e.stack || e)); process.exit(2); });
