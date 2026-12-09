// Package toollock keeps the per-set record of approved tool descriptors.
//
// Карантин живёт файлом, а не памятью: одобрение переживает перезапуск
// набора, а пишут его два процесса — прокси набора (замечает изменение) и
// панель (одобряет). Формат знает только этот пакет.
package toollock

import (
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
	"syscall"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/atomicfile"
)

// Entry — одна запись об инструменте. Hash — одобренный дескриптор; Seen —
// хэш текущего, когда он разошёлся с одобренным. Seen заполняет процесс
// набора: только он видит дескрипторы, и панель одобряет ровно то, что он
// видел, — хэш не считается в двух местах.
type Entry struct {
	Hash       string `json:"hash"`
	Seen       string `json:"seen,omitempty"`
	ApprovedAt string `json:"approvedAt"`
	ApprovedBy string `json:"approvedBy"`
}

// File — содержимое tools.lock.json; ключ записи — "сервер/инструмент".
type File struct {
	Tools map[string]Entry `json:"tools"`
}

// SkillFile — содержимое skills.lock.json; ключ записи — "сервер/скилл".
type SkillFile struct {
	Skills map[string]Entry `json:"skills"`
}

// Path — <dataDir>/sets/<id>/tools.lock.json, рядом с servers.json набора.
func Path(dataDir, setID string) string {
	return filepath.Join(dataDir, "sets", setID, "tools.lock.json")
}

// SkillsPath — <dataDir>/sets/<id>/skills.lock.json, рядом с tools.lock.json:
// одобрения скиллов и инструментов живут в одном каталоге набора.
func SkillsPath(dataDir, setID string) string {
	return filepath.Join(dataDir, "sets", setID, "skills.lock.json")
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
		slog.Warn("tools.lock.json не прочитан — одобрения неизвестны", "path", path, "err", err)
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
		slog.Warn("skills.lock.json не прочитан — одобрения неизвестны", "path", path, "err", err)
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
	return updateDoc(path, ReadFile, Write, fn)
}

// UpdateSkills — Update для skills.lock.json: одобрения скиллов пишут те же
// два процесса, что и одобрения инструментов, и той же блокировкой.
func UpdateSkills(path string, fn func(f *SkillFile) bool) error {
	return updateDoc(path, ReadSkillsFile, WriteSkills, fn)
}

// updateDoc — единственный писатель файла карантина: читает под межпроцессной
// блокировкой, отдаёт правку и пишет, если fn сказал, что изменил.
//
// Битый файл — ошибка, а не пустой список: иначе всё одобрилось бы заново как
// новое, и карантин снялся бы сам. Отсутствующий файл — обычный старт набора,
// правка применяется.
func updateDoc[T any](path string, read func(string) (T, error), write func(string, T) error, fn func(*T) bool) error {
	unlock, err := lock(path + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	f, err := read(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if !fn(&f) {
		return nil
	}
	return write(path, f)
}

// lock берёт эксклюзивную flock на отдельном файле: сам tools.lock.json
// подменяется rename-ом, и блокировать его inode бессмысленно.
func lock(path string) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	fh, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(fh.Fd()), syscall.LOCK_EX); err != nil {
		_ = fh.Close() // первична ошибка flock
		return nil, err
	}
	return func() {
		_ = syscall.Flock(int(fh.Fd()), syscall.LOCK_UN) // снимется и закрытием файла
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

// WriteSkills — Write для skills.lock.json: та же атомарная замена.
func WriteSkills(path string, f SkillFile) error {
	if f.Skills == nil {
		f.Skills = map[string]Entry{}
	}
	return writeDoc(path, f)
}

func writeDoc[T any](path string, f T) error {
	raw, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(path, append(raw, '\n'))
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

// Skill — манифест скилла в той части, которую одобряет человек: адрес, имя,
// описание и файлы. Байты проверяются по digest при каждом чтении.
type Skill struct {
	URI         string          `json:"uri"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Resources   []SkillResource `json:"resources"`
}

// SkillHash — sha256 канонического манифеста скилла. Ресурсы сортируются по
// URI: апстрим вправе переставить порядок файлов, не меняя скилл, и такая
// перестановка не должна требовать одобрения. Digest и Size добивают порядок:
// у двух ресурсов с одним URI порядок входа не должен решать, иначе тот же
// манифест в другой перестановке даёт другой хэш.
func SkillHash(s Skill) string {
	res := append([]SkillResource(nil), s.Resources...)
	sort.Slice(res, func(i, j int) bool {
		if res[i].URI != res[j].URI {
			return res[i].URI < res[j].URI
		}
		if res[i].Digest != res[j].Digest {
			return res[i].Digest < res[j].Digest
		}
		return res[i].Size < res[j].Size
	})
	canon := struct {
		URI         string          `json:"uri"`
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Resources   []SkillResource `json:"resources"`
	}{
		URI:         s.URI,
		Name:        s.Name,
		Description: s.Description,
		Resources:   res,
	}
	raw, err := json.Marshal(canon)
	if err != nil {
		// Поля пришли из JSON: кодирование их же не падает.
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
