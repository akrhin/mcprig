package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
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
			out[i].Error = scrubErrorText(out[i].Error, secrets)
		}
	}
	// Потолок веера — maxAllowedBytes, как у одного вызова: восемь ответов по
	// maxBytes иначе отдали бы до 8 МиБ. При превышении сокращаются значения
	// result (затем error) отдельных элементов: полный текст элемента уходит
	// в tool-out дамп, а на проводе остаётся маркер со ссылкой на него. Сам
	// ответ веера всегда остаётся валидным JSON-массивом записей manyAnswer,
	// поэтому ok/error/ms/server/command_name элементов не теряются.
	res, err := m.capManyBatch(ctx, out, maxAllowedBytes)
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
	// Бюджет веера — фактический предел слота и очереди: с ним агент
	// сравнивает всю пачку, у элементов свой timeout_ms.
	return withTimeoutMeta(res, budget), nil
}

const (
	// manySpillPreview — сколько байт result/error элемента остаётся на
	// проводе перед маркером; полный текст лежит в дампе.
	manySpillPreview = 512
	// manySpillMin — поля короче не сокращаем: маркер с превью вышел бы
	// длиннее исходного значения.
	manySpillMin = 2 * manySpillPreview
)

const (
	// manyPrettyMaxDepth limits MarshalIndent to shallow batches: deeply
	// nested compact JSON would allocate huge indentation for no value. Over
	// the cap the batch is measured and serialized compactly throughout.
	manyPrettyMaxDepth = 12
	// manySpillNoPointerNotice is the last-resort bounded marker when even the
	// short relative pointer does not fit the replacement budget.
	manySpillNoPointerNotice = "\n[обрезано: результат выгружен; указатель опущен из-за лимита ответа]"
	// manySpillFailureNotice is the neutral bounded marker when the dump write
	// failed; it never carries system error text or paths.
	manySpillFailureNotice = "\n[обрезано: результат выгружен не полностью — выгрузка недоступна]"
	// manyErrorAttachmentNotice replaces a failed cut/spill of an isError
	// result that carried attachments, keeping ok:false and the error text.
	manyErrorAttachmentNotice = "\n[обрезано: результат ошибки не удалось сохранить — вложение недоступно]"
)

// jsonMaxDepth returns the maximum bracket nesting of a JSON document without
// allocating, so callers can skip expensive pretty printing for deep values.
func jsonMaxDepth(data []byte) int {
	depth, max := 0, 0
	inString, escaped := false, false
	for _, b := range data {
		if inString {
			if escaped {
				escaped = false
				continue
			}
			switch b {
			case '\\':
				escaped = true
			case '"':
				inString = false
			}
			continue
		}
		switch b {
		case '"':
			inString = true
		case '{', '[':
			depth++
			if depth > max {
				max = depth
			}
		case '}', ']':
			depth--
		}
	}
	return max
}

