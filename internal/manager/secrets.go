package manager

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/akrhin/mcprig/internal/atomicfile"
	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/platform"
	"github.com/akrhin/mcprig/internal/safelog"
)

// Источники значения переменной, по порядку цепочки.
const (
	sourceOpenBao = "openbao"
	sourceFile    = "file"
	sourceEnv     = "env"
)

var errSecretNotFound = errors.New("секрет не найден")

// secretValidationError — ошибка входных параметров (имя или store), а не сбой
// хранилища: API отвечает на неё 400, а сбои диска/OpenBao — 500 с записью в лог.
type secretValidationError struct{ msg string }

func (e *secretValidationError) Error() string { return e.msg }

func invalidSecretf(format string, args ...any) error {
	return &secretValidationError{msg: fmt.Sprintf(format, args...)}
}

var secretNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// envFile — <dataDir>/env.json: плоский объект, только строки, 0600.
type envFile struct {
	mu     sync.Mutex
	path   string
	values map[string]string
}

func loadEnvFile(path string) (*envFile, error) {
	f := &envFile{path: path, values: map[string]string{}}
	body, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return nil, err
	}
	// Существующий env.json мог быть создан с широкими правами/DACL: секреты
	// не должны оставаться читаемыми шире владельца до следующей записи.
	if err := platform.ProtectFile(path, 0o600); err != nil {
		return nil, err
	}
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("env.json: %w", err)
	}
	for k, v := range raw {
		if s, ok := v.(string); ok {
			f.values[k] = s
		} else {
			slog.Warn("env.json: нестроковое значение пропущено", "key", safelog.Value(k), "path", safelog.Value(path))
		}
	}
	return f, nil
}

func (f *envFile) get(name string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.values[name]
	return v, ok
}

func (f *envFile) set(name, value string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	next := make(map[string]string, len(f.values)+1)
	for k, v := range f.values {
		next[k] = v
	}
	next[name] = value
	return f.commitLocked(next)
}

func (f *envFile) delete(name string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.values[name]; !ok {
		return false, nil
	}
	next := make(map[string]string, len(f.values))
	for k, v := range f.values {
		if k != name {
			next[k] = v
		}
	}
	return true, f.commitLocked(next)
}

// names — копия ключей файла: панель показывает и те, на которые уже никто не
// ссылается, иначе забыть значение можно только помня имя наизусть.
func (f *envFile) names() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, 0, len(f.values))
	for name := range f.values {
		out = append(out, name)
	}
	return out
}

// commitLocked пишет next на диск и только после успеха делает его живым
// состоянием: ошибка записи оставляет память как была, а не впереди диска.
func (f *envFile) commitLocked(next map[string]string) error {
	body, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	if err := writeAtomic(f.path, append(body, '\n')); err != nil {
		// Ошибка после rename: файл уже заменён, память обязана следовать за ним.
		if atomicfile.Committed(err) {
			f.values = next
		}
		return err
	}
	f.values = next
	return nil
}

// bao — клиент OpenBao KV v2.
type bao struct {
	addr   string
	token  string
	mount  string
	prefix string
	client *http.Client
}

func newBaoFromEnv() *bao {
	addr := envOr(os.Getenv("BAO_ADDR"), os.Getenv("OPENBAO_ADDR"))
	token := envOr(os.Getenv("BAO_TOKEN"), os.Getenv("OPENBAO_TOKEN"))
	if addr == "" || token == "" {
		return nil
	}
	return &bao{
		addr:   strings.TrimRight(addr, "/"),
		token:  token,
		mount:  envOr(os.Getenv("BAO_MOUNT"), "secret"),
		prefix: strings.Trim(envOr(os.Getenv("BAO_PREFIX"), "mcp"), "/"),
		client: newBaoClient(),
	}
}

// newBaoClient — http.Client OpenBao: редирект на другой хост и понижение
// https→http запрещены, иначе X-Vault-Token уходит чужому хосту (Go его не
// вырезает) или в открытый канал.
func newBaoClient() *http.Client {
	return &http.Client{
		Timeout: 5 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("OpenBao: слишком много редиректов — проверьте BAO_ADDR")
			}
			if len(via) == 0 {
				return nil
			}
			if req.URL.Host != via[0].URL.Host {
				return errors.New("OpenBao: редирект на другой хост запрещён — проверьте BAO_ADDR")
			}
			if (via[0].URL.Scheme == "https" || via[len(via)-1].URL.Scheme == "https") && req.URL.Scheme != "https" {
				return fmt.Errorf("OpenBao: редирект с https на %s запрещён — проверьте BAO_ADDR", req.URL.Scheme)
			}
			return nil
		},
	}
}

