// Приёмка панели: 45 сценариев (33 без ACC_DAP и 12 с ACC_DAP) от чистого каталога данных — рейл,
// наборы, серверы, ключи, инструменты, поиск, статистика, журнал, переменные,
// импорт.
//
// Запуск (нужен playwright; панель поднимается на чистом каталоге, без пароля):
//   MCPRIG_DATA_DIR=$(mktemp -d) MCPRIG_AUTH=off MCPRIG_PORT=9131 ./mcprig panel &
//   ACC_BASE=http://127.0.0.1:9131 ACC_DAP=/path/to/stdio-mcp npm i -g playwright && node panel.cjs
//
// ACC_DAP — любой stdio MCP-сервер: по нему проверяются привязка, инструменты и журнал.
// Без ACC_DAP эти шаги пропускаются (в CI браузер есть, stdio-сервера нет), остальные
// выполняются, и итог failed считается по выполненным.
const { chromium } = require("playwright");
const fs = require("fs");
const os = require("os");
const path = require("path");
const BASE = process.env.ACC_BASE || "http://127.0.0.1:9131";
const DAP = process.env.ACC_DAP || "";

const results = [];
let page, dialogMode = "accept", dialogs = [];

function ok(name, extra) { results.push({ name, pass: true, extra: extra === undefined ? "" : String(extra) }); }
function bad(name, why) { results.push({ name, pass: false, why: String(why).replace(/\s+/g, " ").slice(0, 300) }); }
let lastStep = "-";
async function step(name, fn) {
  lastStep = name;
  try {
    const v = await fn();
    if (v === false) { bad(name, "assert"); } else { ok(name, v); }
  } catch (e) { bad(name, e.message); }
}
const skipped = [];
function skip(name) { skipped.push(name); console.log(`skip ${name} (ACC_DAP не задан)`); }
// Шаги с привязанным stdio-сервером: без ACC_DAP их нечем проверить.
const stepDap = (name, fn) => (DAP ? step(name, fn) : skip(name));
const api = async (path, opts) => page.evaluate(async ([p, o]) => {
  const r = await fetch(p, Object.assign({ headers: { Origin: location.origin, "Content-Type": "application/json" } }, o || {}));
  const t = await r.text();
  try { return { status: r.status, body: JSON.parse(t) }; } catch (e) { return { status: r.status, body: t }; }
}, [path, opts || null]);
const state = async () => (await api("/api/state")).body;
const setOf = async id => ((await state()).sets || []).find(s => s.id === id);
async function go(hash) {
  const url = `${BASE}/${hash}`;
  const same = page.url() === url;
  await page.goto(url, { waitUntil: "networkidle" });
  if (same) { await page.reload({ waitUntil: "networkidle" }); } // goto на тот же адрес не перезагружает: маршрут не отработает
  // ждём, пока маршрут отработает и страница отрисуется: иначе следующий шаг
  // проверяет ещё пустой DOM и падает «элемента нет»
  // Таймаут здесь — провал шага, а не повод идти дальше: иначе следующий шаг
  // падает «элемента нет» на недорисованной странице и прячет настоящую причину.
  await page.waitForFunction((h) => location.hash === h, hash, { timeout: 8000 });
  if (hash.indexOf("#/set/") === 0) {
    await page.waitForFunction(() => document.querySelectorAll("#tabs button[data-tab]").length >= 6, null, { timeout: 8000 });
  }
  await page.waitForTimeout(400);
}
async function waitFor(fn, ms = 15000, gap = 300) {
  const end = Date.now() + ms;
  while (Date.now() < end) { const v = await fn(); if (v) return v; await page.waitForTimeout(gap); }
  return null;
}
// Каталог набора греется по первому контакту клиента (prewarm on contact):
// пока клиент не пришёл, /api/sets/<id>/tools пуст, и таблица tools в панели
// тоже пуста. Выдаём ключ и делаем один tools/list прямо на эндпоинте набора.
async function warmCatalog(id) {
  const set = await setOf(id);
  if (!set) throw new Error("набора " + id + " нет");
  const issued = await api(`/api/sets/${id}/keys`, { method: "POST", body: JSON.stringify({ label: "acceptance-contact" }) });
  const token = issued.body && issued.body.token;
  if (!token) throw new Error("ключ для контакта не выдан: " + JSON.stringify(issued.body).slice(0, 200));
  const url = `http://${new URL(BASE).hostname}:${set.port}/mcp`;
  let answered = false, last = "";
  for (let i = 0; i < 40 && !answered; i++) {
    const r = await fetch(url, {
      method: "POST",
      headers: { "Content-Type": "application/json", "Accept": "application/json, text/event-stream", Authorization: "Bearer " + token },
      body: JSON.stringify({ jsonrpc: "2.0", id: 1, method: "tools/list", params: {} }),
    }).catch(() => null);
    answered = !!(r && r.ok);
    last = r ? "HTTP " + r.status : "нет ответа";
    if (!answered) await new Promise(res => setTimeout(res, 500));
  }
  if (!answered) throw new Error("набор " + id + " не принял tools/list за 20 с: " + last);
  const n = await waitFor(async () => {
    const t = (await api(`/api/sets/${id}/tools`)).body.tools;
    return t && t.length ? t.length : null;
  }, 40000);
  if (!n) throw new Error("каталог пуст через 40 с после контакта: /api/sets/" + id + "/tools");
  return n;
}

