package registry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/akrhin/mcprig/internal/atomicfile"
	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/safepath"
)

// Store is the manager registry. Every exported method takes the lock, so the
// HTTP layer may call it from concurrent handlers.
type Store struct {
	mu           sync.Mutex
	dir          string
	path         string
	data         Data
	dropped      []string
	nextInstance uint64
	// pendingIDs/pendingPorts резервируют проверенные id и порт на время
	// beforePublish (очистка каталога идёт вне Store.mu, но публикация
	// видит кандидата занятым).
	pendingIDs   map[string]bool
	pendingPorts map[int]bool
}

// Open reads <dir>/registry.json. A missing file starts an empty registry; an
// unparsable one is renamed to registry.json.corrupt-<unix> and replaced with
// an empty one. An empty registry is filled from MANAGER_SEED_FILE when set.
func Open(dir string) (*Store, error) {
	s := &Store{dir: dir, path: filepath.Join(dir, RegistryFile)}
	first, _ := PortRange()
	s.data = Data{Version: 1, NextPort: first}

	raw, readErr := os.ReadFile(s.path)
	switch {
	case readErr == nil:
		var data Data
		if uerr := json.Unmarshal(raw, &data); uerr != nil {
			backup := fmt.Sprintf("%s.corrupt-%d", s.path, time.Now().Unix())
			if rerr := os.Rename(s.path, backup); rerr != nil {
				return nil, fmt.Errorf("реестр %s не разобран: %w. Отложить файл не удалось: %w", s.path, uerr, rerr)
			}
			// Файл отложен, реестр пуст: без записи в Dropped() владелец видит
			// «всё пропало» и пересоздаёт наборы с новыми ключами поверх живых
			// клиентов. Содержимое не разобрать, поэтому счёт наборов — по
			// каталогам, оставшимся на диске.
			lost := 0
			if ents, derr := os.ReadDir(filepath.Join(dir, "sets")); derr == nil {
				lost = len(ents)
			}
			s.dropped = append(s.dropped, fmt.Sprintf(
				"реестр %s не разобран (%v), отложен в %s: наборы и серверы потеряны, каталогов наборов на диске %d, байт %d",
				s.path, uerr, backup, lost, len(raw)))
		} else {
			s.data = data
			s.validateProfiles(raw)
			s.normalize()
			// Persist normalization once, so a migrated legacy key keeps its
			// createdAt instead of being rebuilt on every start.
			canon, merr := marshalData(s.data)
			if merr != nil {
				return nil, merr
			}
			if !bytes.Equal(bytes.TrimSpace(raw), bytes.TrimSpace(canon)) {
				if serr := s.saveOpen(); serr != nil {
					return nil, serr
				}
			}
		}
	case errors.Is(readErr, fs.ErrNotExist):
		// Fresh registry, no file yet.
	default:
		return nil, readErr
	}

	if len(s.data.Servers) == 0 && len(s.data.Sets) == 0 {
		if seed := os.Getenv("MANAGER_SEED_FILE"); seed != "" {
			body, err := os.ReadFile(seed) //nolint:gosec // G703: путь сида задаёт администратор через MANAGER_SEED_FILE
			if err != nil {
				return nil, fmt.Errorf("сид %s: %w", seed, err)
			}
			if err := s.applySeed(body); err != nil {
				return nil, fmt.Errorf("сид %s: %w", seed, err)
			}
			if err := s.saveOpen(); err != nil {
				return nil, err
			}
		}
	}
	return s, nil
}