// capManyBatch builds the single-text JSON array answer within maxAllowedBytes.
// Normal batches that fit keep the pretty jsonResult format (shallow ones);
// over the cap the wire form is compact json.Marshal and elements are spilled
// there, measured in the same compact representation, so deep nesting cannot
// cause repeated giant MarshalIndent allocations. While over the cap, the
// largest element result (then error) is dumped to tool-out and replaced by a
// marker bounded to the cap; an oversized full marker degrades to a short
// relative pointer+token, and only if even that cannot fit to the honest
// no-pointer notice. If still over, the largest remaining full markers degrade
// to those short pointers (or the notice when no pointer exists) while every
// status stays on the wire. A failed dump write never turns the batch into a
// tool error. If only status fields remain the valid JSON array is the floor.
// Downstream calls are never repeated here.
func (m *Manager) capManyBatch(ctx context.Context, out []manyAnswer, maxAllowedBytes int) (*mcp.CallToolResult, error) {
	compact, err := json.Marshal(out)
	if err != nil {
		return errResult(err)
	}
	textOnly := func(text string) *mcp.CallToolResult {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}
	}
	if len(compact) <= maxAllowedBytes {
		text := string(compact)
		if jsonMaxDepth(compact) <= manyPrettyMaxDepth {
			pretty, err := json.MarshalIndent(out, "", "  ")
			if err != nil {
				return errResult(err)
			}
			if len(pretty) <= maxAllowedBytes {
				text = string(pretty)
			}
		}
		return textOnly(text), nil
	}
	data := compact
	// A replacement may use up to the whole cap so a full marker keeps its
	// pointer/token while it can still fit the wire; the degrade pass below
	// shrinks only what the cap cannot hold.
	replacementLimit := maxAllowedBytes
	if replacementLimit < 512 {
		replacementLimit = 512
	}
	spilledResult := make([]bool, len(out))
	spilledError := make([]bool, len(out))
	shortResult := make([]string, len(out))
	shortError := make([]string, len(out))
	// pick returns the largest unspilled candidate at least minSize bytes in
	// the wire representation, preferring result fields over error fields.
	pick := func(minSize int) (idx int, isErr bool, ok bool) {
		idx, size := -1, 0
		for i := range out {
			if spilledResult[i] || out[i].Result == nil {
				continue
			}
			raw, err := json.Marshal(out[i].Result)
			if err != nil || len(raw) < minSize || len(raw) <= size {
				continue
			}
			idx, size = i, len(raw)
		}
		if idx >= 0 {
			return idx, false, true
		}
		for i := range out {
			if spilledError[i] || len(out[i].Error) < minSize || len(out[i].Error) <= size {
				continue
			}
			idx, size = i, len(out[i].Error)
		}
		return idx, true, idx >= 0
	}
	boundedReplacement := func(raw, short string, spillErr error) string {
		if spillErr != nil {
			return manySpillFailureNotice
		}
		if len(raw) <= replacementLimit {
			return raw
		}
		if short != "" && len(short) <= replacementLimit {
			return short
		}
		return manySpillNoPointerNotice
	}
	for round := 0; len(data) > maxAllowedBytes && round < 2*len(out)+2; round++ {
		idx, isErr, ok := pick(manySpillMin)
		if !ok {
			// No big field left: shorten any remaining value, even a small one,
			// rather than return an unfitted array.
			idx, isErr, ok = pick(1)
		}
		if !ok {
			break
		}
		if isErr {
			replacement, spillErr := m.spillManyText(ctx, out[idx].Error)
			shortError[idx] = replacement.short
			out[idx].Error = boundedReplacement(replacement.full, replacement.short, spillErr)
			spilledError[idx] = true
		} else {
			replacement, spillErr := m.spillManyValue(ctx, out[idx].Result)
			shortResult[idx] = replacement.short
			out[idx].Result = boundedReplacement(replacement.full, replacement.short, spillErr)
			spilledResult[idx] = true
		}
		if data, err = json.Marshal(out); err != nil {
			return errResult(err)
		}
	}
	// Degrade in two stages: first replace the largest full markers with their
	// short origin+canonical-path pointer+token; only if the array is still
	// over the cap, replace remaining fields with the honest no-pointer notice.
	// Statuses stay on the wire and the array remains valid JSON.
	var degradeErr error
	degradeFields := func(useShort bool) {
		degradedResult := make([]bool, len(out))
		degradedError := make([]bool, len(out))
		for pass := 0; degradeErr == nil && len(data) > maxAllowedBytes && pass < 2*len(out)+2; pass++ {
			idx, bestSize, isErr := -1, 0, false
			var bestTarget string
			consider := func(i int, err bool) {
				if (err && degradedError[i]) || (!err && degradedResult[i]) {
					return
				}
				if !err && out[i].Result == nil {
					return
				}
				if err && out[i].Error == "" {
					return
				}
				target := manySpillNoPointerNotice
				if useShort {
					if err {
						if shortError[i] == "" {
							return
						}
						target = shortError[i]
					} else {
						if shortResult[i] == "" {
							return
						}
						target = shortResult[i]
					}
				}
				var raw []byte
				var marshalErr error
				if err {
					raw, marshalErr = json.Marshal(out[i].Error)
				} else {
					raw, marshalErr = json.Marshal(out[i].Result)
				}
				if marshalErr != nil {
					return
				}
				targetRaw, _ := json.Marshal(target)
				if len(raw) <= len(targetRaw) || len(raw) <= bestSize {
					return
				}
				idx, bestSize, isErr, bestTarget = i, len(raw), err, target
			}
			for i := range out {
				consider(i, false)
			}
			if idx < 0 {
				for i := range out {
					consider(i, true)
				}
			}
			if idx < 0 {
				break
			}
			if isErr {
				out[idx].Error = bestTarget
				degradedError[idx] = true
			} else {
				out[idx].Result = bestTarget
				degradedResult[idx] = true
			}
			if data, degradeErr = json.Marshal(out); degradeErr != nil {
				return
			}
		}
	}
	degradeFields(true)
	if degradeErr != nil {
		return errResult(degradeErr)
	}
	degradeFields(false)
	if degradeErr != nil {
		return errResult(degradeErr)
	}
	// Floor: if every element candidate was already shortened and the array is
	// still over the cap (bounded status fields only), keep the valid JSON
	// array with all statuses rather than fail the batch.
	return textOnly(string(data)), nil
}

// manySpillPair holds a full marker and, when a bounded pointer is available,
// the origin+canonical-path variant that keeps that pointer and token.
type manySpillPair struct {
	full  string
	short string
}

// manySpillDump writes payload to a text dump and locates it for the caller.
func (m *Manager) spillManyDump(ctx context.Context, payload []byte) (toolOutTarget, string, string, error) {
	path, token, err := spillOverLimit(ctx, payload, 0)
	if err != nil {
		return toolOutTarget{}, "", "", err
	}
	return m.locateToolOut(ctx, path, token), path, token, nil
}

// maxManyShortRef bounds the origin+canonical-path+token short pointer: it is
// meant to fit bounded markers, so an absurd/unparseable/very long base (or a
// filesystem path) falls back to the honest no-pointer notice instead.
const maxManyShortRef = 4096

