// Package toollock keeps the per-set record of approved tool descriptors.
//
// Карантин живёт файлом, а не памятью: одобрение переживает перезапуск
// набора, а пишут его два процесса — прокси набора (замечает изменение) и
// панель (одобряет). Формат знает только этот пакет.
package toollock

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/atomicfile"
	"github.com/akrhin/mcprig/internal/platform"
	"github.com/akrhin/mcprig/internal/safelog"
	"github.com/akrhin/mcprig/internal/safepath"
)

// Entry — одна запись об инструменте. Hash — одобренный дескриптор; Seen —
// хэш текущего, когда он разошёлся с одобренным. Seen заполняет процесс
// набора: только он видит дескрипторы, и панель одобряет ровно то, что он
// видел, — хэш не считается в двух местах.
//
// HashVersion — канон, которым посчитан Hash: 0/1 — старый (у скиллов name,
// description и ресурсы), 2 — весь frontmatter. Версия живёт на записи, а не
// только на файле: запись, не виденная после апгрейда, остаётся v1, и её Hash
// проверяется старым каноном, а не выдаётся за подмену. У инструментов канон
// не менялся, поле у них остаётся нулём.
type Entry struct {
	Hash       string `json:"hash"`
	Seen       string `json:"seen,omitempty"`
	ApprovedAt string `json:"approvedAt"`
	ApprovedBy string `json:"approvedBy"`
	// Stale — инструмент в последнем перечислении каталога не появился.
	// Запись остаётся (одобрение и ожидание целы) и оживает, когда инструмент
	// вернётся; панель показывает только живые пары.
	Stale       bool `json:"stale,omitempty"`
	HashVersion int  `json:"hashVersion,omitempty"`
}

// File — содержимое tools.lock.json; ключ записи — "сервер/инструмент".
type File struct {
	Tools map[string]Entry `json:"tools"`
}

// SkillLockVersion — версия формата skills.lock.json: хэш скилла считается по
// полному frontmatter. На файле это версия формата, которую пишет текущий код;
// на записи — канон, которым посчитан её Hash.
const SkillLockVersion = 2

// SkillFile — содержимое skills.lock.json; ключ записи — "сервер/скилл".
// Version пишется текущим кодом при любой записи и читается только для
// сведения: записи старого файла без поля мигрируются по одной при появлении
// скилла, массового pending это не поднимает.
type SkillFile struct {
	Version int              `json:"version,omitempty"`
	Skills  map[string]Entry `json:"skills"`
}

// Path — <dataDir>/sets/<id>/tools.lock.json, рядом с servers.json набора.
func Path(dataDir, setID string) string {
	dir, err := safepath.Join(dataDir, "sets", setID)
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "tools.lock.json")
}

// SkillsPath — <dataDir>/sets/<id>/skills.lock.json, рядом с tools.lock.json:
// одобрения скиллов и инструментов живут в одном каталоге набора.
func SkillsPath(dataDir, setID string) string {
	dir, err := safepath.Join(dataDir, "sets", setID)
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "skills.lock.json")
}

// Key собирает ключ записи. Имена серверов и инструментов не содержат "/",
// поэтому Split возвращает их обратно без словаря.
func Key(server, tool string) string { return server + "/" + tool }

// Split разбирает ключ записи.
func Split(key string) (server, tool string) {
	if i := strings.IndexByte(key, '/'); i >= 0 {
		return key[:i], key[i+1:]
	}
	return key, ""
}

// Read читает записи. Отсутствующий или битый файл — пустой список: первое
// доверие пишется при первом появлении инструмента, и сломанный файл не
// должен запирать набор целиком. Битый файл не молчит: потерянные одобрения
// иначе выглядят как «карантин сам снялся».
//
// shortcut: битый файл теряет прежние одобрения (инструменты одобрятся
// заново как новые); перейти на резервную копию, если это начнёт мешать.
func Read(path string) File {
	f, err := ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		slog.Warn("tools.lock.json не прочитан — одобрения неизвестны", "path", safelog.Value(path), "err", safelog.Value(err.Error()))
	}
	return f
}

// ReadFile — Read с ошибкой: карантин обязан отличить «записей нет»
// (fs.ErrNotExist — обычный старт набора) от «записи не прочитаны»: во втором
// случае решение брать неоткуда, и вызов fail-closed отклоняется.
func ReadFile(path string) (File, error) {
	return readDoc(path, "tools.lock.json",
		func() File { return File{Tools: map[string]Entry{}} },
		func(f *File) {
			if f.Tools == nil {
				f.Tools = map[string]Entry{}
			}
		})
}

