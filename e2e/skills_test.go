package e2e

// Aggregation of skills from several stdio downstreams: two servers declare
// the same skill name, so the set URL must expose both under unique namespaced
// URIs, serve the exact bytes of each, and refuse a manifest whose digest does
// not match its bytes.
//
//	go test ./e2e -run TestLifecycleSkillsAggregation -v

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLifecycleSkillsAggregation(t *testing.T) {
	requirePOSIX(t, "e2e зависит от POSIX-процессов, shell и сигналов")
	if testing.Short() {
		t.Skip("сборка бинарей и супервизия процессов — долгий сценарий")
	}
	l := newLifecycle(t)
	defer l.close()

	fixture := l.build("./cmd/testskills", "testskills")
	bodyA := richSkillBody("shared", "skill from server sk-a", "ALPHA-BODY-7391")
	bodyB := skillBody("shared", "skill from server sk-b", "BRAVO-BODY-2846")
	bodyBad := skillBody("shared", "skill from server sk-bad", "CHARLIE-BODY-5510")
	dirA := writeSkillDir(t, l.dir, "a", "shared", bodyA, "notes.txt", []byte("shared extra file\n"))
	dirB := writeSkillDir(t, l.dir, "b", "shared", bodyB, "", nil)
	dirBad := writeSkillDir(t, l.dir, "bad", "shared", bodyBad, "", nil)

	l.post("/api/servers", map[string]any{
		"name":    "sk-a",
		"command": []string{fixture},
		"env":     map[string]string{"TESTSKILLS_DIR": dirA},
		"expose":  []string{"skills"},
	}, http.StatusCreated)
	l.post("/api/servers", map[string]any{
		"name":    "sk-b",
		"command": []string{fixture},
		"env":     map[string]string{"TESTSKILLS_DIR": dirB},
		"expose":  []string{"skills"},
	}, http.StatusCreated)
	l.post("/api/servers", map[string]any{
		"name":    "sk-bad",
		"command": []string{fixture},
		"env":     map[string]string{"TESTSKILLS_DIR": dirBad, "TESTSKILLS_CORRUPT": "1"},
		"expose":  []string{"skills"},
	}, http.StatusCreated)

	created := l.post("/api/sets", map[string]any{
		"name":    "life",
		"servers": []string{"sk-a", "sk-b", "sk-bad"},
	}, http.StatusCreated)
	port := int(created["port"].(float64))
	key := l.post("/api/sets/life/keys", nil, http.StatusOK)
	token, _ := key["token"].(string)
	if len(token) != 48 {
		t.Fatalf("ключ не 48 hex: %q", token)
	}
	if started := l.post("/api/sets/life/start", nil, http.StatusOK); started["running"] != true {
		t.Fatalf("набор не запустился: %v", started)
	}
	url := fmt.Sprintf("http://127.0.0.1:%d/mcp", port)
	l.mcpInit(url, token)

	list := skillCall(t, l, url, token, 2, "skills/list", map[string]any{})
	// This raw client negotiates 2025-06-18, so the 2026-07-28 result type and
	// cache hints are omitted; a modern client gets them (see the protocol test).
	if got, present := list["resultType"]; present {
		t.Fatalf("legacy session carried resultType = %v: %v", got, list)
	}
	uris := skillURIs(t, list)
	wantA := "skill://mcprig/sk-a/shared/SKILL.md"
	wantB := "skill://mcprig/sk-b/shared/SKILL.md"
	own := "skill://mcprig/mcprig-usage/SKILL.md"

	// 1) Both colliding skills are visible under unique namespaced URIs, and
	// the set's own skill keeps its 2-segment URI.
	for _, want := range []string{wantA, wantB, own} {
		if !uris[want] {
			t.Fatalf("в skills/list нет %q; список: %v", want, skillURIList(uris))
		}
	}
	if n := len(uris); n != len(list["skills"].([]any)) {
		t.Fatalf("URI в skills/list не уникальны: %d URI на %d скиллов: %v", n, len(list["skills"].([]any)), skillURIList(uris))
	}
	if depth := uriDepth(own); depth != 2 {
		t.Fatalf("свой скилл не 2-сегментный: %q, глубина %d", own, depth)
	}
	if depth := uriDepth(wantA); depth != 3 {
		t.Fatalf("скилл downstream не 3-сегментный: %q, глубина %d", wantA, depth)
	}

	// 2) resources/read returns exactly the bytes of each colliding SKILL.md,
	// and the namespaced manifest carries the same digest and size.
	skillManifest := manifestOf(t, list, wantA)
	checkSkillBytes(t, l, url, token, wantA, bodyA, skillManifest, 10)
	checkSkillBytes(t, l, url, token, wantB, bodyB, manifestOf(t, list, wantB), 20)

	// 3) The corrupt server keeps its skill in the list (the metadata is valid)
	// and the read fails on the digest mismatch: no bytes escape.
	badURI := "skill://mcprig/sk-bad/shared/SKILL.md"
	if !uris[badURI] {
		t.Fatalf("sk-bad пропал из skills/list: %v", skillURIList(uris))
	}
	status, msg, raw := rawSkillCall(t, l, url, token, 30, "resources/read", map[string]any{"uri": badURI})
	if status == http.StatusOK && msg["error"] == nil {
		t.Fatalf("чтение скилла с неверным digest не отказало (http %d): %s", status, raw)
	}
	if bytes.Contains(raw, []byte("CHARLIE-BODY-5510")) {
		t.Fatalf("байты скилла с неверным digest ушли клиенту: %s", raw)
	}

	// 4) Repeat reads are byte-identical: the digest check is deterministic.
	first := readSkillText(t, l, url, token, wantA, 40)
	second := readSkillText(t, l, url, token, wantA, 41)
	if first != second {
		t.Fatalf("повторное чтение %q вернуло другие байты", wantA)
	}
	if first != bodyA {
		t.Fatalf("тело %q не совпало с файлом на диске (%d байт)", wantA, len(first))
	}
}

