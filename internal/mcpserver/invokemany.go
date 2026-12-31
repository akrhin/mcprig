package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

const (
	// maxFanOut caps one invoke_many request: a larger batch belongs in several
	// requests, where the caller can react to failures halfway.
	maxFanOut = 8
	// maxPerServer bounds simultaneous calls to one downstream inside a fan-out:
	// eight at once made a single downstream drop the whole batch.
	maxPerServer = 4
)

type invokeManyInput struct {
	Calls []json.RawMessage `json:"calls"`
	// MaxBytes — предел каждого ответа веера. Суммарный ответ дополнительно
	// режется общим потолком maxAllowedBytes (см. invokeMany).
	MaxBytes int `json:"maxBytes,omitempty"`
}

type manyCall struct {
	Server      string          `json:"server"`
	CommandName string          `json:"command_name"`
	Command     string          `json:"command"` // синоним command_name: list_commands называет это поле command
	Parameters  json.RawMessage `json:"parameters,omitempty"`
	// TimeoutMs — предел этого вызова; 0 — requestTimeout набора.
	TimeoutMs int `json:"timeoutMs,omitempty"`
}

// manyAnswer is one entry of the fan-out answer. Result carries the value in
// the same form invoke_command gives its client: the structuredContent object
// (with _mcprig_truncated when the object is cut), the string of a single
// text item (also a cut answer reduced to one text item), or the whole
// CallToolResult otherwise — policy/quarantine refusals, zero or multiple
// content items that fit, or non-text content (image/resource) under the cap —
// capped at maxBytes.
// A failed call keeps its slot with ok:false and error, so the order always
// matches calls; a policy refusal deliberately keeps the whole result object
// (content plus _meta marker) that invoke_command builds, where its client
// sees only the text.
type manyAnswer struct {
	OK          bool   `json:"ok"`
	Server      string `json:"server"`
	CommandName string `json:"command_name"`
	// Result без omitempty: пустая строка и «ответа не было» — разные вещи.
	// Успешный вызов без результата несёт null, пустой ответ — "".
	Result any    `json:"result"`
	Error  string `json:"error,omitempty"`
	MS     int64  `json:"ms"`
	// TimeoutMS — предел, под которым шёл этот вызов: свой timeoutMs или
	// requestTimeout набора. 0 — предела не было.
	TimeoutMS int `json:"timeout_ms,omitempty"`
}

