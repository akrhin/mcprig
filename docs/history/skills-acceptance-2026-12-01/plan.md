# skills-accept — локальная сборка + приёмка (fd4df1e)

Цель: собрать mcprig из origin/master fd4df1e, доказать skills A1/A2/B1/B2 через живой opencode 2.4.2 + панель, и регрессию существующего.

## Ворота
1. build exit 0, --version, sha256
2. go vet exit 0; go test ./... -race -count=1 -p 1 exit 0
3. skills A1/A2/B1/B2 PASS (живой opencode + panel UI)
4. регрессия: panel.cjs 39/39 failed:0 (ACC_DAP); contract-e2e 0 FAIL; sandbox-e2e 14/14; живой прокси-сценарий (search_tools BM25, invoke_command, list_servers/commands, resources/prompts); panel core UI

## Полосы
- [lane-tests] validator: vet + full go test -race -p 1 → logs/lane-tests.log
- [lane-regress] validator: contract-e2e (panel 9260) + sandbox-e2e → logs/lane-regress.log
- [lane-panel] paladin-live: panel.cjs ACC_DAP (panel 9270) → logs/lane-panel.log + ACC_OUT
- [me] skills A1/A2/B1/B2 (panel 9280, opencode 2.4.2)

## HOLD
живой прокси 9088/9101/9102, feat/agent-adoption, теги; не мержить; не чинить дефекты.

## Сборка
bin: /tmp/opencode/skills-accept/mcprig, version 0.8.0-accept
sha256: 569560ebcec923e55cefe6ed47d61e70087d51acf0ceca57f889560f50ca7aae
testskills: 9b241a1c470603aeac3d4f54c1d32f54d453bc8945924409f94c5e4c07a7b8b3
