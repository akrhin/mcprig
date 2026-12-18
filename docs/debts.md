# Долги mcprig

Единый файл долгов: каждая находка аудита живёт здесь, а не в чате и не в
CURRENT-GOAL. Строка закрывается коммитом и получает ссылку на него; статус
`решение` — когда выяснилось, что менять не нужно.

Ревизия 2026-11-18, источники: полный аудит
[`history/audits/2026-11-18-full-repo-audit.md`](history/audits/2026-11-18-full-repo-audit.md),
независимый свежий аудит того же дня (чтением, ~54 тыс. строк; находки совпали)
и отдельный аудит безопасности по скиллу `security-audit` (прогон
`mcprig-2026-11-18-1416`, 49 юнитов покрытия, только чтение исходников — отсюда
D10–D13).

## Открытые

D1–D16 и D18 закрыты или оказались решениями (ниже, в «Закрытых»). Внесены
приёмкой 0.9.5 (`history/audits/2026-12-11-acceptance-0.9.5.md`): P1 того
прогона закрыт в ветке, ниже — P2/P3, до тега не меняются.

- **D17 · Nice · панель: мелкие гонки и навигация** — `web/app.js`: тик 5 с
  не смотрит `st.callsMore.busy` и отменяет «Показать ещё»; строка сервера
  показывает `—` после добавления сервера (кэш `st.setTools` не сброшен);
  фильтр сервера переносится на другой набор; `catch` `loadHealth`/`loadTools`
  показывает ошибку покинутого набора; skip-link `#content` уводит на список
  наборов; «назад» на удалённый набор зацикливается. Всё — пре-существующее,
  не из 0.9.5.

## Закрытые

- **D14 · Should · reload молчит о `toolOutTtl`/`toolOutMax`** — закрыт фазой 3
  (A3): `transportRestart` (`internal/mcpserver/manager.go`) сравнивает оба поля
  и добавляет `"toolOutTtl"` / `"toolOutMax"` в `restartNeeded`; `keepLiveTransport`
  не скрывает неприменённое, API отвечает `reloaded:false` с причиной. Тесты:
  `TestTransportRestartFields`, `TestReloadTransportToolOutNeedsRestart`
  (`internal/mcpserver/reload_phase3_test.go`).
- **D15 · Should · смерть сервера по сигналу неотличима от гашения набора** —
  закрыт фазой 3 (A5): `groupConn.Close` помечает `signaled`, когда сам послал
  сигнал; `closeErr` (`internal/downstream/procgroup.go`) различает намеренное
  закрытие (`nil`) и внешнюю смерть по сигналу (ошибка с сигналом),
  `guard.go` проверяет `ProcessState` и выходит `128+sig` при прочих сигналах;
  менеджер пишет причину `убит сигналом SIGKILL`/`SIGTERM` в лог (`reason`),
  `p.err` и вебхук. Тесты: `TestCloseErrIgnoresSignalDeath`,
  `TestCloseReportsExternalSignalDeath`, `TestSignalDeathReportsSignalKill`,
  `TestSignalDeathReportsSignalTerm`.
