package manager

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/mcpserver"
	"github.com/akrhin/mcprig/internal/registry"
	"github.com/akrhin/mcprig/internal/safelog"
	"github.com/akrhin/mcprig/internal/toollock"
)

const (
	skillOriginEmbedded = "embedded"
	skillOriginSet      = "set"
	skillOriginCopy     = "copy"
	skillOriginLive     = "live"
	// skillOriginDir — скилл из skillsDir сервера: прокси читает его сам, как и
	// каталог набора, но путь принадлежит серверу и панель его не правит.
	skillOriginDir = "dir"

	// Раскладка копий — контракт процесса набора: <setDir>/skills-downstream/
	// <server>/<name>/ и marker <server>/<name>.mcprig.json рядом с каталогом.
	skillCopiesDir     = "skills-downstream"
	skillCopyMarkerExt = ".mcprig.json"
)

// approveReloadBudget — сколько approve ждёт подтверждения reload: reloadBudget
// (3 с) на ack процесса плюс 7 с запаса на захват замка набора (конкурентный
// start/stop/restart) и запись servers.json/reload.request с fsync под нагрузкой,
// чтобы внутренний reloadBudget не срезался внешним таймером. Это всё ещё в 3
// раза меньше клиентского таймаута CLI 30 с. Шов для тестов.
var approveReloadBudget = reloadBudget + 7*time.Second

// skillView — запись карантина скиллов набора. ApprovedHash — одобренный
// манифест (entry.Hash, всегда); Hash — что набор видел в последний раз: при
// changed это entry.Seen и он расходится с ApprovedHash, иначе хеши совпадают.
// Origin — «copy», когда одобренный манифест уже материализован на диске,
// иначе «live» (карантин не повышает доверия ни тому, ни другому). Pending —
// обновление ждёт одобрения.
type skillView struct {
	Server       string `json:"server"`
	Skill        string `json:"skill"`
	Hash         string `json:"hash"`
	ApprovedHash string `json:"approvedHash"`
	State        string `json:"state"`
	Origin       string `json:"origin"`
	Pending      bool   `json:"pending"`
	// Source — источник, который прокси читает у сервера: dir или extension.
	// Пусто — сервер не объявляет скиллов вовсе (запись могла остаться).
	Source string `json:"source,omitempty"`
}

// skillRow — строка доверенной части инвентаря: скилл набора с происхождением.
// Вшитые только читаются, каталог набора оператор редактирует.
type skillRow struct {
	mcpserver.SkillSummary
	Origin   string `json:"origin"`
	Editable bool   `json:"editable"`
	// Server — сервер строки каталога сервера (origin=dir). Active — источник
	// сервера реально читается: при обоих заданных решает SkillsPriority.
	Server string `json:"server,omitempty"`
	Active bool   `json:"active,omitempty"`
}

type skillCounts struct {
	Embedded   int `json:"embedded"`
	Dir        int `json:"dir"`
	Server     int `json:"server"`
	Downstream int `json:"downstream"`
	Pending    int `json:"pending"`
	Approved   int `json:"approved"`
}

// skillInventory сводит вшитые скиллы и каталог набора в один список с
// происхождением: каталог заменяет вшитый с тем же именем, как в процессе
// набора, а невалидная запись каталога ничего не заменяет. Счётчики считают
// строки, а не файлы: ошибка каталога скиллом не считается.
func skillInventory(embedded, dir []mcpserver.SkillSummary) ([]skillRow, skillCounts) {
	rows := make([]skillRow, 0, len(embedded)+len(dir))
	at := make(map[string]int, len(embedded))
	for _, s := range embedded {
		at[s.Name] = len(rows)
		rows = append(rows, skillRow{SkillSummary: s, Origin: skillOriginEmbedded})
	}
	counts := skillCounts{Embedded: len(embedded)}
	for _, s := range dir {
		if s.Error == "" {
			counts.Dir++
		}
		if i, ok := at[s.Name]; ok && s.Error == "" {
			rows[i] = skillRow{SkillSummary: s, Origin: skillOriginSet, Editable: true}
			counts.Embedded--
			continue
		}
		rows = append(rows, skillRow{SkillSummary: s, Origin: skillOriginSet, Editable: true})
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Name < rows[j].Name })
	return rows, counts
}

// skillCopyOnDisk — есть ли материализованная копия одобренного манифеста:
// каталог копии и marker с тем же hash и именем манифеста, как в loadCopy.
// Marker пишется последним, поэтому расхождение значит «копии этой версии нет».
func skillCopyOnDisk(setDir, server, skill, hash string) bool {
	if setDir == "" || hash == "" || !skillPathSegment(server) || !skillPathSegment(skill) {
		return false
	}
	dir := filepath.Join(setDir, skillCopiesDir, server, skill)
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return false
	}
	data, err := os.ReadFile(filepath.Join(setDir, skillCopiesDir, server, skill+skillCopyMarkerExt))
	if err != nil {
		return false
	}
	var marker struct {
		Hash     string `json:"hash"`
		Manifest struct {
			Frontmatter struct {
				Name string `json:"name"`
			} `json:"frontmatter"`
		} `json:"manifest"`
	}
	if err := json.Unmarshal(data, &marker); err != nil {
		return false
	}
	return marker.Hash == hash && marker.Manifest.Frontmatter.Name == skill
}

