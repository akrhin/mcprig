package mcpserver

// Копии одобренных downstream-скиллов. Живая сессия — источник истины, но
// доверие к ней уже выдано человеком (skills.lock.json): без копии выключенный
// апстрим уносил бы одобренные инструкции, а смена манифеста оставляла бы
// агента без последней одобренной версии.
//
// Копия пишется только после allowed-вердикта карантина и сама одобренной не
// становится: marker сверяется с Hash из lock, а нечитаемый lock — отказ
// (fail-closed). Скилл, удалённый у апстрима, копию сохраняет: одобрение дал
// человек, и пропажа файла на той стороне не должна стирать инструкцию.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/atomicfile"
	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/downstream"
	"github.com/akrhin/mcprig/internal/safelog"
	"github.com/akrhin/mcprig/internal/toollock"
)

const (
	// skillCopyDir — namespace копий под каталогом набора: <SetDir>/skills-downstream/<server>/<name>/.
	// Операторский <SetDir>/skills/ и вшитые скиллы сюда не попадают.
	skillCopyDir       = "skills-downstream"
	skillCopyMarkerExt = ".mcprig.json"
	skillOriginLive    = "live"
	skillOriginCopy    = "copy"
)

// skillCopyMu сериализует записи копий в процессе: два одновременных list
// иначе могли бы смешать файлы двух манифестов под одним marker. Копии пишет
// только процесс набора, поэтому одного мьютекса на процесс достаточно.
var skillCopyMu sync.Mutex

// skillCopyWrite — точка записи файлов копии: тесты подменяют её, чтобы
// проверить откат прежней копии при ошибке посреди записи.
var skillCopyWrite = atomicfile.Write

// skillCopyDurabilityError — файл копии уже заменён на диске (rename прошёл),
// но durability (fsync каталога) не подтверждена. Копия считается записанной,
// а ошибка лишь сообщает о неподтверждённой durability.
type skillCopyDurabilityError struct{ Err error }

func (e *skillCopyDurabilityError) Error() string {
	return "копия записана, но durability не подтверждена: " + e.Err.Error()
}
func (e *skillCopyDurabilityError) Unwrap() error { return e.Err }
func (e *skillCopyDurabilityError) Committed() bool {
	return true
}

// writeSkillCopyFile пишет файл копии и отделяет ошибку после rename
// (atomicfile.Committed) от настоящего отказа: заменённый файл уже на диске,
// его нельзя откатывать или удалять, а durability лишь предупреждение.
func writeSkillCopyFile(path string, data []byte) (err, durability error) {
	err = skillCopyWrite(path, data)
	if err != nil && atomicfile.Committed(err) {
		return nil, err
	}
	return err, nil
}

// logSkillCopyUpdateError пишет исход materializeSkillFromDir: committed-ошибка
// значит копия записана, а не подтверждена только durability; остальные —
// «копия не обновлена».
func (m *Manager) logSkillCopyUpdateError(server, name string, err error, secrets []string) {
	msg := scrubReason(err.Error(), secrets)
	if atomicfile.Committed(err) {
		m.skillsLogf("skill %s/%s: %s", safelog.Value(server), safelog.Value(name), msg)
		return
	}
	m.skillsLogf("skill %s/%s: копия не обновлена: %s", safelog.Value(server), safelog.Value(name), msg)
}

// skillCopyMarker — <server>/<name>.mcprig.json рядом с каталогом копии.
// Пишется последним: совпадение Hash с одобренным и целые файлы значит, что
// копия дописана; недописанная — не отдаётся. Hash считается по всему
// манифесту (канон v2); FullHash отдельно закрывает frontmatter и нужен
// маркерам старой версии, чей Hash посчитан без прочих полей frontmatter.
// Пустой FullHash у старого маркера — читается по v1-канону, как раньше.
type skillCopyMarker struct {
	Hash     string                   `json:"hash"`
	FullHash string                   `json:"fullHash,omitempty"`
	Manifest downstream.SkillManifest `json:"manifest"`
}

// skillFrontmatterHash — sha256 над каноническим JSON frontmatter: map
// сериализуется с сортировкой ключей, так что порядок обхода роли не играет.
// Повторный round-trip через any приводит числа к тому же виду, в котором их
// вернёт чтение marker, — иначе законная копия с int-полем не сошлась бы сама с
// собой после JSON.
func skillFrontmatterHash(fm downstream.SkillFrontmatter) string {
	raw, err := json.Marshal(fm)
	if err != nil {
		return ""
	}
	var canonical any
	if err := json.Unmarshal(raw, &canonical); err != nil {
		return ""
	}
	raw, err = json.Marshal(canonical)
	if err != nil {
		return ""
	}
	return skillDigest(raw)
}