- **D16 · Should · `skills.dir` набора проверяется слабее серверного
  `skillsDir`** — закрыт фазой 3 (A4): правила сведены в
  `config.SetSkillsDirProblem` (относительный, очищенный, не `.`/`..`, NUL,
  длина > 4096, `\`, запрещённые первые компоненты `skills-downstream` /
  `skills.lock.json`; серверный `config.SkillsDirProblem` дополнительно
  разрешает абсолютный путь). `registry/validate.go` и `mcpserver/skills.go`
  делегируют туда. Тесты: `TestSetSkillsDirProblem`, `TestSkillsDirRefusals`,
  `TestMergeSkillsRejectsAbsoluteAndSharedDirRules`.
- **D18 · Nice · `resources/list_changed` на каждый reload** — закрыт фазой 3
  (A7): ручное уведомление уходит только при изменении видимого снимка
  (downstream-скиллы, вердикты карантина, конфиг скилл-серверов, права,
  профили/ключи, секреты); об изменении своих ресурсов один раз уведомляет SDK;
  перезагрузка без изменений молчит, `skills/list` не обходит деревья дважды.
  Тесты: `TestSkillsReloadUnchangedDoesNotNotify`,
  `TestSkillsReloadUnchangedDownstreamDoesNotNotify`,
  `TestSkillsReloadOwnChangeNotifiesOnce`,
  `TestSkillsReloadDownstreamAndVerdictNotify`,
  `TestSkillsConcurrentListReloadNoSpuriousNotify`,
  `TestSkillsReloadDownstreamConfigChangesNotify`
  (`internal/mcpserver/skills_notify_change_test.go`).
- **D13 · Needs validation · имя тега в тексте shell** — `dc95bc6`: тег
  приходит через `env:` (`TAG`, `REF`) и читается как переменная, checkout
  релиза идёт с `persist-credentials: false`. Остаток — не код: кто вправе
  пушить теги `v*` и запускать dispatch, решают protection rules на хостинге,
  из репозитория этого не видно. Проверено 2026-11-18 по API обоих хостов:
  `tag_protections` и `branch_protections` в Gitea — `[]`, `rulesets` на
  GitHub — `[]`, то есть **любой, у кого есть право записи, может запушить
  `v*` и запустить release**. Правило поставлено 2026-11-18 на обоих хостах:
  ruleset `protect release tags` (id 27553037, `creation`/`update`/`deletion`
  для `refs/tags/v*`, обход — только роль admin) и tag protection Gitea
  (id 1, `v*`, whitelist `sintez`). Репозиторий это не проверяет — состояние
  читается по API хоста.
- **D7 · Nice · кэш статистики обнулялся целиком** — `c5d32f3`: переполнение
  `cacheMax = 4096` вытесняет старейшую четверть по `mtime` файла
  (`TestCacheEvictsOldestQuarter`).
- **D11 · Should · `/stats` отдавал любому ключу чужие данные** — `7e9c0c2`,
  закрыт: полный снимок получает только служебный вызов панели, который несёт
  `X-MCPRig-Caller: panel` и `X-MCPRig-Service-Token` — служебный токен набора
  из `registry.json`, записанный в `servers.json` как `transport.serviceToken`
  (`0600`) и сверяемый за постоянное число операций. Без настроенного токена,
  без заголовка или с неверным — редакция с метками `(аноним)` и пустыми
  текстами ошибок, а вызовы вызывающего пишутся в статистику и аудит
  (`TestStatsRedactedPerCaller`). Документация приведена в соответствие:
  `docs/en|ru/architecture.md`, `docs/en|ru/panel.md`.
- **D10 · Should · reload расщеплял поколения токенов и профилей** — `0dfb26d`:
  `Reload` первым, `SetAuth` только при пустом `RestartNeeded`, иначе одна
  строка `Warn` (`TestReloadRejectsKeyWhileProfilesRolledBack`,
  `TestReloadAppliesKeyAndProfileTogether`).
- **D12 · Should · текст ошибки апстрима шёл мимо маскировки** — `0dfb26d`:
  `err` чистится после решения о повторе, `recordMeta` маскирует мета-ошибку
  объединением секретов всех серверов (`TestInvokeCommandMasksSecretInProtocolError`,
  `TestMetaStatsMaskUpstreamSecret`).
- **D1 · Should · карта `refreshAt` не удаляла записи** — `0dfb26d`:
  `sweepRefresh` выметает метки старше `catalogRefreshEvery` каждые 1024
  записи или при потолке 4096 (`TestMayRefreshSweepsStaleMarks`).
- **D2 · Should · кэш здоровья вечно ждал после паники пробы** — `d9e1198`:
  `loadGuarded` с `recover`, один `Warn`, `wait` закрыт, вид пуст
  (`TestHealthCachePanicDoesNotHang`).
- **D3 · Should · webhook-состояние не чистилось при удалении набора** —
  `d9e1198`: `notifier.clearSet(id)` рядом с `rt.Forget(id)`
  (`TestNotifyStateClearedOnDelete`).
- **D4 · Should · маскирование только по имени поля** — `d9e1198`: фильтр имени
  снят, маскируется любое значение `env`/`headers` от 8 байт, `Bearer `
  снимается (`TestSecretsMasksEveryValue`).
- **D5 · Should · неудачные входы чистились только при >1024** — `d9e1198`:
  просроченные окна убираются при каждой записи, сверх `loginFailsMax = 1024`
  вытесняется запись с самым ранним окном (`TestLoginFailsMapBounded`,
  `TestLoginFailsDropsExpired`).
- **D6 · Should · приёмка панели не гонялась в CI** — `04a607a`: `ACC_DAP`
  стал необязательным (26 шагов без stdio-сервера, 11 пропускаются с явной
  строкой), job `acceptance` в `.github/workflows/ci.yml` собирает бинарь,
  поднимает панель на свободном порту 9100–9189 и гоняет приёмку, бюджет
  8 минут. Локальный прогон блока: `total 26, skipped 11, failed 0`.
  На реальном раннере проверено: прогон
  [44316150632](https://github.com/akrhin/mcprig/actions/runs/44316150632),
  job `acceptance` — success, 13:40:49 → 13:46:10Z (5 мин 21 с из 8):
  `playwright install --with-deps chromium`, сборка бинаря, панель, 26 шагов,
  `failed: 0`.

- README застыл на v0.6.3 (`README.md:34`, `README.ru.md:34`) — заменено на
  `releases/latest` в `e469bd1`.

## Решения

- **`GET /api/state` отдаёт `env` и `headers` сервера открыто — оставлено
  осознанно (находка #13 приёмки 0.9.5).** Ответ доступен только с сессией
  панели (401 без неё), а форма правки сервера без значений не работает;
  панельные переменные (`GET /api/env`) и ключи наборов значений не раскрывают.
  Риск — XSS или украденная сессия видят секреты серверов; отдельная модель
  write-only секретов — решение на будущее, до тега не меняется. Ссылка:
  `history/audits/2026-12-11-acceptance-0.9.5.md`, находка #13.

- **Метка «— запуск —» ставится на старт процесса, менять нечего (бывший D8).**
  Проверено по коду на `840779c`: `Writer` вызывается ровно в одном месте —
  `internal/downstream/connect.go:181`, внутри stdio-ветки, которая собирает
  `exec.Command` для нового процесса сервера; живая сессия (`conn.sess`) до
  `Writer` не доходит. Файл хвоста живёт дольше процесса, поэтому метка на
  каждое переподключение — это метка на каждый новый процесс, как и требуется.
  Забить 256 КиБ метками можно только потоком падений, и тогда хвост обрезается
  вместе с ними.

- **Кнопка «Показать ключ» в панели убрана, а не починена.** Панель принципиально
  не хранит полный ключ набора — показывает только префикс, поэтому показывать
  нечего. Вернуться к вопросу, если понадобится: либо хранить полный ключ при
  создании и отдавать его один раз явным действием, либо оставить как есть и
  не обещать в интерфейсе. Ссылка на макет — `design/ui/note.md`.
- **tool-out: 410 уже отдаётся, менять нечего (бывший D9).** Проверено по коду
  на `2d9a561`: просроченная выгрузка отвечает `410` («полный ответ больше не
  хранится»), отсутствующая или чужая — `404` с одинаковым текстом, чтобы не
  подтверждать существование файла. Расхождение — только в паре «файл умер и
  имя забыто», и это осознанно: имя — capability внутри клиента.
- **Приёмник OAuth слушает только loopback.** На браузер с другого устройства
  редирект на `127.0.0.1:8947` не возвращается — нужен проброс порта
  (`ssh -L 8947:127.0.0.1:8947`). Если это окажется неудобным, следующий шаг —
  явный адрес приёмника в настройках набора; просто разрешать не-loopback нельзя:
  код на приёмнике подменит любой в локальной сети.