// skillPathSegment отбивает имена, которые вывели бы путь копии за каталог набора.
func skillPathSegment(s string) bool {
	return s != "" && s != "." && s != ".." && !strings.ContainsAny(s, `/\`)
}

// skillServerSource — источник, который процесс набора реально читает у
// сервера. Повторяет правило рантайма: при обоих заданных решает
// SkillsPriority, пустое значение — расширение; проигравший не читается вовсе.
func skillServerSource(srv *config.Server) string {
	if srv == nil {
		return ""
	}
	dir := srv.SkillsDir != ""
	ext := false
	for _, e := range srv.Expose {
		if e == config.ExposeSkills {
			ext = true
			break
		}
	}
	if dir && ext && srv.SkillsPriority != config.SkillsPriorityDir {
		dir = false
	}
	switch {
	case dir:
		return config.SkillsPriorityDir
	case ext:
		return config.SkillsPriorityExtension
	}
	return ""
}

func skillLockViews(setDir string, lock toollock.SkillFile, sourceOf func(server string) string) []skillView {
	out := make([]skillView, 0, len(lock.Skills))
	for key, entry := range lock.Skills {
		server, skill := toollock.Split(key)
		view := skillView{
			Server: server, Skill: skill,
			Hash: entry.Hash, ApprovedHash: entry.Hash, State: "ok",
			Origin: skillOriginLive, Source: sourceOf(server),
		}
		if entry.Seen != "" && entry.Seen != entry.Hash {
			view.Hash = entry.Seen
			view.State = "changed"
		}
		if skillCopyOnDisk(setDir, server, skill, entry.Hash) {
			view.Origin = skillOriginCopy
		}
		view.Pending = view.State == "changed"
		out = append(out, view)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Server != out[j].Server {
			return out[i].Server < out[j].Server
		}
		return out[i].Skill < out[j].Skill
	})
	return out
}

// scrubDataDir срезает абсолютный путь каталога данных в нативной и slash-форме.
func scrubDataDir(text, dataDir string) string {
	dataDir = strings.TrimRight(dataDir, `/\`)
	if dataDir == "" {
		return text
	}
	for _, prefix := range []string{dataDir + string(os.PathSeparator), strings.ReplaceAll(dataDir, `\`, "/") + "/"} {
		text = strings.ReplaceAll(text, prefix, "")
	}
	return text
}

// apiSetSkills — read-only список скиллов набора: что процесс набора прочитает
// с диска при старте и reload. Тумблер живёт в PUT /api/sets/{id} телом
// {"skills":{"enabled":false}}: панель меняет тот же блок, что лежит в реестре.
func (m *Manager) apiSetSkills(req *request) error {
	id := req.args[0]
	set := m.store.Set(id)
	if set == nil {
		return notFound("набор " + id + " не найден")
	}
	enabled := set.Skills == nil || set.Skills.Enabled == nil || *set.Skills.Enabled
	dir := "skills"
	if set.Skills != nil && set.Skills.Dir != "" {
		dir = set.Skills.Dir
	}
	// Каталог читается и при выключенном блоке: панели нужно показать, что
	// лежит на диске, иначе тумблер выглядит как потеря содержимого.
	setDir := filepath.Join(m.rt.dataDir, "sets", id)
	// Ручная правка registry.json не должна уводить чтение за набор: те же
	// канонические правила skills.dir, что у skillSetRoot и загрузчика набора.
	if msg := config.SetSkillsDirProblem(dir); msg != "" {
		return badRequest(fmt.Sprintf("skills.dir %q: %s", dir, msg))
	}
	skillsPath := filepath.Join(setDir, filepath.FromSlash(dir))
	if rel, err := filepath.Rel(setDir, skillsPath); err != nil || rel == ".." ||
		strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return badRequest(fmt.Sprintf("skills.dir %q выходит за каталог набора", dir))
	}
	var summaries []mcpserver.SkillSummary
	var errs []error
	if root, err := os.OpenRoot(setDir); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			errs = []error{fmt.Errorf("каталог скиллов %s: %w",
				filepath.Join("sets", id, filepath.FromSlash(dir)), err)}
		}
	} else {
		defer root.Close()
		_, statErr := root.Stat(filepath.FromSlash(dir))
		switch {
		case statErr == nil:
			// Тот же root, что проверил containment, читает каталог: повторное
			// открытие пути (было через LoadSkillsDir) давало TOCTOU при
			// подмене промежуточного каталога симлинком между Stat и чтением.
			summaries, errs = mcpserver.LoadSkillsRoot(root, dir)
		case !errors.Is(statErr, fs.ErrNotExist):
			errs = []error{fmt.Errorf("каталог скиллов %s: %w",
				filepath.Join("sets", id, filepath.FromSlash(dir)), statErr)}
		}
	}
	errList := make([]string, 0, len(errs))
	secrets := m.setSecrets(set)
	// Абсолютный путь каталога данных наружу не нужен: оператору хватает
	// пути внутри набора, как в хвосте лога сервера.
	scrub := func(text string) string {
		return config.ScrubSecrets(scrubDataDir(text, m.rt.dataDir), secrets)
	}
	for _, err := range errs {
		errList = append(errList, scrub(err.Error()))
	}
	rows, counts := skillInventory(mcpserver.EmbeddedSkills(), summaries)
	servers := setServers(set, m.store.Servers())
	sources := make(map[string]string, len(servers))
	for _, srv := range servers {
		if srv != nil {
			sources[srv.Name] = skillServerSource(srv)
		}
	}
	// Скиллы серверов из skillsDir: панель видит то же, что прочитает процесс
	// набора. ${VAR} раскрываются как в процессе (config.go expandSecretsWith),
	// иначе литерал пути давал бы ложное «каталог не найден». Относительный
	// путь резолвится от каталога набора, как в Load; ошибка одного каталога не
	// отменяет остальные строки. Выключенный сервер процесс набора не сканирует:
	// его каталог строк не даёт, но одобренные копии остаются в lock со своим
	// источником. Неразрешимая ссылка — та же ошибка, что у рантайма: сервер
	// unusable, его каталог не читается.
	for _, srv := range servers {
		if srv == nil || srv.SkillsDir == "" || !srv.Enabled {
			continue
		}
		exp := expandServer(srv, m.sec)
		if exp.ConfigError != "" {
			errList = append(errList, srv.Name+": "+scrub(exp.ConfigError))
			continue
		}
		// ${VAR} с пустым значением раскрывается в пустой путь — это «каталог
		// не задан», как в config.Load: ни warning, ни строк.
		if exp.SkillsDir == "" {
			continue
		}
		dirPath := exp.SkillsDir
		if !filepath.IsAbs(dirPath) {
			dirPath = filepath.Join(setDir, filepath.FromSlash(dirPath))
		}
		cp := *exp
		cp.SkillsDir, cp.SetDir = dirPath, setDir
		items, badDir := mcpserver.LoadServerSkillsDir(req.r.Context(), &cp)
		for _, err := range badDir {
			errList = append(errList, srv.Name+": "+scrub(err.Error()))
		}
		active := sources[srv.Name] == config.SkillsPriorityDir
		for _, item := range items {
			// Причина битого скилла уходит в текст панели: путь каталога данных
			// и раскрытые секреты маскируются, как у ошибок каталога.
			if item.Error != "" {
				item.Error = scrub(item.Error)
			}
			if item.Error == "" {
				counts.Server++
			}
			rows = append(rows, skillRow{
				SkillSummary: item, Origin: skillOriginDir,
				Server: srv.Name, Active: active,
			})
		}
	}
	// Один и тот же скилл может прийти из каталога набора и от сервера:
	// порядок строк не должен зависеть от порядка серверов в наборе.
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Name != rows[j].Name {
			return rows[i].Name < rows[j].Name
		}
		return rows[i].Server < rows[j].Server
	})
	lock := skillLockViews(setDir, toollock.ReadSkills(toollock.SkillsPath(m.rt.dataDir, id)),
		func(server string) string { return sources[server] })
	counts.Downstream = len(lock)
	for _, view := range lock {
		if view.Pending {
			counts.Pending++
		}
	}
	counts.Approved = len(lock) - counts.Pending
	writeJSON(req.w, http.StatusOK, struct {
		Enabled bool        `json:"enabled"`
		Dir     string      `json:"dir"`
		Skills  []skillRow  `json:"skills"`
		Counts  skillCounts `json:"counts"`
		Errors  []string    `json:"errors"`
		Lock    []skillView `json:"lock"`
	}{enabled, dir, rows, counts, errList, lock})
	return nil
}

// apiSetSkillsApprove одобряет текущий манифест: {server, skill} для одного
// скилла или {all: true} для всех изменившихся набора.
func (m *Manager) apiSetSkillsApprove(req *request) error {
	id := req.args[0]
	set := m.store.Set(id)
	if set == nil {
		return notFound("набор " + id + " не найден")
	}
	var in struct {
		Server string `json:"server"`
		Skill  string `json:"skill"`
		All    bool   `json:"all"`
	}
	if err := decodeJSON(req.r, &in); err != nil {
		return badRequest("тело запроса: " + err.Error())
	}
	if !in.All && (in.Server == "" || in.Skill == "") {
		return badRequest("нужны server и skill или all: true")
	}

	path := toollock.SkillsPath(m.rt.dataDir, id)
	now := time.Now().UTC().Format(time.RFC3339)
	approved := make([]string, 0, 8)
	// Автор записи — всегда панель: CLI одобряет тем же маршрутом, и поле by
	// в теле не принимается, иначе одобрение выдаёт себя за чужое.
	err := toollock.UpdateSkillsContext(req.r.Context(), path, func(lock *toollock.SkillFile) bool {
		dirty := false
		for key, entry := range lock.Skills {
			server, skill := toollock.Split(key)
			if !in.All && (server != in.Server || skill != in.Skill) {
				continue
			}
			approvedEntry, ok := toollock.ApproveSkill(entry, "panel", now)
			if !ok {
				continue
			}
			lock.Skills[key] = approvedEntry
			approved = append(approved, key)
			dirty = true
		}
		return dirty
	})
	if err != nil {
		return m.scrubServerError("запись skills.lock.json", err, m.setSecrets(set))
	}
	if !in.All && len(approved) == 0 {
		return conflict("нечего одобрять: " + in.Server + "/" + in.Skill + " не менялся или неизвестен")
	}
	sort.Strings(approved)
	// Одобренный манифест должен дойти до запущенного набора: он перечитает
	// каталог и разошлёт клиентам list_changed. Ответ панели ждёт подтверждения
	// перезагрузки: запись уже сделана, поэтому отказ набора — reloadError.
	reloadErr := ""
	if len(approved) > 0 {
		if _, errText := m.skillReloadResult(req.r.Context(), set); errText != "" {
			reloadErr = errText
		}
	}
	// Ответ — фактическое состояние файла после записи: процесс набора мог
	// успеть заметить новое изменение, и тогда «одобрено» было бы неправдой.
	if len(approved) > 0 {
		final := toollock.ReadSkills(path).Skills
		kept := approved[:0]
		for _, key := range approved {
			if cur, ok := final[key]; ok && cur.Seen == "" {
				kept = append(kept, key)
			}
		}
		approved = kept
	}
	resp := map[string]any{"approved": approved}
	if reloadErr != "" {
		resp["reloadError"] = reloadErr
	}
	writeJSON(req.w, http.StatusOK, resp)
	return nil
}

// ─── редактор операторских скиллов набора ────────────────────────────────────
//
// Панель пишет только <dataDir>/sets/<id>/<skills.dir>/<name>/ — namespace, из
// которого процесс набора читает свои скиллы. Вшитые (embed) и нижестоящие
// (skills-downstream) живут в других местах и маршрутов правки не имеют:
// создать одноимённый операторский скилл можно, и он по правилам загрузчика
// перекроет вшитый, но это новая запись, а не правка вшитой.

const (
	skillDocName      = "SKILL.md"
	skillMaxDescLen   = 1024
	skillMaxResources = 512
	skillMaxTotalSize = 16 << 20
	// skillMaxBody — тело запроса: base64 раздувает 16 МиБ примерно до 22 МиБ.
	skillMaxBody = 32 << 20
)

type skillFileIn struct {
	Path          string `json:"path"`
	ContentBase64 string `json:"contentBase64"`
}

type skillEditIn struct {
	Name        string        `json:"name"`
	Description string        `json:"description"`
	Body        string        `json:"body"`
	Resources   []skillFileIn `json:"resources"`
}

type skillFileView struct {
	Path          string `json:"path"`
	ContentBase64 string `json:"contentBase64"`
}

// skillDocView — скилл каталога набора для формы правки: тело отдельно от
// frontmatter, ресурсы — байты в base64.
type skillDocView struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Body        string          `json:"body"`
	Resources   []skillFileView `json:"resources"`
}

// decodeSkillJSON читает тело с запасом под base64 ресурсов: общий лимит
// панели (1 МБ) для скиллов мал.
func decodeSkillJSON(r *http.Request, v any) error {
	if r.Body == nil {
		return badRequest("тело запроса должно быть JSON")
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, skillMaxBody+1))
	if err != nil {
		return badRequest("не удалось прочитать тело запроса")
	}
	if len(body) == 0 {
		return badRequest("тело запроса должно быть JSON")
	}
	if len(body) > skillMaxBody {
		return badRequest("тело запроса больше 32 МБ")
	}
	if err := json.Unmarshal(body, v); err != nil {
		return badRequest("тело запроса должно быть JSON")
	}
	// Неизвестное поле — 400, а не молчаливый пропуск: опечатка files вместо
	// resources иначе создавала пустой скилл. Тело уже проверено выше, поэтому
	// строгий проход ловит только лишние поля.
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return badRequest("тело запроса: " + err.Error())
	}
	return nil
}

// skillResourcePath повторяет правила загрузчика: путь относительный, чистый
// и остаётся внутри каталога скилла. SKILL.md собирается из полей формы.
func skillResourcePath(p string) (string, error) {
	bad := func(why string) error { return fmt.Errorf("путь ресурса %q: %s", p, why) }
	switch {
	case p == "":
		return "", bad("пустой путь")
	case strings.ContainsAny(p, `\`):
		return "", bad("обратный слэш не допускается")
	case path.IsAbs(p) || filepath.IsAbs(p):
		return "", bad("нужен относительный путь")
	case path.Clean(p) != p:
		return "", bad("путь должен быть чистым")
	case p == "." || p == ".." || strings.HasPrefix(p, "../"):
		return "", bad("путь вне каталога скилла")
	case p == skillDocName:
		return "", bad("SKILL.md собирается из name, description и body")
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return "", bad("управляющие символы не допускаются")
		}
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", bad("путь вне каталога скилла")
		}
	}
	if err := mcpserver.ValidateSkillRelPath(p); err != nil {
		return "", bad("путь не годится для URI ресурса (? и #, битый %-escape)")
	}
	return p, nil
}

// buildSkillFiles проверяет поля по правилам загрузчика и собирает файлы
// скилла: SKILL.md из name/description/body плюс ресурсы. Счётчики включают
// SKILL.md: пустой список ресурсов — законный скилл из одного файла.
func buildSkillFiles(name, description, body string, resources []skillFileIn) (map[string][]byte, error) {
	if err := mcpserver.ValidateSkillName(name); err != nil {
		return nil, fmt.Errorf("имя %q: %w", name, err)
	}
	// «approve» занят маршрутом одобрения карантина: такой каталог был бы
	// создан, но недоступен для GET/PUT/DELETE по имени.
	if name == "approve" {
		return nil, fmt.Errorf("имя %q зарезервировано маршрутом одобрения", name)
	}
	if !utf8.ValidString(description) || !utf8.ValidString(body) {
		return nil, errors.New("описание и тело должны быть в UTF-8")
	}
	if n := utf8.RuneCountInString(description); n < 1 || n > skillMaxDescLen {
		return nil, fmt.Errorf("описание: длина %d вне 1..%d", n, skillMaxDescLen)
	}
	if len(resources)+1 > skillMaxResources {
		return nil, fmt.Errorf("ресурсов %d: допустимо не больше %d с SKILL.md",
			len(resources)+1, skillMaxResources)
	}
	doc := "---\nname: " + name + "\ndescription: " + strconv.Quote(description) + "\n---\n" + body
	files := map[string][]byte{skillDocName: []byte(doc)}
	total := int64(len(doc))
	// Лимит проверяется до цикла ресурсов: документ без ресурсов иначе
	// записывался, хотя загрузчик отверг бы такой скилл.
	if total > skillMaxTotalSize {
		return nil, fmt.Errorf("размер скилла %d байт превышает %d", total, skillMaxTotalSize)
	}
	for _, r := range resources {
		rel, err := skillResourcePath(r.Path)
		if err != nil {
			return nil, err
		}
		if _, dup := files[rel]; dup {
			return nil, fmt.Errorf("путь ресурса %q повторяется", rel)
		}
		data, err := base64.StdEncoding.DecodeString(r.ContentBase64)
		if err != nil {
			return nil, fmt.Errorf("ресурс %q: contentBase64: %w", rel, err)
		}
		total += int64(len(data))
		if total > skillMaxTotalSize {
			return nil, fmt.Errorf("размер скилла %d байт превышает %d", total, skillMaxTotalSize)
		}
		files[rel] = data
	}
	paths := make([]string, 0, len(files))
	for rel := range files {
		paths = append(paths, rel)
	}
	sort.Strings(paths)
	for _, rel := range paths {
		for i := strings.IndexByte(rel, '/'); i >= 0; {
			prefix := rel[:i]
			if _, ok := files[prefix]; ok {
				return nil, fmt.Errorf("путь ресурса %q конфликтует с файлом %q: файл и каталог с одним именем недопустимы", rel, prefix)
			}
			next := strings.IndexByte(rel[i+1:], '/')
			if next < 0 {
				break
			}
			i += 1 + next
		}
	}
	return files, nil
}

// ─── доступ к каталогу скиллов через os.Root ─────────────────────────────────
//
// Лексической проверки мало: симлинк <set>/<skills.dir> или подкаталога ресурса
// вывел бы запись, чтение и удаление за пределы набора. Root открывается на
// каталоге наборов, все пути относительны, и симлинк наружу Root отвергает —
// так же, как загрузчик набора (loadSkillsPath).

var errSkillTooLarge = errors.New("скилл вне лимитов загрузчика")

// skillSetRoot открывает Root на каталоге самого набора и отдаёт относительный
// путь каталога скиллов (skills.dir). Loader корневится так же: симлинк на
// соседний набор внутри <dataDir>/sets остаётся вне Root и отвергается.
func (m *Manager) skillSetRoot(set *registry.Set, create bool) (*os.Root, string, error) {
	id := set.ID
	dir := "skills"
	if set.Skills != nil && set.Skills.Dir != "" {
		dir = set.Skills.Dir
	}
	bad := func(why string) error { return badRequest(fmt.Sprintf("skills.dir %q: %s", dir, why)) }
	if msg := config.SetSkillsDirProblem(dir); msg != "" {
		return nil, "", bad(msg)
	}
	if !skillPathSegment(id) {
		return nil, "", badRequest("идентификатор набора не годится для пути")
	}
	secrets := m.setSecrets(set)
	setDir := filepath.Join(m.rt.dataDir, "sets", id)
	// create допустим только под замком набора после проверки реестра: иначе
	// мутация удалённого набора воскресила бы каталог с пустыми скиллами.
	if create {
		if err := os.MkdirAll(setDir, 0o700); err != nil {
			return nil, "", m.scrubServerError("каталог набора", err, secrets)
		}
	}
	root, err := os.OpenRoot(setDir)
	if err != nil {
		if !create && errors.Is(err, fs.ErrNotExist) {
			return nil, "", notFound("каталог набора " + id + " не найден")
		}
		return nil, "", m.scrubServerError("каталог набора", err, secrets)
	}
	// Отсутствие каталога скиллов — не «нет набора»: тексты различаются,
	// чтобы панель не говорила о пропавшем наборе, который есть в реестре.
	if !create {
		info, statErr := root.Stat(dir)
		switch {
		case errors.Is(statErr, fs.ErrNotExist):
			if err := root.Close(); err != nil {
				slog.Warn("skills: закрытие корня набора", "set", safelog.Value(id), "err", safelog.Value(err.Error()))
			}
			return nil, "", notFound("каталог скиллов " + dir + " не найден")
		case statErr != nil:
			if err := root.Close(); err != nil {
				slog.Warn("skills: закрытие корня набора", "set", safelog.Value(id), "err", safelog.Value(err.Error()))
			}
			return nil, "", m.skillFsError("каталог скиллов", statErr, secrets)
		case !info.IsDir():
			if err := root.Close(); err != nil {
				slog.Warn("skills: закрытие корня набора", "set", safelog.Value(id), "err", safelog.Value(err.Error()))
			}
			return nil, "", notFound("каталог скиллов " + dir + " не найден")
		}
	}
	return root, dir, nil
}

// skillFsError переводит отказ Root в ответ API: побег через симлинк Root
// отдаёт PathError «path escapes from parent» — это 409, а не 500.
func (m *Manager) skillFsError(what string, err error, secrets []string) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, fs.ErrNotExist):
		return notFound(what + ": не найдено")
	case errors.Is(err, fs.ErrPermission):
		return conflict(what + ": нет доступа")
	case strings.Contains(err.Error(), "path escapes from parent"):
		return conflict(what + ": путь выходит за каталог набора (симлинк)")
	default:
		return m.scrubServerError(what, err, secrets)
	}
}

// skillTarget склеивает относительный каталог скиллов и проверяет, что имя
// осталось одним сегментом: валидатор уже это гарантирует, Dir — страховка.
func skillTarget(skillsRel, name string) (string, error) {
	if err := mcpserver.ValidateSkillName(name); err != nil {
		return "", badRequest(fmt.Sprintf("имя скилла %q: %v", name, err))
	}
	target := path.Join(skillsRel, name)
	if path.Dir(target) != skillsRel || path.Base(target) != name {
		return "", badRequest("имя скилла выходит за каталог набора")
	}
	return target, nil
}

var skillTmpSeq atomic.Uint64

// rootWriteFile — атомарная замена файла внутри Root: временный файл рядом,
// write+fsync, rename, fsync каталога. Rename заменяет сам симлинк, а не его
// цель, поэтому внешняя ссылка не перезаписывается.
func rootWriteFile(root *os.Root, name string, data []byte) error {
	dir, base := path.Split(name)
	for attempt := 0; attempt < 8; attempt++ {
		tmp := path.Join(dir, fmt.Sprintf(".%s.tmp-%d-%d", base, os.Getpid(), skillTmpSeq.Add(1)))
		f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return err
		}
		_, werr := f.Write(data)
		serr := f.Sync()
		cerr := f.Close()
		if werr == nil {
			werr = serr
		}
		if werr == nil {
			werr = cerr
		}
		if werr != nil {
			_ = root.Remove(tmp)
			return werr
		}
		if err := root.Rename(tmp, name); err != nil {
			_ = root.Remove(tmp)
			return err
		}
		if d, err := root.Open(dir); err == nil {
			_ = d.Sync() // ENOTSUP на части ФС — не ошибка записи
			_ = d.Close()
		}
		return nil
	}
	return fmt.Errorf("не удалось создать временный файл для %s", name)
}

// writeSkillFiles пишет файлы через Root, SKILL.md последним: оборванная
// запись оставит прежний манифест, а не полупустой новый.
//
// shortcut: несколько файлов не переключаются одной операцией; полноценная
// замена потребовала бы временного каталога и двух rename.
func writeSkillFiles(root *os.Root, target string, files map[string][]byte) error {
	names := make([]string, 0, len(files))
	for rel := range files {
		if rel != skillDocName {
			names = append(names, rel)
		}
	}
	sort.Strings(names)
	names = append(names, skillDocName)
	for _, rel := range names {
		full := path.Join(target, rel)
		if full != target+"/"+rel {
			return fmt.Errorf("путь ресурса %q выходит за каталог скилла", rel)
		}
		if err := root.MkdirAll(path.Dir(full), 0o700); err != nil {
			return fmt.Errorf("каталог %s: %w", path.Dir(rel), err)
		}
		if err := rootWriteFile(root, full, files[rel]); err != nil {
			return fmt.Errorf("запись %s: %w", rel, err)
		}
	}
	return nil
}

// skillWriteConflicts проверяет до записи, что новые файлы не пересекаются с
// существующими файлами и каталогами скилла как файл↔каталог: замена ресурса
// «a» на «a/b» и обратно иначе падает на середине с ошибкой ОС, а повторное
// сохранение её не исправляет. Конфликт возвращается понятной ошибкой до
// каких-либо изменений на диске.
func skillWriteConflicts(root *os.Root, target string, files map[string][]byte) error {
	paths := make([]string, 0, len(files))
	for rel := range files {
		paths = append(paths, rel)
	}
	sort.Strings(paths)
	for _, rel := range paths {
		for i := strings.IndexByte(rel, '/'); i >= 0; {
			prefix := rel[:i]
			// Ошибки stat (симлинк наружу и т.п.) не наш случай: их разбирает
			// writeSkillFiles своим текстом про симлинк.
			if info, err := root.Stat(path.Join(target, prefix)); err == nil && !info.IsDir() {
				return fmt.Errorf("ресурс %q: путь пересекается с существующим файлом %q — удалите или переименуйте его отдельным сохранением", rel, prefix)
			}
			next := strings.IndexByte(rel[i+1:], '/')
			if next < 0 {
				break
			}
			i += 1 + next
		}
		if info, err := root.Stat(path.Join(target, rel)); err == nil && info.IsDir() {
			return fmt.Errorf("ресурс %q: путь занят существующим каталогом — удалите вложенные ресурсы отдельным сохранением", rel)
		}
	}
	return nil
}

// pruneSkillFiles удаляет внутри Root файлы прошлого набора, которых нет в
// новом, и пустые каталоги: правка заменяет набор ресурсов целиком.
func pruneSkillFiles(root *os.Root, target string, files map[string][]byte) error {
	var dirs []string
	fsys := root.FS()
	err := fs.WalkDir(fsys, target, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == target {
			return nil
		}
		if d.IsDir() {
			dirs = append(dirs, p)
			return nil
		}
		rel := strings.TrimPrefix(p, target+"/")
		if _, keep := files[rel]; keep {
			return nil
		}
		if err := root.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("удаление %s: %w", rel, err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	for i := len(dirs) - 1; i >= 0; i-- {
		_ = root.Remove(dirs[i]) // непустой каталог Root.Remove не тронет
	}
	return nil
}

// parseSkillDoc отделяет frontmatter от тела в формате buildSkillFiles.
func parseSkillDoc(data []byte) (description, body string, err error) {
	s := string(data)
	const open = "---\n"
	if !strings.HasPrefix(s, open) {
		return "", "", fmt.Errorf("%s должен начинаться с frontmatter", skillDocName)
	}
	rest := s[len(open):]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return "", "", fmt.Errorf("%s: frontmatter не закрыт", skillDocName)
	}
	for _, line := range strings.Split(rest[:end], "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok || strings.TrimSpace(key) != "description" {
			continue
		}
		value = strings.TrimSpace(value)
		if strings.HasPrefix(value, `"`) {
			unquoted, uerr := strconv.Unquote(value)
			if uerr != nil {
				return "", "", fmt.Errorf("%s description: %w", skillDocName, uerr)
			}
			description = unquoted
			continue
		}
		description = value
	}
	body = strings.TrimPrefix(rest[end+len("\n---"):], "\n")
	return description, body, nil
}