func (m *Manager) invokeMany(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	start := time.Now()
	label := labelOf(ctx, req)
	var in invokeManyInput
	refuseBatch := func(reason string, err error) (*mcp.CallToolResult, error) {
		m.recordLocalRefusal(ctx, label, "mcprig", "invoke_many", start, reason, err)
		return errResult(err)
	}
	if err := strictArgs(req, &in, "каждый вызов: server, command_name (синоним — command), parameters, timeoutMs", "calls", "maxBytes"); err != nil {
		return refuseBatch("strict_args", err)
	}
	if len(in.Calls) == 0 {
		return refuseBatch("invalid_args", errors.New("calls: нужен хотя бы один вызов"))
	}
	if len(in.Calls) > maxFanOut {
		return refuseBatch("invalid_args", fmt.Errorf("calls: допустимо не больше %d вызовов", maxFanOut))
	}
	maxBytes, err := resolveMaxBytes(in.MaxBytes)
	if err != nil {
		return refuseBatch("invalid_args", err)
	}
	calls, err := parseManyCalls(in.Calls)
	if err != nil {
		return refuseBatch("invalid_args", err)
	}

	// Один бюджет на весь веер: медленный downstream не должен растягивать
	// ответ на восемь requestTimeout подряд. Свой timeoutMs вызова бюджет
	// поднимает — иначе вызов, попросивший больше, срезался бы раньше срока;
	// предел самого вызова ставится ниже, до ожидания слота.
	// requestTimeout 0 — предела нет: дедлайн соседа не должен срезать вызов,
	// который своего timeoutMs не просил.
	budget := m.config().RequestTimeout
	if budget > 0 {
		for _, c := range calls {
			if c.TimeoutMs > budget {
				budget = c.TimeoutMs
			}
		}
		callCtx, cancel := m.callCtxFor(ctx, budget)
		defer cancel()
		ctx = callCtx
	}

	out := make([]manyAnswer, len(calls))
	slots := m.slots
	var wg sync.WaitGroup
	for i, c := range calls {
		wg.Add(1)
		go func() {
			defer wg.Done()
			start := time.Now()
			limit := m.callTimeoutMs(c.TimeoutMs)
			ans := manyAnswer{Server: c.Server, CommandName: c.CommandName, TimeoutMS: limit}
			// Бюджет элемента (свой timeoutMs или requestTimeout поверх общего
			// бюджета веера) покрывает и разрешение пути до resolveServer.
			callCtx, stop := m.callCtxFor(ctx, c.TimeoutMs)
			defer stop()
			// Длинные поля подменяются до первого early return: ответ не
			// должен эхо-повторять многомиллионную строку, оба поля независимо.
			if len(c.Server) > maxRefusalServerBytes {
				ans.Server = "<слишком длинный>"
			}
			if len(c.CommandName) > maxRefusalToolBytes {
				ans.CommandName = "<слишком длинный>"
			}
			if len(c.Server) > maxRefusalServerBytes {
				err := errors.New("server слишком длинный (максимум 256 байт)")
				m.recordLocalRefusal(ctx, label, c.Server, c.CommandName, start, "invalid_args", err)
				ans.Error = err.Error()
				ans.MS = time.Since(start).Milliseconds()
				out[i] = ans
				return
			}
			if len(c.CommandName) > maxRefusalToolBytes {
				err := errors.New("command_name слишком длинный (максимум 512 байт)")
				m.recordLocalRefusal(ctx, label, c.Server, c.CommandName, start, "invalid_args", err)
				ans.Error = err.Error()
				ans.MS = time.Since(start).Milliseconds()
				out[i] = ans
				return
			}
			e, rest, err := m.resolveServer(callCtx, c.Server)
			if err != nil {
				if budgetExpired(callCtx, err) {
					timeoutErr := m.callTimeoutError(callCtx, c.TimeoutMs, c.Server, c.CommandName)
					m.recordLocalRefusal(ctx, label, c.Server, c.CommandName, start, "timeout", timeoutErr)
					ans.Error = timeoutErr.Error()
					ans.MS = time.Since(start).Milliseconds()
					out[i] = ans
					return
				}
				if errors.Is(err, context.Canceled) || callCtx.Err() == context.Canceled {
					ans.Error = err.Error()
					ans.MS = time.Since(start).Milliseconds()
					out[i] = ans
					return
				}
				reason := "unknown_server"
				var rk *resolveKindError
				if errors.As(err, &rk) {
					reason = rk.reason
				}
				m.recordLocalRefusal(ctx, label, c.Server, c.CommandName, start, reason, err)
				ans.Error = err.Error()
				ans.MS = time.Since(start).Milliseconds()
				out[i] = ans
				return
			}
			// Лимит считается на каждый внутренний вызов, как у invoke_command:
			// после локальных проверок в runManyCall, чтобы отказ по политике
			// или аргументам не съедал квоту ключа.
			// Слот ключуется именем корня: у пути это физический канал набора,
			// а не виртуальный ребёнок. Запись перезагрузка подменяет, имя — нет.
			slot := slots.get(e.server().Name)
			wait := time.Now()
			// Свой timeoutMs ограничивает и очередь за слотом, и сам вызов:
			// иначе при requestTimeout 0 вызов с timeoutMs ждал бы слот вечно.
			// Без предела сам вызов не срезается, а очередь ограничена
			// slotWaitTimeout.
			waitCtx, waitCancel := slotWaitCtx(callCtx)
			select {
			case slot <- struct{}{}:
				waitCancel()
				defer func() { <-slot }()
				if callCtx.Err() == context.DeadlineExceeded {
					timeoutErr := m.callTimeoutError(callCtx, c.TimeoutMs, c.Server, c.CommandName)
					m.recordLocalRefusal(ctx, label, c.Server, c.CommandName, start, "timeout", timeoutErr)
					ans.Error = timeoutErr.Error()
					ans.MS = time.Since(start).Milliseconds()
					out[i] = ans
					return
				}
				if err := m.runManyCallAt(ctx, callCtx, label, e, rest, c, limit, maxBytes, &ans, start); err != nil {
					ans.Error = err.Error()
				}
			case <-waitCtx.Done():
				werr := waitCtx.Err()
				waitCancel()
				if errors.Is(werr, context.Canceled) {
					// Клиент отменил ожидание слота: это не slot_timeout и не пишется.
					ans.Error = werr.Error()
					ans.MS = time.Since(start).Milliseconds()
					out[i] = ans
					return
				}
				// Слота не дождались, вызов не уходил: это очередь, а не
				// молчание апстрима, и отказ обязан это сказать.
				slotErr := fmt.Errorf("нет свободного слота у сервера %s (лимит %d): ждали %s, вызов не отправлен: %w",
					e.server().Name, slots.limit, time.Since(wait).Round(time.Millisecond), werr)
				target := e.server().Name
				if rest != "" {
					target += "/" + rest
				}
				m.recordLocalRefusal(ctx, label, target, c.CommandName, start, "slot_timeout", slotErr)
				ans.Error = slotErr.Error()
			}
			ans.MS = time.Since(start).Milliseconds()
			out[i] = ans
		}()
	}
	wg.Wait()
	// Ошибки пачки несут текст апстрима так же охотно, как одиночный ответ:
	// маска — до того, как ответ уйдёт клиенту. Успешный result уже почищен
	// callWithRetry/recordNestedCall.
	secrets := m.allSecrets()
	for i := range out {
		if !out[i].OK {
			out[i].Error = config.ScrubSecrets(out[i].Error, secrets)
		}
	}
	res, err := jsonResult(out)
	if err != nil {
		return res, err
	}
	// Как у одиночного вызова: упало всё — ответ ошибка, а не успех с
	// ошибками внутри. Частичный отказ остаётся данными.
	failed := 0
	for _, ans := range out {
		if !ans.OK {
			failed++
		}
	}
	if len(out) > 0 && failed == len(out) {
		res.IsError = true
	}
	// Потолок веера — maxAllowedBytes, как у одного вызова: восемь ответов по
	// maxBytes иначе отдали бы до 8 МиБ, а полный веер лёг бы в выгрузку,
	// которую клиент не увидит. Сборный JSON-текст веера (jsonResult без
	// StructuredContent) при превышении режется текстовым префиксом по границе
	// UTF-8/слова с маркером [обрезано: ...] и полным текстом в файле спила —
	// урезанный вывод веера целиком не является валидным JSON; записи result
	// отдельных structured-инструментов при этом несут урезанный
	// structuredContent объект.
	if res, err = m.truncateResult(ctx, res, maxAllowedBytes); err != nil {
		return res, err
	}
	// Бюджет веера — фактический предел слота и очереди: с ним агент
	// сравнивает всю пачку, у элементов свой timeout_ms.
	return withTimeoutMeta(res, budget), nil
}