// normalize repairs the invariants of a loaded file; it is called before the
// store is shared, so no locking is needed.
func (s *Store) normalize() {
	if s.data.Version == 0 {
		s.data.Version = 1
	}
	if first, last := PortRange(); s.data.NextPort < first || s.data.NextPort > last {
		s.data.NextPort = first
	}
	servers := make([]Server, 0, len(s.data.Servers))
	for _, srv := range s.data.Servers {
		if srv == nil {
			continue
		}
		if srv.Transport == "" {
			if srv.URL != "" {
				srv.Transport = config.TransportHTTP
			} else {
				srv.Transport = config.TransportStdio
			}
		}
		servers = append(servers, srv)
	}
	s.data.Servers = servers

	now := time.Now().UTC().Format(time.RFC3339)
	sets := make([]*Set, 0, len(s.data.Sets))
	for _, set := range s.data.Sets {
		if set == nil {
			continue
		}
		// id попадает в путь sets/<id>/servers.json: битый id отбрасывает
		// запись целиком, но не роняет загрузку остальных.
		if !safepath.Name(set.ID) {
			s.dropped = append(s.dropped, fmt.Sprintf("id набора %q не подходит под шаблон [a-z0-9][a-z0-9_-]{0,63}", set.ID))
			continue
		}
		if set.Name == "" {
			set.Name = set.ID
		}
		if set.Skills != nil {
			if msg := config.SetSkillsDirProblem(set.Skills.Dir); msg != "" {
				s.dropped = append(s.dropped, fmt.Sprintf("skills.dir набора %q отброшен: %s", set.ID, msg))
				set.Skills.Dir = ""
				if set.Skills.Enabled == nil {
					set.Skills = nil
				}
			}
		}
		set.Keys = normalizeKeys(set.Keys, set.Token, now)
		set.Token = activeToken(set.Keys)
		// Реестр до появления поля: токен досоздаётся один раз и сохраняется
		// канонической записью Open, поэтому перезапуск его не меняет.
		set.ServiceToken = strings.TrimSpace(set.ServiceToken)
		if set.ServiceToken == "" {
			set.ServiceToken = randomHex(24)
		}
		s.nextInstance++
		set.Instance = s.nextInstance
		sets = append(sets, set)
	}
	s.data.Sets = sets
}

// validateProfiles re-checks every set's profiles block against the raw file.
// The lenient unmarshal into Set loses an unknown key — "denny" leaves a valid
// empty profile, and normalization would then write that loss back, silently
// turning a typo into "allow everything". A block that fails strict parsing is
// dropped whole and reported: keys still naming it are refused, not freed.
func (s *Store) validateProfiles(raw []byte) {
	var shape struct {
		Sets []struct {
			ID       string          `json:"id"`
			Profiles json.RawMessage `json:"profiles"`
		} `json:"sets"`
	}
	if err := json.Unmarshal(raw, &shape); err != nil {
		return
	}
	bad := make(map[string]string, len(shape.Sets))
	for _, one := range shape.Sets {
		if _, err := config.ParseProfiles(one.Profiles); err != nil {
			bad[one.ID] = err.Error()
		}
	}
	if len(bad) == 0 {
		return
	}
	for _, set := range s.data.Sets {
		reason, ok := bad[set.ID]
		if !ok {
			continue
		}
		set.Profiles = nil
		s.dropped = append(s.dropped, fmt.Sprintf("profiles набора %q отброшены: %s", set.ID, reason))
	}
}

// Dropped возвращает записи, отброшенные при загрузке (битые id наборов),
// с причиной. Реестр при этом не падает — отчёт только для лога вызывающего.
func (s *Store) Dropped() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.dropped...)
}