func (b *bao) dataURL(name string) string {
	p := b.prefix
	if p == "" {
		p = name
	} else {
		p += "/" + name
	}
	return b.addr + "/v1/" + b.mount + "/data/" + p
}

func (b *bao) metaURL(name string) string {
	p := b.prefix
	if p == "" {
		p = name
	} else {
		p += "/" + name
	}
	return b.addr + "/v1/" + b.mount + "/metadata/" + p
}

func (b *bao) do(req *http.Request) ([]byte, error) {
	req.Header.Set("X-Vault-Token", b.token)
	resp, err := b.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, errSecretNotFound
	case resp.StatusCode >= 300:
		return nil, fmt.Errorf("OpenBao: %s: %s", resp.Status, truncate(strings.TrimSpace(string(body)), 300))
	}
	return body, nil
}

func (b *bao) get(name string) (string, error) {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, b.dataURL(name), nil)
	if err != nil {
		return "", err
	}
	body, err := b.do(req)
	if err != nil {
		return "", err
	}
	var out struct {
		Data struct {
			Data map[string]any `json:"data"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return "", fmt.Errorf("OpenBao вернул не JSON: %w", err)
	}
	// Пустая строка — существующий секрет с пустым значением; «не найден» —
	// только 404 от OpenBao (b.do) или отсутствие поля value.
	v, ok := out.Data.Data["value"].(string)
	if !ok {
		return "", fmt.Errorf("секрет %s не найден: %w", name, errSecretNotFound)
	}
	return v, nil
}

func (b *bao) put(name, value string) error {
	payload, err := json.Marshal(map[string]any{"data": map[string]string{"value": value}})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, b.dataURL(name), strings.NewReader(string(payload)))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	_, err = b.do(req)
	return err
}

func (b *bao) delete(name string) (bool, error) {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodDelete, b.metaURL(name), nil)
	if err != nil {
		return false, err
	}
	_, err = b.do(req)
	if errors.Is(err, errSecretNotFound) {
		return false, nil
	}
	return err == nil, err
}

// secretCacheTTL — сколько Get держит ответ. Переменные спрашивают на каждый
// старт набора и на каждый GET /api/env, а больной OpenBao отдаёт 5 с на запрос.
const secretCacheTTL = 30 * time.Second

type secretEntry struct {
	value   string
	source  string
	expires time.Time
}

// Secrets — цепочка OpenBao → env.json → окружение процесса.
type Secrets struct {
	local     *envFile
	bao       *bao
	mu        sync.Mutex // защищает cache
	cache     map[string]secretEntry
	remoteErr atomic.Pointer[string]
}

func NewSecrets(dataDir string) (*Secrets, error) {
	f, err := loadEnvFile(filepath.Join(dataDir, "env.json"))
	if err != nil {
		return nil, err
	}
	return &Secrets{local: f, bao: newBaoFromEnv()}, nil
}

func (s *Secrets) setRemoteErr(err error, extra ...string) {
	if err == nil {
		s.remoteErr.Store(nil)
		return
	}
	if hasShortExplicit(extra...) {
		msg := shortValueRedacted
		s.remoteErr.Store(&msg)
		return
	}
	msg := err.Error()
	var secrets []string
	for _, v := range extra {
		secrets = appendScrubValue(secrets, v)
	}
	if len(secrets) > 0 {
		msg = config.ScrubSecrets(msg, secrets)
	}
	s.remoteErr.Store(&msg)
}

func (s *Secrets) RemoteError() string {
	if p := s.remoteErr.Load(); p != nil {
		return *p
	}
	return ""
}

// StoredNames — имена, сохранённые в env.json. OpenBao не перечисляем: дешёвого
// list у KV v2 нет, и придумывать его ради списка не будем.
func (s *Secrets) StoredNames() []string { return s.local.names() }

// reservedSecret: переменные самого менеджера. Их нельзя подставлять в
// сервер набора — иначе чужой конфиг унесёт пароль панели или токен OpenBao.
// Список один — config.ReservedEnvPrefixes, им же отбивается загрузка набора.
func reservedSecret(name string) bool {
	return config.ReservedEnvName(name)
}

// secretValue — значение переменной и его источник.
type secretValue struct {
	value  string
	source string
}

// Get возвращает первое найденное значение и его источник. Ответ кэшируется
// на secretCacheTTL; пустой ответ тоже — иначе отсутствующая переменная снова
// идёт в сеть на каждом старте набора.
func (s *Secrets) Get(name string) (string, string) {
	v, source, err, touched := s.lookup(name)
	s.noteRemoteErr(err, source, touched)
	return v, source
}

// noteRemoteErr: реальная ошибка OpenBao записывается; 404/отсутствие значения
// её не затирает; снимает прежнюю ошибку только успешный ответ со значением.
func (s *Secrets) noteRemoteErr(err error, source string, touched bool) {
	if !touched {
		return
	}
	if err != nil {
		s.setRemoteErr(err)
		return
	}
	if source != "" {
		s.setRemoteErr(nil)
	}
}

// secretsResolveHook — шов теста: вызывается перед Resolve и позволяет
// проверить, что успешный reload и дедлайн-отказы не ходят за секретами.
var secretsResolveHook func(names []string)

// ResolveCached отдаёт значения только из активного кэша, env.json и
// окружения процесса, не обращаясь к OpenBao. complete=false значит, что хотя бы
// одна неслужебная ссылка неизвестна и маскировать свободный текст по такому
// инвентарю нельзя.
func (s *Secrets) ResolveCached(names []string) ([]secretValue, bool) {
	out := make([]secretValue, len(names))
	complete := true
	for i, name := range names {
		if reservedSecret(name) {
			continue
		}
		if s == nil {
			complete = false
			continue
		}
		if v, source, ok := s.cached(name); ok {
			out[i] = secretValue{value: v, source: source}
			continue
		}
		if s.local != nil {
			if v, ok := s.local.get(name); ok {
				out[i] = secretValue{value: v, source: sourceFile}
				continue
			}
		}
		if v, ok := os.LookupEnv(name); ok {
			out[i] = secretValue{value: v, source: sourceEnv}
			continue
		}
		complete = false
	}
	return out, complete
}

// Resolve резолвит переменные параллельно, не больше 8 сразу, и отдаёт их в
// порядке объявленных имён. Больной OpenBao отвечает до 5 с на переменную, и
// последовательный обход растягивал старт набора и первый GET /api/env на
// минуты. remoteErr ставится в том же порядке, что и при последовательном
// обходе, поэтому его текст не зависит от того, кто ответил первым.
func (s *Secrets) Resolve(names []string) []secretValue {
	if hook := secretsResolveHook; hook != nil {
		hook(names)
	}
	out := make([]secretValue, len(names))
	errs := make([]error, len(names))
	touched := make([]bool, len(names))
	const parallel = 8
	sem := make(chan struct{}, parallel)
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, name string) {
			defer wg.Done()
			defer func() { <-sem }()
			out[i].value, out[i].source, errs[i], touched[i] = s.lookup(name)
		}(i, name)
	}
	wg.Wait()
	var firstErr error
	foundAny := false
	for i := range names {
		if !touched[i] {
			continue
		}
		if firstErr == nil && errs[i] != nil {
			firstErr = errs[i]
		}
		if errs[i] == nil && out[i].source != "" {
			foundAny = true
		}
	}
	// 404 одной переменной не затирает сбой OpenBao у другой; успешный ответ
	// со значением без реальных ошибок снимает прежний remoteErr.
	if firstErr != nil {
		s.setRemoteErr(firstErr)
	} else if foundAny {
		s.setRemoteErr(nil)
	}
	return out
}

// lookup — Get без записи remoteErr: ответ из кэша или служебная переменная
// OpenBao не спрашивают, и touched=false говорит об этом вызывающему.
func (s *Secrets) lookup(name string) (v, source string, err error, touched bool) {
	if reservedSecret(name) {
		return "", "", nil, false
	}
	if v, source, ok := s.cached(name); ok {
		return v, source, nil, false
	}
	v, source, err = s.resolve(name)
	// Ошибку OpenBao не кэшируем: иначе 30 секунд секрет «отсутствует» даже
	// после того, как хранилище вернулось.
	if err == nil {
		s.cachePut(name, secretEntry{value: v, source: source})
	}
	return v, source, err, true
}

func (s *Secrets) cached(name string) (string, string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.cache[name]
	if !ok || time.Now().After(e.expires) {
		return "", "", false
	}
	return e.value, e.source, true
}

func (s *Secrets) cachePut(name string, e secretEntry) {
	s.mu.Lock()
	if s.cache == nil {
		s.cache = map[string]secretEntry{}
	}
	e.expires = time.Now().Add(secretCacheTTL)
	s.cache[name] = e
	s.mu.Unlock()
}

func (s *Secrets) cacheDrop(name string) {
	s.mu.Lock()
	delete(s.cache, name)
	s.mu.Unlock()
}

// resolve идёт по цепочке OpenBao → env.json → окружение. Ошибка OpenBao
// возвращается текстом: это сбой, а не «нет секрета», и такой ответ не
// кэшируется.
func (s *Secrets) resolve(name string) (string, string, error) {
	var remoteErr error
	if s.bao != nil {
		v, err := s.bao.get(name)
		switch {
		case err == nil:
			return v, sourceOpenBao, nil
		case errors.Is(err, errSecretNotFound):
		default:
			remoteErr = err
		}
	}
	if v, ok := s.local.get(name); ok {
		return v, sourceFile, remoteErr
	}
	if v, ok := os.LookupEnv(name); ok {
		return v, sourceEnv, remoteErr
	}
	return "", "", remoteErr
}

// Set пишет в явный store или в первый доступный (OpenBao, если настроен).
func (s *Secrets) Set(name, value, store string) (string, error) {
	if !secretNameRe.MatchString(name) {
		return "", invalidSecretf("переменная %q: имя должно быть вида A-Za-z_", name)
	}
	defer s.cacheDrop(name)
	if store == "" {
		if s.bao != nil {
			store = sourceOpenBao
		} else {
			store = sourceFile
		}
	}
	switch storeName(store) {
	case sourceOpenBao:
		if s.bao == nil {
			return "", invalidSecretf("OpenBao не настроен: нужны BAO_ADDR и BAO_TOKEN")
		}
		if err := s.bao.put(name, value); err != nil {
			s.setRemoteErr(err, value)
			return "", err
		}
		s.setRemoteErr(nil)
		return sourceOpenBao, nil
	case sourceFile:
		return sourceFile, s.local.set(name, value)
	default:
		return "", invalidSecretf("store: допустимо local или openbao")
	}
}

// storeName — контракт TS-эталона называет файл `local`, наш источник — `file`.
func storeName(store string) string {
	if store == "local" {
		return sourceFile
	}
	return store
}

// DeleteFrom удаляет секрет из указанного store и говорит, откуда значение
// ушло, а также возвращает прежнее значение — для маскировки эха в ошибке
// OpenBao/диска (OpenBao-only секрет envSecrets ещё не знает).
// Пустой store значит «удалить секрет отовсюду»: сначала OpenBao, затем
// env.json. Копию в env.json убираем и после успешного OpenBao: иначе Get
// снова находит секрет в файле и «удалённая» переменная возвращается.
func (s *Secrets) DeleteFrom(name, store string) (bool, string, string, error) {
	if !secretNameRe.MatchString(name) {
		return false, "", "", invalidSecretf("переменная %q: имя должно быть вида A-Za-z_", name)
	}
	defer s.cacheDrop(name)
	if store == "" {
		return s.deleteDefault(name)
	}
	switch storeName(store) {
	case sourceOpenBao:
		if s.bao == nil {
			return false, "", "", invalidSecretf("OpenBao не настроен: нужны BAO_ADDR и BAO_TOKEN")
		}
		value, _ := s.bao.get(name)
		removed, err := s.bao.delete(name)
		if err != nil {
			s.setRemoteErr(err, value)
			return false, "", value, err
		}
		s.setRemoteErr(nil)
		return removed, sourceOpenBao, value, nil
	case sourceFile:
		value, _ := s.local.get(name)
		removed, err := s.local.delete(name)
		return removed, sourceFile, value, err
	default:
		return false, "", "", invalidSecretf("store: допустимо local или openbao")
	}
}

func (s *Secrets) deleteDefault(name string) (bool, string, string, error) {
	source := ""
	value := ""
	if s.bao != nil {
		baoValue, _ := s.bao.get(name)
		removed, err := s.bao.delete(name)
		if err != nil {
			s.setRemoteErr(err, baoValue)
			return false, "", baoValue, err
		}
		s.setRemoteErr(nil)
		if removed {
			source = sourceOpenBao
			value = baoValue
		}
	}
	fileValue, _ := s.local.get(name)
	fileRemoved, err := s.local.delete(name)
	if err == nil || atomicfile.Committed(err) {
		if source == "" && fileRemoved {
			source = sourceFile
			value = fileValue
		}
	}
	if err != nil {
		if value == "" {
			value = fileValue
		}
		return source != "", source, value, err
	}
	return source != "", source, value, nil
}

// truncate cuts at the last rune that fits, so a multi-byte character is never
// split in half (the panel renders these strings as UTF-8 JSON).
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

func envOr(v, def string) string {
	if v != "" {
		return v
	}
	return def
}