// parseManyCalls validates every call before anything runs: a malformed entry
// fails the request rather than half of it.
func parseManyCalls(raw []json.RawMessage) ([]manyCall, error) {
	calls := make([]manyCall, len(raw))
	for i, item := range raw {
		extra, err := extraKeys(item, "server", "command_name", "command", "parameters", "timeoutMs")
		if err != nil {
			return nil, fmt.Errorf("calls[%d]: нужен объект вызова", i)
		}
		if len(extra) > 0 {
			return nil, fmt.Errorf("calls[%d]: лишние ключи: %s. Допустимые: server, command_name, command, parameters, timeoutMs. Аргументы кладутся в parameters", i, strings.Join(extra, ", "))
		}
		if err := json.Unmarshal(item, &calls[i]); err != nil {
			if text, ok := typeErrorText(err, fmt.Sprintf("calls[%d]: ", i)); ok {
				return nil, errors.New(text)
			}
			return nil, fmt.Errorf("calls[%d]: %w", i, err)
		}
		if calls[i].Server == "" {
			return nil, fmt.Errorf("calls[%d]: укажите server", i)
		}
		if calls[i].CommandName == "" {
			calls[i].CommandName = calls[i].Command
		} else if calls[i].Command != "" && calls[i].Command != calls[i].CommandName {
			return nil, fmt.Errorf("calls[%d]: укажите command_name (или command)", i)
		}
		if calls[i].CommandName == "" {
			return nil, fmt.Errorf("calls[%d]: укажите command_name (или command)", i)
		}
		if _, err := parametersOf(calls[i].Parameters); err != nil {
			return nil, fmt.Errorf("calls[%d]: %w", i, err)
		}
		if err := checkTimeoutMs(calls[i].TimeoutMs); err != nil {
			return nil, fmt.Errorf("calls[%d]: %w", i, err)
		}
	}
	return calls, nil
}

// runManyCall executes one call and fills ans. A downstream isError counts as a
// failed call, as it does in the counter. limit — предел, под которым вызов
// шёл: свой timeoutMs или requestTimeout набора, 0 — предела не было.
func (m *Manager) runManyCall(ctx context.Context, label string, e *entry, rest string, c manyCall, limit, maxBytes int, ans *manyAnswer) error {
	return m.runManyCallAt(ctx, ctx, label, e, rest, c, limit, maxBytes, ans, time.Now())
}