// skillsDir сервера читается прокси напрямую: путь panel API → реестр →
// набор → HTTP отдаёт namespaced URI и точные байты без процесса-ребёнка.
func TestLifecycleSkillsDir(t *testing.T) {
	requirePOSIX(t, "e2e зависит от POSIX-процессов, shell и сигналов")
	if testing.Short() {
		t.Skip("сборка бинарей и супервизия процессов — долгий сценарий")
	}
	l := newLifecycle(t)
	defer l.close()

	dir := filepath.Join(l.dir, "vendor-skills")
	body := skillBody("alpha", "Alpha from disk.", "DIR-ALPHA-3174")
	extra := []byte("extra-file-bytes\n")
	skillDir := filepath.Join(dir, "alpha")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "notes.txt"), extra, 0o644); err != nil {
		t.Fatal(err)
	}

	// Без expose: skillsDir сам делает каталог источником, процесс не нужен.
	l.post("/api/servers", map[string]any{
		"name": "sk-dir", "transport": "stdio", "command": []string{"/bin/true"},
		"skillsDir": dir,
	}, http.StatusCreated)
	created := l.post("/api/sets", map[string]any{"name": "life", "servers": []string{"sk-dir"}}, http.StatusCreated)
	port := int(created["port"].(float64))
	key := l.post("/api/sets/life/keys", nil, http.StatusOK)
	token, _ := key["token"].(string)
	if started := l.post("/api/sets/life/start", nil, http.StatusOK); started["running"] != true {
		t.Fatalf("набор не запустился: %v", started)
	}
	url := fmt.Sprintf("http://127.0.0.1:%d/mcp", port)
	l.mcpInit(url, token)

	list := skillCall(t, l, url, token, 50, "skills/list", map[string]any{})
	uri := "skill://mcprig/sk-dir/alpha/SKILL.md"
	extraURI := "skill://mcprig/sk-dir/alpha/notes.txt"
	if !skillURIs(t, list)[uri] {
		t.Fatalf("в skills/list нет %q: %v", uri, skillURIList(skillURIs(t, list)))
	}
	if got := readSkillText(t, l, url, token, uri, 51); got != body {
		t.Fatalf("SKILL.md: %d байт, на диске %d", len(got), len(body))
	}
	if got := readSkillText(t, l, url, token, extraURI, 52); got != string(extra) {
		t.Fatalf("notes.txt = %q, на диске %q", got, extra)
	}
	if first, second := readSkillText(t, l, url, token, uri, 53), readSkillText(t, l, url, token, uri, 54); first != second {
		t.Fatalf("повторное чтение %q вернуло другие байты", uri)
	}
}