// applySeed fills an empty registry from the token-free seed format.
func (s *Store) applySeed(body []byte) error {
	var seed struct {
		Servers []json.RawMessage `json:"servers"`
		Sets    []json.RawMessage `json:"sets"`
	}
	if err := json.Unmarshal(body, &seed); err != nil {
		return fmt.Errorf("не разобран: %w", err)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	for _, raw := range seed.Servers {
		in, err := decodeObject(raw)
		if err != nil {
			return fmt.Errorf("сервер: %w", err)
		}
		name, err := requiredString(in, "name")
		if err != nil {
			return fmt.Errorf("сервер: %w", err)
		}
		if s.serverLocked(name) != nil {
			continue
		}
		srv, err := parseServer(name, in)
		if err != nil {
			return fmt.Errorf("сервер %s: %w", name, err)
		}
		s.data.Servers = append(s.data.Servers, srv)
	}
	for _, raw := range seed.Sets {
		in, err := decodeObject(raw)
		if err != nil {
			return fmt.Errorf("набор: %w", err)
		}
		// Сид повторяет форму servers.json, где requestTimeout и healthMonitor
		// пишет менеджер: константы здесь игнорируем, проверка API остаётся.
		delete(in, "requestTimeout")
		delete(in, "healthMonitor")
		set, err := s.buildSet(nil, in)
		if err != nil {
			return err
		}
		// resume buildSet не читает: в сиде он приходит тем же полем, что в API.
		if resume, present, err := strictBool(in, "resume"); err != nil {
			return fmt.Errorf("набор %s: %w", set.ID, err)
		} else if present {
			set.Resume = resume
		}
		if s.setLocked(set.ID) != nil {
			continue
		}
		if !set.Open {
			// The seed carries no tokens: issue a fresh one, except for an
			// open set, which runs without a key.
			set.Keys = []Key{newKey(now)}
			set.Token = set.Keys[0].Token
		}
		s.nextInstance++
		set.Instance = s.nextInstance
		s.data.Sets = append(s.data.Sets, set)
	}
	return nil
}

func marshalData(data Data) ([]byte, error) {
	body, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(body, '\n'), nil
}

// saveLocked writes the live state; used where the state is already final
// (Open normalization, seeding). An error after rename already
// replaced the file: it is wrapped so callers can tell a durability failure
// from a write that never happened.
func (s *Store) saveLocked() error {
	body, err := marshalData(s.data)
	if err != nil {
		return err
	}
	if err := s.writeLocked(body); err != nil {
		if atomicfile.Committed(err) {
			return fmt.Errorf("реестр записан на диск, но durability не подтверждена: %w", err)
		}
		return err
	}
	return nil
}

// saveOpen persists Open normalization/seeding: a committed write is already on
// disk, so log the durability warning and let Open continue.
func (s *Store) saveOpen() error {
	if err := s.saveLocked(); err != nil {
		if atomicfile.Committed(err) {
			slog.Warn("реестр записан без подтверждения durability", "path", s.path, "err", err)
			return nil
		}
		return err
	}
	return nil
}

// commitLockedOutcome persists next and makes it live after rename: a
// pre-commit error leaves memory unchanged; a post-commit durability failure
// already replaced the file, so memory follows the disk and the failure is
// returned as a separate warning, never as an error that discards the change.
func (s *Store) commitLockedOutcome(next Data) (warning, err error) {
	body, err := marshalData(next)
	if err != nil {
		return nil, err
	}
	if err := s.writeLocked(body); err != nil {
		if atomicfile.Committed(err) {
			s.data = next
			return fmt.Errorf("реестр записан на диск, но durability не подтверждена: %w", err), nil
		}
		return nil, err
	}
	s.data = next
	return nil, nil
}

// commitLocked persists next and only then makes it the live state: an error
// before rename leaves memory as it was, never ahead of disk. An error after
// rename (durability) already replaced the file, so memory follows the disk
// and is returned as an error for callers that do not split warnings.
func (s *Store) commitLocked(next Data) error {
	warning, err := s.commitLockedOutcome(next)
	if err != nil {
		return err
	}
	return warning
}

// writeAtomic — точка подмены для теста сбоя durability после rename.
var writeAtomic = atomicfile.Write

// SetWriteAtomicForTest — шов для тестов других пакетов (manager): подменяет
// запись файлов реестра и возвращает восстановление. Не для production;
// тесты, использующие его, должны идти последовательно.
func SetWriteAtomicForTest(fn func(path string, body []byte) error) func() {
	prev := writeAtomic
	writeAtomic = fn
	return func() { writeAtomic = prev }
}

// writeLocked writes bytes atomically, keeps the previous version in
// registry.json.bak and never leaves a partial registry.json behind.
func (s *Store) writeLocked(body []byte) error {
	if old, err := os.ReadFile(s.path); err == nil {
		if err := writeAtomic(s.path+".bak", old); err != nil {
			// rename .bak уже прошёл: это не повод отказывать основной записи,
			// её fsync каталога синхронизирует и резервную копию.
			if !atomicfile.Committed(err) {
				return fmt.Errorf("резервная копия реестра: %w", err)
			}
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return writeAtomic(s.path, body)
}

// clone copies the slice headers, so a mutation of the copy cannot reach the
// live state. The entries themselves are never mutated in place.
func (d Data) clone() Data {
	d.Servers = append([]Server(nil), d.Servers...)
	d.Sets = append([]*Set(nil), d.Sets...)
	return d
}

// Servers returns a copy of the server list.
func (s *Store) Servers() []Server {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Server(nil), s.data.Servers...)
}

// Server returns the named server, or nil.
func (s *Store) Server(name string) Server {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.serverLocked(name)
}

func (s *Store) serverLocked(name string) Server {
	if i := s.serverIndexLocked(name); i >= 0 {
		return s.data.Servers[i]
	}
	return nil
}

func (s *Store) serverIndexLocked(name string) int {
	for i, srv := range s.data.Servers {
		if srv.Name == name {
			return i
		}
	}
	return -1
}

// removeAt drops element i and copies the rest, so the result never aliases in.
func removeAt[T any](in []T, i int) []T {
	out := make([]T, 0, len(in)-1)
	out = append(out, in[:i]...)
	return append(out, in[i+1:]...)
}

// AddServer validates and stores one server entry given as a JSON object.
func (s *Store) AddServer(raw json.RawMessage) (Server, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	in, err := decodeObject(raw)
	if err != nil {
		return nil, err
	}
	name, err := requiredString(in, "name")
	if err != nil {
		return nil, err
	}
	if s.serverLocked(name) != nil {
		return nil, fmt.Errorf("сервер %s уже есть", name)
	}
	// Маска "***" значит «оставить сохранённое»: у нового сервера сохранённого
	// нет, и ключ с маской отбрасывается, а не становится паролем.
	for k, v := range in {
		in[k] = keepMaskedValues(nil, k, v)
	}
	srv, err := parseServer(name, in)
	if err != nil {
		return nil, err
	}
	next := s.data.clone()
	next.Servers = append(next.Servers, srv)
	if err := s.commitLocked(next); err != nil {
		return nil, err
	}
	return srv, nil
}

// UpdateServer applies a partial patch; the name never changes.
func (s *Store) UpdateServer(name string, patch json.RawMessage) (Server, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur := s.serverLocked(name)
	if cur == nil {
		return nil, fmt.Errorf("сервер %s не найден", name)
	}
	in, err := decodeObject(patch)
	if err != nil {
		return nil, err
	}
	merged, err := mergeServer(cur, in)
	if err != nil {
		return nil, err
	}
	srv, err := parseServer(name, merged)
	if err != nil {
		return nil, err
	}
	next := s.data.clone()
	next.Servers[s.serverIndexLocked(name)] = srv
	if err := s.commitLocked(next); err != nil {
		return nil, err
	}
	return srv, nil
}

// DeleteServer removes a server and every reference to it from the sets. A set
// left without servers stays: an empty set is a legal state (decision 0004).
func (s *Store) DeleteServer(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.serverIndexLocked(name)
	if idx < 0 {
		return fmt.Errorf("сервер %s не найден", name)
	}
	next := s.data.clone()
	next.Servers = removeAt(next.Servers, idx)
	for i, set := range next.Sets {
		kept := make([]string, 0, len(set.Servers))
		for _, serverName := range set.Servers {
			if serverName != name {
				kept = append(kept, serverName)
			}
		}
		if len(kept) == len(set.Servers) {
			continue
		}
		cp := *set
		cp.Servers = kept
		next.Sets[i] = &cp
	}
	return s.commitLocked(next)
}

// Sets returns a snapshot of the set list; callers never get live pointers.
func (s *Store) Sets() []*Set {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*Set, 0, len(s.data.Sets))
	for _, set := range s.data.Sets {
		out = append(out, set.snapshot())
	}
	return out
}

// Set returns a snapshot of the set with this id, or nil.
func (s *Store) Set(id string) *Set {
	s.mu.Lock()
	defer s.mu.Unlock()
	if set := s.setLocked(id); set != nil {
		return set.snapshot()
	}
	return nil
}

// SnapshotContext reads a set snapshot together with the server list from one
// Store.mu acquisition, bounded by ctx: a slow writer cannot hold an API
// operation past its deadline and the set/servers pair stays consistent.
func (s *Store) SnapshotContext(ctx context.Context, id string) (*Set, []Server, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		if s.mu.TryLock() {
			var out *Set
			if set := s.setLocked(id); set != nil {
				out = set.snapshot()
			}
			servers := make([]Server, len(s.data.Servers))
			copy(servers, s.data.Servers)
			s.mu.Unlock()
			return out, servers, nil
		}
		select {
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		case <-ticker.C:
		}
	}
}