func (m *Manager) runManyCallAt(base, ctx context.Context, label string, e *entry, rest string, c manyCall, limit, maxBytes int, ans *manyAnswer, start time.Time) error {
	// Снимок на весь вызов: перезагрузка может подменить конфиг посередине,
	// а вызов должен проверяться по одному правилу, не по двум.
	srv := e.server()
	target := srv.Name
	if rest != "" {
		target += "/" + rest
	}
	record := func(reason string, cause error) {
		m.recordLocalRefusal(base, label, target, c.CommandName, start, reason, cause)
	}
	if !usable(srv) {
		problem := serverProblem(srv)
		record("server_unavailable", problem)
		return problem
	}
	if rest != "" {
		return m.runManyNested(base, ctx, label, e, rest, c, limit, maxBytes, ans, start)
	}
	if message, denied := m.gate(ctx, srv.Name, c.CommandName, srv.Permissions); denied {
		// Тот же shape, что у invoke_command: маркер в content и Meta с
		// lazyMcpPolicy — хук-клиент ищет их там, а не в строке error.
		record("policy_denied", errors.New(message))
		blocked := blockedResult(srv.Name, c.CommandName, message)
		ans.Result = blocked
		ans.Error = resultMessage(blocked)
		return nil
	}
	// Та же сверка, что у invoke_command: неизвестное имя не идёт в апстрим,
	// иначе отказ приходит тремя разными текстами. Пустой кэш каталог не
	// отменяет — см. toolForCall.
	tool, err := m.toolForCall(ctx, e, srv, c.CommandName)
	if err != nil {
		if budgetExpired(ctx, err) {
			timeoutErr := m.callTimeoutError(ctx, limit, srv.Name, c.CommandName)
			record("timeout", timeoutErr)
			return timeoutErr
		}
		if errors.Is(err, context.Canceled) || ctx.Err() == context.Canceled {
			// Клиент оборвал запрос сам: это не отказ каталога/инструмента.
			return err
		}
		reason := "tool_catalog"
		if strings.HasPrefix(err.Error(), "неизвестный инструмент ") {
			reason = "unknown_tool"
		}
		record(reason, err)
		return err
	}
	if tool != nil {
		// Один изменившийся инструмент не тянет за собой соседние: отбит
		// только он, остальные вызовы пачки идут как обычно.
		if message, changed := m.quarantine(srv.Name, tool); changed {
			record("quarantine", errors.New(message))
			ans.Result = quarantineResult(message)
			ans.Error = message
			return nil
		}
	}
	args, err := parametersOf(c.Parameters)
	if err != nil {
		record("invalid_args", err)
		return err
	}
	// Та же готовность, что у invoke_command: отказ считается в ans.Error и
	// не тянет за собой соседние вызовы пачки.
	if err := preflightError(srv.Name, c.CommandName, inputSchemaOf(tool), c.Parameters); err != nil {
		scrubbed := errors.New(config.ScrubSecrets(err.Error(), m.allSecrets()))
		record("preflight", scrubbed)
		return scrubbed
	}
	// Лимит — после локальных проверок, как у invoke_command: отказ по
	// аргументам или политике не должен съедать бюджет ключа.
	if err := m.throttle(ctx, srv.Name, c.CommandName); err != nil {
		record("rate_limit", err)
		return err
	}

	res, err := m.callWithRetry(ctx, label, e, c.CommandName, args)
	if err != nil {
		// Отвязанный вызов мог истечь по своему пределу раньше, чем ctx
		// пачки: цепочка ошибки несёт DeadlineExceeded и после маски.
		if budgetExpired(ctx, err) {
			if !recordsOutcome(res, err) {
				timeoutErr := m.callTimeoutError(ctx, limit, srv.Name, c.CommandName)
				record("timeout", timeoutErr)
				return timeoutErr
			}
			return m.callTimeoutError(ctx, limit, srv.Name, c.CommandName)
		}
		if startedTimeout(err) {
			return m.callTimeoutError(ctx, limit, srv.Name, c.CommandName)
		}
		return err
	}
	if res == nil {
		ans.OK = true
		return nil
	}
	if res.IsError {
		return errors.New(resultMessage(res))
	}
	value, err := m.unpackResult(ctx, res, maxBytes)
	if err != nil {
		return err
	}
	ans.OK = true
	ans.Result = value
	return nil
}