(async () => {
  const browser = await chromium.launch();
  const context = await browser.newContext({ viewport: { width: 1280, height: 900 }, permissions: ["clipboard-read", "clipboard-write"] });
  page = await context.newPage();
  const consoleErrors = [], httpErrors = [];
  const toolsLog = [];
page.on("response", async (r) => {
  if (!/\/tools(\?|$)/.test(r.url())) return;
  let n = -1;
  try { const j = await r.json(); n = Array.isArray(j.tools) ? j.tools.length : -1; } catch (e) { n = -2; }
  toolsLog.push({ t: Date.now(), status: r.status(), n });
});
page.on("pageerror", e => consoleErrors.push("pageerror@" + lastStep + ": " + (e.stack || e.message).split("\n").slice(0, 4).join(" / ")));
  page.on("console", m => { if (m.type() === "error" && !/Failed to load resource/.test(m.text())) consoleErrors.push(m.text()); });
  page.on("response", r => { if (r.status() >= 400) httpErrors.push(r.status() + " " + r.request().method() + " " + new URL(r.url()).pathname + new URL(r.url()).search); });
  page.on("dialog", d => { dialogs.push(d.message()); if (dialogMode === "accept") { d.accept(); } else { d.dismiss(); } });

  await page.goto(`${BASE}/#/`, { waitUntil: "networkidle" });
  await page.waitForTimeout(400);

  /* ---------- рейл и оболочка ---------- */
  await step("R1 рейл складывается кнопкой", async () => {
    const probe = () => page.evaluate(() => [document.documentElement.classList.contains("rail-compact"), localStorage.getItem("mcprig.rail"), document.querySelector("#rail-toggle").getAttribute("aria-pressed")].join("|"));
    const before = await probe();
    await page.click("#rail-toggle");
    await page.waitForTimeout(300);
    const after = await probe();
    await page.click("#rail-toggle");
    await page.waitForTimeout(300);
    const back = await probe();
    if (before === after) throw new Error("состояние не изменилось: " + before);
    if (back.split("|")[0] !== before.split("|")[0]) throw new Error(`не вернулось обратно: ${before} → ${back}`);
    return `${before} → ${after} → ${back}`;
  });

  await step("R2 пустое состояние: кнопка «создать набор» открывает форму", async () => {
    await go("#/");
    await page.click("#empty-add");
    await page.waitForTimeout(300);
    if (!(await page.isVisible("#add-name"))) throw new Error("форма не открылась");
    await page.click("#add-cancel").catch(() => page.click("#add-toggle"));
    await page.waitForTimeout(300);
  });

  await step("R3 отмена формы не создаёт набор", async () => {
    const s = await state();
    if ((s.sets || []).length) throw new Error("набор появился");
  });

  await step("R4 пустое имя отклоняется", async () => {
    await page.click("#add-toggle");
    await page.fill("#add-name", "");
    await page.fill("#add-port", "");
    await page.click("#addform button[type=submit]");
    await page.waitForTimeout(700);
    const s = await state();
    const err = (await page.textContent("#add-err").catch(() => "")) || "";
    const open = await page.isVisible("#add-name");
    if ((s.sets || []).length) throw new Error("набор создан без имени");
    if (!err.trim() && !open) throw new Error("и ошибки нет, и форма закрыта");
    return err.trim().slice(0, 60) || "форма осталась открытой";
  });

  await step("R5 порт вне диапазона отклоняется", async () => {
    await page.fill("#add-name", "zz");
    await page.fill("#add-port", "22");
    await page.click("#addform button[type=submit]");
    await page.waitForTimeout(600);
    const s = await state();
    if ((s.sets || []).find(x => x.id === "zz")) throw new Error("создан с портом 22");
    return ((await page.textContent("#add-err").catch(() => "")) || "").trim().slice(0, 60);
  });

  let alphaPort = 0;
  await step("R6 создание набора, адрес и вкладки", async () => {
    await page.fill("#add-name", "alpha");
    await page.fill("#add-port", "");
    await page.click("#addform button[type=submit]");
    const a = await waitFor(async () => (await setOf("alpha")));
    if (!a) throw new Error("набора нет");
    alphaPort = a.port;
    const hash = await waitFor(async () => { const h = await page.evaluate(() => location.hash); return h === "#/set/alpha" ? h : null; }, 5000);
    // состав, а не число: седьмая вкладка не должна проходить мимо шага
    const tabs = await page.$$eval("#tabs .tab", els => els.map(e => e.dataset.tab));
    const want = ["overview", "servers", "keys", "tools", "search", "skills", "calls", "logs"];
    if (!hash) throw new Error("адрес " + (await page.evaluate(() => location.hash)));
    if (tabs.join(",") !== want.join(",")) throw new Error("вкладки: " + JSON.stringify(tabs));
    return `порт ${alphaPort}`;
  });

  await step("R7 дубль имени отклоняется", async () => {
    await go("#/");
    await page.click("#add-toggle");
    await page.fill("#add-name", "alpha");
    await page.fill("#add-port", "9190");
    await page.click("#addform button[type=submit]");
    await page.waitForTimeout(800);
    const s = await state();
    if ((s.sets || []).filter(x => x.id === "alpha").length !== 1) throw new Error("создан второй alpha");
    return ((await page.textContent("#add-err").catch(() => "")) || "").trim().slice(0, 60);
  });

  await step("R8 занятый порт отклоняется", async () => {
    await page.fill("#add-name", "beta");
    await page.fill("#add-port", String(alphaPort));
    await page.click("#addform button[type=submit]");
    await page.waitForTimeout(800);
    if (await setOf("beta")) throw new Error("beta создан на занятом порту");
    return ((await page.textContent("#add-err").catch(() => "")) || "").trim().slice(0, 60);
  });

  await step("R9 свободный порт принимается, второй набор виден в рейле", async () => {
    await page.fill("#add-port", "9190");
    await page.click("#addform button[type=submit]");
    const b = await waitFor(async () => (await setOf("beta")));
    if (!b) throw new Error("beta не создан");
    const rail = await waitFor(async () => (await page.locator('#rail-sets [data-id="beta"]').count()) > 0, 8000);
    if (!rail) throw new Error("в рейле нет beta");
    return "порт " + b.port;
  });

  await step("R10 клик по набору в рейле открывает его с любой страницы", async () => {
    await go("#/stats/today");
    await page.click('#rail-sets [data-id="alpha"]');
    await page.waitForTimeout(500);
    const h = await page.evaluate(() => location.hash);
    if (h !== "#/set/alpha") throw new Error("адрес " + h);
    await go("#/");
    await page.click('#rail-sets [data-id="beta"]');
    await page.waitForTimeout(400);
    const h2 = await page.evaluate(() => location.hash);
    if (h2 !== "#/set/beta") throw new Error("с обзора: " + h2);
  });

  await step("S1 список наборов открывает набор", async () => {
    await go("#/sets");
    const rows = await page.locator("#sets-table tbody tr").count();
    if (rows !== 2) throw new Error("строк " + rows);
    await page.click('#sets-table tbody a[href="#/set/alpha"]');
    await page.waitForTimeout(500);
    const h = await page.evaluate(() => location.hash);
    if (!h.startsWith("#/set/alpha")) throw new Error("адрес " + h);
  });

  /* ---------- скиллы сервера ---------- */
  await step("K1 вкладка Skills: скиллы из skillsDir, счётчик и пустое состояние", async () => {
    // Отдельный остановленный набор: рантайм каталог не читает, панель читает.
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), "acc-skills-"));
    try {
      for (const [name, desc] of [["alpha", "Acceptance skill"], ["broken", ""]]) {
        fs.mkdirSync(path.join(dir, name), { recursive: true });
        fs.writeFileSync(path.join(dir, name, "SKILL.md"),
          `---\nname: ${name}\ndescription: "${desc}"\n---\n# ${name}\n`, { mode: 0o600 });
      }
      const srv = await api("/api/servers", {
        method: "POST",
        body: JSON.stringify({ name: "skillacc-srv", transport: "stdio", command: ["/bin/true"], skillsDir: dir }),
      });
      if (srv.status !== 201) throw new Error("сервер: " + srv.status + " " + JSON.stringify(srv.body).slice(0, 120));
      const set = await api("/api/sets", {
        method: "POST",
        body: JSON.stringify({ name: "skillacc", servers: ["skillacc-srv"] }),
      });
      if (set.status !== 201) throw new Error("набор: " + set.status + " " + JSON.stringify(set.body).slice(0, 160));
      await go("#/set/skillacc/skills");
      const body = await waitFor(async () => {
        const text = await page.textContent("#skills-body").catch(() => "");
        return text && text.indexOf("dir: skillacc-srv") >= 0 ? text : null;
      }, 15000);
      if (!body) throw new Error("нет строк скиллов сервера: " + ((await page.textContent("#tab-skills").catch(() => "")) || "").slice(0, 160));
      // причина битого скилла — в строке, усечение/отказ каталога — в warning
      if (body.indexOf("description length") < 0) throw new Error("битый скилл без причины: " + body.replace(/\s+/g, " ").slice(0, 200));
      const counts = (await page.textContent("#skills-count")) || "";
      if (!/servers:\s*1/.test(counts)) throw new Error("счётчики: " + counts.trim());
      if (await page.isVisible("#skills-empty")) throw new Error("пустое состояние при скиллах сервера");
      if (await page.isVisible("#skills-warn")) throw new Error("warning вместо строки: " + ((await page.textContent("#skills-warn")) || "").slice(0, 160));
      return "dir: skillacc-srv, server: 1, пустое скрыто";
    } finally {
      // Фикстура не должна переживать шаг, даже упавший.
      fs.rmSync(dir, { recursive: true, force: true });
    }
  });

  await step("S2 навигация по страницам и назад", async () => {
    const seen = [];
    for (const [label, slug] of [["Overview", "host"], ["Sets", "sets"], ["Statistics", "stats"], ["All servers", "servers"], ["Variables", "vars"]]) {
      await page.click(`a[data-page="${slug}"]`);
      await page.waitForTimeout(350);
      const h = await page.evaluate(() => location.hash);
      if (h.indexOf(slug === "host" ? "#/" : "#/" + slug) !== 0) throw new Error(label + " → " + h);
      seen.push(h);
    }
    await page.goBack();
    await page.waitForTimeout(400);
    const back = await page.evaluate(() => location.hash);
    if (back !== "#/servers") throw new Error("назад → " + back);
    return seen.join(" ");
  });

  await step("S3 неизвестный адрес показывает список наборов", async () => {
    await go("#/nonsense");
    const list = await page.isVisible("#sets-list");
    const host = await page.isVisible("#page-host");
    if (!list || host) throw new Error(`list=${list} host=${host}`);
  });

  await step("T1 копирование эндпоинта в буфер", async () => {
    await go("#/set/alpha");
    await page.click("#copy");
    await page.waitForTimeout(400);
    const clip = await page.evaluate(() => navigator.clipboard.readText().catch(() => ""));
    if (!clip || clip.indexOf("/mcp") < 0) throw new Error("в буфере " + JSON.stringify(clip));
    return clip;
  });

  await step("T2 смена языка туда и обратно", async () => {
    await page.selectOption("#lang", "ru");
    await page.waitForTimeout(500);
    const ru = await page.textContent("#host-h").catch(() => "");
    await page.selectOption("#lang", "en");
    await page.waitForTimeout(400);
    const en = await page.textContent("#host-h").catch(() => "");
    if (!/[А-Яа-я]/.test(ru || "")) throw new Error("RU не применился: " + ru);
    if (/[А-Яа-я]/.test(en || "")) throw new Error("EN не вернулся: " + en);
  });

  await step("T3 все восемь схем применяются и дают разный фон", async () => {
    const bgs = {};
    for (const [theme, pal] of [["default", "dark"], ["default", "light"], ["default", "nord"], ["default", "gruvbox"],
      ["win98", "w98"], ["win98", "w98-cool"], ["win98", "w98-warm"], ["win98", "w98-hc"]]) {
      await page.evaluate(([t, p]) => {
        localStorage.setItem("mcprig.theme", t);
        localStorage.setItem("mcprig.palette", p);
        localStorage.setItem("mcprig.palette.win98", p);
      }, [theme, pal]);
      await page.reload({ waitUntil: "networkidle" });
      await page.waitForTimeout(300);
      const m = await page.evaluate(() => [document.documentElement.dataset.theme, document.documentElement.dataset.palette, getComputedStyle(document.body).backgroundColor]);
      if (m[0] !== theme || m[1] !== pal) throw new Error(`${pal}: ${m[0]}/${m[1]}`);
      bgs[pal] = m[2];
    }
    const uniq = new Set(Object.values(bgs));
    if (uniq.size < 5) throw new Error("фоны почти одинаковы: " + JSON.stringify(bgs));
    await page.evaluate(() => {
      localStorage.setItem("mcprig.theme", "default");
      localStorage.setItem("mcprig.palette", "dark");
    });
    await page.reload({ waitUntil: "networkidle" });
    return uniq.size + " разных фонов";
  });

  await step("T4 меню темы открывается и закрывается по Esc", async () => {
    await page.click("#theme-btn");
    const open = await page.isVisible("#theme-menu");
    await page.keyboard.press("Escape");
    await page.waitForTimeout(250);
    const closed = !(await page.isVisible("#theme-menu"));
    if (!open || !closed) throw new Error(`open=${open} closed=${closed}`);
  });

  /* ---------- серверы ---------- */
  await stepDap("U1 создание сервера: пустое имя отклоняется", async () => {
    await go("#/servers");
    await page.click("#srv-new");
    await page.waitForTimeout(300);
    await page.fill("#sf-name", "");
    await page.fill("#sf-command", DAP);
    await page.click("#srv-save");
    await page.waitForTimeout(600);
    const dlgOpen = await page.isVisible("#srv-dlg");
    const err = (await page.textContent("#srv-err").catch(() => "")) || "";
    if (!dlgOpen) throw new Error("диалог закрылся без сохранения");
    if (!err.trim()) throw new Error("нет ошибки");
    return err.trim().slice(0, 50);
  });

  await stepDap("U2 создание сервера stdio", async () => {
    await page.fill("#sf-name", "dap");
    await page.selectOption("#sf-transport", "stdio");
    await page.fill("#sf-command", DAP);
    await page.click("#srv-save");
    await page.waitForTimeout(800);
    const s = await state();
    const srv = (s.servers || []).find(x => x.name === "dap");
    if (!srv) throw new Error("сервера нет");
    if (srv.command[0] !== DAP) throw new Error(JSON.stringify(srv.command));
    if (!(await page.isVisible("#all-srv-table"))) throw new Error("таблица не показана");
  });

  await stepDap("U3 правка сервера сохраняет env, cwd и описание", async () => {
    await go("#/servers");
    await page.click('#all-srv-table tr[data-name="dap"] [data-edit]');
    await page.waitForTimeout(400);
    await page.fill("#sf-desc", "debug adapter");
    await page.fill("#sf-env", "FOO=bar");
    await page.fill("#sf-cwd", "/tmp");
    await page.click("#srv-save");
    await page.waitForTimeout(800);
    const srv = ((await state()).servers || []).find(x => x.name === "dap");
    if ((srv.env || {}).FOO !== "bar") throw new Error("env " + JSON.stringify(srv.env));
    if (srv.cwd !== "/tmp") throw new Error("cwd " + srv.cwd);
    if (srv.description !== "debug adapter" && srv.desc !== "debug adapter") throw new Error("описание " + JSON.stringify(srv));
  });

  await stepDap("U4 проверка сервера кнопкой check", async () => {
    await page.click('#all-srv-table tr[data-name="dap"] [data-check]');
    const cell = await waitFor(async () => {
      const t = await page.textContent('#all-srv-table tbody tr[data-name="dap"]');
      return /answers|healthy|not running|unreachable|error/i.test(t) ? t : null;
    }, 20000);
    if (!cell) throw new Error("состояние не обновилось");
    return cell.replace(/\s+/g, " ").slice(0, 60);
  });

  await stepDap("U5 лог сервера из реестра", async () => {
    const visible = await page.isVisible('#all-srv-table tr[data-name="dap"] [data-log]');
    if (!visible) return "кнопка спрятана: сервер не привязан к набору";
    await page.click('#all-srv-table tr[data-name="dap"] [data-log]');
    await page.waitForTimeout(700);
    const open = await page.isVisible("#srvlog-dlg");
    const txt = (await page.textContent("#srvlog").catch(() => "")) || "";
    if (!open) throw new Error("диалог не открылся");
    await page.click("#srvlog-close");
    await page.waitForTimeout(300);
    if (await page.isVisible("#srvlog-dlg")) throw new Error("диалог не закрылся");
    return txt.trim().split("\n").length + " строк";
  });

  await stepDap("V1 привязка сервера к набору", async () => {
    await go("#/set/alpha/servers");
    await page.selectOption("#srv-attach", "dap");
    await page.click("#srv-attach-add");
    const bound = await waitFor(async () => ((await setOf("alpha")).servers || []).indexOf("dap") >= 0, 8000);
    if (!bound) throw new Error("не привязан");
    const row = await waitFor(async () => (await page.locator('#set-srv-body tr[data-name="dap"]').count()) > 0, 8000);
    if (!row) throw new Error("нет строки в таблице набора");
  });

  await stepDap("V2 кнопка tools у сервера набора открывает вкладку с фильтром", async () => {
    await page.click('#set-srv-body tr[data-name="dap"] [data-tools]');
    await page.waitForTimeout(600);
    const h = await page.evaluate(() => location.hash);
    const sel = await page.inputValue("#tools-server");
    if (h !== "#/set/alpha/tools") throw new Error("адрес " + h);
    if (sel !== "dap") throw new Error("фильтр " + sel);
  });

  await stepDap("V3 проверка сервера набора", async () => {
    await go("#/set/alpha/servers");
    await page.click('#set-srv-body tr[data-name="dap"] [data-check]');
    const t = await waitFor(async () => {
      const row = await page.textContent('#set-srv-body tr[data-name="dap"]');
      return /answers|healthy|not running|unreachable|error|ошибк/i.test(row) ? row : null;
    }, 20000);
    if (!t) throw new Error("состояние не обновилось");
    return t.replace(/\s+/g, " ").slice(0, 60);
  });

  await stepDap("W1 запуск набора кнопкой Start", async () => {
    await go("#/set/alpha");
    const label = await page.textContent("#run");
    await page.click("#run");
    const a = await waitFor(async () => { const s = await setOf("alpha"); return s && s.runtime && s.runtime.running ? s : null; }, 30000);
    if (!a) throw new Error("не запустился");
    await page.waitForTimeout(600);
    const after = await page.textContent("#run");
    if (label.trim() === after.trim()) throw new Error("подпись кнопки не сменилась: " + after);
    return `«${label.trim()}» → «${after.trim()}»`;
  });

  await stepDap("W2 перезапуск набора", async () => {
    await page.click("#restart");
    // перезапуск = стоп + старт: ждём состояния, а не времени
    const a = await waitFor(async () => { const s = await setOf("alpha"); return s && s.runtime && s.runtime.running ? s : null; }, 30000);
    if (!a) throw new Error("после перезапуска не работает");
  });

  await stepDap("W3 инструменты: таблица, фильтр и одобрение", async () => {
    await warmCatalog("alpha");
    await go("#/set/alpha/tools");
    const rows = await waitFor(async () => { const n = await page.locator("#lock-body tr").count(); return n > 0 ? n : null; }, 40000);
    if (!rows) {
      const diag = await page.evaluate(async () => {
        const t = await (await fetch("/api/sets/alpha/tools")).json().catch(e => ({ err: String(e) }));
        const s = await (await fetch("/api/state")).json().catch(() => ({}));
        const set = (s.sets || []).find(x => x.id === "alpha") || {};
        return { tools: JSON.stringify(t).slice(0, 200), running: !!(set.runtime && set.runtime.running), hash: location.hash, rows: document.querySelectorAll("#lock-body tr").length, empty: (document.getElementById("lock-body") || {}).innerHTML?.length };
      });
      throw new Error("таблица пуста: " + JSON.stringify(diag).slice(0, 300) + " tools=" + JSON.stringify(toolsLog.slice(-6)));
    }
    const opts = await page.locator("#tools-server option").count();
    if (opts < 2) throw new Error("нет фильтра по серверам");
    const btn = page.locator("#lock-body [data-approve]").first();
    const shown = await btn.isVisible().catch(() => false);
    if (shown) {
      await btn.click();
      await page.waitForTimeout(1200);
      const changed = await page.locator("#lock-body tr .badge-warn").count();
      return `${rows} строк, одобрено, changed ${changed}`;
    }
    return `${rows} строк, одобрять нечего`;
  });

  await stepDap("W4 колонка tools берёт число из каталога набора без проверки", async () => {
    // чистая страница: проба и каталог в памяти панели пустеют только с
    // перезагрузкой документа, и число обязано появиться само, из каталога
    await page.evaluate(() => { location.hash = "#/set/alpha/servers"; });
    await page.reload();
    const cell = await waitFor(async () => {
      const t = (await page.textContent('#set-srv-body tr[data-name="dap"] td.num')).trim();
      return t && t !== "—" ? t : null;
    }, 20000);
    if (!cell) throw new Error("колонка tools пуста до проверки");
    // реестр хоста живёт тем же числом: сервер из работающего набора известен
    await page.evaluate(() => { location.hash = "#/host"; });
    await page.reload();
    const reg = await waitFor(async () => {
      const t = (await page.textContent('#servers tr[data-name="dap"] td.num')).trim();
      return t && t !== "—" ? t : null;
    }, 20000);
    if (!reg) throw new Error("в реестре хоста tools пуст до проверки");
    return `набор ${cell}, реестр ${reg}`;
  });

  await step("X1 выдача ключа с подписью", async () => {
    await go("#/set/alpha/keys");
    // Ждём по имени, а не по количеству: выдача ключа перезапускает набор,
    // список может перерисоваться и потерять или переставить прежние строки,
    // а фиксированная пауза под нагрузкой не дожидается ответа демона.
    const beforeIds = (await page.locator("#key-list li .key-name").allTextContents()).map(s => s.trim());
    await page.fill("#key-label", "cli");
    await page.click("#key-form button[type=submit]");
    const fresh = await waitFor(async () => {
      const ids = (await page.locator("#key-list li .key-name").allTextContents()).map(s => s.trim());
      return ids.find(id => id && beforeIds.indexOf(id) < 0) || null;
    }, 60000);
    const box = (await page.textContent("#new-key-box").catch(() => "")) || "";
    if (!fresh) {
      const now = (await page.locator("#key-list li .key-name").allTextContents()).map(s => s.trim());
      throw new Error(`нового ключа нет в списке за 60 с: было [${beforeIds.join(", ")}], сейчас [${now.join(", ")}]`);
    }
    if (box.indexOf("shown") < 0 && box.trim().length < 5) throw new Error("нет подсказки «показывается один раз»");
    const a = await setOf("alpha");
    if (!a.keys.some(k => k.id === fresh)) throw new Error(`ключа ${fresh} нет в состоянии`);
    if (!a.keys.some(k => k.label === "cli")) throw new Error("подписи нет в состоянии");
    return box.trim().slice(0, 40);
  });

  await step("X2 подпись ключа можно изменить и сохранить", async () => {
    const input = page.locator("#key-list li .key-note .input").first();
    await input.fill("cli-2");
    await page.locator("#key-list [data-note-save]").first().click();
    const saved = await waitFor(async () => (await setOf("alpha")).keys.some(k => k.label === "cli-2"), 15000);
    const a = await setOf("alpha");
    if (!saved) throw new Error(JSON.stringify(a.keys.map(k => k.label)));
  });

  await step("X3 отзыв ключа помечает строку и (на работающем наборе) предупреждает", async () => {
    await go("#/set/alpha/keys");
    const active = page.locator("#key-list li[data-revoked='false'] [data-revoke]");
    if (!(await active.count())) throw new Error("нет активного ключа для отзыва");
    await active.first().click();
    // отзыв активного ключа останавливает набор: под нагрузкой остановка идёт
    // десятками секунд, поэтому ждём до 30 с (панель всё это время говорит
    // «отзываем ключ и останавливаем набор»)
    const revoked = await waitFor(async () => (await page.locator('#key-list li[data-revoked="true"]').count()) > 0, 30000);
    if (!revoked) {
      const d = await page.evaluate(async () => {
        const k = await (await fetch("/api/sets/alpha/keys")).json().catch(e => ({ err: String(e) }));
        const s = await (await fetch("/api/state")).json().catch(() => ({}));
        const set = (s.sets || []).find(x => x.id === "alpha") || {};
        return { keys: JSON.stringify(k).slice(0, 240), running: !!(set.runtime && set.runtime.running),
                 items: [...document.querySelectorAll("#key-list li")].map(li => li.dataset.revoked + ":" + (li.dataset.key || "")).join(","),
                 warn: (document.getElementById("keys-warn") || {}).textContent, warnHidden: (document.getElementById("keys-warn") || {}).hidden };
      });
      throw new Error("нет строки с data-revoked=true: " + JSON.stringify(d).slice(0, 420));
    }
    const warn = await page.isVisible("#keys-warn");
    return "отозвано, предупреждение " + (warn ? "показано" : "нет");
  });

  await step("Y1 удаление набора: отмена подтверждения ничего не удаляет", async () => {
    await go("#/set/beta");
    dialogMode = "dismiss";
    await page.click("#set-del");
    await page.waitForTimeout(700);
    dialogMode = "accept";
    if (!(await setOf("beta"))) throw new Error("набор удалён при отмене");
  });

  await step("Y2 удаление набора: подтверждение удаляет и уводит на список", async () => {
    await go("#/set/beta");
    await page.click("#set-del");
    await page.waitForTimeout(1200);
    if (await setOf("beta")) throw new Error("beta остался");
    const a = await setOf("alpha");
    if (!a) throw new Error("alpha пропал");
    const h = await page.evaluate(() => location.hash);
    const list = await page.isVisible("#sets-list");
    if (h !== "#/sets" || !list) throw new Error("после удаления адрес " + h + ", список " + list);
  });

  await step("Y3 пустые состояния: вкладки пустого набора", async () => {
    await page.click("#add-toggle");
    await page.fill("#add-name", "empty");
    // порт не задаём: жёсткий 9191 держали остатки прошлых прогонов, и набор не
    // создавался — панель сама берёт первый свободный
    await page.click("#addform button[type=submit]");
    // Панель сама выбирает созданный набор (pushState на #/set/empty). Если шаг
    // уходил на вкладку раньше этого выбора, route читал уже переписанный адрес
    // #/set/empty и /servers не возвращался — go() падал таймаутом 8 с вместо
    // настоящей причины. Ждём и набор, и выбор панели.
    const created = await waitFor(async () => (await setOf("empty")), 15000);
    if (!created) throw new Error("набор empty не создан: " + ((await page.textContent("#add-err").catch(() => "")) || "").trim().slice(0, 120));
    const picked = await waitFor(async () => {
      const h = await page.evaluate(() => location.hash);
      return h.indexOf("#/set/empty") === 0 ? h : null;
    }, 15000);
    if (!picked) throw new Error("панель не выбрала созданный набор: " + (await page.evaluate(() => location.hash)));
    await go("#/set/empty/servers");
    const srvEmpty = await waitFor(async () => page.isVisible("#set-srv-empty"), 20000, 300);
    await go("#/set/empty/tools");
    const toolsEmpty = await waitFor(async () => page.isVisible("#tools-empty"), 20000, 300);
    await go("#/set/empty/calls");
    await page.waitForTimeout(800);
    const callsEmpty = await page.evaluate(() => document.querySelectorAll("#calls-body tr").length === 0);
    if (!srvEmpty) throw new Error("нет пустого состояния серверов");
    if (!toolsEmpty) throw new Error("нет пустого состояния инструментов");
    if (!callsEmpty) throw new Error("вызовы появились у пустого набора");
  });

  await step("Y4 вкладка Search: слои, маска ключа, выключение", async () => {
    // Предыдущие шаги состояние набора не гарантируют: с DAP он запущен (W1),
    // без DAP не запускался. Проверка ниже — про сохранение на остановленном
    // наборе, поэтому останавливаем его наблюдаемым фактом, а не надеждой.
    await go("#/set/alpha");
    const pre = await setOf("alpha");
    if (pre && pre.runtime && pre.runtime.running) {
      await page.click("#run");
      const stopped = await waitFor(async () => { const s = await setOf("alpha"); return s && !(s.runtime && s.runtime.running); }, 30000);
      if (!stopped) throw new Error("набор не остановился перед проверкой сохранения");
      // /api/state показывает stopped раньше, чем act() в web/app.js сбросит
      // st.busy: без ожидания кнопки следующий saveSearch ловил busy.wait.
      await page.waitForFunction(() => {
        const b = document.getElementById("run");
        return b && !b.disabled && (b.textContent || "").trim() !== "…";
      }, null, { timeout: 30000 });
    }
    await go("#/set/alpha/search");
    await page.waitForSelector("#search-form", { state: "visible" });
    const fresh = await page.evaluate(() => ({
      dense: document.getElementById("search-dense").checked,
      rerank: document.getElementById("search-rerank").checked,
      embDisabled: document.getElementById("search-emb-model").disabled,
      prewarm: document.getElementById("search-prewarm").checked,
    }));
    if (fresh.dense || fresh.rerank) throw new Error("слои включены у набора без настроек: " + JSON.stringify(fresh));
    if (!fresh.embDisabled) throw new Error("поле embeddings не погашено без dense");
    if (!fresh.prewarm) throw new Error("prewarm снят по умолчанию");
    await page.check("#search-dense");
    await page.check("#search-rerank");
    if (await page.isDisabled("#search-emb-model")) throw new Error("поле embeddings не ожило после галочки dense");
    if (await page.isDisabled("#search-rerank-model")) throw new Error("поле rerank не ожило после галочки");
    // endpoint заведомо мёртвый, набор остановлен: сохранение не должно ходить в сеть
    await page.fill("#search-emb-endpoint", "http://127.0.0.1:1/v1");
    await page.fill("#search-emb-model", "nomic-embed-text");
    await page.fill("#search-rerank-model", "m");
    await page.fill("#search-rerank-key", "s3cret");
    await page.uncheck("#search-prewarm");
    await page.fill("#search-idle", "5m");
    // Клик и PUT ловим вместе: под нагрузкой 8-секундный опрос состояния
    // мигал раньше, чем панель успевала отправить запрос. Ответ — факт
    // сохранения; состояние после него — пост-проверка.
    const saveSearch = async () => {
      // Защита от повторного клика, пока PUT предыдущего saveSearch ещё в полёте
      // (st.busy от stop выше уже сброшен ожиданием #run).
      await page.waitForFunction(() => {
        const b = document.getElementById("search-save");
        return b && !b.disabled;
      }, null, { timeout: 15000 });
      const [res] = await Promise.all([
        page.waitForResponse(r => r.url().includes("/api/sets/alpha") && r.request().method() === "PUT"),
        page.click("#search-save"),
      ]);
      if (!res.ok()) throw new Error("PUT /api/sets/alpha: " + res.status() + " " + (await res.text()).slice(0, 300));
    };
    await saveSearch();
    const saved = await waitFor(async () => {
      const s = await setOf("alpha");
      return s && s.search && s.search.embeddings_model === "nomic-embed-text" ? s : null;
    }, 15000);
    if (!saved) throw new Error("PUT не сохранил dense-слой: " + JSON.stringify(await setOf("alpha")));
    const msg = await waitFor(async () => (await page.isVisible("#search-msg"))
      ? ((await page.textContent("#search-msg")) || "").trim() : null, 8000);
    if (await page.isVisible("#search-err")) throw new Error("ошибка сохранения: " + (await page.textContent("#search-err")));
    if (!msg) throw new Error("сообщение о сохранении не показано");
    if (saved.search.rerank_key !== "***") throw new Error("rerank_key в /api/state: " + JSON.stringify(saved.search.rerank_key));
    if (saved.prewarm !== false) throw new Error("prewarm в /api/state: " + JSON.stringify(saved.prewarm));
    if (saved.idle_timeout !== "5m") throw new Error("idle_timeout в /api/state: " + JSON.stringify(saved.idle_timeout));
    if (!/stopped/i.test(msg)) throw new Error("сообщение без stopped: " + msg);

    // пустое поле ключа шлёт маску "***": реестр оставляет сохранённый секрет
    await page.fill("#search-rerank-model", "m2");
    await saveSearch();
    const edited = await waitFor(async () => {
      const s = await setOf("alpha");
      return s && s.search && s.search.rerank_model === "m2" ? s : null;
    }, 15000);
    if (!edited) throw new Error("правка rerank_model не сохранилась");
    if (edited.search.rerank_key !== "***") throw new Error("маска ключа пропала после правки: " + JSON.stringify(edited.search.rerank_key));

    // обе галочки сняты — блок search уходит целиком
    await page.uncheck("#search-dense");
    await page.uncheck("#search-rerank");
    await saveSearch();
    const cleared = await waitFor(async () => { const s = await setOf("alpha"); return s && !s.search ? s : null; }, 15000);
    if (!cleared) throw new Error("search не снят: " + JSON.stringify((await setOf("alpha")) || {}));
    return "dense+rerank, маска ключа, снятие";
  });

  await step("P6R4-A2 профиль ключа переживает EN→RU, пропавший профиль блокирует POST", async () => {
    let r = await api("/api/sets/alpha", { method: "PUT", body: JSON.stringify({ profiles: { reader: { deny: ["*/*_write"] } } }) });
    if (r.status !== 200) throw new Error("PUT profiles: " + r.status + " " + JSON.stringify(r.body).slice(0, 120));
    await go("#/set/alpha/keys");
    await page.waitForSelector("#key-profile", { state: "visible", timeout: 8000 });
    const opts = await page.$$eval("#key-profile option", os => os.map(o => o.value));
    if (opts.indexOf("reader") < 0) throw new Error("в селекте профилей нет reader: " + opts.join(","));
    await page.selectOption("#lang", "en");
    await page.waitForFunction(() => document.documentElement.lang === "en");
    await page.waitForTimeout(150);
    await page.selectOption("#key-profile", "reader");
    await page.fill("#key-label", "reader-relang");
    await page.selectOption("#lang", "ru");
    await page.waitForFunction(() => document.documentElement.lang === "ru");
    await page.waitForTimeout(200);
    const selVal = await page.inputValue("#key-profile");
    if (selVal !== "reader") throw new Error("после EN→RU профиль сброшен: " + selVal);
    const before = (await setOf("alpha")).keys.length;
    const [resp] = await Promise.all([
      page.waitForResponse(res => {
        const u = new URL(res.url());
        return u.pathname === "/api/sets/alpha/keys" && res.request().method() === "POST";
      }, { timeout: 60000 }),
      page.click("#key-form button[type=submit]")
    ]);
    if (resp.status() !== 200) throw new Error("POST ключа HTTP " + resp.status());
    const body = await resp.json();
    if (!body.key || body.key.profile !== "reader") throw new Error("ключ без профиля reader: " + JSON.stringify(body.key || body).slice(0, 160));
    const after = (await setOf("alpha")).keys.length;
    if (after <= before) throw new Error("ключ не попал в состояние");

    const rm = await api("/api/sets/alpha", { method: "PUT", body: JSON.stringify({ profiles: null }) });
    if (rm.status !== 200) throw new Error("PUT profiles:null: " + rm.status);
    await page.waitForFunction(() => {
      const w = document.getElementById("keys-warn");
      const sel = document.getElementById("key-profile");
      return w && !w.hidden && /reader/.test(w.textContent || "") && sel && sel.value === "reader";
    }, null, { timeout: 10000 });
    let posts = 0;
    const onReq = req => {
      const u = new URL(req.url());
      if (u.pathname === "/api/sets/alpha/keys" && req.method() === "POST") { posts++; }
    };
    page.on("request", onReq);
    await page.fill("#key-label", "must-not-issue");
    await page.click("#key-form button[type=submit]");
    await page.waitForTimeout(600);
    page.off("request", onReq);
    if (posts !== 0) throw new Error("POST ключа без профиля прошёл при пропавшем профиле: " + posts);
    const warn = await page.evaluate(() => {
      const w = document.getElementById("keys-warn");
      const sel = document.getElementById("key-profile");
      const o = sel && sel.options[sel.selectedIndex];
      return { text: w ? w.textContent : "", hidden: w ? w.hidden : true, val: sel ? sel.value : "", disabled: !!(o && o.disabled) };
    });
    if (warn.hidden || warn.val !== "reader" || !warn.disabled) throw new Error("состояние пропавшего профиля потеряно: " + JSON.stringify(warn));
    await page.selectOption("#key-profile", "");
    await page.waitForFunction(() => {
      const w = document.getElementById("keys-warn");
      return w && w.hidden;
    }, null, { timeout: 3000 });
    await page.selectOption("#lang", "en");
    await page.waitForFunction(() => document.documentElement.lang === "en");
    return "reader→EN→RU сохранён, POST с reader; пропавший профиль без POST, явный выбор снял предупреждение";
  });

  await step("P6R4-A10 хост и Calls: partial-строки с предупреждением и unavailable без нуля", async () => {
    const row = n => ({
      time: new Date(Date.now() - n * 60000).toISOString(), client: "ci/1.0", set: "alpha",
      server: "srv", tool: "tool" + n, ms: 7, failed: false
    });
    const statsBody = (calls, unreachable, errors) => ({
      period: "7d", bucket: "day", from: new Date().toISOString(), to: new Date().toISOString(),
      totals: { calls, failures: 0, totalMs: 7 * calls, p50ms: 7, p95ms: 7 },
      series: [], tools: [], servers: [], clients: [], bySet: [],
      unreachable: unreachable || [], errors: errors || []
    });
    // Отказы сети страницы ловят console.error в fail(); этот сценарий идёт
    // в отдельном контексте, чтобы ожидаемые сбои не пачкали Z3 основного.
    const actx = await browser.newContext({ viewport: { width: 1280, height: 900 } });
    const ap = await actx.newPage();
    const goA = async hash => {
      await ap.goto(`${BASE}/${hash}`, { waitUntil: "domcontentloaded" });
      await ap.waitForTimeout(300);
    };
    let mode = "partial";
    const callsRoute = async route => {
      if (mode === "partial") {
        await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({
          calls: [row(1)], unreachable: ["ghost"], errors: ["alpha: partial history"]
        }) });
      } else if (mode === "fail") {
        await route.abort("failed");
      } else { await route.continue(); }
    };
    const statsRoute = async route => {
      if (mode === "partial") {
        await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(statsBody(7, ["ghost"], ["alpha: day corrupt"])) });
      } else if (mode === "fail") {
        await route.abort("failed");
      } else { await route.continue(); }
    };
    let moreMode = "partial";
    const firstRows = [];
    for (let i = 0; i < 100; i++) { firstRows.push(row(100 + i)); }
    const tabCalls = async route => {
      const u = new URL(route.request().url());
      if (moreMode === "fail") { await route.abort("failed"); return; }
      if (!u.searchParams.get("before")) {
        await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ calls: firstRows, unreachable: [], errors: [] }) });
        return;
      }
      if (moreMode === "partial") {
        await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({
          calls: [row(400)], unreachable: ["ghost-old"], errors: ["old-tail-error"]
        }) });
      } else if (moreMode === "emptybad") {
        await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({
          calls: [], unreachable: ["ghost-tail"], errors: ["tail-empty-error"]
        }) });
      } else { await route.continue(); }
    };
    try {
      await ap.route("**/api/calls*", callsRoute);
      await ap.route("**/api/stats*", statsRoute);
      await goA("#/");
      await ap.waitForFunction(() => {
        const note = document.getElementById("host-calls-note");
        return document.getElementById("h-calls").textContent.trim() === "7" &&
          document.querySelectorAll("#host-calls-body tr").length === 1 &&
          note && /ghost/.test(note.textContent || "") && /partial/i.test(note.textContent || "");
      }, null, { timeout: 12000 });
      const partial = await ap.evaluate(() => ({
        note: document.getElementById("host-calls-note").textContent,
        rows: document.querySelectorAll("#host-calls-body tr").length,
        emptyHidden: document.getElementById("host-calls-empty").hidden,
        calls: document.getElementById("h-calls").textContent.trim()
      }));
      if (partial.rows !== 1 || !partial.emptyHidden || partial.calls !== "7") throw new Error("partial-обзор потерял строки/число: " + JSON.stringify(partial));
      await ap.selectOption("#lang", "ru");
      await ap.waitForFunction(() => document.documentElement.lang === "ru" &&
        (document.getElementById("host-calls-note").textContent || "").indexOf("неполн") >= 0 &&
        document.querySelectorAll("#host-calls-body tr").length === 1);
      const ruPartial = await ap.locator("#host-calls-note").textContent();
      if (!/ghost/.test(ruPartial)) throw new Error("RU partial потерял имена наборов: " + ruPartial);
      await ap.selectOption("#lang", "en");
      await ap.waitForFunction(() => document.documentElement.lang === "en");

      mode = "fail";
      await goA("#/");
      await ap.reload({ waitUntil: "domcontentloaded" });
      await ap.waitForTimeout(300);
      await ap.waitForFunction(() => {
        const note = document.getElementById("host-calls-note");
        const empty = document.getElementById("host-calls-empty");
        const title = empty && empty.querySelector(".empty-title");
        return document.getElementById("h-calls").textContent.trim() === "—" &&
          note && /unavailable/i.test(note.textContent || "") &&
          empty && !empty.hidden && title && /unavailable/i.test(title.textContent || "") &&
          document.querySelectorAll("#host-calls-body tr").length === 0;
      }, null, { timeout: 12000 });
      const failed = await ap.evaluate(() => ({
        note: document.getElementById("host-calls-note").textContent,
        title: document.querySelector("#host-calls-empty .empty-title").textContent,
        text: document.querySelector("#host-calls-empty .empty-text").textContent,
        calls: document.getElementById("h-calls").textContent.trim()
      }));
      if (/calls appear here/i.test(failed.title + " " + failed.text)) throw new Error("отказ Calls показан пустым журналом: " + JSON.stringify(failed));
      await ap.selectOption("#lang", "ru");
      await ap.waitForFunction(() => document.documentElement.lang === "ru" &&
        /недоступн/i.test(document.querySelector("#host-calls-empty .empty-title").textContent || "") &&
        /недоступн/i.test(document.getElementById("host-calls-note").textContent || ""));
      await ap.selectOption("#lang", "en");
      await ap.waitForFunction(() => document.documentElement.lang === "en");
      await ap.unroute("**/api/calls*", callsRoute);
      await ap.unroute("**/api/stats*", statsRoute);

      // Лента Calls: ошибки/недоступность со второй страницы сохраняются вместе
      // со строками, а пустая неполная страница не выключает «ещё» молча.
      moreMode = "partial";
      await ap.route("**/api/calls*", tabCalls);
      await goA("#/set/alpha/calls");
      await ap.waitForFunction(() => document.querySelectorAll("#calls-body tr").length === 100 &&
        !document.getElementById("calls-more").hidden, null, { timeout: 12000 });
      await ap.click("#calls-more");
      await ap.waitForFunction(() => {
        const a = document.getElementById("calls-alert");
        return document.querySelectorAll("#calls-body tr").length === 101 &&
          a && !a.hidden && /ghost-old/.test(a.textContent || "") && /old-tail-error/.test(a.textContent || "") &&
          !document.getElementById("calls-more").hidden;
      }, null, { timeout: 12000 });
      await ap.selectOption("#lang", "ru");
      await ap.waitForFunction(() => document.documentElement.lang === "ru" &&
        document.querySelectorAll("#calls-body tr").length === 101 &&
        !document.getElementById("calls-alert").hidden &&
        /ghost-old/.test(document.getElementById("calls-alert").textContent || ""));
      await ap.selectOption("#lang", "en");
      await ap.waitForFunction(() => document.documentElement.lang === "en");

      moreMode = "emptybad";
      await ap.click("#calls-more");
      await ap.waitForFunction(() => {
        const a = document.getElementById("calls-alert");
        return document.querySelectorAll("#calls-body tr").length === 101 &&
          a && !a.hidden && /ghost-tail/.test(a.textContent || "") && /tail-empty-error/.test(a.textContent || "") &&
          !document.getElementById("calls-more").hidden && !document.getElementById("calls-more").disabled;
      }, null, { timeout: 12000 });

      moreMode = "fail";
      await ap.click("#calls-more");
      await ap.waitForFunction(() => {
        const a = document.getElementById("calls-alert");
        return document.querySelectorAll("#calls-body tr").length === 101 &&
          a && !a.hidden && /partial|unavailable|неполн|недоступн/i.test(a.textContent || "") &&
          !document.getElementById("calls-more").hidden && !document.getElementById("calls-more").disabled;
      }, null, { timeout: 12000 });
      await ap.unroute("**/api/calls*", tabCalls);

      // Первая страница Calls при сетевом отказе — unavailable, а не ноль/пусто.
      moreMode = "fail";
      await ap.route("**/api/calls*", tabCalls);
      await ap.reload({ waitUntil: "domcontentloaded" });
      await ap.waitForTimeout(300);
      await ap.waitForFunction(() => {
        const note = document.getElementById("calls-note");
        const title = note && note.querySelector(".empty-title");
        return note && !note.hidden && document.querySelectorAll("#calls-body tr").length === 0 &&
          title && /unavailable/i.test(title.textContent || "");
      }, null, { timeout: 12000 });
      await ap.selectOption("#lang", "ru");
      await ap.waitForFunction(() => document.documentElement.lang === "ru" &&
        /недоступн/i.test(document.querySelector("#calls-note .empty-title").textContent || ""));
      await ap.selectOption("#lang", "en");
      await ap.waitForFunction(() => document.documentElement.lang === "en");
    } finally {
      await ap.unroute("**/api/calls*").catch(() => {});
      await ap.unroute("**/api/stats*").catch(() => {});
      await ap.unroute("**/api/calls*").catch(() => {});
      await actx.close();
    }
    return "хост partial/unavailable (EN/RU), лента partial/empty/fail с сохранением строк и кнопки";
  });

  await step("P6R5-Stats/KPI: partial с числами, unavailable без нуля/пустого, реальный пустой и EN↔RU", async () => {
    const statsBody = (calls, unreachable, errors) => ({
      period: "7d", bucket: "day", from: new Date().toISOString(), to: new Date().toISOString(),
      totals: { calls, failures: 0, totalMs: 7 * calls, p50ms: 7, p95ms: 7 },
      series: [], tools: [], servers: [], clients: [], bySet: [],
      unreachable: unreachable || [], errors: errors || []
    });
    let mode = "partial";
    const statsRoute = async route => {
      if (mode === "partial") {
        await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(statsBody(7, ["ghost"], ["alpha: day corrupt"])) });
      } else if (mode === "emptybad") {
        await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(statsBody(0, ["ghost"], ["alpha: day corrupt"])) });
      } else if (mode === "emptyok") {
        await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(statsBody(0, [], [])) });
      } else if (mode === "fail") {
        await route.abort("failed");
      } else { await route.continue(); }
    };
    // Сетевые отказы дают ожидаемый console.error в fail(); отдельный контекст
    // не пачкает Z3/W1 основной страницы.
    const sctx = await browser.newContext({ viewport: { width: 1280, height: 900 } });
    const sp = await sctx.newPage();
    const waitSp = (fn, timeout = 12000) => sp.waitForFunction(fn, null, { timeout });
    const asEn = async () => {
      if ((await sp.locator("html").getAttribute("lang")) !== "en") {
        await sp.selectOption("#lang", "en");
      }
      await waitSp(() => document.documentElement.lang === "en");
    };
    try {
      await sp.route("**/api/stats*", statsRoute);
      await sp.goto(`${BASE}/#/set/alpha`, { waitUntil: "domcontentloaded" });
      await waitSp(() => document.getElementById("set-name") && document.getElementById("set-name").textContent.trim() === "alpha");
      await asEn();

      // Обзор набора: частичный 200 — предупреждение и доступные числа вместе.
      await waitSp(() => {
        const w = document.getElementById("kpi-warn");
        return w && !w.hidden && /partial/i.test(w.textContent || "") && /ghost/.test(w.textContent || "") &&
          document.getElementById("k-calls").textContent.trim() === "7" &&
          !document.querySelector("#kpis .kpi .kpi-num.is-muted") &&
          document.getElementById("k-p50").textContent.trim() !== "—" &&
          document.getElementById("k-p95").textContent.trim() !== "—";
      });
      await sp.selectOption("#lang", "ru");
      await waitSp(() => document.documentElement.lang === "ru" &&
        !document.getElementById("kpi-warn").hidden &&
        /неполн/i.test(document.getElementById("kpi-warn").textContent || "") &&
        /ghost/.test(document.getElementById("kpi-warn").textContent || "") &&
        document.getElementById("k-calls").textContent.trim() === "7" &&
        document.getElementById("k-p50").textContent.trim() !== "—");
      await sp.selectOption("#lang", "en");
      await waitSp(() => document.documentElement.lang === "en" &&
        !document.getElementById("kpi-warn").hidden &&
        /partial/i.test(document.getElementById("kpi-warn").textContent || ""));
      const kpiPartial = await sp.evaluate(() => ({
        warn: document.getElementById("kpi-warn").textContent,
        calls: document.getElementById("k-calls").textContent.trim(),
        p50: document.getElementById("k-p50").textContent.trim()
      }));
      if (kpiPartial.calls !== "7" || /^0/.test(kpiPartial.p50)) throw new Error("partial KPI потерял числа: " + JSON.stringify(kpiPartial));

      // Обзор набора: сетевой отказ — прочерки и причина, не ноль.
      mode = "fail";
      await sp.reload({ waitUntil: "domcontentloaded" });
      await waitSp(() => {
        const w = document.getElementById("kpi-warn");
        return w && !w.hidden && /unavailable/i.test(w.textContent || "") &&
          ["k-calls", "k-err", "k-p50", "k-p95"].every(id => document.getElementById(id).textContent.trim() === "—");
      });
      const kpiFail = await sp.evaluate(() => ({
        warn: document.getElementById("kpi-warn").textContent,
        calls: document.getElementById("k-calls").textContent.trim(),
        mute: document.querySelectorAll("#kpis .kpi-num.is-muted").length
      }));
      if (kpiFail.calls !== "—" || !/no connection|failed/i.test(kpiFail.warn)) throw new Error("отказ KPI не показал unavailable: " + JSON.stringify(kpiFail));
      await sp.selectOption("#lang", "ru");
      await waitSp(() => document.documentElement.lang === "ru" &&
        !document.getElementById("kpi-warn").hidden &&
        /недоступн/i.test(document.getElementById("kpi-warn").textContent || "") &&
        ["k-calls", "k-err", "k-p50", "k-p95"].every(id => document.getElementById(id).textContent.trim() === "—"));
      await sp.selectOption("#lang", "en");
      await waitSp(() => document.documentElement.lang === "en" &&
        !document.getElementById("kpi-warn").hidden &&
        /unavailable/i.test(document.getElementById("kpi-warn").textContent || ""));

      // Экран Stats: частичный 200 — предупреждение и числа, без «пустого» экрана.
      mode = "partial";
      await sp.goto(`${BASE}/#/stats/7d`, { waitUntil: "domcontentloaded" });
      await waitSp(() => {
        const u = document.getElementById("stats-unreach");
        const e = document.getElementById("stats-empty");
        const m = document.getElementById("s-meta");
        return location.hash === "#/stats/7d" && u && !u.hidden &&
          /partial/i.test(u.textContent || "") && /ghost/.test(u.textContent || "") &&
          e && e.hidden && /\b7\b/.test(m.textContent || "") && !document.getElementById("s-grid").hidden;
      });
      const statsPartial = await sp.evaluate(() => ({
        warn: document.getElementById("stats-unreach").textContent,
        meta: document.getElementById("s-meta").textContent,
        emptyHidden: document.getElementById("stats-empty").hidden
      }));
      if (statsPartial.emptyHidden !== true || !/7/.test(statsPartial.meta)) throw new Error("partial Stats потерял числа/предупреждение: " + JSON.stringify(statsPartial));
      await sp.selectOption("#lang", "ru");
      await waitSp(() => document.documentElement.lang === "ru" &&
        !document.getElementById("stats-unreach").hidden &&
        /неполн/i.test(document.getElementById("stats-unreach").textContent || "") &&
        /ghost/.test(document.getElementById("stats-unreach").textContent || "") &&
        document.getElementById("stats-empty").hidden &&
        /\b7\b/.test(document.getElementById("s-meta").textContent || ""));
      await sp.selectOption("#lang", "en");
      await waitSp(() => document.documentElement.lang === "en" &&
        !document.getElementById("stats-unreach").hidden &&
        /partial/i.test(document.getElementById("stats-unreach").textContent || ""));

      // Stats: 200 с unreachable/errors и нулевыми totals — это недоступность,
      // #stats-unreach видим, а не «вызовов нет».
      mode = "emptybad";
      await sp.reload({ waitUntil: "domcontentloaded" });
      await waitSp(() => {
        const u = document.getElementById("stats-unreach");
        const e = document.getElementById("stats-empty");
        const h = document.getElementById("stats-empty-h");
        const w = document.getElementById("stats-empty-why");
        return u && !u.hidden && /ghost/.test(u.textContent || "") &&
          /not running/i.test(u.textContent || "") && /history files could not be read/i.test(u.textContent || "") &&
          e && !e.hidden && h && /unavailable/i.test(h.textContent || "") &&
          w && /no reliable totals/i.test(w.textContent || "") &&
          document.getElementById("s-meta").textContent.trim() === "" &&
          document.getElementById("s-grid").hidden;
      });
      const badEmpty = await sp.evaluate(() => ({
        title: document.getElementById("stats-empty-h").textContent,
        why: document.getElementById("stats-empty-why").textContent,
        warn: document.getElementById("stats-unreach").textContent
      }));
      if (/no calls in this period/i.test(badEmpty.title + " " + badEmpty.why)) throw new Error("unreachable 200 показан пустым периодом: " + JSON.stringify(badEmpty));
      await sp.selectOption("#lang", "ru");
      await waitSp(() => document.documentElement.lang === "ru" &&
        !document.getElementById("stats-unreach").hidden &&
        /набор не запущен/i.test(document.getElementById("stats-unreach").textContent || "") &&
        /файлы истории не прочитаны/i.test(document.getElementById("stats-unreach").textContent || "") &&
        /недоступны/i.test(document.getElementById("stats-empty-h").textContent || "") &&
        /достоверных итогов нет/i.test(document.getElementById("stats-empty-why").textContent || "") &&
        document.getElementById("s-meta").textContent.trim() === "");
      await sp.selectOption("#lang", "en");
      await waitSp(() => document.documentElement.lang === "en" &&
        /unavailable/i.test(document.getElementById("stats-empty-h").textContent || ""));

      // Stats: настоящий пустой успешный ответ — только здесь «вызовов нет».
      mode = "emptyok";
      await sp.reload({ waitUntil: "domcontentloaded" });
      await waitSp(() => {
        const u = document.getElementById("stats-unreach");
        const e = document.getElementById("stats-empty");
        const h = document.getElementById("stats-empty-h");
        const w = document.getElementById("stats-empty-why");
        return u && u.hidden && e && !e.hidden && h && /no calls in this period/i.test(h.textContent || "") &&
          w && /no calls/i.test(w.textContent || "") &&
          document.getElementById("s-meta").textContent.trim() === "" &&
          document.getElementById("s-grid").hidden;
      });
      const okEmpty = await sp.evaluate(() => ({
        title: document.getElementById("stats-empty-h").textContent,
        why: document.getElementById("stats-empty-why").textContent,
        warnHidden: document.getElementById("stats-unreach").hidden
      }));
      if (!okEmpty.warnHidden || /unavailable|failed/i.test(okEmpty.title + " " + okEmpty.why)) throw new Error("пустой успех показан как ошибка: " + JSON.stringify(okEmpty));
      await sp.selectOption("#lang", "ru");
      await waitSp(() => document.documentElement.lang === "ru" &&
        document.getElementById("stats-unreach").hidden &&
        !document.getElementById("stats-empty").hidden &&
        /за период вызовов нет/i.test(document.getElementById("stats-empty-h").textContent || "") &&
        document.getElementById("s-meta").textContent.trim() === "");
      await sp.selectOption("#lang", "en");
      await waitSp(() => document.documentElement.lang === "en" &&
        /no calls in this period/i.test(document.getElementById("stats-empty-h").textContent || ""));

      // Stats: сетевой отказ — Data unavailable с причиной, не пустой период.
      mode = "fail";
      await sp.reload({ waitUntil: "domcontentloaded" });
      await waitSp(() => {
        const u = document.getElementById("stats-unreach");
        const e = document.getElementById("stats-empty");
        const h = document.getElementById("stats-empty-h");
        const w = document.getElementById("stats-empty-why");
        return u && u.hidden && e && !e.hidden && h && /unavailable/i.test(h.textContent || "") &&
          w && /stats request failed/i.test(w.textContent || "") && /no connection/i.test(w.textContent || "") &&
          document.getElementById("s-meta").textContent.trim() === "" &&
          document.getElementById("s-grid").hidden;
      });
      const statsFail = await sp.evaluate(() => ({
        title: document.getElementById("stats-empty-h").textContent,
        why: document.getElementById("stats-empty-why").textContent,
        warnHidden: document.getElementById("stats-unreach").hidden
      }));
      if (/no calls/i.test(statsFail.title + " " + statsFail.why)) throw new Error("сетевой отказ Stats показан пустым периодом: " + JSON.stringify(statsFail));
      await sp.selectOption("#lang", "ru");
      await waitSp(() => document.documentElement.lang === "ru" &&
        document.getElementById("stats-unreach").hidden &&
        /недоступны/i.test(document.getElementById("stats-empty-h").textContent || "") &&
        /запрос статистики не удался/i.test(document.getElementById("stats-empty-why").textContent || "") &&
        document.getElementById("s-meta").textContent.trim() === "");
      await sp.selectOption("#lang", "en");
      await waitSp(() => document.documentElement.lang === "en" &&
        /unavailable/i.test(document.getElementById("stats-empty-h").textContent || ""));
    } finally {
      await sp.unroute("**/api/stats*").catch(() => {});
      await sctx.close();
    }
    return "KPI partial/fail EN↔RU с числами/прочерками; Stats partial/emptybad/emptyok/fail EN↔RU, пусто только у успешного нуля";
  });

  await step("P6R4-Search черновик переживает EN→RU без отправки", async () => {
    await go("#/set/alpha/search");
    await page.waitForSelector("#search-form", { state: "visible", timeout: 8000 });
    await page.check("#search-dense");
    await page.check("#search-rerank");
    await page.fill("#search-emb-endpoint", "http://127.0.0.1:9/v1");
    await page.fill("#search-emb-model", "draft-model");
    await page.fill("#search-vector-cache", "draft-cache");
    await page.fill("#search-rerank-endpoint", "http://127.0.0.1:9/rerank");
    await page.fill("#search-rerank-model", "draft-rerank");
    await page.fill("#search-rerank-key", "draft-" + "local");
    await page.uncheck("#search-prewarm");
    await page.fill("#search-idle", "5m");
    let saves = 0;
    const onReq = req => {
      const u = new URL(req.url());
      if (u.pathname === "/api/sets/alpha" && (req.method() === "PUT" || req.method() === "PATCH")) { saves++; }
    };
    page.on("request", onReq);
    await page.selectOption("#lang", "ru");
    await page.waitForFunction(() => document.documentElement.lang === "ru");
    await page.waitForTimeout(300);
    const draft = await page.evaluate(() => ({
      dense: document.getElementById("search-dense").checked,
      rerank: document.getElementById("search-rerank").checked,
      prewarm: document.getElementById("search-prewarm").checked,
      emb: document.getElementById("search-emb-endpoint").value,
      embModel: document.getElementById("search-emb-model").value,
      cache: document.getElementById("search-vector-cache").value,
      rerankEp: document.getElementById("search-rerank-endpoint").value,
      rerankModel: document.getElementById("search-rerank-model").value,
      rerankKey: document.getElementById("search-rerank-key").value,
      idle: document.getElementById("search-idle").value
    }));
    await page.selectOption("#lang", "en");
    await page.waitForFunction(() => document.documentElement.lang === "en");
    await page.waitForTimeout(200);
    const back = await page.evaluate(() => ({
      embModel: document.getElementById("search-emb-model").value,
      rerankModel: document.getElementById("search-rerank-model").value,
      emb: document.getElementById("search-emb-endpoint").value
    }));
    page.off("request", onReq);
    if (saves !== 0) throw new Error("смена языка отправила сохранение Search: " + saves);
    if (!draft.dense || !draft.rerank || draft.prewarm !== false ||
      draft.emb !== "http://127.0.0.1:9/v1" || draft.embModel !== "draft-model" ||
      draft.cache !== "draft-cache" || draft.rerankEp !== "http://127.0.0.1:9/rerank" ||
      draft.rerankModel !== "draft-rerank" || draft.rerankKey !== "draft-local" || draft.idle !== "5m") {
      throw new Error("черновик Search после RU потерян: " + JSON.stringify(draft));
    }
    if (back.embModel !== "draft-model" || back.rerankModel !== "draft-rerank" || back.emb !== "http://127.0.0.1:9/v1") {
      throw new Error("черновик Search после возврата EN потерян: " + JSON.stringify(back));
    }
    return "10 полей и 3 галочки сохранены EN→RU→EN, PUT=0";
  });

  await step("P6R4-Export гонка: старый ответ не перетирает реестр после импорта, скачанный JSON содержит сервер", async () => {
    const name = "p6race" + Date.now().toString(36);
    await go("#/set/alpha");
    let exportHits = 0, firstReady = false, releaseFirst = null;
    const held = new Promise(r => { releaseFirst = r; });
    const expRoute = async route => {
      exportHits++;
      if (exportHits === 1) {
        const resp = await route.fetch();
        const body = await resp.text();
        const pre = JSON.parse(body);
        if ((pre.servers || []).some(s => s.name === name)) {
          firstReady = true;
          await route.fulfill({ status: 500, contentType: "application/json", body: JSON.stringify({ error: "server present before import" }) });
          return;
        }
        firstReady = true;
        await held;
        await route.fulfill({ status: resp.status(), contentType: "application/json", body });
        return;
      }
      await route.continue();
    };
    await page.route("**/api/export/registry*", expRoute);
    try {
      await page.click("#io");
      await page.waitForSelector("#io-dlg[open]", { timeout: 5000 });
      const ready = await waitFor(async () => firstReady, 8000, 50);
      if (!ready) throw new Error("первый экспорт реестра не начался");
      await page.fill("#io-text", JSON.stringify({ mcpServers: { [name]: { command: ["/bin/true"] } } }));
      await page.waitForFunction(() => !document.getElementById("io-add").disabled, null, { timeout: 5000 });
      await page.click("#io-add");
      const added = await waitFor(async () => ((await state()).servers || []).some(s => s.name === name), 15000);
      if (!added) throw new Error("сервер не импортирован: " + ((await page.textContent("#io-err").catch(() => "")) || "").slice(0, 120));
      const fresh = await waitFor(async () => exportHits >= 2 && !(await page.isDisabled("#io-reg-dl")), 15000);
      if (!fresh) throw new Error("после импорта реестр не перечитан (hits=" + exportHits + ")");
      releaseFirst();
      await page.waitForTimeout(500);
      const stillEnabled = !(await page.isDisabled("#io-reg-dl"));
      if (!stillEnabled) throw new Error("устаревший ответ снова выключил экспорт");
      const [dl] = await Promise.all([
        page.waitForEvent("download", { timeout: 8000 }),
        page.click("#io-reg-dl")
      ]);
      const p = await dl.path();
      const got = JSON.parse(fs.readFileSync(p, "utf8"));
      if (!(got.servers || []).some(s => s.name === name)) {
        throw new Error("скачанный реестр без импортированного сервера: " + (got.servers || []).map(s => s.name).slice(0, 8).join(","));
      }
      if (dl.suggestedFilename() !== "mcprig-registry.json") throw new Error("имя файла экспорта: " + dl.suggestedFilename());
      return `скачан реестр с ${name} после устаревшего ответа (hits=${exportHits})`;
    } finally {
      if (releaseFirst) { releaseFirst(); }
      await page.unroute("**/api/export/registry*", expRoute);
      const dlgOpen = await page.evaluate(() => { const d = document.getElementById("io-dlg"); return !!(d && d.open); });
      if (dlgOpen) { await page.evaluate(() => { const d = document.getElementById("io-dlg"); if (d && d.open) { d.close(); } }); }
      const del = await api("/api/servers/" + encodeURIComponent(name), { method: "DELETE" });
      if (del.status >= 400) { console.log("cleanup p6race: DELETE " + name + " -> " + del.status); }
    }
  });

  await step("Z1 375 px: страницы не скроллятся вбок", async () => {
    await page.setViewportSize({ width: 375, height: 812 });
    const routes = ["#/", "#/sets", "#/servers", "#/vars", "#/stats/today", "#/set/alpha",
      "#/set/alpha/servers", "#/set/alpha/keys", "#/set/alpha/tools", "#/set/alpha/search",
      "#/set/alpha/calls", "#/set/alpha/logs"];
    const wide = [];
    for (const r of routes) {
      await go(r);
      const m = await page.evaluate(() => [document.documentElement.scrollWidth, document.documentElement.clientWidth]);
      if (m[0] > m[1]) wide.push(r + " " + m.join("/"));
    }
    if (wide.length) throw new Error(wide.join(", "));
    return routes.length + " маршрутов";
  });

  await step("Z2 тач-цели не меньше 44 px на 375", async () => {
    const small = [];
    const routes = ["#/", "#/set/alpha", "#/set/alpha/servers", "#/set/alpha/keys", "#/set/alpha/search", "#/servers"];
    for (const r of routes) {
      await go(r);
      // чекбокс — часть подписи label.check, её цель измеряется тоже
      const s = await page.evaluate(() => {
        const pick = e => { const b = e.getBoundingClientRect(); return { t: (e.id || e.getAttribute("aria-label") || e.textContent || e.tagName).trim().replace(/\s+/g, " ").slice(0, 24), w: Math.round(b.width), h: Math.round(b.height) }; };
        const box = sel => Array.from(document.querySelectorAll(sel))
          .filter(e => e.offsetParent !== null && !e.closest(".rail"))
          .map(pick)
          .filter(x => x.h > 0 && (x.h < 44 || x.w < 44));
        return box("button, a, select, input:not([type=checkbox]):not([type=radio]), textarea")
          .concat(box("label.check").map(x => Object.assign(x, { t: "label.check " + x.t })));
      });
      if (s.length) small.push(r + ": " + s.slice(0, 4).map(x => `${x.t} ${x.w}x${x.h}`).join(", "));
    }
    if (small.length) throw new Error(small.join(" | "));
    return routes.length + " маршрутов";
  });

  await step("Z3 консоль без ошибок, HTTP без неожиданных отказов", async () => {
    const unexpected = httpErrors.filter(x => !/^(409|400|404) (POST|GET) /.test(x));
    if (consoleErrors.length) throw new Error("console: " + consoleErrors.slice(0, 3).join(" | "));
    if (unexpected.length) throw new Error("http: " + unexpected.slice(0, 5).join(" | "));
    return "ожидаемых отказов " + httpErrors.length + ", диалогов " + dialogs.length;
  });

  await browser.close();
  const failed = results.filter(r => !r.pass);
  if (process.env.ACC_OUT) {
    require("fs").writeFileSync(process.env.ACC_OUT, JSON.stringify(results, null, 1), { mode: 0o600 });
  }
  console.log(JSON.stringify({ total: results.length, skipped: skipped.length, failed: failed.length, failedList: failed.map(f => f.name + " :: " + f.why) }, null, 1));
  process.exit(failed.length ? 1 : 0);
})();