// Оба источника заданы, skillsPriority=dir: процесс http-сервера не
// поднимается вовсе, а скиллы отдаются из каталога.
func TestLifecycleSkillsDirPriority(t *testing.T) {
	requirePOSIX(t, "e2e зависит от POSIX-процессов, shell и сигналов")
	if testing.Short() {
		t.Skip("сборка бинарей и супервизия процессов — долгий сценарий")
	}
	l := newLifecycle(t)
	defer l.close()

	dir := filepath.Join(l.dir, "priority-skills")
	body := skillBody("beta", "Beta from disk.", "DIR-BETA-6481")
	skillDir := filepath.Join(dir, "beta")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	// Незанятый адрес: соединения нет, каталог — единственный источник.
	l.post("/api/servers", map[string]any{
		"name": "sk-http", "transport": "http",
		"url":            fmt.Sprintf("http://127.0.0.1:%d/mcp", freePort(t)),
		"expose":         []string{"skills"},
		"skillsPriority": "dir",
		"skillsDir":      dir,
	}, http.StatusCreated)
	created := l.post("/api/sets", map[string]any{"name": "life", "servers": []string{"sk-http"}}, http.StatusCreated)
	port := int(created["port"].(float64))
	key := l.post("/api/sets/life/keys", nil, http.StatusOK)
	token, _ := key["token"].(string)
	if started := l.post("/api/sets/life/start", nil, http.StatusOK); started["running"] != true {
		t.Fatalf("набор не запустился: %v", started)
	}
	url := fmt.Sprintf("http://127.0.0.1:%d/mcp", port)
	l.mcpInit(url, token)

	list := skillCall(t, l, url, token, 60, "skills/list", map[string]any{})
	uri := "skill://mcprig/sk-http/beta/SKILL.md"
	if !skillURIs(t, list)[uri] {
		t.Fatalf("в skills/list нет %q: %v", uri, skillURIList(skillURIs(t, list)))
	}
	if got := readSkillText(t, l, url, token, uri, 61); got != body {
		t.Fatalf("SKILL.md из dir при skillsPriority=dir: %d байт, на диске %d", len(got), len(body))
	}
}

// skillBody builds a SKILL.md whose frontmatter carries name and description.
func skillBody(name, description, marker string) string {
	return "---\nname: " + name + "\ndescription: " + description + "\n---\n\n# Shared skill\n\n" + marker + "\n"
}

// richSkillBody adds the optional frontmatter fields the client verifies against
// SKILL.md, nested metadata included: the served document must keep them.
func richSkillBody(name, description, marker string) string {
	return "---\nname: " + name + "\ndescription: " + description + "\n" +
		"license: MIT\n" +
		"compatibility: Requires git and node 22+\n" +
		"metadata:\n  author: example-org\n  version: \"1.0\"\n" +
		"allowed-tools: Bash(git:*) Read\n" +
		"---\n\n# Shared skill\n\n" + marker + "\n"
}

