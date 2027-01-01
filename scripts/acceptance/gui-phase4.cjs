// Приёмка GUI/UX и доступности (фаза 4): истечение сессии, поиск по
// инструментам, меню оформления с клавиатуры, одобрение скиллов в демо,
// переполнение таблицы скиллов, мобильные 390px, h1 на страницах, role=alert,
// OAuth-поля формы сервера (создание и правка с маской секрета), axe-core
// 4.14.1 (52 страницы матрицы + все 8 палитр на keys + /login), fallback
// копирования без Clipboard API, тач-цели 44px.
//
// Запуск (нужны playwright и axe-core@4.14.1; панель на чистом каталоге, без
// пароля; ACC_BASE обязателен — скрипт не угадывает порт панели; ACC_LOGIN_BASE
// обязателен — база парольной панели, GET /login отдаёт форму входа):
//   MCPRIG_DATA_DIR=$(mktemp -d) MCPRIG_AUTH=off MCPRIG_PORT=9131 ./mcprig panel &
//   MCPRIG_DATA_DIR=$(mktemp -d) MCPRIG_PASSWORD=secret MCPRIG_PORT=9132 ./mcprig panel &
//   NODE_PATH=/path/to/axe/node_modules ACC_BASE=http://127.0.0.1:9131 \
//     ACC_LOGIN_BASE=http://127.0.0.1:9132 node scripts/acceptance/gui-phase4.cjs
//
// ACC_DAP не нужен: все проверки идут против панели и её ?mock=1.
// В scripts/gate.sh --full скрипт запускается на той же панели после panel.cjs.
const { chromium } = require("playwright");
const { randomBytes } = require("node:crypto");
const fs = require("fs");
const path = require("path");
let axeVersion = "";
try {
  require("axe-core");
  axeVersion = require("axe-core/package.json").version;
} catch (e) {
  console.error("gui-phase4.cjs: нужен axe-core@4.14.1 — npm i -g axe-core@4.14.1 (или NODE_PATH=/путь/к/node_modules): " + e.message);
  process.exit(2);
}
if (axeVersion !== "4.14.1") {
  console.error("gui-phase4.cjs: нужен ровно axe-core@4.14.1, найден " + axeVersion + " — npm i -g axe-core@4.14.1");
  process.exit(2);
}
const AXE_SRC = fs.readFileSync(require.resolve("axe-core/axe.min.js"), "utf8");
const BASE = String(process.env.ACC_BASE || "").replace(/\/+$/, "");
if (!BASE) {
  console.error("gui-phase4.cjs: задайте ACC_BASE=http://127.0.0.1:<порт панели>");
  process.exit(2);
}
const LOGIN_BASE = String(process.env.ACC_LOGIN_BASE || "").replace(/\/+$/, "");
const LOGIN_PASSWORD = process.env.ACC_LOGIN_PASSWORD || process.env.E2E_PASSWORD || process.env.MCPRIG_PASSWORD || "";
const LOGIN_USER = process.env.ACC_LOGIN_USER || "admin";
if (!LOGIN_BASE) {
  console.error("gui-phase4.cjs: задайте ACC_LOGIN_BASE=http://127.0.0.1:<порт парольной панели> (GET /login должен отдавать форму входа)");
  process.exit(2);
}

const results = [];
function ok(name, extra) { results.push({ name, pass: true, extra: extra === undefined ? "" : String(extra) }); }
function bad(name, why) { results.push({ name, pass: false, why: String(why).replace(/\s+/g, " ").slice(0, 300) }); }
async function step(name, fn) {
  try {
    const v = await fn();
    if (v === false) { bad(name, "assert"); } else { ok(name, v); }
  } catch (e) { bad(name, e.message); }
}
function assert(cond, msg) { if (!cond) { throw new Error(msg); } }
// Ожидание условия с дедлайном вместо фиксированной паузы.
async function waitFor(predicate, message, timeout = 5000, interval = 100) {
  const end = Date.now() + timeout;
  let last;
  while (Date.now() < end) {
    last = await predicate();
    if (last) { return last; }
    await new Promise(res => setTimeout(res, interval));
  }
  throw new Error((message || "условие") + " за " + timeout + " мс: " + JSON.stringify(last));
}
// Окно без активности: условие — ни одного совпадения за период, дедлайн — период + запас.
async function waitQuiet(hits, windowMs, label, spareMs = 1500) {
  const start = Date.now();
  const end = start + windowMs + spareMs;
  while (Date.now() < end) {
    const n = hits();
    if (n > 0) { throw new Error(label + ": запросов " + n); }
    const left = windowMs - (Date.now() - start);
    if (left <= 0) { return; }
    await new Promise(res => setTimeout(res, Math.min(100, left)));
  }
  const n = hits();
  if (n > 0) { throw new Error(label + ": запросов " + n); }
  throw new Error(label + ": окно наблюдения не уложилось в дедлайн");
}
// Ожидание события с дедлайном: таймер только страхует зависший ответ.
async function withDeadline(promise, ms, message) {
  let timer;
  try {
    return await Promise.race([
      promise,
      new Promise((_, reject) => { timer = setTimeout(() => reject(new Error(message)), ms); })
    ]);
  } finally {
    clearTimeout(timer);
  }
}
const jsErrors = [];
function watchPage(p, label) {
  p.on("pageerror", e => { jsErrors.push(label + ": " + String(e && (e.stack || e.message) || e).split("\n").slice(0, 2).join(" / ")); });
  p.on("console", m => {
    if (m.type() === "error" && !/Failed to load resource/.test(m.text())) {
      jsErrors.push(label + " console: " + m.text());
    }
  });
  return p;
}

async function api(page, p, opts) {
  return page.evaluate(async ([pth, o]) => {
    const r = await fetch(pth, Object.assign({
      headers: { Origin: location.origin, "Content-Type": "application/json" }
    }, o || {}));
    const t = await r.text();
    let body;
    try { body = JSON.parse(t); } catch (e) { body = t; }
    return { status: r.status, body };
  }, [p, opts || null]);
}

let navSeq = 0;
async function mockGo(page, hash) {
  await page.goto(`${BASE}/?mock=1&t=${++navSeq}${hash}`, { waitUntil: "networkidle" });
  await page.waitForTimeout(350);
}
async function waitVisibleTools(page, want) {
  await page.waitForFunction((wantNames) => {
    const vis = Array.from(document.querySelectorAll("#lock-body tr"))
      .filter(tr => tr.offsetParent !== null)
      .map(tr => (tr.dataset.server || "") + "/" + (tr.dataset.tool || ""));
    return vis.length === wantNames.length && wantNames.every(n => vis.indexOf(n) >= 0);
  }, want, { timeout: 5000 });
}

async function axeViolations(page) {
  await page.evaluate(AXE_SRC);
  return await page.evaluate(async () => {
    const res = await axe.run(document, { resultTypes: ["violations"] });
    return res.violations.map(v => ({
      id: v.id,
      impact: v.impact,
      nodes: v.nodes.length,
      msg: v.nodes.map(n => {
        const any = n.any && n.any.length ? n.any.map(a => a.message).join("; ") : "";
        return (n.failureSummary || any || v.help || "").replace(/\s+/g, " ").trim();
      }).join(" | "),
      html: ((v.nodes[0] && v.nodes[0].html) || "").slice(0, 120)
    }));
  });
}
function axeSummary(vs, limit = 3) {
  const s = vs.slice(0, limit).map(v => `${v.id}(${v.impact || "?"}) x${v.nodes}: ${v.msg.slice(0, 200)} [${v.html}]`).join(" ; ");
  return s + (vs.length > limit ? ` ; +${vs.length - limit}` : "");
}
async function prefsContext(browser, c) {
  const ctx = await browser.newContext({ viewport: { width: c.width, height: c.height } });
  await ctx.addInitScript(([theme, palette, lang]) => {
    try {
      localStorage.setItem("mcprig.theme", theme);
      localStorage.setItem("mcprig.palette", palette);
      if (theme === "win98") { localStorage.setItem("mcprig.palette.win98", palette); }
      localStorage.setItem("mcprig.lang", lang);
    } catch (e) {}
  }, [c.theme, c.palette, c.lang]);
  return ctx;
}
async function prefsSnapshot(page) {
  return await page.evaluate(() => ({
    theme: document.documentElement.dataset.theme,
    palette: document.documentElement.dataset.palette,
    lang: document.documentElement.lang,
    sw: document.documentElement.scrollWidth,
    cw: document.documentElement.clientWidth
  }));
}