// ReadSkills — Read для skills.lock.json: та же сделка — битый файл не молчит,
// отсутствующий значит «записей нет».
func ReadSkills(path string) SkillFile {
	f, err := ReadSkillsFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		slog.Warn("skills.lock.json не прочитан — одобрения неизвестны", "path", safelog.Value(path), "err", safelog.Value(err.Error()))
	}
	return f
}

// ReadSkillsFile — ReadSkills с ошибкой: карантин отличает «записей нет» от
// «записи не прочитаны», как и у инструментов.
func ReadSkillsFile(path string) (SkillFile, error) {
	return readDoc(path, "skills.lock.json",
		func() SkillFile { return SkillFile{Skills: map[string]Entry{}} },
		func(f *SkillFile) {
			if f.Skills == nil {
				f.Skills = map[string]Entry{}
			}
		})
}

// readDoc — общее чтение файла карантина: пустой документ на отсутствующий
// файл, ошибка с именем файла на битый, fix ставит не-nil карты после разбора.
func readDoc[T any](path, name string, empty func() T, fix func(*T)) (T, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return empty(), err
	}
	var f T
	if err := json.Unmarshal(raw, &f); err != nil {
		return empty(), fmt.Errorf("%s не разобран: %w", name, err)
	}
	fix(&f)
	return f, nil
}

// Update — единственный писатель файла: читает под межпроцессной блокировкой,
// отдаёт правку и пишет, если fn сказал, что изменил. Панель и процесс набора
// пишут один файл из разных процессов, и без блокировки поздняя запись
// затирала чужое одобрение.
//
// Битый файл — ошибка, а не пустой список: иначе все дескрипторы одобрились бы
// заново как новые, и карантин снялся бы сам. Отсутствующий файл — обычный
// старт набора, правка применяется.
func Update(path string, fn func(f *File) bool) error {
	// Без контекста вызывающего ожидание всё равно ограничено: чужой процесс
	// не должен вешать запись одобрений навсегда.
	return UpdateContext(context.Background(), path, fn)
}

// UpdateContext — Update с контекстом ожидания межпроцессной блокировки: при
// отмене или дедлайне ожидание прекращается, дескриптор закрывается, а ошибка
// возвращается вызывающему — продолжать без обязательной записи нельзя.
// Локальный потолок defaultLockWait действует и здесь: контекст без дедлайна
// (или с большим дедлайном) не делает ожидание бесконечным.
func UpdateContext(ctx context.Context, path string, fn func(f *File) bool) error {
	if path == "" {
		return errors.New("пустой путь файла карантина")
	}
	waitCtx, cancel := context.WithTimeout(ctx, defaultLockWait)
	defer cancel()
	return updateDoc(waitCtx, path, ReadFile, Write, fn)
}

// UpdateSkills — Update для skills.lock.json: одобрения скиллов пишут те же
// два процесса, что и одобрения инструментов, и той же блокировкой.
func UpdateSkills(path string, fn func(f *SkillFile) bool) error {
	return UpdateSkillsContext(context.Background(), path, fn)
}

// UpdateSkillsContext — UpdateContext для skills.lock.json.
func UpdateSkillsContext(ctx context.Context, path string, fn func(f *SkillFile) bool) error {
	if path == "" {
		return errors.New("пустой путь файла карантина")
	}
	waitCtx, cancel := context.WithTimeout(ctx, defaultLockWait)
	defer cancel()
	return updateDoc(waitCtx, path, ReadSkillsFile, WriteSkills, fn)
}

// updateDoc — единственный писатель файла карантина: читает под межпроцессной
// блокировкой, отдаёт правку и пишет, если fn сказал, что изменил.
//
// Битый файл — ошибка, а не пустой список: иначе всё одобрилось бы заново как
// новое, и карантин снялся бы сам. Отсутствующий файл — обычный старт набора,
// правка применяется.
func updateDoc[T any](ctx context.Context, path string, read func(string) (T, error), write func(string, T) error, fn func(*T) bool) error {
	unlock, err := lock(ctx, path+".lock")
	if err != nil {
		return err
	}
	defer unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	f, err := read(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if !fn(&f) {
		return nil
	}
	return write(path, f)
}

// lock берёт эксклюзивную блокировку на отдельном файле: сам tools.lock.json
// подменяется rename-ом, и блокировать его inode бессмысленно.
// defaultLockWait — локальный потолок ожидания межпроцессного замка для
// Update/UpdateSkills и их *Context-вариантов; держатели замка пишут мелкий
// JSON за миллисекунды. Переменная, а не const: тест проверяет потолок без
// десятисекундной задержки.
var defaultLockWait = 10 * time.Second

func lock(ctx context.Context, path string) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("замок %s: %w", path, err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	fh, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		err := platform.LockFile(fh)
		if err == nil {
			break
		}
		if !errors.Is(err, platform.ErrLocked) {
			_ = fh.Close() // первична ошибка блокировки
			return nil, err
		}
		// Блокировка неблокирующая: ждём владельца, как ждал бы flock, но
		// отмена или дедлайн вызывающего обрывают ожидание.
		timer := time.NewTimer(5 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			_ = fh.Close()
			return nil, fmt.Errorf("замок %s: %w", path, ctx.Err())
		case <-timer.C:
		}
	}
	if err := ctx.Err(); err != nil {
		_ = platform.UnlockFile(fh)
		_ = fh.Close()
		return nil, fmt.Errorf("замок %s: %w", path, err)
	}
	return func() {
		_ = platform.UnlockFile(fh) // снимется и закрытием файла
		_ = fh.Close()
	}, nil
}