// readSkillFiles читает скилл внутри Root и применяет лимиты загрузчика до
// чтения байтов: 512 файлов и 16 МиБ. Симлинки загрузчик ресурсами не считает,
// поэтому и здесь они пропускаются (и наружу не читаются).
func readSkillFiles(root *os.Root, target string) (skillDocView, error) {
	fsys := root.FS()
	view := skillDocView{Name: path.Base(target), Resources: []skillFileView{}}
	var doc []byte
	files := 0
	var total int64
	err := fs.WalkDir(fsys, target, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == target || d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		files++
		if files > skillMaxResources {
			return fmt.Errorf("%w: файлов больше %d", errSkillTooLarge, skillMaxResources)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		total += info.Size()
		if total > skillMaxTotalSize {
			return fmt.Errorf("%w: суммарный размер больше %d байт", errSkillTooLarge, skillMaxTotalSize)
		}
		data, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(p, target+"/")
		if rel == skillDocName {
			doc = data
			return nil
		}
		view.Resources = append(view.Resources, skillFileView{
			Path: rel, ContentBase64: base64.StdEncoding.EncodeToString(data),
		})
		return nil
	})
	if err != nil {
		return skillDocView{}, err
	}
	if doc == nil {
		return skillDocView{}, fmt.Errorf("%s не найден", skillDocName)
	}
	view.Description, view.Body, err = parseSkillDoc(doc)
	if err != nil {
		return skillDocView{}, err
	}
	sort.Slice(view.Resources, func(i, j int) bool { return view.Resources[i].Path < view.Resources[j].Path })
	return view, nil
}