// SetContext is Set with a bounded wait for the store mutex: if another
// operation holds Store.mu past ctx's deadline it returns ctx.Err() instead of
// blocking an API request beyond its operation budget.
func (s *Store) SetContext(ctx context.Context, id string) (*Set, error) {
	set, _, err := s.SnapshotContext(ctx, id)
	return set, err
}

// snapshot copies the mutable parts of a set, so a caller cannot write back
// into registry state through the returned pointer. Profiles, the rate limit
// and Notify are maps or pointers: a shallow copy would let a handler edit the
// store's state past the lock.
func (set *Set) snapshot() *Set {
	cp := *set
	cp.Servers = append([]string(nil), set.Servers...)
	cp.Keys = append([]Key(nil), set.Keys...)
	if set.Notify != nil {
		n := *set.Notify
		cp.Notify = &n
	}
	if set.RateLimit != nil {
		rl := *set.RateLimit
		if set.RateLimit.PerTool != nil {
			rl.PerTool = make(map[string]config.RateLimit, len(set.RateLimit.PerTool))
			for name, limit := range set.RateLimit.PerTool {
				rl.PerTool[name] = limit
			}
		}
		cp.RateLimit = &rl
	}
	if set.Profiles != nil {
		cp.Profiles = make(map[string]*config.Profile, len(set.Profiles))
		for name, profile := range set.Profiles {
			if profile == nil {
				cp.Profiles[name] = nil
				continue
			}
			p := *profile
			p.Deny = append([]string(nil), profile.Deny...)
			p.Allow = append([]string(nil), profile.Allow...)
			cp.Profiles[name] = &p
		}
	}
	return &cp
}