(async () => {
  const browser = await chromium.launch();
  try {
    /* ---------- 1. истечение сессии: 401 на /api/state (ru) ---------- */
    await step("S1 401 /api/state: сообщение, старый дашборд убран, опрос остановлен", async () => {
      const ctx = await browser.newContext({ viewport: { width: 1280, height: 900 } });
      await ctx.addInitScript(() => {
        try { localStorage.setItem("mcprig.lang", "ru"); } catch (e) {}
      });
      const p = watchPage(await ctx.newPage(), "S1");
      try {
        await p.goto(`${BASE}/#/`, { waitUntil: "networkidle" });
        await p.waitForSelector("#host-h", { state: "visible", timeout: 8000 });
        let stateHits = 0, allApi = 0, count = false;
        p.on("request", req => {
          if (!count) { return; }
          const u = new URL(req.url());
          if (u.pathname.indexOf("/api/") === 0) { allApi++; }
          if (u.pathname === "/api/state") { stateHits++; }
        });
        await p.route("**/api/state*", route => route.fulfill({
          status: 401, contentType: "application/json",
          body: JSON.stringify({ error: "нужна авторизация", login: true })
        }));
        await p.waitForSelector("#session-expired", { state: "visible", timeout: 9000 });
        const info = await p.evaluate(() => ({
          msg: document.querySelector("#session-expired").textContent,
          href: document.querySelector("#session-expired a") && document.querySelector("#session-expired a").getAttribute("href"),
          old: !!document.querySelector("#host-h") || !!document.querySelector("#pagenav"),
          err: !!document.querySelector("#errbar") || document.body.textContent.indexOf("HTTP 401") >= 0,
          html: document.documentElement.lang
        }));
        assert(info.msg.indexOf("Сессия истекла — войдите снова") >= 0, "нет русского сообщения: " + info.msg.slice(0, 100));
        assert(info.href === "/login", "ссылка входа = " + info.href);
        assert(!info.old, "старый дашборд остался в DOM");
        assert(!info.err, "показана сырая ошибка HTTP 401 / errbar");
        assert(info.html === "ru", "язык документа = " + info.html);
        await p.waitForLoadState("networkidle");
        count = true;
        stateHits = 0; allApi = 0;
        try {
          await waitQuiet(() => allApi + stateHits, 5600, "опрос не остановлен");
        } finally {
          count = false;
        }
        assert(allApi === 0 && stateHits === 0, `опрос не остановлен: /api/${allApi}, state=${stateHits}`);
        return "RU, старый DOM удалён, /api запросов за 5.6 с: 0";
      } finally {
        await ctx.close();
      }
    });

    /* ---------- 2. истечение сессии: 200 {login:true} ---------- */
    await step("S2 login:true в теле /api/state останавливает панель (en)", async () => {
      const ctx = await browser.newContext({ viewport: { width: 1280, height: 900 } });
      const p = watchPage(await ctx.newPage(), "S2");
      try {
        await p.route("**/api/state*", route => route.fulfill({
          status: 200, contentType: "application/json", body: JSON.stringify({ login: true })
        }));
        await p.goto(`${BASE}/#/`, { waitUntil: "domcontentloaded" });
        await p.waitForSelector("#session-expired", { state: "visible", timeout: 8000 });
        const info = await p.evaluate(() => ({
          msg: document.querySelector("#session-expired").textContent,
          old: !!document.querySelector("#host-h"),
          err: !!document.querySelector("#errbar") || document.body.textContent.indexOf("HTTP 401") >= 0
        }));
        assert(info.msg.indexOf("Session expired — sign in again") >= 0, "нет английского сообщения: " + info.msg.slice(0, 100));
        assert(!info.old, "старый дашборд остался");
        assert(!info.err, "видна ошибка errbar");
        return "EN, старый DOM удалён";
      } finally {
        await ctx.close();
      }
    });

    /* ---------- 3. истечение сессии: 401 на send() ---------- */
    await step("S3 401 на POST /api/sets: диалоги закрыты, оболочка очищена, без ошибок", async () => {
      const ctx = await browser.newContext({ viewport: { width: 1280, height: 900 } });
      const p = watchPage(await ctx.newPage(), "S3");
      try {
        await p.goto(`${BASE}/#/`, { waitUntil: "networkidle" });
        await p.waitForSelector("#host-h", { state: "visible", timeout: 8000 });
        // открыть диалог импорта и форму набора до истечения
        const dlgOpened = await p.evaluate(() => {
          const btn = (!document.querySelector("#empty-state").hidden && document.querySelector("#empty-io")) || document.querySelector("#io");
          if (btn && btn.getClientRects().length) { btn.click(); return true; }
          const d = document.querySelector("#io-dlg");
          if (d && typeof d.showModal === "function" && !d.open) { d.showModal(); return true; }
          return false;
        });
        assert(dlgOpened, "не удалось открыть диалог импорта");
        await p.waitForSelector("#io-dlg[open]");
        // форма набора открыта за диалогом: обе части оболочки должны исчезнуть
        await p.evaluate(() => document.querySelector("#add-toggle").click());
        await p.fill("#add-name", "p4-expire-send");
        await p.fill("#io-text", JSON.stringify({ mcpServers: { "p4-expire-tmp": { command: "true" } } }));
        await p.waitForSelector("#io-add:not([disabled])", { timeout: 5000 });
        await p.route("**/api/import", route => {
          if (route.request().method() !== "POST") { return route.continue(); }
          return route.fulfill({ status: 401, contentType: "application/json", body: JSON.stringify({ error: "unauthorized", login: true }) });
        });
        await p.click("#io-add");
        await p.waitForSelector("#session-expired", { state: "visible", timeout: 8000 });
        const info = await p.evaluate(() => ({
          msg: document.querySelector("#session-expired").textContent,
          raw: document.body.textContent.indexOf("HTTP 401") >= 0,
          old: !!document.querySelector("#host-h") || !!document.querySelector("#pagenav"),
          dialogs: Array.from(document.querySelectorAll("dialog")).filter(d => d.open).length,
          ioText: document.querySelector("#io-text").value,
          railHidden: document.querySelector("#rail").hidden === true,
          railEmpty: document.querySelector("#rail-sets").children.length === 0,
          statusHidden: document.querySelector(".statusbar").hidden === true,
          endpoint: document.querySelector("#endpoint").textContent,
          copyHidden: document.querySelector("#copy").hidden === true,
          hasLink: !!document.querySelector('#session-expired a[href="/login"]')
        }));
        assert(info.msg.indexOf("Session expired") >= 0, "нет сообщения сессии: " + info.msg.slice(0, 100));
        assert(!info.raw, "сырой HTTP 401 в тексте");
        assert(!info.old, "старый дашборд остался");
        assert(info.dialogs === 0, "открытые диалоги после истечения: " + info.dialogs);
        assert(info.ioText === "", "текст старого диалога не очищен: " + info.ioText.slice(0, 30));
        assert(info.railHidden && info.railEmpty, "рейл со старыми наборами остался");
        assert(info.statusHidden && info.copyHidden && info.endpoint === "—", "данные верхней/нижней полосы не очищены");
        assert(info.hasLink, "нет ссылки /login");

        // смена языка после истечения: сообщение остаётся локализованным, ошибок нет
        await p.selectOption("#lang", "ru");
        await p.waitForFunction(() => document.documentElement.lang === "ru" &&
          /Сессия истекла — войдите снова/.test(document.querySelector("#session-expired h1").textContent), null, { timeout: 5000 });
        await p.selectOption("#lang", "en");
        await p.waitForFunction(() => document.documentElement.lang === "en" &&
          /Session expired — sign in again/.test(document.querySelector("#session-expired h1").textContent), null, { timeout: 5000 });
        // клики по старым глобальным контролам и смена hash после истечения — no-op без исключений
        await p.evaluate(() => {
          const rt = document.querySelector("#rail-toggle");
          if (rt) { rt.click(); }
          const ro = document.querySelector("#rail-open");
          if (ro) { ro.click(); }
          const racks = document.querySelector("#rail-sets");
          if (racks) { racks.dispatchEvent(new MouseEvent("click", { bubbles: true })); }
          location.hash = "#/sets";
        });
        await p.waitForTimeout(150);
        const after = await p.evaluate(() => ({
          still: !!document.querySelector("#session-expired"),
          msg: document.querySelector("#session-expired").textContent,
          old: !!document.querySelector("#host-h") || !!document.querySelector("#pagenav"),
          endpoint: document.querySelector("#endpoint").textContent
        }));
        assert(after.still && after.msg.indexOf("Session expired") >= 0, "сообщение пропало после смены языка/hash");
        assert(!after.old && after.endpoint === "—", "старый дашборд вернулся после действий");

        // опроса /api после истечения нет
        let apiHits = 0;
        const onReq = req => {
          if (new URL(req.url()).pathname.indexOf("/api/") === 0) { apiHits++; }
        };
        p.on("request", onReq);
        try {
          await waitQuiet(() => apiHits, 5600, "опрос /api после истечения");
        } finally {
          p.off("request", onReq);
        }
        assert(apiHits === 0, "после истечения остался опрос /api: " + apiHits);
        return "диалоги закрыты, оболочка очищена, язык и контролы без ошибок, /api=0";
      } finally {
        await ctx.close();
      }
    });

    /* ---------- 3b. истечение сессии: отложенный успешный /api/state ---------- */
    await step("S4 отложенный успешный /api/state после истечения не возвращает старый дашборд", async () => {
      const ctx = await browser.newContext({ viewport: { width: 1280, height: 900 } });
      const p = watchPage(await ctx.newPage(), "S4");
      try {
        await p.route("**/api/sets", route => {
          if (route.request().method() !== "POST") { return route.continue(); }
          return route.fulfill({ status: 401, contentType: "application/json", body: JSON.stringify({ error: "unauthorized", login: true }) });
        });
        let stateReq = 0, savedText = null, heldResolve = null, arrivedResolve = null, doneResolve = null;
        const held = new Promise(res => { heldResolve = res; });
        const arrived = new Promise(res => { arrivedResolve = res; });
        const done = new Promise(res => { doneResolve = res; });
        await p.route("**/api/state*", async route => {
          stateReq++;
          if (stateReq === 1) {
            const resp = await route.fetch();
            savedText = await resp.text();
            await route.fulfill({ status: resp.status(), contentType: "application/json", body: savedText });
            return;
          }
          if (stateReq === 2) {
            arrivedResolve();
            await held;
            await route.fulfill({ status: 200, contentType: "application/json", body: savedText || "{}" });
            doneResolve();
            return;
          }
          await route.continue();
        });
        await p.goto(`${BASE}/#/`, { waitUntil: "domcontentloaded" });
        await p.waitForSelector("#host-h", { state: "visible", timeout: 8000 });
        await withDeadline(arrived, 7000, "не дождались второго /api/state");
        // пока ответ /api/state висит в полёте, сессия истекает на действии
        await p.click("#add-toggle");
        await p.fill("#add-name", "p4-delayed-state");
        await p.click('#addform button[type="submit"]');
        await p.waitForSelector("#session-expired", { state: "visible", timeout: 8000 });
        heldResolve();
        await done;
        await p.waitForFunction(() => {
          const exp = document.querySelector("#session-expired");
          if (!exp || exp.offsetParent === null) { return false; }
          if (document.querySelector("#host-h") || document.querySelector("#pagenav")) { return false; }
          const content = document.querySelector("#content");
          return !!(content && content.textContent.indexOf("Session expired") >= 0 &&
            content.textContent.indexOf("Host") < 0 && content.textContent.indexOf("Наборы") < 0);
        }, null, { timeout: 5000 });
        const info = await p.evaluate(() => ({
          expired: !!document.querySelector("#session-expired"),
          msg: document.querySelector("#session-expired").textContent,
          dashboard: !!document.querySelector("#host-h") || !!document.querySelector("#pagenav") || !!document.querySelector("#rail-count").textContent,
          text: document.querySelector("#content").textContent.trim()
        }));
        assert(info.expired && info.msg.indexOf("Session expired") >= 0, "истёкшая сессия пропала после отложенного 200");
        assert(!info.dashboard, "отложенный /api/state вернул старый дашборд");
        assert(info.text.indexOf("Session expired") >= 0 && info.text.indexOf("Host") < 0, "в #content остался старый текст: " + info.text.slice(0, 80));
        return "отложенный 200 отброшен, истёкший экран на месте";
      } finally {
        await ctx.close();
      }
    });

    /* ---------- 4. errbar role=alert + h1 на пяти маршрутах ---------- */
    const ctx = await browser.newContext({ viewport: { width: 1280, height: 900 } });
    const page = watchPage(await ctx.newPage(), "main");

    await step("A1 #errbar role=alert", async () => {
      await mockGo(page, "#/");
      const role = await page.getAttribute("#errbar", "role");
      assert(role === "alert", "role=" + role);
      return role;
    });

    await step("A2 ровно один видимый h1 на пяти маршрутах", async () => {
      const routes = [
        ["#/", "host-h"], ["#/sets", "sets-h"], ["#/stats/today", "stats-h"],
        ["#/servers", "all-srv-h"], ["#/vars", "vars-h"], ["#/set/main", "set-name"]
      ];
      const out = [];
      for (const [hash, id] of routes) {
        await mockGo(page, hash);
        await page.waitForTimeout(250);
        const hs = await page.evaluate(() => Array.from(document.querySelectorAll("h1"))
          .filter(h => h.getClientRects().length > 0).map(h => h.id));
        assert(hs.length === 1, `${hash}: видимых h1 ${hs.length} (${hs.join(",")})`);
        assert(hs[0] === id, `${hash}: h1=${hs[0]}, ожидался ${id}`);
        out.push(hash + "=" + id);
      }
      return out.join(" ");
    });

    await step("G1 статусбар в потоке и не накрывает контент на 1280", async () => {
      await mockGo(page, "#/set/main");
      const sb = await page.evaluate(() => {
        const el = document.querySelector(".statusbar");
        const cs = getComputedStyle(el);
        const content = document.querySelector("#content");
        window.scrollTo(0, document.documentElement.scrollHeight);
        const sr = el.getBoundingClientRect();
        const cr = content.getBoundingClientRect();
        return {
          position: cs.position, top: cs.top, bottom: cs.bottom,
          height: sr.height, sbTop: sr.top, contentBottom: cr.bottom,
          fixed: cs.position === "fixed" || cs.position === "sticky"
        };
      });
      assert(!sb.fixed && sb.position === "static", "статусбар не в потоке: " + JSON.stringify(sb));
      assert(sb.height > 0 && sb.sbTop >= sb.contentBottom - 1, "статусбар накрывает контент: " + JSON.stringify(sb));
      return `position=${sb.position}, statusbar ${Math.round(sb.height)}px под контентом`;
    });

    /* ---------- 5. поиск по инструментам ---------- */
    await step("T1 #tools-q фильтрует по инструменту и серверу, openTools сбрасывает поиск", async () => {
      await mockGo(page, "#/set/main/tools");
      await page.waitForFunction(() => document.querySelectorAll("#lock-body tr").length > 0, null, { timeout: 8000 });
      const names = await page.evaluate(() => Array.from(document.querySelectorAll("#lock-body tr"))
        .map(tr => (tr.dataset.server || "") + "/" + (tr.dataset.tool || "")));
      const total = names.length;
      assert(total > 0, "в демо нет инструментов");
      const wantFind = names.filter(n => /find_symbol/i.test(n.split("/")[1] || ""));
      assert(wantFind.length > 0, "в демо нет find_symbol для проверки поиска: " + names.join(","));
      await page.fill("#tools-q", "FIND_SYMBOL");
      await waitVisibleTools(page, wantFind);
      await page.fill("#tools-q", "serena");
      const wantSerena = names.filter(n => n.indexOf("serena/") === 0);
      await waitVisibleTools(page, wantSerena);
      const wantCombo = names.filter(n => n.indexOf("gitea/") === 0 && /list/i.test(n.slice(6)));
      assert(wantCombo.length > 0, "в демо нет инструмента gitea/list*: " + names.join(","));
      await page.fill("#tools-q", "");
      await page.selectOption("#tools-server", "gitea");
      await page.fill("#tools-q", "list");
      await waitVisibleTools(page, wantCombo);
      // openTools(server) из строки сервера сбрасывает старый поиск (без перезагрузки SPA)
      await page.fill("#tools-q", "FIND_SYMBOL");
      await page.click('#tabs [data-tab="servers"]');
      await page.waitForSelector("#set-srv-body [data-tools]", { state: "visible", timeout: 8000 });
      await page.click("#set-srv-body [data-tools]");
      await page.waitForSelector("#tab-tools:not([hidden])", { timeout: 8000 });
      await page.waitForFunction(() => document.querySelectorAll("#lock-body tr").length > 0, null, { timeout: 8000 });
      const reset = await page.evaluate(() => ({
        q: document.querySelector("#tools-q").value,
        server: document.querySelector("#tools-server").value,
        visible: Array.from(document.querySelectorAll("#lock-body tr")).filter(tr => tr.offsetParent !== null).length
      }));
      assert(reset.q === "", "openTools не очистил #tools-q: " + reset.q);
      assert(reset.server !== "" && reset.visible > 0, "openTools не выбрал сервер/не показал строки: " + JSON.stringify(reset));
      return `всего ${total}; find_symbol→${wantFind.length}; serena→${wantSerena.length}; gitea+list→${wantCombo.join(",")}; openTools сбросил поиск`;
    });

    /* ---------- 6. меню оформления с клавиатуры ---------- */
    await step("M1 стрелки в #theme-menu ходят по видимым пунктам, Escape возвращает фокус", async () => {
      await mockGo(page, "#/");
      await page.click("#theme-btn");
      await page.waitForSelector("#theme-menu:not([hidden])");
      const desc = () => page.evaluate(() => {
        const a = document.activeElement;
        return a ? (a.dataset.themeOpt ? "theme:" + a.dataset.themeOpt : a.dataset.paletteOpt ? "pal:" + a.dataset.paletteOpt : a.id || a.tagName) : "none";
      });
      assert(await desc() === "theme:default", "начальный фокус = " + await desc());
      await page.keyboard.press("ArrowDown");
      assert(await desc() === "theme:win98", "ArrowDown 1 = " + await desc());
      await page.keyboard.press("ArrowDown");
      const second = await desc();
      assert(second.indexOf("pal:") === 0, "ArrowDown 2 = " + second);
      await page.keyboard.press("ArrowUp");
      assert(await desc() === "theme:win98", "ArrowUp = " + await desc());
      await page.keyboard.press("ArrowUp");
      assert(await desc() === "theme:default", "ArrowUp wrap = " + await desc());
      await page.keyboard.press("ArrowUp");
      const last = await desc();
      assert(last.indexOf("pal:") === 0, "ArrowUp wrap последний = " + last);
      await page.keyboard.press("ArrowDown");
      assert(await desc() === "theme:default", "ArrowDown wrap = " + await desc());
      await page.keyboard.press("Escape");
      const closed = await page.evaluate(() => ({
        hidden: document.querySelector("#theme-menu").hidden,
        active: document.activeElement.id
      }));
      assert(closed.hidden && closed.active === "theme-btn", "Escape: " + JSON.stringify(closed));
      return "цикл и возврат фокуса";
    });

    /* ---------- 6b. skip-link: Tab→Enter не меняет SPA-маршрут ---------- */
    await step("M2 skip-link: Tab→Enter сохраняет маршрут, фокус на main#content", async () => {
      await mockGo(page, "#/");
      await page.evaluate(() => { if (document.activeElement) { document.activeElement.blur(); } });
      await page.keyboard.press("Tab");
      const before = await page.evaluate(() => {
        const e = document.activeElement, s = getComputedStyle(e);
        return {
          cls: String(e.className), href: e.getAttribute("href"),
          outline: s.outlineStyle, width: s.outlineWidth,
          h: Math.round(e.getBoundingClientRect().height)
        };
      });
      assert(/\bskip\b/.test(before.cls) && before.href === "#content", "первый Tab не на skip-link: " + JSON.stringify(before));
      assert(before.outline !== "none" && before.width !== "0px", "skip-link без видимого фокуса: " + JSON.stringify(before));
      await page.keyboard.press("Enter");
      await page.waitForTimeout(300);
      const after = await page.evaluate(() => ({
        hash: location.hash,
        active: document.activeElement.id,
        host: !document.querySelector("#page-host").hidden,
        sets: !document.querySelector("#sets-list").hidden,
        h1: Array.from(document.querySelectorAll("h1")).filter(h => h.getClientRects().length > 0).map(h => h.id)
      }));
      assert(after.hash === "#/", "skip-link сменил hash: " + JSON.stringify(after));
      assert(after.active === "content", "фокус не на main#content: " + JSON.stringify(after));
      assert(after.host && !after.sets && after.h1.length === 1 && after.h1[0] === "host-h",
        "skip-link сменил экран: " + JSON.stringify(after));
      return "hash=#/, focus=content, экран Host";
    });

    /* ---------- 7-8. скиллы: переполнение и одобрение в демо ---------- */
    const baseSkills = JSON.parse(fs.readFileSync(path.join(__dirname, "..", "..", "web", "mock", "skills.json"), "utf8"));
    const longErr = 'skill "long-error": чтение skills/long-error/SKILL.md: ' + "очень-длинная-ошибка-".repeat(45) + "конец";
    const skillsFixture = JSON.parse(JSON.stringify(baseSkills));
    skillsFixture.skills.push({
      name: "long-error", description: "Очень длинное описание для проверки переноса", uri: "",
      resources: 0, size: 0, error: longErr, origin: "set", editable: true
    });
    skillsFixture.lock.push({
      server: "serena", skill: "find-symbol", hash: "sha256:1111222233334444",
      approvedHash: "sha256:aaaabbbbccccdddd", state: "changed", origin: "copy", pending: true, source: "dir"
    });
    skillsFixture.counts.dir += 1;
    skillsFixture.counts.downstream = skillsFixture.lock.length;
    skillsFixture.counts.pending = skillsFixture.lock.filter(r => r.pending).length;
    skillsFixture.counts.approved = skillsFixture.lock.length - skillsFixture.counts.pending;
    await page.route("**/mock/skills.json*", route => route.fulfill({
      status: 200, contentType: "application/json", body: JSON.stringify(skillsFixture)
    }));

    await step("K1 таблица скиллов с длинной ошибкой не вылезает за .tools-wrap на 1280", async () => {
      await mockGo(page, "#/set/main/skills");
      await page.waitForSelector("#skills-body tr", { timeout: 8000 });
      await page.waitForFunction(() => {
        const tr = Array.from(document.querySelectorAll("#skills-body tr"))
          .find(r => r.querySelector(".cell-name-text") && r.querySelector(".cell-name-text").textContent === "long-error");
        return !!tr;
      }, null, { timeout: 8000 });
      const probe = () => page.evaluate(() => {
        const table = document.querySelector("#skills-table");
        const wrap = table.closest(".tools-wrap");
        const row = Array.from(document.querySelectorAll("#skills-body tr"))
          .find(r => r.querySelector(".cell-name-text") && r.querySelector(".cell-name-text").textContent === "long-error");
        const btn = row.querySelector("td.cell-actions button");
        const wr = wrap.getBoundingClientRect(), tr = table.getBoundingClientRect();
        const br = btn ? btn.getBoundingClientRect() : null;
        const note = row.querySelector(".cell-reason");
        return {
          sw: wrap.scrollWidth, cw: wrap.clientWidth,
          tableRight: tr.right, wrapRight: wr.right,
          btnVisible: !!btn && btn.getClientRects().length > 0 && br.width > 0,
          btnRight: br && br.right,
          expanded: note.getAttribute("aria-expanded"), open: note.classList.contains("is-open")
        };
      });
      let r = await probe();
      assert(r.sw <= r.cw + 1, `горизонтальное переполнение: ${r.sw}>${r.cw}`);
      assert(r.tableRight <= r.wrapRight + 1, "таблица шире контейнера");
      assert(r.btnVisible && r.btnRight <= r.wrapRight + 1, "кнопка Actions вне контейнера");
      await page.evaluate(() => {
        const row = Array.from(document.querySelectorAll("#skills-body tr"))
          .find(r => r.querySelector(".cell-name-text") && r.querySelector(".cell-name-text").textContent === "long-error");
        row.querySelector(".cell-reason").click();
      });
      await page.waitForTimeout(120);
      r = await probe();
      assert(r.expanded === "true" && r.open, "раскрытие ошибки не сработало");
      assert(r.sw <= r.cw + 1, `после раскрытия переполнение: ${r.sw}>${r.cw}`);
      await page.evaluate(() => {
        const row = Array.from(document.querySelectorAll("#skills-body tr"))
          .find(r => r.querySelector(".cell-name-text") && r.querySelector(".cell-name-text").textContent === "long-error");
        row.querySelector(".cell-reason").click();
      });
      await page.waitForTimeout(120);
      r = await probe();
      assert(r.expanded === "false" && !r.open, "сворачивание ошибки не сработало");
      return `scrollWidth=${r.sw}/${r.cw}, Actions внутри`;
    });

    await step("K2 mock approve: одиночное и approve all одобряют строки карантина", async () => {
      const lock = skillsFixture.lock || [];
      const pending = lock.filter(r => r.pending).length;
      assert(pending >= 1, "в фикстуре нет pending-строк");
      await mockGo(page, "#/set/main/skills");
      await page.waitForFunction((n) => document.querySelectorAll("#skills-lock-body tr").length === n, lock.length, { timeout: 8000 });
      const row = page.locator('#skills-lock-body tr[data-server="gitea"][data-skill="pr-review"]');
      assert(await row.locator("[data-skill-approve]").isVisible(), "кнопка approve не видна у pending gitea");
      await row.locator("[data-skill-approve]").click();
      await page.waitForFunction(() => {
        const r = document.querySelector('#skills-lock-body tr[data-server="gitea"][data-skill="pr-review"]');
        return r && r.querySelector("[data-skill-approve]").hidden && r.children[3].querySelectorAll(".badge")[2].hidden;
      }, null, { timeout: 8000 });
      const still = await page.evaluate(() => ({
        allVisible: !document.querySelector("#skills-approve-all").hidden,
        pendingButtons: Array.from(document.querySelectorAll("#skills-lock-body [data-skill-approve]"))
          .filter(b => !b.hidden).length
      }));
      assert(still.allVisible, "approve all пропал при оставшемся pending");
      assert(still.pendingButtons === pending - 1, `pending кнопок ${still.pendingButtons}, ожидалось ${pending - 1}`);
      await page.click("#skills-approve-all");
      await page.waitForFunction((n) => {
        const bs = Array.from(document.querySelectorAll("#skills-lock-body [data-skill-approve]"));
        return bs.length === n && bs.every(b => b.hidden) && document.querySelector("#skills-approve-all").hidden;
      }, lock.length, { timeout: 8000 });
      const states = await page.evaluate(() => Array.from(document.querySelectorAll("#skills-lock-body tr"))
        .map(tr => tr.children[3].querySelectorAll(".badge")[1].textContent.trim()));
      assert(states.length === lock.length && states.every(t => t === "ok"), "state после approve all: " + states.join(","));
      return `pending ${pending} → ${pending - 1} → 0, state=ok (${lock.length} строк)`;
    });

    await ctx.close();

    /* ---------- 9-10. мобильные 390px ---------- */
    const mctx = await browser.newContext({ viewport: { width: 390, height: 844 } });
    const mp = watchPage(await mctx.newPage(), "mobile");

    await step("Z1 390px: полосы прокрутки вкладок/страниц видны, KPI без переноса и сирот", async () => {
      await mp.goto(`${BASE}/?mock=1&t=m1#/set/main`, { waitUntil: "networkidle" });
      await mp.waitForSelector("#kpis .kpi", { timeout: 8000 });
      await mp.waitForFunction(() => document.querySelector("#k-calls").textContent !== "—", null, { timeout: 10000 }).catch(() => {});
      const tabs = await mp.evaluate(() => {
        const el = document.querySelector("#tabs");
        const cs = getComputedStyle(el);
        const wk = getComputedStyle(el, "::-webkit-scrollbar");
        const thumb = getComputedStyle(el, "::-webkit-scrollbar-thumb");
        return {
          sw: el.scrollWidth, cw: el.clientWidth,
          thin: cs.scrollbarWidth, color: cs.scrollbarColor,
          wkHeight: wk.height, thumbBg: thumb.backgroundColor
        };
      });
      assert(tabs.sw > tabs.cw, `#tabs не переполняется на 390: ${tabs.sw}/${tabs.cw}`);
      assert(tabs.thin === "thin", "scrollbar-width = " + tabs.thin);
      assert(tabs.wkHeight === "5px", "webkit полоса прокрутки #tabs = " + tabs.wkHeight);
      assert(tabs.color.indexOf("rgba(0, 0, 0, 0)") !== 0, "scrollbar-color без видимого большого пальца: " + tabs.color);
      assert(tabs.thumbBg !== "rgba(0, 0, 0, 0)", "thumb прозрачный: " + tabs.thumbBg);
      const mov = await mp.evaluate(() => {
        const el = document.querySelector("#tabs");
        el.scrollLeft = el.scrollWidth;
        const skills = document.querySelector("#tabbtn-skills");
        skills.scrollIntoView({ inline: "center", block: "nearest" });
        const tr = el.getBoundingClientRect(), sr = skills.getBoundingClientRect();
        return { left: el.scrollLeft, inside: sr.left >= tr.left - 1 && sr.right <= tr.right + 1 };
      });
      assert(mov.left > 0 && mov.inside, "Skills не доскролливается: " + JSON.stringify(mov));
      const nav = await mp.evaluate(() => {
        const el = document.querySelector("#pagenav");
        const cs = getComputedStyle(el);
        return {
          sw: el.scrollWidth, cw: el.clientWidth, thin: cs.scrollbarWidth,
          wkHeight: getComputedStyle(el, "::-webkit-scrollbar").height
        };
      });
      assert(nav.thin === "thin", "pagenav scrollbar-width = " + nav.thin);
      assert(nav.wkHeight === "5px", "webkit полоса pagenav = " + nav.wkHeight);
      const kpi = await mp.evaluate(() => {
        const box = document.querySelector("#kpis");
        const br = box.getBoundingClientRect();
        const cs = getComputedStyle(box);
        const items = Array.from(box.querySelectorAll(".kpi")).map(k => {
          const nr = k.querySelector(".kpi-num").getBoundingClientRect();
          const lr = k.querySelector(".kpi-label").getBoundingClientRect();
          const kr = k.getBoundingClientRect();
          const ks = getComputedStyle(k);
          return {
            text: k.textContent.trim().replace(/\s+/g, " "),
            nowrap: ks.whiteSpace, wrap: ks.flexWrap,
            inside: kr.left >= br.left - 1 && kr.right <= br.right + 1,
            sameLine: nr.top < lr.bottom && lr.top < nr.bottom,
            borderLeft: ks.borderLeftWidth, paddingLeft: ks.paddingLeft,
            prev: !!k.previousElementSibling
          };
        });
        return { cols: cs.gridTemplateColumns, flex: cs.display, items };
      });
      assert(kpi.flex === "grid", "kpis display = " + kpi.flex);
      assert(kpi.cols.trim().split(/\s+/).length === 2, "колонок KPI = " + kpi.cols);
      assert(kpi.items.length === 4, "KPI не 4: " + kpi.items.length);
      for (const it of kpi.items) {
        assert(it.nowrap === "nowrap", "kpi white-space: " + it.text);
        assert(it.inside, "kpi вылез за контейнер: " + it.text);
        assert(it.sameLine, "число и подпись разорваны: " + it.text);
        if (it.prev) {
          assert(it.borderLeft === "0px" && it.paddingLeft === "0px", "разделитель остался: " + it.text + " " + it.borderLeft + "/" + it.paddingLeft);
        }
      }
      assert(kpi.items.some(x => /p95/i.test(x.text)), "P95 не найден");
      const msb = await mp.evaluate(() => {
        const el = document.querySelector(".statusbar");
        const cs = getComputedStyle(el);
        const content = document.querySelector("#content");
        window.scrollTo(0, document.documentElement.scrollHeight);
        const sr = el.getBoundingClientRect(), cr = content.getBoundingClientRect();
        return { position: cs.position, height: sr.height, sbTop: sr.top, contentBottom: cr.bottom };
      });
      assert(msb.position === "static" && msb.height > 0, "мобильный статусбар не в потоке: " + JSON.stringify(msb));
      assert(msb.sbTop >= msb.contentBottom - 1, "мобильный статусбар накрывает контент: " + JSON.stringify(msb));
      return `tabs ${tabs.sw}/${tabs.cw} thin/5px; KPI 2×2 без переносов; статусбар в потоке`;
    });

    await step("Z2 390px: имя инструмента в статистике переносится, не режется", async () => {
      await mp.goto(`${BASE}/?mock=1&t=m2#/stats/7d`, { waitUntil: "networkidle" });
      await mp.waitForFunction(() => document.querySelectorAll("#tools-body tr").length > 0, null, { timeout: 10000 });
      const info = await mp.evaluate(() => {
        const cells = Array.from(document.querySelectorAll("#tools-body .cell-name"));
        const rows = cells.map(c => {
          const cs = getComputedStyle(c);
          const r = c.getBoundingClientRect();
          return {
            text: c.textContent.trim(),
            ws: cs.whiteSpace, to: cs.textOverflow, ov: cs.overflow,
            sw: c.scrollWidth, cw: c.clientWidth, h: c.getBoundingClientRect().height,
            right: r.right, left: r.left
          };
        });
        const longest = rows.slice().sort((a, b) => b.text.length - a.text.length)[0];
        return { longest, count: rows.length, pageOverflow: document.documentElement.scrollWidth > window.innerWidth + 1, vw: window.innerWidth };
      });
      assert(info.count > 0, "строк статистики нет");
      assert(!info.pageOverflow, "страница скроллится вбок на 390");
      const l = info.longest;
      assert(l.ws === "normal", "white-space = " + l.ws);
      assert(l.to !== "ellipsis" && l.ov === "visible", `text-overflow=${l.to}, overflow=${l.ov}`);
      assert(l.sw <= l.cw + 1, `имя обрезано: ${l.sw}>${l.cw}`);
      assert(l.left >= 0 && l.right <= info.vw + 1, "ячейка имени вне экрана");
      return `строк ${info.count}, самое длинное «${l.text.slice(0, 40)}» ws=${l.ws} to=${l.to}`;
    });
    await step("Z3 390px RU: KPI, статистика и вкладки без горизонтального переполнения", async () => {
      await mp.selectOption("#lang", "ru");
      await mp.waitForFunction(() => document.documentElement.lang === "ru", null, { timeout: 5000 });
      await mp.goto(`${BASE}/?mock=1&t=ru1#/set/main`, { waitUntil: "networkidle" });
      await mp.waitForSelector("#kpis .kpi", { timeout: 8000 });
      await mp.waitForFunction(() => document.querySelector("#k-calls").textContent !== "—", null, { timeout: 10000 }).catch(() => {});
      const main = await mp.evaluate(() => {
        const docOverflow = document.documentElement.scrollWidth > window.innerWidth + 1;
        const tabs = document.querySelector("#tabs");
        const tcs = getComputedStyle(tabs);
        const kpi = document.querySelector("#kpis");
        const kcs = getComputedStyle(kpi);
        const items = Array.from(kpi.querySelectorAll(".kpi")).map(k => {
          const r = k.getBoundingClientRect(), br = kpi.getBoundingClientRect();
          const num = k.querySelector(".kpi-num").getBoundingClientRect();
          const lbl = k.querySelector(".kpi-label").getBoundingClientRect();
          return {
            text: k.textContent.trim().replace(/\s+/g, " "),
            inside: r.left >= br.left - 1 && r.right <= br.right + 1,
            sameLine: num.top < lbl.bottom && lbl.top < num.bottom,
            ws: getComputedStyle(k).whiteSpace
          };
        });
        return {
          docOverflow, tabsOver: tabs.scrollWidth > tabs.clientWidth,
          tabsThin: tcs.scrollbarWidth, tabsWk: getComputedStyle(tabs, "::-webkit-scrollbar").height,
          cols: kcs.gridTemplateColumns.trim().split(/\s+/).length, items,
          cyr: /\p{Script=Cyrillic}/u.test(kpi.textContent)
        };
      });
      assert(!main.docOverflow, "RU set/main 390: страница скроллится вбок");
      assert(main.tabsOver && main.tabsThin === "thin" && main.tabsWk === "5px", "RU вкладки без видимой полосы: " + JSON.stringify(main));
      assert(main.cols === 2 && main.items.length === 4, "RU KPI сетка: " + main.cols + "/" + main.items.length);
      assert(main.cyr, "RU KPI без русского текста");
      for (const it of main.items) {
        assert(it.ws === "nowrap" && it.inside && it.sameLine, "RU KPI сломан: " + JSON.stringify(it));
      }
      await mp.goto(`${BASE}/?mock=1&t=ru2#/stats/7d`, { waitUntil: "networkidle" });
      await mp.waitForFunction(() => document.querySelectorAll("#tools-body tr").length > 0, null, { timeout: 10000 });
      const stats = await mp.evaluate(() => {
        const docOverflow = document.documentElement.scrollWidth > window.innerWidth + 1;
        const cells = Array.from(document.querySelectorAll("#tools-body .cell-name")).map(c => {
          const cs = getComputedStyle(c), r = c.getBoundingClientRect();
          return { text: c.textContent.trim(), ws: cs.whiteSpace, to: cs.textOverflow, ov: cs.overflow, sw: c.scrollWidth, cw: c.clientWidth, left: r.left, right: r.right };
        });
        const longest = cells.slice().sort((a, b) => b.text.length - a.text.length)[0];
        const cyr = /\p{Script=Cyrillic}/u.test(document.body.textContent);
        return { docOverflow, longest, count: cells.length, cyr, vw: window.innerWidth };
      });
      assert(!stats.docOverflow && stats.count > 0, "RU stats 390: overflow или нет строк");
      assert(stats.cyr, "RU stats без русского текста");
      const sl = stats.longest;
      assert(sl.ws === "normal" && sl.to !== "ellipsis" && sl.ov === "visible" && sl.sw <= sl.cw + 1 && sl.left >= 0 && sl.right <= stats.vw + 1,
        "RU stats имя обрезано/вылезло: " + JSON.stringify(sl));
      return "RU 390: set/KPI и stats без overflow, вкладки с полосой";
    });
    await step("Z3b 390px default/Win98: цели не меньше 44 px, без горизонтального overflow", async () => {
      const routes = ["#/", "#/set/main", "#/set/main/servers", "#/set/main/search", "#/servers", "#/vars", "#/stats/7d"];
      const themes = ["default", "win98"];
      const bad = [];
      for (const theme of themes) {
        await mp.evaluate((th) => {
          try {
            localStorage.setItem("mcprig.theme", th);
            if (th === "win98") { localStorage.setItem("mcprig.palette.win98", "w98"); }
            else { localStorage.setItem("mcprig.palette", "dark"); }
          } catch (e) {}
        }, theme);
        await mp.reload({ waitUntil: "networkidle" });
        await mp.waitForTimeout(200);
        const applied = await mp.evaluate(() => document.documentElement.dataset.theme);
        assert(applied === theme, `${theme}: theme.js выставил ${applied}`);
        for (let i = 0; i < routes.length; i++) {
          const r = routes[i];
          await mp.goto(`${BASE}/?mock=1&t=z3b-${theme}-${i}${r}`, { waitUntil: "networkidle" });
          await mp.waitForTimeout(300);
          const info = await mp.evaluate(() => {
            // чекбокс — часть подписи label.check; её цель >=44 проверяется отдельно
            const tiny = Array.from(document.querySelectorAll("button, a, select, input:not([type=checkbox]):not([type=radio]), textarea"))
              .filter(e => e.offsetParent !== null && !e.closest(".rail"))
              .map(e => {
                const b = e.getBoundingClientRect();
                return {
                  t: (e.id || e.getAttribute("aria-label") || e.textContent || e.tagName).trim().replace(/\s+/g, " ").slice(0, 32),
                  w: Math.round(b.width), h: Math.round(b.height)
                };
              })
              .filter(x => x.h > 0 && (x.h < 44 || x.w < 44));
            const labels = Array.from(document.querySelectorAll("label.check"))
              .filter(e => e.offsetParent !== null)
              .map(e => { const b = e.getBoundingClientRect(); return { t: e.textContent.trim().slice(0, 24), w: Math.round(b.width), h: Math.round(b.height) }; })
              .filter(x => x.h > 0 && (x.h < 44 || x.w < 44));
            return {
              theme: document.documentElement.dataset.theme,
              tiny, labels,
              ov: [document.documentElement.scrollWidth, document.documentElement.clientWidth]
            };
          });
          if (info.theme !== theme) bad.push(`${theme} ${r} dataset.theme=${info.theme}`);
          if (info.ov[0] > info.ov[1]) bad.push(`${theme} ${r} overflow ${info.ov.join("/")}`);
          if (info.tiny.length) bad.push(`${theme} ${r}: ${info.tiny.slice(0, 4).map(x => `${x.t} ${x.w}x${x.h}`).join(", ")}`);
          if (info.labels.length) bad.push(`${theme} ${r} label.check: ${info.labels.slice(0, 3).map(x => `${x.t} ${x.w}x${x.h}`).join(", ")}`);
        }
      }
      assert(!bad.length, bad.join(" | "));
      return `${themes.length} темы x ${routes.length} маршрутов, цели и label.check >=44, overflow нет`;
    });
    await step("Z4 768px RU: вызовы dark/light без горизонтального переполнения страницы", async () => {
      const out = [];
      for (const palette of ["dark", "light"]) {
        const zctx = await browser.newContext({ viewport: { width: 768, height: 1024 } });
        await zctx.addInitScript((pal) => {
          try {
            localStorage.setItem("mcprig.lang", "ru");
            localStorage.setItem("mcprig.theme", "default");
            localStorage.setItem("mcprig.palette", pal);
          } catch (e) {}
        }, palette);
        const zp = watchPage(await zctx.newPage(), "Z4-" + palette);
        try {
          await zp.goto(`${BASE}/?mock=1&t=z4-${palette}#/set/main/calls`, { waitUntil: "networkidle" });
          await zp.waitForSelector("#calls-body tr", { timeout: 10000 });
          const info = await zp.evaluate(() => {
            const doc = document.documentElement;
            const table = document.querySelector("#calls-table");
            const wrap = table && table.parentElement;
            const wr = wrap ? wrap.getBoundingClientRect() : null;
            return {
              lang: doc.lang, theme: doc.dataset.theme, palette: doc.dataset.palette,
              docSw: doc.scrollWidth, docCw: doc.clientWidth,
              rows: document.querySelectorAll("#calls-body tr").length,
              wrap: wrap ? wrap.className : "", wrapOverflowX: wrap ? getComputedStyle(wrap).overflowX : "",
              wrapRight: wr ? wr.right : 0, vw: window.innerWidth
            };
          });
          assert(info.lang === "ru", palette + ": язык = " + info.lang);
          assert(info.theme === "default" && info.palette === palette, palette + ": тема = " + info.theme + "/" + info.palette);
          assert(info.rows > 0, palette + ": строк вызовов нет");
          assert(info.docSw <= info.docCw, palette + ": страница скроллится вбок: " + info.docSw + " > " + info.docCw);
          assert(info.wrap === "table-scroll" && info.wrapOverflowX === "auto", palette + ": нет прокручиваемой обёртки таблицы вызовов");
          assert(info.wrapRight <= info.vw + 1, palette + ": обёртка вылезла за вьюпорт: " + info.wrapRight + " > " + info.vw);
          out.push(`${palette} ${info.docSw}/${info.docCw}`);
        } finally {
          await zctx.close();
        }
      }
      return "RU 768: calls " + out.join(", ") + " без overflow страницы";
    });
    await mctx.close();

    /* ---------- 11. OAuth в форме сервера ---------- */
    await step("O1 форма сервера: OAuth создать, маска секрета на правке, пустой oauth не шлётся", async () => {
      const ctx = await browser.newContext({ viewport: { width: 1280, height: 900 } });
      const p = watchPage(await ctx.newPage(), "O1");
      const sfx = Date.now().toString(36) + randomBytes(3).toString("hex");
      const names = ["p4-oauth-" + sfx, "p4-plain-" + sfx, "p4-star-" + sfx];
      const [oauthName, plainName, starName] = names;
      const cleanup = async () => {
        for (const n of names) {
          await api(p, "/api/servers/" + n, { method: "DELETE" }).catch(() => {});
        }
      };
      const reg = async () => (await api(p, "/api/export/registry")).body;
      const find = (r, n) => (r.servers || []).find(s => s.name === n);
      const srvDiag = () => p.evaluate(() => {
        const d = document.querySelector("#srv-dlg"), b = document.querySelector("#srv-save");
        const err = document.querySelector("#srv-err"), bar = document.querySelector("#errbar"), msg = document.querySelector("#errbar-msg");
        return {
          open: !!(d && d.open), disabled: !!(b && b.disabled),
          err: err && !err.hidden ? err.textContent : "",
          bar: bar && !bar.hidden ? (msg ? msg.textContent : "") : ""
        };
      }).catch(() => ({}));
      // Клик и ответ POST/PUT /api/servers ждём вместе: один только опрос
      // закрытия диалога под нагрузкой пропускал медленный сохранённый ответ
      // (9-секундный потолок), а реальные отказы формы всё так же валят шаг.
      const saveSrv = async () => {
        await p.waitForSelector("#srv-save:not([disabled])", { state: "visible", timeout: 15000 });
        const respP = p.waitForResponse(r => {
          const m = r.request().method();
          const u = new URL(r.url());
          return (m === "POST" && u.pathname === "/api/servers") ||
            (m === "PUT" && u.pathname.indexOf("/api/servers/") === 0);
        }, { timeout: 30000 });
        await p.click("#srv-save");
        let resp;
        try {
          resp = await respP;
        } catch (e) {
          const d = await srvDiag();
          throw new Error("сохранение сервера: запрос не ушёл " + JSON.stringify(d));
        }
        try {
          await p.waitForFunction(() => {
            const d = document.querySelector("#srv-dlg");
            if (!d || !d.open) { return true; }
            const err = document.querySelector("#srv-err");
            if (err && !err.hidden) { return true; }
            const bar = document.querySelector("#errbar");
            return !!(bar && !bar.hidden);
          }, null, { timeout: 15000 });
        } catch (e) {
          const d = await srvDiag();
          throw new Error("сохранение сервера: диалог не закрылся после HTTP " + resp.status() + " " + JSON.stringify(d));
        }
        const ui = await srvDiag();
        if (ui.open) {
          if (ui.err) { throw new Error("сохранение сервера: " + ui.err); }
          if (ui.bar) { throw new Error("сохранение сервера: " + ui.bar); }
          throw new Error("сохранение сервера: диалог не закрылся после HTTP " + resp.status());
        }
        if (!resp.ok()) {
          let body = "";
          try { body = (await resp.text()).replace(/\s+/g, " ").trim().slice(0, 200); } catch (e) {}
          throw new Error("сохранение сервера: HTTP " + resp.status() + (body ? " " + body : ""));
        }
      };
      const openEdit = async (n) => {
        await p.waitForSelector(`[data-edit="${n}"]`, { state: "visible", timeout: 8000 });
        await p.click(`[data-edit="${n}"]`);
        await p.waitForSelector("#srv-dlg[open]");
      };
      const clearOauth = async () => {
        if (await p.isChecked("#sf-oauth-disabled")) { await p.uncheck("#sf-oauth-disabled"); }
        await p.fill("#sf-oauth-port", "");
        await p.fill("#sf-oauth-redirect", "");
        await p.fill("#sf-oauth-id", "");
        await p.fill("#sf-oauth-secret", "");
        await p.fill("#sf-oauth-scopes", "");
      };
      try {
        await p.goto(`${BASE}/#/servers`, { waitUntil: "networkidle" });
        await p.waitForSelector("#srv-new", { state: "visible", timeout: 8000 });
        await cleanup();

        // 1) новый stdio-сервер: OAuth-набор скрыт; http показывает и сохраняет поля
        await p.click("#srv-new");
        await p.waitForSelector("#srv-dlg[open]");
        assert(!(await p.isVisible("#sf-oauth")), "OAuth-набор виден для stdio");
        await p.fill("#sf-name", oauthName);
        await p.selectOption("#sf-transport", "http");
        await p.waitForSelector("#sf-oauth", { state: "visible", timeout: 5000 });
        await p.fill("#sf-url", "http://example.com/mcp");
        await p.fill("#sf-oauth-port", "8999");
        await p.fill("#sf-oauth-redirect", "http://127.0.0.1:8999/oauth/callback");
        await p.fill("#sf-oauth-id", "cid-1");
        await p.fill("#sf-oauth-secret", "s3cret");
        await p.fill("#sf-oauth-scopes", "read, write");
        await saveSrv();
        let r = await reg();
        let srv = find(r, oauthName);
        assert(srv, "сервер " + oauthName + " не создан");
        const oa = srv.oauth || {};
        assert(oa.callbackPort === 8999, "callbackPort = " + JSON.stringify(oa.callbackPort));
        assert(oa.redirectUrl === "http://127.0.0.1:8999/oauth/callback", "redirectUrl = " + oa.redirectUrl);
        assert(oa.clientId === "cid-1", "clientId = " + oa.clientId);
        assert(oa.clientSecret === "s3cret", "clientSecret в реестре = " + oa.clientSecret);
        assert(Array.isArray(oa.scopes) && oa.scopes.join(",") === "read,write", "scopes = " + JSON.stringify(oa.scopes));

        // 2) правка: маска ***, изменение другого поля сохраняет секрет
        await openEdit(oauthName);
        assert(await p.isVisible("#sf-oauth"), "OAuth-набор скрыт у http при правке");
        const masked = await p.inputValue("#sf-oauth-secret");
        assert(masked === "***", "секрет в форме = " + masked);
        await p.fill("#sf-oauth-port", "9001");
        await saveSrv();
        r = await reg();
        srv = find(r, oauthName);
        assert(srv && srv.oauth && srv.oauth.callbackPort === 9001, "callbackPort не обновился");
        assert(srv.oauth.clientSecret === "s3cret", "маска *** перезаписала секрет: " + srv.oauth.clientSecret);

        // 3) пустой секрет при других заполненных полях сохраняет секрет
        await openEdit(oauthName);
        await p.fill("#sf-oauth-port", "9002");
        await p.fill("#sf-oauth-secret", "");
        await saveSrv();
        r = await reg();
        srv = find(r, oauthName);
        assert(srv && srv.oauth && srv.oauth.callbackPort === 9002, "callbackPort 9002 не сохранился");
        assert(srv.oauth.clientSecret === "s3cret", "пустой секрет стёр сохранённый: " + srv.oauth.clientSecret);

        // 4) очистить все поля http-сервера и оставить disabled снятым — блок oauth снимается
        await openEdit(oauthName);
        await clearOauth();
        await saveSrv();
        r = await reg();
        srv = find(r, oauthName);
        assert(srv && !srv.oauth, "очищенный OAuth не снят: " + JSON.stringify(srv && srv.oauth));

        // 5) новый http-сервер без OAuth-полей не получает oauth; disabled=true сохраняется
        await p.click("#srv-new");
        await p.waitForSelector("#srv-dlg[open]");
        await p.fill("#sf-name", plainName);
        await p.selectOption("#sf-transport", "http");
        await p.waitForSelector("#sf-oauth", { state: "visible", timeout: 5000 });
        await p.fill("#sf-url", "http://example.com/plain");
        await saveSrv();
        r = await reg();
        let plain = find(r, plainName);
        assert(plain, "сервер " + plainName + " не создан");
        assert(!plain.oauth, "пустой oauth отправлен: " + JSON.stringify(plain.oauth));
        await openEdit(plainName);
        await p.check("#sf-oauth-disabled");
        await saveSrv();
        r = await reg();
        plain = find(r, plainName);
        assert(plain && plain.oauth && plain.oauth.disabled === true, "oauth.disabled не сохранён: " + JSON.stringify(plain && plain.oauth));
        // 6) снять disabled и оставить поля пустыми — блок снимается и у сервера только с disabled
        await openEdit(plainName);
        await clearOauth();
        await saveSrv();
        r = await reg();
        plain = find(r, plainName);
        assert(plain && !plain.oauth, "oauth с одним disabled не снят: " + JSON.stringify(plain && plain.oauth));

        // 7) POST нового сервера: литерал "***" в секрете не уходит секретом
        await p.click("#srv-new");
        await p.waitForSelector("#srv-dlg[open]");
        await p.fill("#sf-name", starName);
        await p.selectOption("#sf-transport", "http");
        await p.waitForSelector("#sf-oauth", { state: "visible", timeout: 5000 });
        await p.fill("#sf-url", "http://example.com/star");
        await p.fill("#sf-oauth-id", "cid-2");
        await p.fill("#sf-oauth-secret", "***");
        await saveSrv();
        r = await reg();
        const star = find(r, starName);
        assert(star && star.oauth && star.oauth.clientId === "cid-2", "сервер " + starName + " без clientId");
        assert(!star.oauth.clientSecret || star.oauth.clientSecret === "", "литерал *** ушёл секретом на POST: " + star.oauth.clientSecret);

        return `создан oauth (port 8999), *** и пустой секрет сохраняют s3cret, очистка снимает oauth, plain disabled удаляется, POST *** не секрет`;
      } finally {
        await cleanup();
        await ctx.close();
      }
    });

    await step("O2 mock OAuth: маска секрета, сохранение при ***, валидация callbackPort", async () => {
      const ctx = await browser.newContext({ viewport: { width: 1280, height: 900 } });
      const p = watchPage(await ctx.newPage(), "O2");
      try {
        await p.goto(`${BASE}/?mock=1#/servers`, { waitUntil: "networkidle" });
        await p.waitForSelector("#srv-new", { state: "visible", timeout: 8000 });
        const sfx = Date.now().toString(36) + randomBytes(3).toString("hex");
        const name = "p4-mock-oauth-" + sfx;
        const name2 = "p4-mock-star-" + sfx;
        await p.click("#srv-new");
        await p.waitForSelector("#srv-dlg[open]");
        await p.fill("#sf-name", name);
        await p.selectOption("#sf-transport", "http");
        await p.waitForSelector("#sf-oauth", { state: "visible", timeout: 5000 });
        await p.fill("#sf-url", "http://example.com/mock");
        await p.fill("#sf-oauth-port", "8998");
        await p.fill("#sf-oauth-id", "cid-mock");
        await p.fill("#sf-oauth-secret", "s3cret");
        await p.click("#srv-save");
        await p.waitForFunction(() => !document.querySelector("#srv-dlg").open, null, { timeout: 8000 });
        await p.waitForSelector(`[data-edit="${name}"]`, { state: "visible", timeout: 8000 });
        await p.click(`[data-edit="${name}"]`);
        await p.waitForSelector("#srv-dlg[open]");
        assert(await p.inputValue("#sf-oauth-secret") === "***", "mock GET не маскирует clientSecret: " + await p.inputValue("#sf-oauth-secret"));
        await p.fill("#sf-oauth-port", "8997");
        await p.click("#srv-save");
        await p.waitForFunction(() => !document.querySelector("#srv-dlg").open, null, { timeout: 8000 });
        await p.click(`[data-edit="${name}"]`);
        await p.waitForSelector("#srv-dlg[open]");
        assert(await p.inputValue("#sf-oauth-port") === "8997", "mock PUT не сохранил callbackPort");
        assert(await p.inputValue("#sf-oauth-secret") === "***", "mock PUT с *** потерял секрет");
        // валидация callbackPort вне диапазона — ошибка в форме, не сохранение
        await p.fill("#sf-oauth-port", "70000");
        await p.click("#srv-save");
        await p.waitForFunction(() => {
          const e = document.querySelector("#srv-err");
          return e && !e.hidden && /65535/.test(e.textContent) && document.querySelector("#srv-dlg").open;
        }, null, { timeout: 5000 });
        await p.click("#srv-cancel");
        await p.waitForFunction(() => !document.querySelector("#srv-dlg").open, null, { timeout: 5000 });
        // POST с литералом *** не сохраняет секрет: при правке поле пустое
        await p.click("#srv-new");
        await p.waitForSelector("#srv-dlg[open]");
        await p.fill("#sf-name", name2);
        await p.selectOption("#sf-transport", "http");
        await p.waitForSelector("#sf-oauth", { state: "visible", timeout: 5000 });
        await p.fill("#sf-url", "http://example.com/mock2");
        await p.fill("#sf-oauth-id", "cid-mock2");
        await p.fill("#sf-oauth-secret", "***");
        await p.click("#srv-save");
        await p.waitForFunction(() => !document.querySelector("#srv-dlg").open, null, { timeout: 8000 });
        await p.click(`[data-edit="${name2}"]`);
        await p.waitForSelector("#srv-dlg[open]");
        const starSecret = await p.inputValue("#sf-oauth-secret");
        assert(starSecret === "", "mock POST сохранил литерал *** как секрет: " + starSecret);
        await p.click("#srv-cancel");
        return "mock: GET маскирует ***, PUT сохраняет секрет, callbackPort 70000 отклонён, POST *** не секрет";
      } finally {
        await ctx.close();
      }
    });

    await step("O3 startAuth: POST authorize 500 показывает ошибку в диалоге и #errbar", async () => {
      const ctx = await browser.newContext({ viewport: { width: 1280, height: 900 } });
      const p = watchPage(await ctx.newPage(), "O3");
      const sfx = Date.now().toString(36) + randomBytes(3).toString("hex");
      const srvName = "p4-auth-err-" + sfx;
      const setName = "p4autherr" + sfx;
      let setId = "";
      try {
        await p.goto(`${BASE}/`, { waitUntil: "networkidle" });
        const srv = await api(p, "/api/servers", {
          method: "POST",
          body: JSON.stringify({ name: srvName, transport: "http", url: "http://127.0.0.1:1/mcp" })
        });
        assert(srv.status === 201, "сервер для O3: HTTP " + srv.status + " " + JSON.stringify(srv.body).slice(0, 160));
        const set = await api(p, "/api/sets", {
          method: "POST",
          body: JSON.stringify({ name: setName, servers: [srvName] })
        });
        assert(set.status === 201, "набор для O3: HTTP " + set.status + " " + JSON.stringify(set.body).slice(0, 160));
        setId = (set.body && (set.body.id || set.body.name)) || setName;
        let authPosts = 0;
        await p.route("**/api/sets/*/servers/*/authorize", route => {
          if (route.request().method() !== "POST") { return route.continue(); }
          authPosts++;
          return route.fulfill({
            status: 500, contentType: "application/json",
            body: JSON.stringify({ error: "authorize upstream boom" })
          });
        });
        await p.goto(`${BASE}/#/set/${setId}`, { waitUntil: "networkidle" });
        await p.waitForFunction(() => !!document.querySelector("#set-name"), null, { timeout: 8000 });
        await p.evaluate(() => { location.hash = "#/servers"; });
        await p.waitForFunction((name) => {
          const b = document.querySelector(`[data-authorize="${name}"]`);
          return !!(b && b.offsetParent !== null);
        }, srvName, { timeout: 8000 });
        await p.click(`[data-authorize="${srvName}"]`);
        await p.waitForSelector("#auth-dlg[open]", { timeout: 5000 });
        await waitFor(() => p.evaluate(() => {
          const note = document.querySelector("#auth-note");
          const bar = document.querySelector("#errbar");
          const msg = document.querySelector("#errbar-msg");
          const noteText = (note && !note.hidden) ? note.textContent : "";
          const barText = (bar && !bar.hidden && msg) ? msg.textContent : "";
          return noteText.indexOf("authorize upstream boom") >= 0 && barText.indexOf("authorize upstream boom") >= 0
            ? { note: noteText, bar: barText } : null;
        }), "ошибка authorize не показалась в диалоге и #errbar", 5000);
        const shown = await p.evaluate(() => ({
          open: document.querySelector("#auth-dlg").open,
          note: document.querySelector("#auth-note").textContent,
          bar: document.querySelector("#errbar-msg").textContent
        }));
        assert(shown.open, "диалог OAuth закрылся при ошибке");
        assert(shown.note.indexOf("authorize upstream boom") >= 0, "ошибка не в диалоге: " + shown.note);
        assert(shown.bar.indexOf("authorize upstream boom") >= 0, "ошибка не в #errbar: " + shown.bar);
        await waitFor(() => authPosts >= 2, "нет повтора POST authorize после ошибки", 5000);
        await p.click("#auth-done");
        await p.waitForFunction(() => !document.querySelector("#auth-dlg").open, null, { timeout: 5000 });
        return "POST authorize 500: ошибка в диалоге и #errbar, повтор " + authPosts;
      } finally {
        const dlgOpen = await p.evaluate(() => {
          const d = document.querySelector("#auth-dlg");
          if (d && d.open) { const b = document.querySelector("#auth-done"); if (b) { b.click(); } return true; }
          return false;
        }).catch(() => false);
        if (dlgOpen) { /* клик уже закрыл */ }
        if (setId) { await api(p, "/api/sets/" + encodeURIComponent(setId), { method: "DELETE" }).catch(() => {}); }
        await api(p, "/api/servers/" + encodeURIComponent(srvName), { method: "DELETE" }).catch(() => {});
        await ctx.close();
      }
    });

    const AXE_ROUTES = [
      "#/", "#/sets", "#/stats/today", "#/servers", "#/vars",
      "#/set/demo/overview", "#/set/demo/servers", "#/set/demo/keys",
      "#/set/demo/tools", "#/set/demo/search", "#/set/demo/skills",
      "#/set/demo/calls", "#/set/demo/logs"
    ];
    const AXE_COMBOS = [
      { id: "1280-default-dark-en", width: 1280, height: 900, theme: "default", palette: "dark", lang: "en" },
      { id: "1280-default-light-ru", width: 1280, height: 900, theme: "default", palette: "light", lang: "ru" },
      { id: "375-default-dark-ru", width: 375, height: 812, theme: "default", palette: "dark", lang: "ru" },
      { id: "768-win98-w98-ru", width: 768, height: 1024, theme: "win98", palette: "w98", lang: "ru" }
    ];

    await step("X1 axe-core 4.14.1: 13 маршрутов × 4 темы/языка/ширины (52 страницы), 0 нарушений и overflow", async () => {
      const fails = [];
      const kinds = {};
      for (const c of AXE_COMBOS) {
        const cctx = await prefsContext(browser, c);
        const cp = watchPage(await cctx.newPage(), "X1-" + c.id);
        try {
          for (let i = 0; i < AXE_ROUTES.length; i++) {
            const hash = AXE_ROUTES[i];
            await cp.goto(`${BASE}/?mock=1&t=x1-${c.id}-${i}${hash}`, { waitUntil: "networkidle" });
            if (hash === "#/set/demo/keys") {
              await cp.waitForSelector('#key-list .keyitem[data-revoked="true"]', { timeout: 5000 });
            }
            await cp.waitForTimeout(250);
            const s = await prefsSnapshot(cp);
            if (s.theme !== c.theme || s.palette !== c.palette || s.lang !== c.lang) {
              fails.push(`${c.id} ${hash}: тема/палитра/язык ${s.theme}/${s.palette}/${s.lang}, ждали ${c.theme}/${c.palette}/${c.lang}`);
            }
            if (s.sw > s.cw + 1) { fails.push(`${c.id} ${hash}: overflow ${s.sw}>${s.cw}`); }
            const vs = await axeViolations(cp);
            for (const v of vs) { kinds[v.id] = (kinds[v.id] || 0) + 1; }
            if (vs.length) { fails.push(`${c.id} ${hash}: ${axeSummary(vs)}`); }
          }
        } finally {
          await cctx.close();
        }
      }
      const kindText = Object.entries(kinds).map(([k, n]) => `${k}×${n}`).join(", ");
      assert(!fails.length, `${fails.length} страниц с нарушениями${kindText ? " (" + kindText + ")" : ""}: ` + fails.slice(0, 6).join(" | ") + (fails.length > 6 ? ` | +${fails.length - 6}` : ""));
      return `${AXE_COMBOS.length} комбинации × ${AXE_ROUTES.length} маршрутов = ${AXE_COMBOS.length * AXE_ROUTES.length} страниц`;
    });

    const KEY_PALETTES = [
      { theme: "default", palette: "dark" },
      { theme: "default", palette: "light" },
      { theme: "default", palette: "nord" },
      { theme: "default", palette: "gruvbox" },
      { theme: "win98", palette: "w98" },
      { theme: "win98", palette: "w98-cool" },
      { theme: "win98", palette: "w98-warm" },
      { theme: "win98", palette: "w98-hc" }
    ];

    await step("X2 axe-core: #/set/demo/keys все 8 палитр × EN/RU × 1280/375 (32 страницы), 0 нарушений", async () => {
      const fails = [];
      const kinds = {};
      let total = 0;
      for (const width of [1280, 375]) {
        for (const lang of ["en", "ru"]) {
          for (const pal of KEY_PALETTES) {
            const c = {
              id: `keys-${width}-${pal.theme}-${pal.palette}-${lang}`,
              width, height: width === 375 ? 812 : 900,
              theme: pal.theme, palette: pal.palette, lang
            };
            const cctx = await prefsContext(browser, c);
            const cp = watchPage(await cctx.newPage(), "X2-" + c.id);
            try {
              await cp.goto(`${BASE}/?mock=1&t=x2-${c.id}#/set/demo/keys`, { waitUntil: "networkidle" });
              await cp.waitForSelector('#key-list .keyitem[data-revoked="true"]', { timeout: 5000 });
              await cp.waitForTimeout(100);
              const s = await prefsSnapshot(cp);
              total++;
              if (s.theme !== c.theme || s.palette !== c.palette || s.lang !== c.lang) {
                fails.push(`${c.id}: тема/палитра/язык ${s.theme}/${s.palette}/${s.lang}, ждали ${c.theme}/${c.palette}/${c.lang}`);
              }
              if (s.sw > s.cw + 1) { fails.push(`${c.id}: overflow ${s.sw}>${s.cw}`); }
              const vs = await axeViolations(cp);
              for (const v of vs) { kinds[v.id] = (kinds[v.id] || 0) + 1; }
              if (vs.length) { fails.push(`${c.id}: ${axeSummary(vs, 2)}`); }
            } finally {
              await cctx.close();
            }
          }
        }
      }
      const kindText = Object.entries(kinds).map(([k, n]) => `${k}×${n}`).join(", ");
      assert(!fails.length, `${fails.length} страниц с нарушениями${kindText ? " (" + kindText + ")" : ""}: ` + fails.slice(0, 8).join(" | ") + (fails.length > 8 ? ` | +${fails.length - 8}` : ""));
      return `${total} страниц keys: 8 палитр × EN/RU × 1280/375, 0 нарушений`;
    });

    await step("X3 axe-core /login: EN/RU × dark/light × 1280/375 (8 комбинаций), 0 нарушений, цели >=44 px", async () => {
      const fails = [];
      const combos = [];
      for (const width of [1280, 375]) {
        for (const lang of ["en", "ru"]) {
          for (const theme of ["dark", "light"]) {
            combos.push({ width, height: width === 375 ? 812 : 900, lang, theme });
          }
        }
      }
      for (let i = 0; i < combos.length; i++) {
        const c = combos[i];
        const id = `login-${c.width}-${c.lang}-${c.theme}`;
        const lctx = await browser.newContext({ viewport: { width: c.width, height: c.height }, colorScheme: c.theme });
        const lp = watchPage(await lctx.newPage(), "X3-" + id);
        try {
          const resp = await lp.goto(`${LOGIN_BASE}/login?lang=${c.lang}&theme=${c.theme}&t=x3-${i}`, { waitUntil: "networkidle" });
          const info = await lp.evaluate(() => {
            const html = document.documentElement;
            const controls = Array.from(document.querySelectorAll('label, input:not([type="hidden"]), button, .prefs a'))
              .filter(e => e.offsetParent !== null)
              .map(e => {
                const r = e.getBoundingClientRect();
                return { t: (e.id || e.getAttribute("aria-label") || e.textContent || e.tagName).trim().replace(/\s+/g, " ").slice(0, 28), w: Math.round(r.width), h: Math.round(r.height) };
              });
            return {
              lang: html.lang, theme: html.dataset.theme,
              sw: html.scrollWidth, cw: html.clientWidth,
              hasPass: !!document.querySelector('input[type="password"]'),
              form: !!document.querySelector('form[action="/api/login"]'),
              controls
            };
          });
          if (!resp || resp.status() !== 200) { fails.push(`${id}: GET /login HTTP ${resp ? resp.status() : "нет ответа"}`); }
          if (!info.hasPass || !info.form) { fails.push(`${id}: /login без формы входа (pass=${info.hasPass}, form=${info.form})`); }
          if (info.lang !== c.lang || info.theme !== c.theme) { fails.push(`${id}: lang/theme ${info.lang}/${info.theme}, ждали ${c.lang}/${c.theme}`); }
          if (info.sw > info.cw + 1) { fails.push(`${id}: overflow ${info.sw}>${info.cw}`); }
          const tiny = info.controls.filter(x => x.w < 44 || x.h < 44);
          if (tiny.length) { fails.push(`${id}: цели <44px: ${tiny.slice(0, 4).map(x => `${x.t} ${x.w}x${x.h}`).join(", ")}`); }
          const vs = await axeViolations(lp);
          if (vs.length) { fails.push(`${id}: ${axeSummary(vs)}`); }
        } finally {
          await lctx.close();
        }
      }
      assert(!fails.length, `${fails.length} провалов: ` + fails.slice(0, 6).join(" | ") + (fails.length > 6 ? ` | +${fails.length - 6}` : ""));
      return `${combos.length} комбинаций /login (EN/RU × dark/light × 1280/375), цели >=44 px`;
    });

    await step("P6R4-PW1 прямой адрес без сессии ведёт на /login, query и hash ждут входа", async () => {
      const ctx = await browser.newContext({ viewport: { width: 390, height: 844 } });
      const p = watchPage(await ctx.newPage(), "PW1");
      try {
        await p.goto(`${LOGIN_BASE}/?p6q=1#/vars`, { waitUntil: "domcontentloaded" });
        await waitFor(async () => {
          const u = new URL(p.url());
          return u.pathname === "/login";
        }, "редирект на /login", 8000);
        const info = await p.evaluate(() => {
          const f = document.querySelector("#login-form");
          const next = f && f.elements ? f.elements.next : null;
          const r = document.documentElement;
          const pass = document.querySelector("#password");
          const btn = f && f.querySelector('button[type="submit"]');
          const pr = pass ? pass.getBoundingClientRect() : null;
          const br = btn ? btn.getBoundingClientRect() : null;
          return {
            form: !!f, pass: !!pass, next: next ? next.value : "",
            search: location.search, sw: r.scrollWidth, cw: r.clientWidth,
            passVisible: !!pass && pass.getClientRects().length > 0 && pr.width > 0,
            btnVisible: !!btn && btn.getClientRects().length > 0 && br.width >= 44 && br.height >= 44
          };
        });
        assert(info.form && info.pass, "нет формы входа на /login");
        assert(info.search.indexOf("next=") >= 0, "в адресе /login нет next: " + info.search);
        assert(info.next.indexOf("/?p6q=1") === 0, "скрытый next не сохранил query: " + info.next);
        assert(info.sw <= info.cw + 1, `мобильный /login overflow ${info.sw}/${info.cw}`);
        assert(info.passVisible && info.btnVisible, "поле пароля или кнопка входа не видны/меньше 44px");
        return "редирект /login?next=…, query в next, 390px без overflow";
      } finally {
        await ctx.close();
      }
    });

    if (!LOGIN_PASSWORD) {
      console.log("skip P6R4-PW2 вход/выход/BFCache (ACC_LOGIN_PASSWORD не задан)");
    } else {
      await step("P6R4-PW2 вход с deep link, выход чистит DOM/секрет, назад не показывает панель, cookie отклонена", async () => {
        const ctx = await browser.newContext({ viewport: { width: 1280, height: 900 } });
        const p = watchPage(await ctx.newPage(), "PW2");
        let sid = "";
        try {
          await p.goto(`${LOGIN_BASE}/?p6q=1#/vars`, { waitUntil: "domcontentloaded" });
          await waitFor(async () => new URL(p.url()).pathname === "/login", "редирект на /login", 8000);
          if (await p.isVisible("#user").catch(() => false)) { await p.fill("#user", LOGIN_USER); }
          await p.fill("#password", LOGIN_PASSWORD);
          await p.click('#login-form button[type="submit"]');
          await waitFor(async () => {
            const u = new URL(p.url());
            return u.pathname !== "/login" && u.hash === "#/vars";
          }, "после входа нет deep link: " + p.url(), 10000);
          const landed = await p.evaluate(() => ({ query: location.search, hash: location.hash }));
          assert(landed.query === "?p6q=1", "query не пережил вход: " + landed.query);
          assert(landed.hash === "#/vars", "hash не пережил вход: " + landed.hash);
          await p.waitForSelector("#vars-h", { state: "visible", timeout: 8000 });

          const name = "p6auth" + Date.now().toString(36);
          const cr = await api(p, "/api/sets", { method: "POST", body: JSON.stringify({ name }) });
          assert(cr.status === 200 || cr.status === 201, "POST /api/sets: " + cr.status + " " + JSON.stringify(cr.body).slice(0, 120));
          const stv = await api(p, "/api/state");
          const set = (stv.body.sets || []).find(x => x.name === name || x.id === name);
          assert(!!set, "набор " + name + " не появился в /api/state");
          sid = set.id;
          await p.goto(`${LOGIN_BASE}/#/set/${encodeURIComponent(sid)}/keys`, { waitUntil: "domcontentloaded" });
          await p.waitForSelector("#key-form", { state: "visible", timeout: 8000 });
          await p.fill("#key-label", "cached-key");
          await p.click('#key-form button[type="submit"]');
          const token = await waitFor(async () => {
            const t = ((await p.textContent("#new-key").catch(() => "")) || "").trim();
            return t && t !== "—" && t.length >= 8 ? t : null;
          }, "токен ключа не показан", 15000);
          assert(await p.isVisible("#logout"), "кнопка выхода не видна в password-режиме");
          const oldCookies = await ctx.cookies();
          const oldCookie = oldCookies.map(c => c.name + "=" + c.value).join("; ");
          await p.click("#logout");
          await waitFor(async () => new URL(p.url()).pathname === "/login", "после выхода нет /login: " + p.url(), 8000);
          const out = await p.evaluate(() => ({
            form: !!document.querySelector("#login-form"),
            body: document.body.innerText || "",
            panel: !!document.querySelector("#host-h") || !!document.querySelector("#set-name")
          }));
          assert(out.form, "после выхода нет формы входа");
          assert(!out.panel && out.body.indexOf(token) < 0, "после выхода в DOM осталась панель или токен");
          const leftCookies = await ctx.cookies();
          assert(!leftCookies.some(c => oldCookies.some(o => o.name === c.name && o.value === c.value)), "cookie сессии осталась в браузере после выхода");
          // Старую cookie проверяем вне страницы: /login закрыт CSP default-src 'none' и fetch из DOM запрещён.
          const deniedResp = await fetch(`${LOGIN_BASE}/api/state`, { headers: { Accept: "application/json", Cookie: oldCookie } });
          const denied = { status: deniedResp.status, text: await deniedResp.text() };
          assert(denied.status === 401, "старая cookie принята после выхода: HTTP " + denied.status + " " + denied.text.slice(0, 80));

          await p.goBack({ waitUntil: "domcontentloaded" }).catch(() => {});
          await p.waitForTimeout(400);
          const back = await p.evaluate(() => {
            const b = document.body ? document.body.innerText || "" : "";
            return {
              href: location.href,
              form: !!document.querySelector("#login-form"),
              expired: !!document.querySelector("#session-expired"),
              panel: !!document.querySelector("#host-h") || !!document.querySelector("#set-name") || !!document.querySelector("#pnav"),
              leak: b.indexOf("cached-key") >= 0 || !!document.querySelector("#new-key") && document.querySelector("#new-key").textContent.length > 0
            };
          });
          assert(!back.panel && !back.leak, "назад показал панель/секрет: " + JSON.stringify({ href: back.href, panel: back.panel, leak: back.leak }));
          assert(back.form || back.expired, "назад не показал вход/истёкшую сессию: " + back.href);

          // Уборка: после выхода cookie нет — входим снова и удаляем тестовый набор.
          if (!(await p.isVisible("#login-form").catch(() => false))) {
            await p.goto(`${LOGIN_BASE}/login?next=%2F`, { waitUntil: "domcontentloaded" });
          }
          if (await p.isVisible("#user").catch(() => false)) { await p.fill("#user", LOGIN_USER); }
          await p.fill("#password", LOGIN_PASSWORD);
          await p.click('#login-form button[type="submit"]');
          await waitFor(async () => new URL(p.url()).pathname !== "/login", "повторный вход для уборки", 10000);
          const del = await api(p, "/api/sets/" + encodeURIComponent(sid), { method: "DELETE" });
          assert(del.status === 200 || del.status === 204, "уборка набора: HTTP " + del.status);
          sid = "";

          // Мобильная password-панель: выход виден, горизонтального overflow нет.
          const mctx = await browser.newContext({ viewport: { width: 390, height: 844 } });
          const mp = watchPage(await mctx.newPage(), "PW2-mobile");
          try {
            await mp.goto(`${LOGIN_BASE}/login?lang=ru&theme=dark`, { waitUntil: "domcontentloaded" });
            if (await mp.isVisible("#user").catch(() => false)) { await mp.fill("#user", LOGIN_USER); }
            await mp.fill("#password", LOGIN_PASSWORD);
            await mp.click('#login-form button[type="submit"]');
            await mp.waitForSelector("#host-h", { state: "visible", timeout: 8000 });
            const m = await mp.evaluate(() => {
              const btn = document.querySelector("#logout");
              const r = btn ? btn.getBoundingClientRect() : null;
              return {
                sw: document.documentElement.scrollWidth, cw: document.documentElement.clientWidth,
                logout: !!btn && btn.getClientRects().length > 0 && r.width > 0 && !btn.hidden,
                logoutAuth: document.documentElement.getAttribute("data-auth") || ""
              };
            });
            assert(m.sw <= m.cw + 1, `мобильная password-панель overflow ${m.sw}/${m.cw}`);
            assert(m.logout, "кнопка выхода не видна на 390 в password-режиме");
          } finally {
            await mctx.close();
          }
          return "deep link query+hash, токен вычищен, /api/state 401, назад без панели; 390px logout виден";
        } finally {
          if (sid) {
            try {
              if (await p.isVisible("#login-form").catch(() => false)) {
                if (await p.isVisible("#user").catch(() => false)) { await p.fill("#user", LOGIN_USER); }
                await p.fill("#password", LOGIN_PASSWORD);
                await p.click('#login-form button[type="submit"]');
                await waitFor(async () => new URL(p.url()).pathname !== "/login", "уборка после сбоя", 8000);
              }
              await api(p, "/api/sets/" + encodeURIComponent(sid), { method: "DELETE" });
            } catch (e) { console.log("cleanup p6auth: " + e.message); }
          }
          await ctx.close();
        }
      });
    }

    await step("C1 копирование без navigator.clipboard: copy event, индикатор copied, текст = #endpoint", async () => {
      const cctx = await browser.newContext({ viewport: { width: 1280, height: 900 } });
      await cctx.addInitScript(() => {
        try { Object.defineProperty(navigator, "clipboard", { value: undefined, configurable: true }); } catch (e) {}
        window.__copyEvents = [];
        window.addEventListener("copy", (e) => {
          let dt = "";
          try { if (e.clipboardData) { dt = e.clipboardData.getData("text/plain") || ""; } } catch (err) {}
          const ae = document.activeElement;
          const sel = window.getSelection ? String(window.getSelection()) : "";
          window.__copyEvents.push({
            dt, sel,
            val: ae && typeof ae.value === "string" ? ae.value : "",
            tag: ae ? ae.tagName : ""
          });
        }, true);
      });
      const cp = watchPage(await cctx.newPage(), "C1");
      try {
        await cp.goto(`${BASE}/?mock=1&t=copy-fallback#/set/demo/overview`, { waitUntil: "networkidle" });
        await cp.waitForSelector("#copy:not([disabled])", { timeout: 8000 });
        await cp.waitForFunction(() => {
          const e = document.querySelector("#endpoint");
          return e && e.textContent.trim() && e.textContent.trim() !== "—";
        }, null, { timeout: 8000 });
        const pre = await cp.evaluate(() => ({
          clip: typeof navigator.clipboard,
          endpoint: document.querySelector("#endpoint").textContent.trim()
        }));
        assert(pre.clip === "undefined", "navigator.clipboard не undefined: " + pre.clip);
        assert(/^https?:\/\//.test(pre.endpoint), "#endpoint пустой: " + pre.endpoint);
        await cp.click("#copy");
        await cp.waitForFunction(() => {
          const el = document.querySelector("#copy-label");
          const t = el ? el.textContent.trim() : "";
          return /^(copied|✓|failed|⚠|скопировано|не удалось)/.test(t);
        }, null, { timeout: 3000 });
        const after = await cp.evaluate(() => ({
          label: document.querySelector("#copy-label").textContent.trim(),
          events: window.__copyEvents || []
        }));
        const copied = after.events.some(ev => ev.dt === pre.endpoint || ev.sel === pre.endpoint || ev.val === pre.endpoint);
        assert(/^(copied|✓)$/.test(after.label), `индикатор после #copy = «${after.label}» (ждали copied/✓)`);
        assert(copied, `copy event без endpoint ${pre.endpoint}: ${JSON.stringify(after.events)}`);
        return `индикатор «${after.label}», скопирован ${pre.endpoint}`;
      } finally {
        await cctx.close();
      }
    });

    await step("W1 страница без JS-ошибок и ошибок консоли", async () => {
      assert(jsErrors.length === 0, jsErrors.join(" | "));
      return "0 ошибок";
    });
  } finally {
    await browser.close();
  }

  const failed = results.filter(r => !r.pass);
  for (const r of results) {
    console.log(`${r.pass ? "ok" : "FAIL"} ${r.name}${r.pass ? (r.extra ? " — " + r.extra : "") : " :: " + r.why}`);
  }
  console.log(JSON.stringify({ total: results.length, failed: failed.length, failedList: failed.map(f => f.name + " :: " + f.why) }, null, 1));
  process.exit(failed.length ? 1 : 0);
})().catch(e => {
  console.log(JSON.stringify({ total: results.length, failed: results.filter(r => !r.pass).length, fatal: String(e && e.stack || e) }, null, 1));
  process.exit(1);
});