// approveReloadHint — операторская подсказка в reloadError: одобрение уже
// записано в skills.lock.json, применить его может только перезагрузка набора.
func approveReloadHint(id string) string {
	return "одобрение записано в skills.lock.json; чтобы применить его, перезагрузите набор в панели или POST /api/sets/" + id + "/reload"
}

// skipApproveReloadError — Reload не нашёл работающего набора (набор
// остановился между проверкой и замком или менеджер закрыт): применять правку
// некуда, поэтому approve отвечает без reloadError. Отказ живого процесса
// приходит отдельно как view.ReloadError и сюда не попадает. Ошибки
// reloadSetView уже обёрнуты в *httpError с очищенным текстом, поэтому sentinel
// узнаётся и по точной фразе notRunningError/errManagerClosed.
func skipApproveReloadError(err error) bool {
	if errors.Is(err, errSetNotRunning) || errors.Is(err, errManagerClosed) {
		return true
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var he *httpError
	if errors.As(err, &he) {
		return strings.Contains(he.msg, "не запущен — нажмите «Запустить»") ||
			strings.Contains(he.msg, errManagerClosed.Error())
	}
	return false
}

// skillReloadRes — результат одной попытки reloadSetView для skillReloadResult.
type skillReloadRes struct {
	view setView
	err  error
}

// skillReloadSelect ждёт результат reload из done или срабатывания bctx. В
// ветке bctx.Done() забирает готовый результат из буфера: select между done и
// bctx.Done() случайно выбирает любой, и уже пришедший (даже успешный)
// результат нельзя выбрасывать.
func skillReloadSelect(bctx context.Context, done <-chan skillReloadRes) (skillReloadRes, bool) {
	var res skillReloadRes
	select {
	case res = <-done:
		return res, true
	case <-bctx.Done():
		select {
		case res = <-done:
			return res, true
		default:
			return res, false
		}
	}
}

// skillReloadOutcome превращает результат reload и ошибку бюджета в ответ
// approve. Чистая функция: каждый исход проверяется тестами без сети и часов.
func skillReloadOutcome(res skillReloadRes, got bool, bctxErr error, setID string) (bool, string) {
	fail := func(reason string) (bool, string) {
		return false, reason + "; " + approveReloadHint(setID)
	}
	if !got {
		if errors.Is(bctxErr, context.DeadlineExceeded) {
			return fail("набор " + setID + " не подтвердил перезагрузку за " + approveReloadBudget.String() + " (идёт параллельный запуск, остановка набора или запись конфигурации)")
		}
		return fail("перезагрузка набора " + setID + " не подтверждена (запрос отменён)")
	}
	switch {
	case res.err != nil:
		if bctxErr != nil || errors.Is(res.err, context.DeadlineExceeded) || errors.Is(res.err, context.Canceled) {
			if errors.Is(bctxErr, context.Canceled) && !errors.Is(bctxErr, context.DeadlineExceeded) {
				return fail("перезагрузка набора " + setID + " не подтверждена (запрос отменён)")
			}
			return fail("набор " + setID + " не подтвердил перезагрузку за " + approveReloadBudget.String() + " (бюджет ожидания исчерпан во время перезагрузки)")
		}
		if skipApproveReloadError(res.err) {
			return false, ""
		}
		return fail(res.err.Error())
	case res.view.ReloadError != "":
		return fail(res.view.ReloadError)
	default:
		return true, ""
	}
}

// skillReloadWriteSignal — одноразовый сигнал, что Reload уже начал запись
// servers.json: после него bctx может истечь, но исход коммита терять нельзя.
type skillReloadWriteSignal struct {
	once sync.Once
	ch   chan struct{}
}

func (s *skillReloadWriteSignal) mark() {
	s.once.Do(func() { close(s.ch) })
}

func (s *skillReloadWriteSignal) started() bool {
	select {
	case <-s.ch:
		return true
	default:
		return false
	}
}

// skillReloadSelectHook — шов теста: вызывается после выбора результата
// skillReloadSelect и до ожидания committed-исхода, чтобы детерминированно
// проверить ветку writeStarted без гонки планировщика.
var skillReloadSelectHook func()

// skillReloadResult перезагружает каталог запущенного набора по SIGHUP и
// отдаёт причину отказа для ответа панели. Остановленный набор подхватит файлы
// при следующем старте — писать ему некуда, reloadError пуст. Ожидание
// ограничено approveReloadBudget: замок набора может быть занят параллельным
// стартом/остановкой, и approve не должен висеть без дедлайна.
func (m *Manager) skillReloadResult(ctx context.Context, set *registry.Set) (bool, string) {
	if !m.rt.status(set).Running {
		return false, ""
	}
	bctx, cancel := context.WithTimeout(ctx, approveReloadBudget)
	defer cancel()
	writeStarted := &skillReloadWriteSignal{ch: make(chan struct{})}
	bctx = context.WithValue(bctx, reloadWriteKey{}, writeStarted.mark)
	// Буфер ровно на один результат: завершившаяся после таймаута горутина не
	// блокируется на отправке.
	done := make(chan skillReloadRes, 1)
	go func() {
		view, err := m.reloadSetView(bctx, set)
		done <- skillReloadRes{view: view, err: err}
	}()
	res, got := skillReloadSelect(bctx, done)
	if hook := skillReloadSelectHook; hook != nil {
		hook()
	}
	if !got && writeStarted.started() {
		// Запись уже началась: Reload после коммита завершается своим
		// ограниченным контекстом, поэтому дожидаемся его исхода, а не
		// подменяем committed-результат формулировкой отмены до коммита.
		res = <-done
		got = true
	}
	return skillReloadOutcome(res, got, bctx.Err(), set.ID)
}

// skillReload перечитывает каталог запущенного набора по SIGHUP.
func (m *Manager) skillReload(req *request, set *registry.Set, resp map[string]any) {
	reloaded, errText := m.skillReloadResult(req.r.Context(), set)
	switch {
	case errText != "":
		resp["reloadError"] = errText
	case reloaded:
		resp["reloaded"] = true
	}
}

// skillMutationHook — шов теста: вызывается перед захватом замка набора,
// чтобы тест детерминированно удалил набор между проверкой запроса и мутацией.
var skillMutationHook func(id string)

// skillMutation сериализует правки каталога скиллов тем же замком набора, что
// старт и reload. reloadSetView под него не кладётся: он берёт замок сам.
func (m *Manager) skillMutation(id string, fn func(*registry.Set) error) (*registry.Set, error) {
	if hook := skillMutationHook; hook != nil {
		hook(id)
	}
	l := m.rt.setLock(id)
	l.Lock()
	defer l.Unlock()
	// Набор перечитывается под тем же замком, что и DELETE: правка, начатая до
	// удаления, обязана получить 404, а не создать каталог заново.
	set := m.store.Set(id)
	if set == nil {
		return nil, notFound("набор " + id + " не найден")
	}
	if err := fn(set); err != nil {
		return nil, err
	}
	return set, nil
}

func (m *Manager) skillWritten(req *request, set *registry.Set, name string, code int) error {
	resp := map[string]any{"skill": name, "saved": true, "reloaded": false}
	m.skillReload(req, set, resp)
	writeJSON(req.w, code, resp)
	return nil
}

// apiSkillGet отдаёт поля операторского скилла для формы правки: тело и
// ресурсы нужны целиком, иначе сохранение стёрло бы их.
func (m *Manager) apiSkillGet(req *request) error {
	id, name := req.args[0], req.args[1]
	set := m.store.Set(id)
	if set == nil {
		return notFound("набор " + id + " не найден")
	}
	secrets := m.setSecrets(set)
	root, skillsRel, err := m.skillSetRoot(set, false)
	if err != nil {
		return err
	}
	defer root.Close()
	target, err := skillTarget(skillsRel, name)
	if err != nil {
		return err
	}
	info, err := root.Stat(target)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return notFound("скилл " + name + " не найден в каталоге набора")
	case err != nil:
		return m.skillFsError("скилл "+name, err, secrets)
	case !info.IsDir():
		return notFound("скилл " + name + " не найден в каталоге набора")
	}
	view, err := readSkillFiles(root, target)
	if errors.Is(err, errSkillTooLarge) {
		return conflict("скилл " + name + " вне лимитов загрузчика: " + err.Error())
	}
	if err != nil {
		return m.scrubServerError("чтение скилла "+name, err, secrets)
	}
	writeJSON(req.w, http.StatusOK, view)
	return nil
}