func (s *Store) setLocked(id string) *Set {
	if i := s.setIndexLocked(id); i >= 0 {
		return s.data.Sets[i]
	}
	return nil
}

func (s *Store) setIndexLocked(id string) int {
	for i, set := range s.data.Sets {
		if set.ID == id {
			return i
		}
	}
	return -1
}

// AddSet validates and stores one set, allocating a port and an initial key
// unless the set is open.
func (s *Store) AddSet(raw json.RawMessage) (*Set, error) {
	return s.AddSetAfter(raw, nil)
}

// reserveLocked marks a validated id and port pending while beforePublish runs
// outside Store.mu; concurrent creates/updates treat them as occupied.
func (s *Store) reserveLocked(id string, port int) {
	if s.pendingIDs == nil {
		s.pendingIDs = make(map[string]bool)
	}
	if s.pendingPorts == nil {
		s.pendingPorts = make(map[int]bool)
	}
	s.pendingIDs[id] = true
	s.pendingPorts[port] = true
}

func (s *Store) releaseLocked(id string, port int) {
	delete(s.pendingIDs, id)
	delete(s.pendingPorts, port)
}

// AddSetAfter validates the request and reserves the validated id and port,
// then runs beforePublish WITHOUT holding Store.mu (recursive directory
// cleanup must not block registry reads, reloads or key revokes of other sets).
// After a successful callback it re-checks registry conflicts under the lock
// and publishes atomically. A beforePublish error is returned unchanged and
// stores nothing; the manager uses it to remove leftovers of a deleted set
// without touching them when the new request would be rejected.
func (s *Store) AddSetAfter(raw json.RawMessage, beforePublish func(*Set) error) (*Set, error) {
	s.mu.Lock()
	in, err := decodeObject(raw)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	set, err := s.buildSet(nil, in)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	if s.setLocked(set.ID) != nil || s.pendingIDs[set.ID] {
		s.mu.Unlock()
		return nil, fmt.Errorf("набор %s уже есть", set.ID)
	}
	// Явный порт проверяем в системе и при создании: иначе набор запишется и
	// упадёт на старте.
	if raw, ok := in["port"]; ok && !isNull(raw) && portBusy(set.Port) {
		s.mu.Unlock()
		return nil, fmt.Errorf("порт %d занят процессом — выберите другой", set.Port)
	}
	if beforePublish != nil {
		s.reserveLocked(set.ID, set.Port)
		s.mu.Unlock()
		var cbErr error
		func() {
			defer func() {
				if r := recover(); r != nil {
					s.mu.Lock()
					s.releaseLocked(set.ID, set.Port)
					s.mu.Unlock()
					panic(r)
				}
			}()
			cbErr = beforePublish(set)
		}()
		s.mu.Lock()
		s.releaseLocked(set.ID, set.Port)
		if cbErr != nil {
			s.mu.Unlock()
			return nil, cbErr
		}
		// Пока шла очистка, другой писатель мог занять id/порт, удалить сервер
		// или занять порт процессом: публикуем только после повторной проверки.
		if s.setLocked(set.ID) != nil {
			s.mu.Unlock()
			return nil, fmt.Errorf("набор %s уже есть", set.ID)
		}
		for _, other := range s.data.Sets {
			if other.Port == set.Port {
				s.mu.Unlock()
				return nil, busyErr{fmt.Sprintf("порт %d занят набором %s", set.Port, other.ID)}
			}
		}
		var missing []string
		for _, name := range set.Servers {
			if s.serverLocked(name) == nil {
				missing = append(missing, name)
			}
		}
		if len(missing) > 0 {
			s.mu.Unlock()
			return nil, invalidf("в реестре нет серверов: %s", strings.Join(missing, ", "))
		}
		if portBusy(set.Port) {
			s.mu.Unlock()
			return nil, busyErr{fmt.Sprintf("порт %d занят процессом — выберите другой", set.Port)}
		}
	}
	unlocked := false
	unlock := func() {
		if !unlocked {
			unlocked = true
			s.mu.Unlock()
		}
	}
	defer unlock()
	if !set.Open {
		set.Keys = []Key{newKey(time.Now().UTC().Format(time.RFC3339))}
		set.Token = set.Keys[0].Token
	}
	s.nextInstance++
	set.Instance = s.nextInstance
	next := s.data.clone()
	next.Sets = append(next.Sets, set)
	next.NextPort = nextPort(set.Port)
	if err := s.commitLocked(next); err != nil {
		return nil, err
	}
	unlock()
	return set, nil
}