// TestLifecycleSkillsQuarantine: an already approved downstream skill changes
// on disk; the changed manifest waits for approval, but the last approved copy
// stays in skills/list with origin "copy" and a pending reason, and the read
// serves exactly those bytes without leaking the new ones. Panel approve
// materializes the new version, and the CLI --skill route approves the next
// change.
//
//	go test ./e2e -run TestLifecycleSkillsQuarantine -v
func TestLifecycleSkillsQuarantine(t *testing.T) {
	requirePOSIX(t, "e2e зависит от POSIX-процессов, shell и сигналов")
	if testing.Short() {
		t.Skip("сборка бинарей и супервизия процессов — долгий сценарий")
	}
	l := newLifecycle(t)
	defer l.close()

	fixture := l.build("./cmd/testskills", "testskills")
	v1 := skillBody("shared", "quarantine skill v1", "QUAR-V1-7420")
	v2 := skillBody("shared", "quarantine skill v2", "QUAR-V2-8153")
	v3 := skillBody("shared", "quarantine skill v3", "QUAR-V3-9326")
	dir := writeSkillDir(t, l.dir, "q", "shared", v1, "", nil)
	skillMD := filepath.Join(dir, "shared", "SKILL.md")

	l.post("/api/servers", map[string]any{
		"name":    "sk-a",
		"command": []string{fixture},
		"env":     map[string]string{"TESTSKILLS_DIR": dir},
		"expose":  []string{"skills"},
	}, http.StatusCreated)
	created := l.post("/api/sets", map[string]any{"name": "life", "servers": []string{"sk-a"}}, http.StatusCreated)
	port := int(created["port"].(float64))
	key := l.post("/api/sets/life/keys", nil, http.StatusOK)
	token, _ := key["token"].(string)
	if started := l.post("/api/sets/life/start", nil, http.StatusOK); started["running"] != true {
		t.Fatalf("набор не запустился: %v", started)
	}
	url := fmt.Sprintf("http://127.0.0.1:%d/mcp", port)
	l.mcpInit(url, token)

	uri := "skill://mcprig/sk-a/shared/SKILL.md"
	list := skillCall(t, l, url, token, 100, "skills/list", map[string]any{})
	if !skillURIs(t, list)[uri] {
		t.Fatalf("в skills/list нет %q: %v", uri, list)
	}
	if got := readSkillText(t, l, url, token, uri, 101); got != v1 {
		t.Fatalf("resources/read вернул не v1: %d байт", len(got))
	}

	changeSkill := func(body string) {
		t.Helper()
		if err := os.WriteFile(skillMD, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	restart := func() {
		t.Helper()
		l.post("/api/sets/life/restart", nil, http.StatusOK)
		l.mcpInit(url, token)
	}

	// v2: новый манифест ждёт одобрения, но последняя одобренная копия
	// остаётся в списке (origin copy), и чтение отдаёт ровно её — v1.
	changeSkill(v2)
	restart()
	reason := waitSkillQuarantine(t, l, url, token, uri)
	t.Logf("карантин (v2): %s", reason)
	if !strings.Contains(reason, "обновление ждёт одобрения") {
		t.Fatalf("причина карантина без pending: %s", reason)
	}
	_, listMsg, listRaw := rawSkillCall(t, l, url, token, 110, "skills/list", map[string]any{})
	list, _ = listMsg["result"].(map[string]any)
	if list == nil || listMsg["error"] != nil {
		t.Fatalf("skills/list после смены: %s", listRaw)
	}
	if !skillURIs(t, list)[uri] {
		t.Fatalf("одобренная копия пропала из skills/list: %v", list)
	}
	if origin := skillOrigin(skillEntry(list, uri)); origin != "copy" {
		t.Fatalf("origin изменившегося скилла = %q, ожидали copy", origin)
	}
	if bytes.Contains(listRaw, []byte("QUAR-V2-8153")) || bytes.Contains(listRaw, []byte("quarantine skill v2")) {
		t.Fatalf("skills/list отдал контент неодобренной v2: %s", listRaw)
	}
	status, msg, raw := rawSkillCall(t, l, url, token, 111, "resources/read", map[string]any{"uri": uri})
	if status != http.StatusOK || msg["error"] != nil {
		t.Fatalf("чтение одобренной копии отказало (http %d): %s", status, raw)
	}
	if got := skillTextIn(t, uri, msg); got != v1 {
		t.Fatalf("до одобрения чтение вернуло не v1: %d байт", len(got))
	}
	if bytes.Contains(raw, []byte("QUAR-V2-8153")) {
		t.Fatalf("байты неодобренной v2 ушли клиенту: %s", raw)
	}

	approved := l.post("/api/sets/life/skills/approve", map[string]any{"server": "sk-a", "skill": "shared"}, http.StatusOK)
	if !approvedContains(approved, "sk-a/shared") {
		t.Fatalf("панель одобрила не то: %v", approved)
	}
	list = skillCall(t, l, url, token, 120, "skills/list", map[string]any{})
	if !skillURIs(t, list)[uri] {
		t.Fatalf("после одобрения скилла нет в списке: %v", list)
	}
	if origin := skillOrigin(skillEntry(list, uri)); origin != "live" {
		t.Fatalf("после одобрения origin = %q, ожидали live", origin)
	}
	if got := readSkillText(t, l, url, token, uri, 121); got != v2 {
		t.Fatalf("после одобрения чтение не v2: %d байт", len(got))
	}
	t.Logf("панельное одобрение: %s снова в списке, read = v2", uri)

	// v3: до одобрения отдаётся последняя одобренная копия — v2; новое
	// одобрение приходит CLI-командой --skill.
	changeSkill(v3)
	restart()
	reason = waitSkillQuarantine(t, l, url, token, uri)
	t.Logf("карантин (v3): %s", reason)
	status, msg, raw = rawSkillCall(t, l, url, token, 130, "resources/read", map[string]any{"uri": uri})
	if status != http.StatusOK || msg["error"] != nil {
		t.Fatalf("чтение одобренной копии при карантине v3 отказало (http %d): %s", status, raw)
	}
	if got := skillTextIn(t, uri, msg); got != v2 {
		t.Fatalf("до одобрения v3 чтение вернуло не v2: %d байт", len(got))
	}
	if bytes.Contains(raw, []byte("QUAR-V3-9326")) {
		t.Fatalf("байты неодобренной v3 ушли клиенту: %s", raw)
	}
	cmd := exec.Command(l.bin, "approve", "--panel", l.panel, "--set", "life", "--skill", "sk-a/shared")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("CLI approve --skill: %v\n%s", err, out)
	}
	list = skillCall(t, l, url, token, 131, "skills/list", map[string]any{})
	if !skillURIs(t, list)[uri] {
		t.Fatalf("после CLI-одобрения скилла нет в списке: %v", list)
	}
	if got := readSkillText(t, l, url, token, uri, 132); got != v3 {
		t.Fatalf("после CLI-одобрения чтение не v3: %d байт", len(got))
	}
	t.Logf("CLI --skill: %s снова в списке, read = v3", uri)
}

// TestLifecycleSkillsDirQuarantine: скилл из skillsDir меняется на диске. Его
// новый манифест ждёт одобрения, но последняя одобренная копия остаётся в
// skills/list с origin "copy" и читается; панельное одобрение отдаёт новую
// версию с диска. Процесс-ребёнок не нужен: каталог читает прокси.
//
//	go test ./e2e -run TestLifecycleSkillsDirQuarantine -v
func TestLifecycleSkillsDirQuarantine(t *testing.T) {
	requirePOSIX(t, "e2e зависит от POSIX-процессов, shell и сигналов")
	if testing.Short() {
		t.Skip("сборка бинарей и супервизия процессов — долгий сценарий")
	}
	l := newLifecycle(t)
	defer l.close()

	v1 := richSkillBody("shared", "dir quarantine v1", "DIRQ-V1-3084")
	v2 := richSkillBody("shared", "dir quarantine v2", "DIRQ-V2-5417")
	notes := []byte("dir quarantine notes\n")
	dir := writeSkillDir(t, l.dir, "dq", "shared", v1, "notes.txt", notes)
	skillMD := filepath.Join(dir, "shared", "SKILL.md")

	// Без expose: skillsDir сам делает каталог источником, процесс не нужен.
	l.post("/api/servers", map[string]any{
		"name": "sk-dir", "transport": "stdio", "command": []string{"/bin/true"},
		"skillsDir": dir,
	}, http.StatusCreated)
	created := l.post("/api/sets", map[string]any{"name": "life", "servers": []string{"sk-dir"}}, http.StatusCreated)
	port := int(created["port"].(float64))
	key := l.post("/api/sets/life/keys", nil, http.StatusOK)
	token, _ := key["token"].(string)
	if started := l.post("/api/sets/life/start", nil, http.StatusOK); started["running"] != true {
		t.Fatalf("набор не запустился: %v", started)
	}
	url := fmt.Sprintf("http://127.0.0.1:%d/mcp", port)
	l.mcpInit(url, token)

	uri := "skill://mcprig/sk-dir/shared/SKILL.md"
	notesURI := "skill://mcprig/sk-dir/shared/notes.txt"
	list := skillCall(t, l, url, token, 200, "skills/list", map[string]any{})
	if !skillURIs(t, list)[uri] {
		t.Fatalf("в skills/list нет %q: %v", uri, skillURIList(skillURIs(t, list)))
	}
	if got := readSkillText(t, l, url, token, uri, 201); got != v1 {
		t.Fatalf("SKILL.md: %d байт, на диске %d", len(got), len(v1))
	}
	if got := readSkillText(t, l, url, token, notesURI, 202); got != string(notes) {
		t.Fatalf("notes.txt = %q, на диске %q", got, notes)
	}

	changeSkill := func(body string) {
		t.Helper()
		if err := os.WriteFile(skillMD, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	restart := func() {
		t.Helper()
		l.post("/api/sets/life/restart", nil, http.StatusOK)
		l.mcpInit(url, token)
	}

	// v2: новый манифест ждёт одобрения, список и чтение отдают копию v1.
	changeSkill(v2)
	restart()
	reason := waitSkillQuarantineFor(t, l, url, token, "sk-dir", uri)
	t.Logf("карантин (v2): %s", reason)
	if !strings.Contains(reason, "обновление ждёт одобрения") {
		t.Fatalf("причина карантина без pending: %s", reason)
	}
	_, listMsg, listRaw := rawSkillCall(t, l, url, token, 210, "skills/list", map[string]any{})
	list, _ = listMsg["result"].(map[string]any)
	if list == nil || listMsg["error"] != nil {
		t.Fatalf("skills/list после смены: %s", listRaw)
	}
	if !skillURIs(t, list)[uri] {
		t.Fatalf("одобренная копия пропала из skills/list: %v", list)
	}
	if origin := skillOrigin(skillEntry(list, uri)); origin != "copy" {
		t.Fatalf("origin изменившегося скилла = %q, ожидали copy", origin)
	}
	if bytes.Contains(listRaw, []byte("DIRQ-V2-5417")) || bytes.Contains(listRaw, []byte("dir quarantine v2")) {
		t.Fatalf("skills/list отдал контент неодобренной v2: %s", listRaw)
	}
	status, msg, raw := rawSkillCall(t, l, url, token, 211, "resources/read", map[string]any{"uri": uri})
	if status != http.StatusOK || msg["error"] != nil {
		t.Fatalf("чтение одобренной копии отказало (http %d): %s", status, raw)
	}
	if got := skillTextIn(t, uri, msg); got != v1 {
		t.Fatalf("до одобрения чтение вернуло не v1: %d байт", len(got))
	}
	if bytes.Contains(raw, []byte("DIRQ-V2-5417")) {
		t.Fatalf("байты неодобренной v2 ушли клиенту: %s", raw)
	}

	approved := l.post("/api/sets/life/skills/approve", map[string]any{"server": "sk-dir", "skill": "shared"}, http.StatusOK)
	if !approvedContains(approved, "sk-dir/shared") {
		t.Fatalf("панель одобрила не то: %v", approved)
	}
	list = skillCall(t, l, url, token, 220, "skills/list", map[string]any{})
	if !skillURIs(t, list)[uri] {
		t.Fatalf("после одобрения скилла нет в списке: %v", list)
	}
	if got := readSkillText(t, l, url, token, uri, 221); got != v2 {
		t.Fatalf("после одобрения чтение не v2: %d байт", len(got))
	}
	t.Logf("панельное одобрение: %s снова в списке, read = v2", uri)
}

// waitSkillQuarantine retries skills/list until the changed manifest is held
// back while the last approved copy is served: the URI stays in the list with
// origin "copy", and the skip reason says the update waits for approval. A
// restarted set answers before its downstreams are ready. It returns the reason
// for the log.
func waitSkillQuarantine(t *testing.T, l *lifecycle, url, token, uri string) string {
	t.Helper()
	return waitSkillQuarantineFor(t, l, url, token, "sk-a", uri)
}

// waitSkillQuarantineFor — то же для сервера с произвольным именем: у сервера
// из skillsDir процесс-ребёнок не поднимается, имя задаёт тест.
func waitSkillQuarantineFor(t *testing.T, l *lifecycle, url, token, server, uri string) string {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	var last map[string]any
	for time.Now().Before(deadline) {
		status, msg, _ := rawSkillCall(t, l, url, token, 105, "skills/list", map[string]any{})
		if status == http.StatusOK && msg["error"] == nil {
			if res, ok := msg["result"].(map[string]any); ok {
				last = res
				reason := quarantineReason(res, server)
				origin := skillOrigin(skillEntry(res, uri))
				if origin == "copy" && strings.Contains(reason, "обновление ждёт одобрения") &&
					strings.Contains(reason, "изменился") && strings.Contains(reason, "Требуется одобрение оператором") &&
					!strings.Contains(reason, "mcprig approve") {
					return reason
				}
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("карантин не включился за 20 с: %v", last)
	return ""
}

// skillEntry returns the skills/list entry for uri, or nil when it is absent.
func skillEntry(list map[string]any, uri string) map[string]any {
	skills, _ := list["skills"].([]any)
	for _, raw := range skills {
		skill, _ := raw.(map[string]any)
		if skill["uri"] == uri {
			return skill
		}
	}
	return nil
}

// skillOrigin reads the per-skill origin from _meta, where the SDK skill type
// leaves room; it is absent on own skills.
func skillOrigin(entry map[string]any) string {
	meta, _ := entry["_meta"].(map[string]any)
	origin, _ := meta["origin"].(string)
	return origin
}

func quarantineReason(list map[string]any, server string) string {
	meta, _ := list["_meta"].(map[string]any)
	skills, _ := meta["skills"].(map[string]any)
	skipped, _ := skills["skipped"].([]any)
	for _, raw := range skipped {
		skip, _ := raw.(map[string]any)
		if skip["server"] != server {
			continue
		}
		if reason, _ := skip["reason"].(string); reason != "" {
			return reason
		}
	}
	return ""
}

func approvedContains(out map[string]any, key string) bool {
	approved, _ := out["approved"].([]any)
	for _, raw := range approved {
		if raw == key {
			return true
		}
	}
	return false
}

// writeSkillDir creates <root>/<tag>/<name>/SKILL.md plus one extra file when
// extraName is set, and returns the skills root (the fixture's TESTSKILLS_DIR).
func writeSkillDir(t *testing.T, root, tag, name string, body string, extraName string, extra []byte) string {
	t.Helper()
	dir := filepath.Join(root, "skills-"+tag)
	skillDir := filepath.Join(dir, name)
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if extraName != "" {
		if err := os.WriteFile(filepath.Join(skillDir, extraName), extra, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// rawSkillCall runs one JSON-RPC request and returns the HTTP status plus the
// decoded message; SSE framing is unwrapped. Unlike mcpCall it does not fail
// the test on an HTTP error status: a refusal is the expected answer there.
func rawSkillCall(t *testing.T, l *lifecycle, url, token string, id int, method string, params map[string]any) (int, map[string]any, []byte) {
	t.Helper()
	payload, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	req, _ := http.NewRequest(http.MethodPost, url, bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := l.client.Do(req)
	if err != nil {
		t.Fatalf("MCP %s: %v", method, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, decodeMCP(t, raw), raw
}

// skillCall is rawSkillCall that insists on a JSON-RPC result.
func skillCall(t *testing.T, l *lifecycle, url, token string, id int, method string, params map[string]any) map[string]any {
	t.Helper()
	status, msg, raw := rawSkillCall(t, l, url, token, id, method, params)
	if err := msg["error"]; err != nil {
		t.Fatalf("MCP %s: %v (%s)", method, err, raw)
	}
	if status != http.StatusOK {
		t.Fatalf("MCP %s: http %d: %s", method, status, raw)
	}
	res, ok := msg["result"].(map[string]any)
	if !ok {
		t.Fatalf("MCP %s: нет result: %s", method, raw)
	}
	return res
}

// decodeMCP unwraps a JSON body or the data frame of an SSE answer.
func decodeMCP(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var msg map[string]any
	if json.Unmarshal(raw, &msg) == nil {
		return msg
	}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		data, ok := strings.CutPrefix(line, "data:")
		if !ok {
			continue
		}
		if json.Unmarshal([]byte(strings.TrimSpace(data)), &msg) == nil {
			return msg
		}
	}
	t.Fatalf("ответ MCP не JSON и не SSE-кадр: %q", raw)
	return nil
}

func skillURIs(t *testing.T, list map[string]any) map[string]bool {
	t.Helper()
	skills, ok := list["skills"].([]any)
	if !ok {
		t.Fatalf("skills/list без массива skills: %v", list)
	}
	uris := make(map[string]bool, len(skills))
	for _, raw := range skills {
		skill, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("скилл не объект: %v", raw)
		}
		uri, _ := skill["uri"].(string)
		uris[uri] = true
	}
	return uris
}

// uriDepth counts the path segments before /SKILL.md: mcprig/<name> is 2,
// mcprig/<server>/<name> is 3.
func uriDepth(uri string) int {
	rest, ok := strings.CutPrefix(uri, "skill://")
	if !ok {
		return 0
	}
	rest = strings.TrimSuffix(rest, "/SKILL.md")
	return strings.Count(rest, "/") + 1
}

func manifestOf(t *testing.T, list map[string]any, uri string) map[string]any {
	t.Helper()
	for _, raw := range list["skills"].([]any) {
		skill, _ := raw.(map[string]any)
		if skill["uri"] == uri {
			return skill
		}
	}
	t.Fatalf("в skills/list нет %q", uri)
	return nil
}

// checkSkillBytes reads one namespaced URI and compares the served bytes with
// the file on disk and with the namespaced manifest.
func checkSkillBytes(t *testing.T, l *lifecycle, url, token, uri, want string, manifest map[string]any, id int) {
	t.Helper()
	got := readSkillText(t, l, url, token, uri, id)
	if got != want {
		t.Fatalf("resources/read %q: %d байт, на диске %d; тело не совпало", uri, len(got), len(want))
	}
	sum := sha256.Sum256([]byte(want))
	wantDigest := "sha256:" + hex.EncodeToString(sum[:])
	var found bool
	resources, _ := manifest["resources"].([]any)
	for _, raw := range resources {
		res, _ := raw.(map[string]any)
		if res["uri"] != uri {
			continue
		}
		found = true
		if res["digest"] != wantDigest {
			t.Fatalf("digest %q в манифесте, ожидали %q", res["digest"], wantDigest)
		}
		if size, _ := res["size"].(float64); int(size) != len(want) {
			t.Fatalf("size %v в манифесте, ожидали %d", res["size"], len(want))
		}
	}
	if !found {
		t.Fatalf("в манифесте %q нет ресурса %q", uri, uri)
	}
}

// skillTextIn returns the text of the single content item of a resources/read
// answer decoded to a JSON-RPC message.
func skillTextIn(t *testing.T, uri string, msg map[string]any) string {
	t.Helper()
	res, ok := msg["result"].(map[string]any)
	if !ok {
		t.Fatalf("resources/read %q: нет result: %v", uri, msg)
	}
	return skillContentText(t, uri, res)
}

// skillContentText returns the text of the single content item of a
// resources/read result.
func skillContentText(t *testing.T, uri string, res map[string]any) string {
	t.Helper()
	contents, ok := res["contents"].([]any)
	if !ok || len(contents) != 1 {
		t.Fatalf("resources/read %q: contents = %v", uri, res["contents"])
	}
	item := contents[0].(map[string]any)
	if item["uri"] != uri {
		t.Fatalf("resources/read %q вернул uri %v", uri, item["uri"])
	}
	text, ok := item["text"].(string)
	if !ok {
		t.Fatalf("resources/read %q: SKILL.md не текст: %v", uri, item)
	}
	return text
}

// readSkillText returns the text of the single content item of resources/read.
func readSkillText(t *testing.T, l *lifecycle, url, token, uri string, id int) string {
	t.Helper()
	return skillContentText(t, uri, skillCall(t, l, url, token, id, "resources/read", map[string]any{"uri": uri}))
}

func skillURIList(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