// apiSkillCreate создаёт операторский скилл из name/description/body/resources.
func (m *Manager) apiSkillCreate(req *request) error {
	id := req.args[0]
	set := m.store.Set(id)
	if set == nil {
		return notFound("набор " + id + " не найден")
	}
	var in skillEditIn
	if err := decodeSkillJSON(req.r, &in); err != nil {
		return err
	}
	files, err := buildSkillFiles(in.Name, in.Description, in.Body, in.Resources)
	if err != nil {
		return badRequest(err.Error())
	}
	set, err = m.skillMutation(id, func(set *registry.Set) error {
		secrets := m.setSecrets(set)
		root, skillsRel, err := m.skillSetRoot(set, true)
		if err != nil {
			return err
		}
		defer root.Close()
		target, err := skillTarget(skillsRel, in.Name)
		if err != nil {
			return err
		}
		if _, err := root.Stat(target); err == nil {
			return conflict("скилл " + in.Name + " уже есть в каталоге набора")
		} else if !errors.Is(err, fs.ErrNotExist) {
			return m.skillFsError("скилл "+in.Name, err, secrets)
		}
		if err := root.MkdirAll(skillsRel, 0o700); err != nil {
			return m.skillFsError("каталог скиллов", err, secrets)
		}
		// Mkdir, а не MkdirAll: два одновременных создания не должны слиться в один.
		if err := root.Mkdir(target, 0o700); err != nil {
			if errors.Is(err, fs.ErrExist) {
				return conflict("скилл " + in.Name + " уже есть в каталоге набора")
			}
			return m.skillFsError("каталог скилла "+in.Name, err, secrets)
		}
		if err := writeSkillFiles(root, target, files); err != nil {
			_ = root.RemoveAll(target) // полусозданный скилл не должен попасть в набор
			return m.skillFsError("запись скилла "+in.Name, err, secrets)
		}
		return nil
	})
	if err != nil {
		return err
	}
	return m.skillWritten(req, set, in.Name, http.StatusCreated)
}