// UpdateSet applies a partial patch; the id never changes and keys are managed
// only through IssueKey and RevokeKey.
func (s *Store) UpdateSet(id string, patch json.RawMessage) (*Set, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.setIndexLocked(id)
	if idx < 0 {
		return nil, fmt.Errorf("набор %s не найден", id)
	}
	in, err := decodeObject(patch)
	if err != nil {
		return nil, err
	}
	set, err := s.buildSet(s.data.Sets[idx], in)
	if err != nil {
		return nil, err
	}
	next := s.data.clone()
	next.Sets[idx] = set
	if err := s.commitLocked(next); err != nil {
		return nil, err
	}
	return set, nil
}

// SetResume включает и выключает подъём набора после рестарта сервиса.
// Отдельный метод, потому что buildSet правки набора resume не читает.
func (s *Store) SetResume(id string, v bool) error {
	return s.mutateSet(id, func(set *Set) { set.Resume = v })
}

// SetLastState записывает, работал ли набор при остановке менеджера. Узкая
// правка без buildSet: проверять порт и ключи на каждом старте и остановке
// незачем, а старый порт вне диапазона не должен запрещать запись.
func (s *Store) SetLastState(id, state string) error {
	return s.mutateSet(id, func(set *Set) { set.LastState = state })
}

// mutateSet меняет одно поле набора, не трогая остальные.
func (s *Store) mutateSet(id string, fn func(*Set)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.setIndexLocked(id)
	if idx < 0 {
		return fmt.Errorf("набор %s не найден", id)
	}
	cp := *s.data.Sets[idx]
	fn(&cp)
	next := s.data.clone()
	next.Sets[idx] = &cp
	return s.commitLocked(next)
}

// DeleteSet removes a set.
func (s *Store) DeleteSet(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.setIndexLocked(id)
	if idx < 0 {
		return fmt.Errorf("набор %s не найден", id)
	}
	next := s.data.clone()
	next.Sets = removeAt(next.Sets, idx)
	return s.commitLocked(next)
}