// skillCopySegment rejects names that cannot be one path segment: сервер
// приходит из конфига, а имя скилла — от апстрима.
func skillCopySegment(s string) bool {
	return s != "" && s != "." && s != ".." && !strings.ContainsAny(s, `/\`) && path.Clean(s) == s
}

func (m *Manager) skillCopyServerDir(server string) (string, bool) {
	if m.SetDir == "" || !skillCopySegment(server) {
		return "", false
	}
	return filepath.Join(m.SetDir, skillCopyDir, server), true
}

func (m *Manager) skillCopyPath(server, name string) (dir, marker string, ok bool) {
	sdir, ok := m.skillCopyServerDir(server)
	if !ok || ValidateSkillName(name) != nil {
		return "", "", false
	}
	return filepath.Join(sdir, name), filepath.Join(sdir, name+skillCopyMarkerExt), true
}

// skillCopyLock читает skills.lock.json. Отсутствующий файл — «одобрений нет»
// (пусто, без ошибки), битый — ошибка: решение брать неоткуда, копии не отдаём.
func (m *Manager) skillCopyLock() (toollock.SkillFile, error) {
	empty := toollock.SkillFile{Skills: map[string]toollock.Entry{}}
	lockPath := m.skillsLockPath()
	if lockPath == "" {
		return empty, errSkillCopyMissing
	}
	f, err := toollock.ReadSkillsFile(lockPath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return empty, nil
		}
		return empty, err
	}
	return f, nil
}

func readSkillCopyMarker(markerPath string) (skillCopyMarker, bool) {
	data, err := os.ReadFile(markerPath)
	if err != nil {
		return skillCopyMarker{}, false
	}
	var marker skillCopyMarker
	if err := json.Unmarshal(data, &marker); err != nil || marker.Hash == "" {
		return skillCopyMarker{}, false
	}
	return marker, true
}

// loadCopy отвечает копией скилла ровно для одобренного hash. Marker обязан
// нести этот hash, имя — совпадать с ключом, а каждый файл — совпадать с
// манифестом по digest и размеру; иначе копия считается отсутствующей
// (fail-closed) и следующая материализация перезапишет её. Одного размера
// мало: оборванная запись с теми же длинами залипла бы навсегда.
func (m *Manager) loadCopy(server, name, hash string) (skillEntry, bool) {
	dir, markerPath, ok := m.skillCopyPath(server, name)
	if !ok || hash == "" {
		return skillEntry{}, false
	}
	marker, ok := readSkillCopyMarker(markerPath)
	if !ok || marker.Manifest.Frontmatter.Name() != name {
		return skillEntry{}, false
	}
	// FullHash закрывает весь frontmatter, а не только sealed name/description:
	// подмена любого другого поля в marker не должна сойти за одобренную копию.
	if marker.FullHash != "" && marker.FullHash != skillFrontmatterHash(marker.Manifest.Frontmatter) {
		return skillEntry{}, false
	}
	// Marker обязан описывать ровно одобренный манифест: подмена полей в нём
	// (фронтматтер, ресурсы) не должна выдать себя за копию этого hash. Новый
	// marker несёт v2-хэш манифеста; marker старой версии — v1-хэш того же
	// манифеста и принимается только с FullHash. Запись lock, ещё не
	// пересчитанная на v2 (сервер не появлялся после апгрейда), сверяется с
	// маркером по прежнему канону, иначе копия офлайн-сервера пропала бы.
	manifest := lockSkill(marker.Manifest)
	cur, old := toollock.SkillHash(manifest), toollock.SkillHashV1(manifest)
	markerOK := marker.Hash == hash
	legacyMarkerOK := marker.FullHash != "" && old == marker.Hash
	switch {
	case cur == hash && (markerOK || legacyMarkerOK):
	case markerOK && old == hash:
	default:
		return skillEntry{}, false
	}
	entry, err := namespaceSkill(server, marker.Manifest)
	if err != nil {
		return skillEntry{}, false
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return skillEntry{}, false
	}
	defer root.Close()
	prefix := strings.TrimSuffix(entry.URI, skillFileName)
	for _, res := range entry.Resources {
		rel, ok := strings.CutPrefix(res.URI, prefix)
		if !ok || ValidateSkillRelPath(rel) != nil {
			return skillEntry{}, false
		}
		data, err := readBoundedFile(root, filepath.FromSlash(rel), int64(res.Size))
		if err != nil || len(data) != res.Size || skillDigest(data) != res.Digest {
			return skillEntry{}, false
		}
	}
	return entry, true
}

// copyEntry — одна копия для списка/чтения. Frontmatter повторяет секрет
// сервера — копия не отдаётся с причиной: маскировать нельзя, клиент сверяет
// frontmatter с SKILL.md дословно.
func (m *Manager) copyEntry(server, name string, lock toollock.Entry, explicit []string) (skillEntry, string, bool) {
	entry, ok := m.loadCopy(server, name, lock.Hash)
	if !ok {
		return skillEntry{}, "", false
	}
	if field, secret := frontmatterSecret(entry.Frontmatter, explicit); secret {
		reason := frontmatterSecretReason(field)
		m.skillsLogf("skill %s/%s: копия не отдана — %s",
			safelog.Value(server), safelog.Value(name), reason)
		return skillEntry{}, reason, false
	}
	entry.Origin = skillOriginCopy
	return entry, "", true
}

// approvedCopy ищет одобрение скилла в lock и отдаёт копию по нему. reason
// заполнен, когда копия есть, но отдавать её нельзя (секрет в frontmatter).
func (m *Manager) approvedCopy(server, name string, explicit []string) (skillEntry, string, bool) {
	lock, err := m.skillCopyLock()
	if err != nil {
		return skillEntry{}, "", false
	}
	entry, ok := lock.Skills[toollock.Key(server, name)]
	if !ok {
		return skillEntry{}, "", false
	}
	return m.copyEntry(server, name, entry, explicit)
}

// copyEntries перечисляет все одобренные копии сервера для путей, где живой
// апстрим недоступен. Гейт политики действует и на копии: доверия он не
// повышает. Если копий больше предела, возвращается маркер для
// _meta.skills.skipped — как у живого cap, чтобы срез не был молчаливым.
func (m *Manager) copyEntries(ctx context.Context, srv *config.Server, secrets []string) ([]skillEntry, []skillSkip) {
	lock, err := m.skillCopyLock()
	if err != nil {
		return nil, nil
	}
	explicit := srv.ExplicitSecrets()
	prefix := toollock.Key(srv.Name, "")
	out := make([]skillEntry, 0, len(lock.Skills))
	var skips []skillSkip
	for key, lockEntry := range lock.Skills {
		name, ok := strings.CutPrefix(key, prefix)
		if !ok || name == "" {
			continue
		}
		if message, denied := m.gate(ctx, srv.Name, "skill:"+name, srv.Permissions); denied {
			m.skillsLogf("skill %s/%s: копия не отдана: %s",
				safelog.Value(srv.Name), safelog.Value(name), scrubReason(message, secrets))
			continue
		}
		entry, reason, ok := m.copyEntry(srv.Name, name, lockEntry, explicit)
		if ok {
			out = append(out, entry)
			continue
		}
		if reason != "" {
			skips = append(skips, skillSkip{
				Server: srv.Name,
				URI:    skillURIPrefix + srv.Name + "/" + name + "/" + skillFileName,
				Reason: scrubReason(reason, secrets),
			})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].URI < out[j].URI })
	// Тот же предел, что у живого списка: копии не должны обходить cap сервера.
	if len(out) > skillMaxServerSkills {
		out = out[:skillMaxServerSkills]
		skips = append(skips, skillSkip{
			Server: srv.Name,
			Reason: fmt.Sprintf("more than %d skills: rest not listed", skillMaxServerSkills),
		})
	}
	return out, skips
}

// materializeSkill пишет одобренный манифест и его байты в namespace копий.
// Вызывается только для allowed-вердикта, в уже открытой сессии; если копия
// на месте и цела, сети не касается. Marker пишется последним, поэтому
// оборванная запись не выдаёт себя за одобренную. Ошибка чтения/записи не
// отменяет живой список: она логируется, копия просто останется прежней.
// Текст ошибки — от апстрима, поэтому в лог он идёт только через scrubReason.
func (m *Manager) materializeSkill(ctx context.Context, sess *mcp.ClientSession, server string, man downstream.SkillManifest, secrets func() []string) {
	dir, markerPath, ok := m.skillCopyPath(server, man.Frontmatter.Name())
	if !ok || m.skillsLockPath() == "" || m.find(server) == nil {
		return
	}
	hash := toollock.SkillHash(lockSkill(man))
	if _, ok := m.loadCopy(server, man.Frontmatter.Name(), hash); ok {
		return
	}
	entry, err := namespaceSkill(server, man)
	if err != nil {
		return
	}
	prefix := strings.TrimSuffix(entry.URI, skillFileName)
	type copyFile struct {
		rel    string
		uri    string
		digest string
		size   int
	}
	files := make([]copyFile, 0, len(entry.Resources))
	for i, res := range entry.Resources {
		rel, ok := strings.CutPrefix(res.URI, prefix)
		if !ok {
			m.skillsLogf("skill %s/%s: ресурс %q вне каталога — копия не записана",
				safelog.Value(server), safelog.Value(man.Frontmatter.Name()), safelog.Value(scrubURI(res.URI, secrets())))
			return
		}
		files = append(files, copyFile{rel: rel, uri: man.Resources[i].URI, digest: res.Digest, size: res.Size})
	}
	// Сначала читаем все байты: ошибка на середине не должна тронуть прежнюю копию.
	blobs := make(map[string][]byte, len(files))
	for _, f := range files {
		data, err := readOwnerBytes(ctx, sess, f.uri, f.digest, f.size)
		if err != nil {
			m.skillsLogf("skill %s/%s: копия не обновлена: %s",
				safelog.Value(server), safelog.Value(man.Frontmatter.Name()), scrubReason(err.Error(), secrets()))
			return
		}
		blobs[f.rel] = data
	}
	// Запись под мьютексом: два одновременных list не должны смешать файлы
	// двух манифестов под одним marker. Пока ждали, сосед мог уже всё записать.
	skillCopyMu.Lock()
	defer skillCopyMu.Unlock()
	// Сервер мог уйти из набора, пока читали байты: prune уже мог снести
	// namespace, и запись воскресила бы его.
	if m.find(server) == nil {
		return
	}
	if _, ok := m.loadCopy(server, man.Frontmatter.Name(), hash); ok {
		return
	}
	incoming := int64(0)
	for _, data := range blobs {
		incoming += int64(len(data))
	}
	if used, fits := skillCopyFit(filepath.Join(m.SetDir, skillCopyDir), dir, incoming); !fits {
		m.skillsLogf("skill %s/%s: копия не записана: занято %d байт, %d не помещаются в предел %d",
			safelog.Value(server), safelog.Value(man.Frontmatter.Name()), used, incoming, skillCopyMaxTotalBytes)
		return
	}
	// Снимок прежней копии под тем же мьютексом, до записи: оборванная запись
	// возвращается к нему, и marker с байтами остаются согласованы.
	prev, _ := readSkillCopyMarker(markerPath)
	backup := snapshotCopyFiles(dir, prev)
	written := make([]string, 0, len(files))
	var durability error
	keepDurability := func(err error) {
		if err != nil && durability == nil {
			durability = err
		}
	}
	fail := func(err error) {
		m.rollbackSkillCopy(server, man.Frontmatter.Name(), dir, backup, written, secrets())
		m.skillsLogf("skill %s/%s: копия не записана: %s",
			safelog.Value(server), safelog.Value(man.Frontmatter.Name()), scrubReason(err.Error(), secrets()))
	}
	if data, ok := blobs[skillFileName]; ok {
		if werr, comm := writeSkillCopyFile(filepath.Join(dir, skillFileName), data); werr != nil {
			fail(werr)
			return
		} else {
			keepDurability(comm)
		}
		written = append(written, skillFileName)
	}
	for _, f := range files {
		if f.rel == skillFileName {
			continue
		}
		if werr, comm := writeSkillCopyFile(filepath.Join(dir, filepath.FromSlash(f.rel)), blobs[f.rel]); werr != nil {
			fail(werr)
			return
		} else {
			keepDurability(comm)
		}
		written = append(written, f.rel)
	}
	raw, err := json.Marshal(skillCopyMarker{Hash: hash, FullHash: skillFrontmatterHash(man.Frontmatter), Manifest: man})
	if err != nil {
		fail(err)
		return
	}
	if werr, comm := writeSkillCopyFile(markerPath, raw); werr != nil {
		m.rollbackSkillCopy(server, man.Frontmatter.Name(), dir, backup, written, secrets())
		m.skillsLogf("skill %s/%s: marker копии не записан: %s",
			safelog.Value(server), safelog.Value(man.Frontmatter.Name()), scrubReason(werr.Error(), secrets()))
		return
	} else {
		keepDurability(comm)
	}
	// Marker уже описывает новый набор: файлы прежней версии больше не отдаются
	// и убираются только после коммита.
	keep := make(map[string]bool, len(blobs))
	for rel := range blobs {
		keep[rel] = true
	}
	m.removeStaleCopyFiles(dir, prev.Manifest, keep, secrets())
	if durability != nil {
		m.skillsLogf("skill %s/%s: %s",
			safelog.Value(server), safelog.Value(man.Frontmatter.Name()),
			scrubReason((&skillCopyDurabilityError{Err: durability}).Error(), secrets()))
	}
}

// skillCopyMaxTotalBytes — общий предел байтов namespace копий: даже набор из
// допустимых по отдельности скиллов не должен забить диск. Var, а не const:
// тесты понижают предел, не забивая диск на 64 МиБ.
var skillCopyMaxTotalBytes int64 = 64 << 20

// skillCopyUsedBytes суммирует размер файлов namespace копий, не считая
// каталог заменяемой копии: её байты исчезнут при перезаписи, и второй раз в
// бюджет они не входят. Нечитаемое дерево не отказ: бюджет считается по тому,
// что видно, — запись всё равно не должна забить диск вслепую.
func skillCopyUsedBytes(root, exclude string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil //nolint:nilerr // нечитаемое дерево не отказ: бюджет считается по видимому
		}
		if exclude != "" && (p == exclude || strings.HasPrefix(p, exclude+string(filepath.Separator))) {
			return nil
		}
		if info, err := d.Info(); err == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}

// skillCopyFit — общая проверка бюджета для обеих материализаций: used —
// занятое без заменяемой копии, fits — влезает ли incoming вместе с ним.
func skillCopyFit(root, exclude string, incoming int64) (used int64, fits bool) {
	used = skillCopyUsedBytes(root, exclude)
	return used, used+incoming <= skillCopyMaxTotalBytes
}

// snapshotCopyFiles читает байты прежней копии по её marker: оборванная запись
// возвращает ровно их. Best effort — нечитаемая или несошедшаяся прежняя копия
// не восстанавливается.
func snapshotCopyFiles(dir string, prev skillCopyMarker) map[string][]byte {
	if prev.Manifest.URI == "" {
		return nil
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil
	}
	defer root.Close()
	out := make(map[string][]byte, len(prev.Manifest.Resources))
	prefix := strings.TrimSuffix(prev.Manifest.URI, skillFileName)
	for _, res := range prev.Manifest.Resources {
		rel, ok := strings.CutPrefix(res.URI, prefix)
		if !ok || ValidateSkillRelPath(rel) != nil {
			return nil
		}
		data, err := readBoundedFile(root, filepath.FromSlash(rel), int64(res.Size))
		if err != nil || len(data) != res.Size || skillDigest(data) != res.Digest {
			return nil
		}
		out[rel] = data
	}
	return out
}

// rollbackSkillCopy возвращает прежнюю копию из снимка и убирает файлы,
// записанные оборванной попыткой, которых в снимке нет: иначе новый файл
// остался бы под прежним marker и пережил бы откат.
func (m *Manager) rollbackSkillCopy(server, name, copyDir string, backup map[string][]byte, written []string, secrets []string) {
	for rel, data := range backup {
		if err := skillCopyWrite(filepath.Join(copyDir, filepath.FromSlash(rel)), data); err != nil {
			if atomicfile.Committed(err) {
				m.skillsLogf("skill %s/%s: прежняя копия восстановлена, но durability не подтверждена: %s",
					safelog.Value(server), safelog.Value(name), scrubReason(err.Error(), secrets))
				continue
			}
			m.skillsLogf("skill %s/%s: прежняя копия не восстановлена: %s",
				safelog.Value(server), safelog.Value(name), scrubReason(err.Error(), secrets))
		}
	}
	for _, rel := range written {
		if _, ok := backup[rel]; ok {
			continue
		}
		if err := os.Remove(filepath.Join(copyDir, filepath.FromSlash(rel))); err != nil && !errors.Is(err, fs.ErrNotExist) {
			m.skillsLogf("skill %s/%s: файл оборванной копии %s не убран: %s",
				safelog.Value(server), safelog.Value(name), safelog.Value(rel), scrubReason(err.Error(), secrets))
		}
	}
}

// materializeSkillFromDir пишет одобренный манифест dir-скилла и его байты в
// namespace копий. Байты читаются с диска через os.Root каталога скилла и
// сверяются с манифестом до записи: копия — ровно то, что одобрено. SKILL.md
// пишется первым, marker — последним, поэтому оборванная запись не выдаёт себя
// за одобренную; ошибка не трогает прежнюю копию.
func (m *Manager) materializeSkillFromDir(ctx context.Context, server string, man downstream.SkillManifest, dir string, secrets []string) error {
	if m.SetDir == "" || m.skillsLockPath() == "" || m.find(server) == nil {
		return nil
	}
	name := man.Frontmatter.Name()
	copyDir, markerPath, ok := m.skillCopyPath(server, name)
	if !ok {
		return nil
	}
	hash := toollock.SkillHash(lockSkill(man))
	if _, ok := m.loadCopy(server, name, hash); ok {
		return nil
	}
	entry, err := namespaceSkill(server, man)
	if err != nil {
		return err
	}
	prefix := strings.TrimSuffix(entry.URI, skillFileName)
	type copyFile struct {
		rel    string
		digest string
		size   int
	}
	files := make([]copyFile, 0, len(entry.Resources))
	for _, res := range entry.Resources {
		rel, ok := strings.CutPrefix(res.URI, prefix)
		if !ok || ValidateSkillRelPath(rel) != nil {
			return fmt.Errorf("ресурс %q вне каталога скилла", res.URI)
		}
		files = append(files, copyFile{rel: rel, digest: res.Digest, size: res.Size})
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	// Сначала читаем и сверяем все байты: ошибка на середине не должна
	// тронуть прежнюю копию.
	blobs := make(map[string][]byte, len(files))
	incoming := int64(0)
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		data, err := readBoundedFile(root, filepath.FromSlash(f.rel), int64(f.size))
		if err != nil {
			return fmt.Errorf("ресурс %s: %w", f.rel, err)
		}
		if skillDigest(data) != f.digest || len(data) != f.size {
			return fmt.Errorf("ресурс %s не совпал с манифестом (digest/size)", f.rel)
		}
		blobs[f.rel] = data
		incoming += int64(len(data))
	}
	// Запись под мьютексом: два одновременных list не должны смешать файлы
	// двух манифестов под одним marker. Пока ждали, сосед мог уже всё записать.
	skillCopyMu.Lock()
	defer skillCopyMu.Unlock()
	// Сервер мог уйти из набора, пока читали байты: prune уже мог снести
	// namespace, и запись воскресила бы его.
	if m.find(server) == nil {
		return nil
	}
	if _, ok := m.loadCopy(server, name, hash); ok {
		return nil
	}
	if used, fits := skillCopyFit(filepath.Join(m.SetDir, skillCopyDir), copyDir, incoming); !fits {
		return fmt.Errorf("копии скиллов заняли %d байт: %d не помещаются в предел %d",
			used, incoming, skillCopyMaxTotalBytes)
	}
	// Снимок прежней копии (под тем же мьютексом, до записи): если запись
	// оборвётся, файлы возвращаются к нему, и marker с байтами остаются
	// согласованы. Best effort: нечитаемая прежняя копия не восстанавливается.
	prev, _ := readSkillCopyMarker(markerPath)
	backup := snapshotCopyFiles(copyDir, prev)
	written := make([]string, 0, len(files))
	var durability error
	keepDurability := func(err error) {
		if err != nil && durability == nil {
			durability = err
		}
	}
	fail := func(err error) error {
		m.rollbackSkillCopy(server, name, copyDir, backup, written, secrets)
		return err
	}
	if data, ok := blobs[skillFileName]; ok {
		if werr, comm := writeSkillCopyFile(filepath.Join(copyDir, skillFileName), data); werr != nil {
			return fail(werr)
		} else {
			keepDurability(comm)
		}
		written = append(written, skillFileName)
	}
	for _, f := range files {
		if f.rel == skillFileName {
			continue
		}
		if werr, comm := writeSkillCopyFile(filepath.Join(copyDir, filepath.FromSlash(f.rel)), blobs[f.rel]); werr != nil {
			return fail(werr)
		} else {
			keepDurability(comm)
		}
		written = append(written, f.rel)
	}
	raw, err := json.Marshal(skillCopyMarker{Hash: hash, FullHash: skillFrontmatterHash(man.Frontmatter), Manifest: man})
	if err != nil {
		return fail(err)
	}
	if werr, comm := writeSkillCopyFile(markerPath, raw); werr != nil {
		return fail(werr)
	} else {
		keepDurability(comm)
	}
	// Marker уже описывает новый набор: файлы прежней версии больше не отдаются
	// и убираются только после коммита.
	keep := make(map[string]bool, len(blobs))
	for rel := range blobs {
		keep[rel] = true
	}
	m.removeStaleCopyFiles(copyDir, prev.Manifest, keep, secrets)
	if durability != nil {
		return &skillCopyDurabilityError{Err: durability}
	}
	return nil
}

// removeStaleCopyFiles убирает файлы прежней копии, которых нет в новой.
func (m *Manager) removeStaleCopyFiles(dir string, prev downstream.SkillManifest, keep map[string]bool, secrets []string) {
	if prev.URI == "" {
		return
	}
	prefix := strings.TrimSuffix(prev.URI, skillFileName)
	for _, res := range prev.Resources {
		rel, ok := strings.CutPrefix(res.URI, prefix)
		if !ok || keep[rel] {
			continue
		}
		if err := os.Remove(filepath.Join(dir, filepath.FromSlash(rel))); err != nil && !errors.Is(err, fs.ErrNotExist) {
			m.skillsLogf("skills: лишний файл копии %s не убран: %s", safelog.Value(rel), scrubReason(err.Error(), secrets))
		}
	}
}

var (
	// errSkillCopyMissing means there is no approved copy to fall back to; the
	// caller reports the live failure instead. Any other error from a copy read
	// (broken lock, digest mismatch, secret) is the more precise answer.
	errSkillCopyMissing = errors.New("одобренной копии нет")
	// errSkillNotUpstream — апстрим жив и ответил, но скилла (или расширения)
	// у него больше нет. Копия тогда не отдаётся: список её тоже не увидит, и
	// чтение не должно показывать то, чего нет в каталоге.
	errSkillNotUpstream = errors.New("скилл не объявлен у сервера")
	// errSkillLockUnreadable — skills.lock.json не разобран: ни одна копия не
	// подтверждена и не отдана, решение брать неоткуда (fail-closed).
	errSkillLockUnreadable = errors.New("skills.lock.json не прочитан")
)

// readSkillCopy отвечает ресурсом из одобренной копии. Digest и размер
// сверяются с одобренным манифестом; frontmatter, повторяющий секрет, — отказ
// (маскировать нельзя, клиент сверяет его дословно). В тексте ресурса явный
// секрет — отказ, неявное значение — маска; бинарный blob не переписывается.
func (m *Manager) readSkillCopy(ref skillURI, uri string, secrets, explicit []string) (*mcp.ReadResourceResult, error) {
	lock, err := m.skillCopyLock()
	if err != nil {
		if errors.Is(err, errSkillCopyMissing) {
			return nil, fmt.Errorf("копия %s/%s недоступна: %w", ref.server, ref.name, err)
		}
		return nil, fmt.Errorf("%w: копия %s/%s недоступна: %w", errSkillLockUnreadable, ref.server, ref.name, err)
	}
	lockEntry, ok := lock.Skills[toollock.Key(ref.server, ref.name)]
	if !ok {
		return nil, fmt.Errorf("%w: %s/%s", errSkillCopyMissing, ref.server, ref.name)
	}
	entry, ok := m.loadCopy(ref.server, ref.name, lockEntry.Hash)
	if !ok {
		return nil, fmt.Errorf("%w: копия %s/%s отсутствует или не совпадает с одобренной", errSkillCopyMissing, ref.server, ref.name)
	}
	if field, secret := frontmatterSecret(entry.Frontmatter, explicit); secret {
		return nil, fmt.Errorf("скилл %s: %s", ref.name, frontmatterSecretReason(field))
	}
	prefix := strings.TrimSuffix(entry.URI, skillFileName)
	idx := -1
	for i := range entry.Resources {
		if entry.Resources[i].URI == uri {
			idx = i
			break
		}
	}
	if idx < 0 {
		return nil, fmt.Errorf("ресурс %q вне каталога скилла %s", uri, ref.name)
	}
	rel, ok := strings.CutPrefix(uri, prefix)
	if !ok {
		return nil, fmt.Errorf("ресурс %q вне каталога скилла %s", uri, ref.name)
	}
	dir, _, _ := m.skillCopyPath(ref.server, ref.name)
	if err := ValidateSkillRelPath(rel); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("копия %s: %w", uri, err)
	}
	defer root.Close()
	data, err := readBoundedFile(root, filepath.FromSlash(rel), int64(entry.Resources[idx].Size))
	if err != nil {
		return nil, fmt.Errorf("копия %s: %w", uri, err)
	}
	if skillDigest(data) != entry.Resources[idx].Digest || len(data) != entry.Resources[idx].Size {
		return nil, fmt.Errorf("копия %s не совпала с одобренным манифестом (digest/size)", uri)
	}
	// Текст: явный секрет — отказ, неявное значение — маска. Бинарь не
	// маскируется, поэтому любое настроенное значение — отказ, как у живого чтения.
	if utf8.Valid(data) {
		if secretInText(string(data), explicit) {
			return nil, fmt.Errorf("ресурс %s повторяет секрет сервера — отказ", uri)
		}
	} else if secretInText(string(data), secrets) {
		return nil, fmt.Errorf("ресурс %s повторяет секрет сервера — отказ", uri)
	}
	content := &mcp.ResourceContents{URI: uri, MIMEType: skillMIME(rel, data)}
	if utf8.Valid(data) {
		content.Text = config.ScrubSecrets(string(data), secrets)
	} else {
		content.Blob = data
	}
	return &mcp.ReadResourceResult{
		Cacheable: mcp.Cacheable{TTLMs: skillTTLMs, CacheScope: skillCacheScope},
		Contents:  []*mcp.ResourceContents{content},
	}, nil
}

// pruneSkillCopies убирает namespace серверов, которых больше нет в наборе.
// Копии скилла, удалённого у живого сервера, остаются: см. комментарий в шапке.
// Мьютекс тот же, что у материализации: иначе запись, начатая до reload, могла
// бы воскресить только что удалённый namespace (в критической секции записи
// сервер ещё раз проверяется по serverNames).
func (m *Manager) pruneSkillCopies() {
	if m.SetDir == "" {
		return
	}
	root := filepath.Join(m.SetDir, skillCopyDir)
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	skillCopyMu.Lock()
	defer skillCopyMu.Unlock()
	keep := make(map[string]bool)
	for _, name := range m.serverNames() {
		keep[name] = true
	}
	for _, e := range entries {
		if !e.IsDir() || keep[e.Name()] {
			continue
		}
		if err := os.RemoveAll(filepath.Join(root, e.Name())); err != nil {
			m.skillsLogf("skills: копии удалённого сервера %s не убраны: %s", safelog.Value(e.Name()), safelog.Value(err.Error()))
			continue
		}
		m.skillsLogf("skills: копии сервера %s удалены вместе с сервером", safelog.Value(e.Name()))
	}
}

// readOwnerBytes — единственное место, где байты покидают владельца: обе
// стороны проверяют, что это ровно объявленный манифестом файл.
func readOwnerBytes(ctx context.Context, sess *mcp.ClientSession, uri, digest string, size int) ([]byte, error) {
	_, data, err := readOwnerResource(ctx, sess, uri)
	if err != nil {
		return nil, err
	}
	if skillDigest(data) != digest || len(data) != size {
		return nil, fmt.Errorf("ресурс %s не совпал с манифестом (digest/size)", uri)
	}
	return data, nil
}

// readOwnerResource читает один файл у владельца. И text, и blob сразу —
// двусмысленность на проводе: digest одного и выдача другого была бы дырой,
// поэтому отказ.
func readOwnerResource(ctx context.Context, sess *mcp.ClientSession, uri string) (*mcp.ResourceContents, []byte, error) {
	rr, err := sess.ReadResource(ctx, &mcp.ReadResourceParams{URI: uri, Meta: traceMeta(ctx)})
	if err != nil {
		return nil, nil, fmt.Errorf("ресурс %s: %w", uri, err)
	}
	var content *mcp.ResourceContents
	for _, c := range rr.Contents {
		if c.URI == uri {
			content = c
			break
		}
	}
	if content == nil {
		return nil, nil, fmt.Errorf("сервер не вернул содержимое %s", uri)
	}
	if content.Blob != nil && content.Text != "" {
		return nil, nil, fmt.Errorf("ресурс %s: сервер вернул и text, и blob — отказ", uri)
	}
	data := content.Blob
	if data == nil {
		data = []byte(content.Text)
	}
	return content, data, nil
}