// runManyNested — один путевой вызов пачки: те же права, карантин, preflight и
// бакет, что у одиночного, но без внешнего ретрая; слот уже взят выше по корню.
func (m *Manager) runManyNested(base, ctx context.Context, label string, e *entry, rest string, c manyCall, limit, maxBytes int, ans *manyAnswer, start time.Time) error {
	srv := e.server()
	full := srv.Name + "/" + rest
	record := func(reason string, cause error) {
		m.recordLocalRefusal(base, label, full, c.CommandName, start, reason, cause)
	}
	if message, denied := m.gatePath(ctx, e, rest, c.CommandName, srv.Permissions); denied {
		record("policy_denied", errors.New(message))
		blocked := blockedResult(full, c.CommandName, message)
		ans.Result = blocked
		ans.Error = resultMessage(blocked)
		return nil
	}
	var descriptor *mcp.Tool
	if m.LockPath != "" {
		var err error
		descriptor, err = m.nestedTool(ctx, e, rest, c.CommandName)
		if err != nil {
			if budgetExpired(ctx, err) {
				timeoutErr := m.callTimeoutError(ctx, limit, full, c.CommandName)
				record("timeout", timeoutErr)
				return timeoutErr
			}
			wrapped := fmt.Errorf("%s/%s: %w", full, c.CommandName, err)
			if errors.Is(err, context.Canceled) || ctx.Err() == context.Canceled {
				// Клиент оборвал запрос сам: это не отказ каталога/инструмента.
				return wrapped
			}
			reason := "tool_catalog"
			if strings.HasPrefix(err.Error(), "неизвестный инструмент ") {
				reason = "unknown_tool"
			}
			record(reason, wrapped)
			return wrapped
		}
		qualified, err := m.observeNested(ctx, e, rest, descriptor)
		if err != nil {
			if budgetExpired(ctx, err) {
				timeoutErr := m.callTimeoutError(ctx, limit, full, c.CommandName)
				record("timeout", timeoutErr)
				return timeoutErr
			}
			wrapped := fmt.Errorf("%s/%s: %w", full, c.CommandName, err)
			if errors.Is(err, context.Canceled) || ctx.Err() == context.Canceled {
				// Клиент оборвал запрос сам: это не отказ каталога/инструмента.
				return wrapped
			}
			record("quarantine", wrapped)
			return wrapped
		}
		if message, changed := m.quarantine(srv.Name, qualified); changed {
			record("quarantine", errors.New(message))
			ans.Result = quarantineResult(message)
			ans.Error = message
			return nil
		}
	}
	if _, err := parametersOf(c.Parameters); err != nil {
		record("invalid_args", err)
		return err
	}
	if descriptor != nil {
		if err := preflightError(full, c.CommandName, inputSchemaOf(descriptor), c.Parameters); err != nil {
			scrubbed := errors.New(config.ScrubSecrets(err.Error(), m.allSecrets()))
			record("preflight", scrubbed)
			return scrubbed
		}
	}
	if err := m.throttle(ctx, srv.Name, rest+"/"+c.CommandName); err != nil {
		record("rate_limit", err)
		return err
	}

	upstreamStart := time.Now()
	res, err := m.nestedInvoke(ctx, e, rest, c.CommandName, c.Parameters, maxAllowedBytes, remainingTimeoutMs(ctx))
	// До recordNestedCall: восстановленный хвост тоже проходит через scrubSecrets.
	res = m.restoreNestedAnswer(ctx, e, res)
	res, err = m.recordNestedCall(ctx, label, e, full, c.CommandName, upstreamStart, res, err)
	if err != nil {
		if budgetExpired(ctx, err) {
			if !recordsOutcome(res, err) {
				timeoutErr := m.callTimeoutError(ctx, limit, full, c.CommandName)
				record("timeout", timeoutErr)
				return timeoutErr
			}
			return m.callTimeoutError(ctx, limit, full, c.CommandName)
		}
		if startedTimeout(err) {
			return m.callTimeoutError(ctx, limit, full, c.CommandName)
		}
		return errors.New(config.ScrubSecrets(fmt.Errorf("%s/%s: %w", full, c.CommandName, err).Error(), m.allSecrets()))
	}
	if res == nil {
		ans.OK = true
		return nil
	}
	if res.IsError {
		return errors.New(resultMessage(res))
	}
	value, err := m.unpackResult(ctx, res, maxBytes)
	if err != nil {
		return err
	}
	ans.OK = true
	ans.Result = value
	return nil
}

// serverSlots hands out one bounded channel per server, created on first use.
// Keyed by the server name: a reload swaps the entry but not the name, so the
// limit stays shared instead of briefly doubling, and the map stays as small as
// the set — only a name that resolved to a server reaches here.
type serverSlots struct {
	mu    sync.Mutex
	limit int
	byKey map[string]chan struct{}
}

func newServerSlots(limit int) *serverSlots {
	return &serverSlots{limit: limit, byKey: map[string]chan struct{}{}}
}

func (s *serverSlots) get(name string) chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	ch := s.byKey[name]
	if ch == nil {
		ch = make(chan struct{}, s.limit)
		s.byKey[name] = ch
	}
	return ch
}