// IssueKey adds an active key and returns its plaintext token; earlier keys
// stay valid. profile names one of the set's profiles; empty leaves the key
// unrestricted. More than MaxActiveKeys active keys is refused: revoke one
// first.
func (s *Store) IssueKey(setID, profile, label string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	set := s.setLocked(setID)
	if set == nil {
		return "", fmt.Errorf("набор %s не найден", setID)
	}
	if n := activeKeyCount(set.Keys); n >= MaxActiveKeys {
		return "", fmt.Errorf("у набора %s уже %d действующих ключей — отзовите лишний", setID, n)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	keys := make([]Key, len(set.Keys), len(set.Keys)+1)
	copy(keys, set.Keys)
	key := newKey(now)
	key.Profile = strings.TrimSpace(profile)
	key.Label = strings.TrimSpace(label)
	// note — прежнее имя подписи: старый бинарь читает только его.
	key.Note = key.Label
	keys = append(keys, key)
	cp := *set
	cp.Keys = keys
	cp.Token = activeToken(keys)
	next := s.data.clone()
	next.Sets[s.setIndexLocked(setID)] = &cp
	if err := s.commitLocked(next); err != nil {
		return "", err
	}
	return key.Token, nil
}

// RevokeKey revokes one key and reports how many active keys are left; zero
// leaves the set without a token, and the caller stops it. A post-commit
// durability failure is returned as an error here; callers that must still
// apply the revocation use RevokeKeyWithWarning.
func (s *Store) RevokeKey(setID, keyID string) (remaining int, err error) {
	remaining, warning, err := s.RevokeKeyWithWarning(setID, keyID)
	if err != nil {
		return 0, err
	}
	if warning != nil {
		return remaining, warning
	}
	return remaining, nil
}

// RevokeKeyWithWarning revokes one key and separates the pre-commit error
// (nothing changed, memory and disk consistent) from a post-commit durability
// warning (file and memory already reflect the revocation; the caller must
// deliver the new key list or stop the set before reporting the warning).
func (s *Store) RevokeKeyWithWarning(setID, keyID string) (remaining int, warning, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	set := s.setLocked(setID)
	if set == nil {
		return 0, nil, fmt.Errorf("набор %s не найден", setID)
	}
	idx := -1
	for i, key := range set.Keys {
		if key.ID == keyID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return 0, nil, fmt.Errorf("нет ключа %s у набора %s", keyID, setID)
	}
	keys := make([]Key, len(set.Keys))
	copy(keys, set.Keys)
	if keys[idx].RevokedAt == "" {
		keys[idx].RevokedAt = time.Now().UTC().Format(time.RFC3339)
	}
	remaining = activeKeyCount(keys)
	cp := *set
	cp.Keys = keys
	cp.Token = activeToken(keys)
	next := s.data.clone()
	next.Sets[s.setIndexLocked(setID)] = &cp
	warning, err = s.commitLockedOutcome(next)
	if err != nil {
		return 0, nil, err
	}
	return remaining, warning, nil
}

// SetKeyNote writes the key's label. An empty string clears it. The owner sees
// it in /api/sets, and the set sees it in the statistics client label, so the
// caller applies the change.
func (s *Store) SetKeyNote(setID, keyID, note string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	set := s.setLocked(setID)
	if set == nil {
		return fmt.Errorf("набор %s не найден", setID)
	}
	idx := -1
	for i, key := range set.Keys {
		if key.ID == keyID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("нет ключа %s у набора %s", keyID, setID)
	}
	keys := make([]Key, len(set.Keys))
	copy(keys, set.Keys)
	keys[idx].Label = note
	keys[idx].Note = note
	cp := *set
	cp.Keys = keys
	next := s.data.clone()
	next.Sets[s.setIndexLocked(setID)] = &cp
	return s.commitLocked(next)
}

// allocPortLocked picks a free port without changing the live state.
func (s *Store) allocPortLocked() (int, error) {
	first, last := PortRange()
	used := make(map[int]bool, len(s.data.Sets)+len(s.pendingPorts))
	for _, set := range s.data.Sets {
		used[set.Port] = true
	}
	for port := range s.pendingPorts {
		used[port] = true
	}
	start := s.data.NextPort
	if start < first || start > last {
		start = first
	}
	for port := start; port <= last; port++ {
		if !used[port] && !portBusy(port) {
			return port, nil
		}
	}
	for port := first; port < start; port++ {
		if !used[port] && !portBusy(port) {
			return port, nil
		}
	}
	return 0, fmt.Errorf("свободных портов в диапазоне %d–%d нет — освободите порт или смените диапазон", first, last)
}

// portProbe — адрес, бинд на который проверяет portBusy.
type portProbe struct {
	network string
	addr    string
}

// portProbeAddrs — все адреса, на которых порт мог занять слушатель: wildcard,
// loopback и локальные unicast-адреса интерфейсов. На macOS и Windows бинд
// 0.0.0.0 не конфликтует со слушателем на конкретном адресе, поэтому одной
// wildcard-пробы мало.
func portProbeAddrs() []portProbe {
	probes := []portProbe{
		{"tcp4", "0.0.0.0"},
		{"tcp6", "::"},
		{"tcp4", "127.0.0.1"},
		{"tcp6", "::1"},
	}
	seen := make(map[string]bool, len(probes))
	for _, p := range probes {
		seen[p.network+"|"+p.addr] = true
	}
	ifaces, err := net.InterfaceAddrs()
	if err != nil {
		return probes
	}
	for _, raw := range ifaces {
		ipNet, ok := raw.(*net.IPNet)
		if !ok {
			continue
		}
		ip := ipNet.IP
		if ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() {
			continue
		}
		network := "tcp6"
		if v4 := ip.To4(); v4 != nil {
			ip = v4
			network = "tcp4"
		}
		addr := ip.String()
		key := network + "|" + addr
		if seen[key] {
			continue
		}
		seen[key] = true
		probes = append(probes, portProbe{network, addr})
	}
	return probes
}

// listenProbe — проба биндом: вынесена в переменную, чтобы тест мог проверить
// обход адресов на семантике wildcard, которой нет на Linux.
var listenProbe = func(network, address string) (net.Listener, error) {
	return (&net.ListenConfig{}).Listen(context.Background(), network, address)
}

// portBusy — порт занят в системе, а не только в реестре. Между проверкой и
// стартом набора порт может занять кто-то ещё — тогда start вернёт «порт занят»,
// это осознанно.
//
// Набор слушает wildcard, поэтому проверяется каждая локальная точка бинда:
// слушатель на 127.0.0.1 или на адресе интерфейса занимает порт так же, как
// wildcard.
func portBusy(port int) bool {
	return portBusyWith(port, portProbeAddrs(), listenProbe)
}

func portBusyWith(port int, probes []portProbe, listen func(network, address string) (net.Listener, error)) bool {
	portStr := strconv.Itoa(port)
	for _, p := range probes {
		ln, err := listen(p.network, net.JoinHostPort(p.addr, portStr))
		if err == nil {
			if ln != nil {
				_ = ln.Close()
			}
			continue
		}
		// Ошибка не «занято» (нет IPv6, адрес интерфейса исчез) — этот адрес
		// не проверяем, а не считаем порт свободным или занятым целиком.
		if addrInUse(err) {
			return true
		}
	}
	return false
}

func nextPort(port int) int {
	first, last := PortRange()
	if port >= last {
		return first
	}
	return port + 1
}

// PublicSet is the token-free view of a set for HTTP clients.
func PublicSet(set *Set) PublicSetEntry {
	// Контракт обещает массивы: null у пустого набора ломает клиентов.
	out := PublicSetEntry{
		ID:          set.ID,
		Name:        set.Name,
		Description: set.Description,
		Servers:     append([]string{}, set.Servers...),
		Port:        set.Port,
		KeyPrefix:   keyPrefix(set.Keys),
		Autostart:   set.Autostart,
		Resume:      set.Resume,
		Open:        set.Open,
		Prewarm:     set.Prewarm == nil || *set.Prewarm,
		IdleTimeout: set.IdleTimeout,
	}
	out.Keys = make([]PublicKey, 0, len(set.Keys))
	for _, key := range set.Keys {
		out.Keys = append(out.Keys, PublicKey{
			ID:        key.ID,
			CreatedAt: key.CreatedAt,
			RevokedAt: key.RevokedAt,
			Label:     key.Label,
			Note:      key.Label,
			Profile:   key.Profile,
		})
	}
	for name := range set.Profiles {
		out.Profiles = append(out.Profiles, name)
	}
	sort.Strings(out.Profiles)
	// rerank_key — секрет как токен ключа: в реестре он хранится, наружу
	// уходит под маской. Правка набора, вернувшая маску, оставляет сохранённый
	// ключ (см. buildSet), так что звёздочки в реестр не попадают.
	if set.Search != nil {
		sc := *set.Search
		if sc.RerankKey != "" {
			sc.RerankKey = "***"
		}
		out.Search = &sc
	}
	if set.Skills != nil {
		sk := *set.Skills
		out.Skills = &sk
	}
	return out
}