// apiSkillUpdate правит операторский скилл: name неизменен, ресурсы заменяют
// прежний набор, лишние файлы удаляются.
func (m *Manager) apiSkillUpdate(req *request) error {
	id, name := req.args[0], req.args[1]
	set := m.store.Set(id)
	if set == nil {
		return notFound("набор " + id + " не найден")
	}
	var in skillEditIn
	if err := decodeSkillJSON(req.r, &in); err != nil {
		return err
	}
	files, err := buildSkillFiles(name, in.Description, in.Body, in.Resources)
	if err != nil {
		return badRequest(err.Error())
	}
	set, err = m.skillMutation(id, func(set *registry.Set) error {
		secrets := m.setSecrets(set)
		root, skillsRel, err := m.skillSetRoot(set, false)
		if err != nil {
			return err
		}
		defer root.Close()
		target, err := skillTarget(skillsRel, name)
		if err != nil {
			return err
		}
		info, err := root.Stat(target)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return notFound("скилл " + name + " не найден в каталоге набора")
		case err != nil:
			return m.skillFsError("скилл "+name, err, secrets)
		case !info.IsDir():
			return notFound("скилл " + name + " не найден в каталоге набора")
		}
		if err := skillWriteConflicts(root, target, files); err != nil {
			return conflict(m.scrubClientError(err, secrets))
		}
		if err := writeSkillFiles(root, target, files); err != nil {
			return m.skillFsError("запись скилла "+name, err, secrets)
		}
		if err := pruneSkillFiles(root, target, files); err != nil {
			return m.skillFsError("очистка скилла "+name, err, secrets)
		}
		return nil
	})
	if err != nil {
		return err
	}
	return m.skillWritten(req, set, name, http.StatusOK)
}