// manyShortRef builds the bounded pointer from the same set id, dump name and
// token that toolOutURL uses. For HTTP it keeps the full origin (scheme://host,
// path prefix preserved) so MCP and /tool-out origins cannot diverge; only when
// no valid origin can be carried does it return empty, which makes the caller
// emit the honest no-pointer notice. Token/auth checks are unchanged.
func (m *Manager) manyShortRef(ctx context.Context, target toolOutTarget, path, token string) string {
	if path == "" || token == "" {
		return ""
	}
	if !target.httpURL {
		if target.ref == "" || len(target.ref) > maxManyShortRef {
			return ""
		}
		return target.ref
	}
	base := m.toolOutBase(ctx)
	if base == "" {
		return ""
	}
	u, err := url.Parse(base)
	if err != nil || u.Opaque != "" || u.RawQuery != "" || u.Fragment != "" || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	ref := base + canonicalToolOutPath(m.SetID, path, token)
	if len(ref) > maxManyShortRef {
		return ""
	}
	return ref
}

func manyShortMarker(ref string, total int64) func(int) string {
	if ref == "" {
		return nil
	}
	return func(cut int) string {
		return fmt.Sprintf("\n[обрезано: %d из %d байт, полный ответ — %s]", cut, total, ref)
	}
}

func spillManyPair(s string, ok bool, target toolOutTarget, path string, total int64, shortRef string) manySpillPair {
	marker := target.marker(path, total)
	shortMarker := manyShortMarker(shortRef, total)
	if !ok {
		pair := manySpillPair{full: marker(0)}
		if shortMarker != nil {
			pair.short = shortMarker(0)
		}
		return pair
	}
	preview, _ := fitCut(s, manySpillPreview, marker, true)
	pair := manySpillPair{full: preview}
	if shortMarker != nil {
		shortPreview, _ := fitCut(s, manySpillPreview, shortMarker, true)
		pair.short = shortPreview
	}
	return pair
}

// spillManyValue spills a full element result: text keeps a head preview
// before the marker, other values (structured objects, raw CallToolResult)
// are dumped as JSON and replaced by the marker alone. Both the full marker
// and a short origin+canonical-path pointer variant are returned so
// capManyBatch can keep a usable pointer even when the full base is too long.
func (m *Manager) spillManyValue(ctx context.Context, value any) (manySpillPair, error) {
	var payload []byte
	var err error
	s, isText := value.(string)
	if isText {
		payload = []byte(s)
	} else {
		if payload, err = json.Marshal(value); err != nil {
			return manySpillPair{}, err
		}
	}
	target, path, token, err := m.spillManyDump(ctx, payload)
	if err != nil {
		return manySpillPair{}, err
	}
	shortRef := m.manyShortRef(ctx, target, path, token)
	return spillManyPair(s, isText, target, path, int64(len(payload)), shortRef), nil
}

func (m *Manager) spillManyText(ctx context.Context, text string) (manySpillPair, error) {
	return m.spillManyValue(ctx, text)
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
			return nil, fmt.Errorf("calls[%d]: command и command_name должны совпадать", i)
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

// runManyCallAt executes one call and fills ans. A downstream isError counts as
// a failed call, as it does in the counter. limit — предел, под которым вызов
// шёл: свой timeoutMs или requestTimeout набора, 0 — предела не было.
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
		scrubbed := errors.New(scrubErrorText(err.Error(), m.allSecrets()))
		record("preflight", scrubbed)
		return scrubbed
	}
	if err := m.checkToolOutMarkerBudget(ctx, maxBytes); err != nil {
		record("invalid_args", err)
		return err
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
		ans.Result = m.errorResultAnswer(ctx, res, maxBytes)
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

// errorResultAnswer keeps ok:false and the error text for a downstream
// isError, and when the error result carries non-text blocks preserves a
// bounded result with the block (same shape as a success unpack) instead of
// losing it to result:null. Plain text-only errors stay nil.
func (m *Manager) errorResultAnswer(ctx context.Context, res *mcp.CallToolResult, maxBytes int) any {
	if res == nil || len(nonTextContent(res.Content)) == 0 {
		return nil
	}
	value, err := m.unpackResult(ctx, res, maxBytes)
	if err != nil {
		// A failed cut/spill must not silently erase the attachment: the
		// element keeps ok:false and its error, plus this bounded notice.
		return manyErrorAttachmentNotice
	}
	return value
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
			scrubbed := errors.New(scrubErrorText(err.Error(), m.allSecrets()))
			record("preflight", scrubbed)
			return scrubbed
		}
	}
	if err := m.checkToolOutMarkerBudget(ctx, maxBytes); err != nil {
		record("invalid_args", err)
		return err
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
		return errors.New(scrubErrorText(fmt.Errorf("%s/%s: %w", full, c.CommandName, err).Error(), m.allSecrets()))
	}
	if res == nil {
		ans.OK = true
		return nil
	}
	if res.IsError {
		ans.Result = m.errorResultAnswer(ctx, res, maxBytes)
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