// Write заменяет файл целиком: читатель не видит половину записи.
func Write(path string, f File) error {
	if f.Tools == nil {
		f.Tools = map[string]Entry{}
	}
	return writeDoc(path, f)
}

// WriteSkills — Write для skills.lock.json: та же атомарная замена. Версия
// формата проставляется здесь: любой пишущий это файл код уже умеет v2, а
// миграция отдельных записей идёт в карантине по их HashVersion.
func WriteSkills(path string, f SkillFile) error {
	if f.Skills == nil {
		f.Skills = map[string]Entry{}
	}
	f.Version = SkillLockVersion
	return writeDoc(path, f)
}

// writeAtomic — точка подмены для теста сбоя durability после rename.
var writeAtomic = atomicfile.Write

func writeDoc[T any](path string, f T) error {
	if path == "" {
		return errors.New("пустой путь файла карантина")
	}
	raw, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	if err := writeAtomic(path, append(raw, '\n')); err != nil {
		if atomicfile.Committed(err) {
			// rename уже прошёл: файл записан, несмотря на неподтверждённую
			// durability. Ошибка здесь означала бы ложный отказ карантина.
			slog.Warn("файл карантина записан, но durability не подтверждена", "path", safelog.Value(path), "err", safelog.Value(err.Error()))
			return nil
		}
		return err
	}
	return nil
}

// Approve делает текущий дескриптор одобренным. false — одобрять нечего:
// запись не менялась или её нет.
func Approve(e Entry, by, at string) (Entry, bool) {
	if e.Seen == "" || e.Seen == e.Hash {
		return e, false
	}
	e.Hash, e.Seen, e.ApprovedAt, e.ApprovedBy = e.Seen, "", at, by
	return e, true
}

// ApproveSkill — Approve для записи скилла: Seen посчитан текущим каноном,
// поэтому вместе с Hash запись получает HashVersion. Инструментам это не
// нужно: их канон не менялся.
func ApproveSkill(e Entry, by, at string) (Entry, bool) {
	approved, ok := Approve(e, by, at)
	if !ok {
		return approved, false
	}
	approved.HashVersion = SkillLockVersion
	return approved, true
}

