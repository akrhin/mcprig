# Приёмка skills-from-MCP и локальная сборка 0.8.0-accept

Архив. Приёмка 2026-12-02 в detached worktree `/tmp/opencode/skills-accept`
(ревизия `fd4df1e`, Merge PR #24, skills A1+A2+B1+B2). Worktree снят при уборке
2026-12-02; сохранены план, отчёт и воспроизводящие скрипты.

- `plan.md`, `report.md` — план приёмки и результат: 23/23 Skills PASS,
  `go test` 17 пакетов ok, contract 14 PASS, sandbox 14/14, панель 39/39.
- `acc/` — скрипты полос (`acc_skills.py`, `panel_*.cjs`, `reg_live.py`, `run_opencode.sh`).
- `logs/` — json/логи проверок и гейтов.
- Не сохранены: собранный бинарь, тестовые MCP/skills фикстуры (12–29 МБ,
  пересобираются) и скриншоты панели (пересъёмка `acc/shot.cjs`). Также в `logs/`
  нет логов, пропавших вместе с worktree: `build.log`, `panel-acc.log`,
  `lane-tests-vet.log`, `skills-panel.log`, `oc-a1.out`, `oc-a2.out`, `oc-b1.out` —
  они перечислены в `report.md` в разделе «Логи и артефакты».
- `oc-project.jsonc` — конфиг тестового клиента.
- Токены тестового набора в `logs/acc-regression.json` и `oc-project.jsonc` отредактированы
  (`[redacted]`, префикс сохранён для корреляции); наборы удалены, токены мертвы.

Связанный дизайн фичи — [`../skills-from-mcp-design-2026-12-01.md`](../skills-from-mcp-design-2026-12-01.md).