// apiSkillDelete удаляет каталог операторского скилла целиком.
func (m *Manager) apiSkillDelete(req *request) error {
	id, name := req.args[0], req.args[1]
	set := m.store.Set(id)
	if set == nil {
		return notFound("набор " + id + " не найден")
	}
	fresh, err := m.skillMutation(id, func(set *registry.Set) error {
		secrets := m.setSecrets(set)
		root, skillsRel, err := m.skillSetRoot(set, false)
		if err != nil {
			return err
		}
		defer root.Close()
		target, err := skillTarget(skillsRel, name)
		if err != nil {
			return err
		}
		info, err := root.Stat(target)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return notFound("скилл " + name + " не найден в каталоге набора")
		case err != nil:
			return m.skillFsError("скилл "+name, err, secrets)
		case !info.IsDir():
			return notFound("скилл " + name + " не найден в каталоге набора")
		}
		// Удаление начинается с rename: он требует права записи в каталоге
		// скиллов и потому отказывает до потери файлов. RemoveAll по месту
		// сначала снёс бы SKILL.md, а потом упал на нечитаемом родителе —
		// данные исчезли бы с ответом об ошибке.
		trash := path.Join(skillsRel, fmt.Sprintf(".deleted-%d-%d", os.Getpid(), skillTmpSeq.Add(1)))
		if err := root.Rename(target, trash); err != nil {
			return m.skillFsError("удаление скилла "+name, err, secrets)
		}
		if err := root.RemoveAll(trash); err != nil {
			// Скилла в каталоге уже нет: удаление состоялось, а недочищенные
			// файлы остаются в логе, а не превращают успех в 500.
			m.log.Warn("удаление скилла: каталог убран из выдачи, файлы не дочищены",
				"set", safelog.Value(id), "skill", safelog.Value(name), "err", safelog.Value(err.Error()))
		}
		return nil
	})
	if err != nil {
		return err
	}
	resp := map[string]any{"skill": name, "saved": true, "deleted": true, "reloaded": false}
	m.skillReload(req, fresh, resp)
	writeJSON(req.w, http.StatusOK, resp)
	return nil
}