// Hash — sha256 канонической записи дескриптора. Порядок ключей задаёт
// json.Marshal структуры, а не байты ответа: апстрим вправе переставить ключи
// схемы, не меняя её смысла.
func Hash(t *mcp.Tool) string {
	canon := struct {
		Name         string               `json:"name"`
		Description  string               `json:"description"`
		InputSchema  any                  `json:"inputSchema"`
		OutputSchema any                  `json:"outputSchema"`
		Annotations  *mcp.ToolAnnotations `json:"annotations"`
	}{
		Name:         t.Name,
		Description:  t.Description,
		InputSchema:  canonicalSchema(t.InputSchema),
		OutputSchema: canonicalSchema(t.OutputSchema),
		Annotations:  t.Annotations,
	}
	raw, err := json.Marshal(canon)
	if err != nil {
		// Схемы уже пришли из JSON: кодирование их же не падает.
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// canonicalSchema возвращает схему в том же виде, в каком её видел хэш до
// появления байтовой передачи: json.RawMessage (точные байты для рендера и
// маскировки) разбирается в map с float64. Иначе один и тот же дескриптор
// хэшировался бы по-разному у набора, у панели и в старых tools.lock.json.
func canonicalSchema(schema any) any {
	raw, ok := schema.(json.RawMessage)
	if !ok {
		return schema
	}
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return schema
	}
	return decoded
}

// SkillResource — один файл скилла в манифесте.
type SkillResource struct {
	URI    string `json:"uri"`
	Digest string `json:"digest"`
	Size   int    `json:"size"`
}

// Skill — манифест скилла в той части, которую одобряет человек: адрес, весь
// frontmatter и файлы. Name и Description повторяют два поля frontmatter для
// старого канона SkillHashV1; канон v2 берёт frontmatter целиком. Байты
// проверяются по digest при каждом чтении.
type Skill struct {
	URI         string          `json:"uri"`
	Name        string          `json:"name,omitempty"`
	Description string          `json:"description,omitempty"`
	Frontmatter map[string]any  `json:"frontmatter,omitempty"`
	Resources   []SkillResource `json:"resources"`
}

// sortedResources копирует ресурсы и сортирует их по URI, digest и size:
// порядок входа не должен решать, иначе тот же манифест в другой перестановке
// даёт другой хэш.
func sortedResources(in []SkillResource) []SkillResource {
	res := append([]SkillResource(nil), in...)
	sort.Slice(res, func(i, j int) bool {
		if res[i].URI != res[j].URI {
			return res[i].URI < res[j].URI
		}
		if res[i].Digest != res[j].Digest {
			return res[i].Digest < res[j].Digest
		}
		return res[i].Size < res[j].Size
	})
	return res
}

// SkillHash — sha256 канонического манифеста скилла: адрес, весь frontmatter
// и ресурсы. Frontmatter входит целиком: любое его поле — часть инструкции
// агенту, и правка поля, не названного в каноне, не должна оставлять скилл
// одобренным. Значения проводятся через JSON-круговорот, как у копий: порядок
// ключей map Marshal сортирует сам, а int и float64 одного числа дают один
// JSON. Ресурсы сортируются по URI, digest и size: апстрим вправе переставить
// файлы, не меняя скилл.
func SkillHash(s Skill) string {
	var fm any = map[string]any{}
	if s.Frontmatter != nil {
		fm = s.Frontmatter
		if raw, err := json.Marshal(s.Frontmatter); err == nil {
			var canon any
			if json.Unmarshal(raw, &canon) == nil {
				fm = canon
			}
		}
	}
	canon := struct {
		URI         string          `json:"uri"`
		Frontmatter any             `json:"frontmatter"`
		Resources   []SkillResource `json:"resources"`
	}{
		URI:         s.URI,
		Frontmatter: fm,
		Resources:   sortedResources(s.Resources),
	}
	raw, err := json.Marshal(canon)
	if err != nil {
		// Поля пришли из JSON: кодирование их же не падает.
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// SkillHashV1 — прежний канон хэша скилла: uri, name, description и ресурсы.
// Живёт только для миграции старого skills.lock.json: записи без hashVersion
// считались этим хэшем, и при первом появлении скилла он сверяется с ним,
// чтобы пересчитать Hash на v2 без pending. Новым записям не использовать.
func SkillHashV1(s Skill) string {
	canon := struct {
		URI         string          `json:"uri"`
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Resources   []SkillResource `json:"resources"`
	}{
		URI:         s.URI,
		Name:        s.Name,
		Description: s.Description,
		Resources:   sortedResources(s.Resources),
	}
	raw, err := json.Marshal(canon)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// Message — текст отказа. Он один на все пути: invoke_command, invoke_many и
// кнопка browse называют человеку ту же команду, называя оба хэша.
func Message(server, tool, approved, now, setID string) string {
	command := "mcprig approve " + Key(server, tool)
	if setID != "" {
		command = "mcprig approve --set " + setID + " " + Key(server, tool)
	}
	return fmt.Sprintf("🚫 Инструмент изменился: %s/%s (одобрен %s, сейчас %s); одобрите: %s",
		server, tool, Short(approved), Short(now), command)
}

// SkillMessage — текст отказа карантина скиллов; один на skills/list, skills/get
// и resources/read, как Message у инструментов.
func SkillMessage(server, skill, approved, now, setID string) string {
	command := "mcprig approve --skill " + Key(server, skill)
	if setID != "" {
		command = "mcprig approve --skill --set " + setID + " " + Key(server, skill)
	}
	return fmt.Sprintf("🚫 Скилл изменился: %s/%s (одобрен %s, сейчас %s); одобрите: %s",
		server, skill, Short(approved), Short(now), command)
}

// Short — первые 12 знаков хэша: хватает, чтобы человек сравнил записи в
// панели, и не занимает пол-строки двумя полными хэшами.
func Short(hash string) string {
	if len(hash) > 12 {
		return hash[:12]
	}
	return hash
}
