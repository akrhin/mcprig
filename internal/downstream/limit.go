package downstream

import (
	"fmt"
	"io"
	"mime"
	"net/http"
)

// MaxHTTPBodyBytes — потолок тела HTTP-ответа даунстрима, которое SDK читает
// целиком (io.ReadAll): POST-ответы application/json и тела ошибок. 16 МиБ —
// паритет с потолком stdio и одного SSE-события в SDK: сервер не может
// заставить набор буферизовать многогигабайтный ответ и уронить его по памяти.
const MaxHTTPBodyBytes = 16 << 20

// limitHTTPBody оборачивает транспорт потолком на буферизуемое тело ответа.
func limitHTTPBody(base http.RoundTripper, limit int64) http.RoundTripper {
	return &limitBodyTransport{base: base, limit: limit}
}

type limitBodyTransport struct {
	base  http.RoundTripper
	limit int64
}

func (t *limitBodyTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	// 2xx text/event-stream SDK читает инкрементально, ограничивая только
	// размер одного события; поток живёт всю сессию, и общий потолок оборвал
	// бы его. На не-2xx то же тело SDK буферизует в checkResponse — там
	// потолок нужен.
	if resp.StatusCode >= 200 && resp.StatusCode < 300 &&
		mediaType(resp.Header.Get("Content-Type")) == "text/event-stream" {
		return resp, nil
	}
	resp.Body = &limitBody{ReadCloser: resp.Body, limit: t.limit, addr: r.URL.String()}
	return resp, nil
}

func mediaType(value string) string {
	mt, _, err := mime.ParseMediaType(value)
	if err != nil {
		return ""
	}
	return mt
}

type limitBody struct {
	io.ReadCloser
	limit int64
	read  int64
	addr  string
}

func (b *limitBody) Read(p []byte) (int, error) {
	if b.read > b.limit {
		return 0, b.tooBig()
	}
	// Читаем не больше чем на байт сверх потолка: лишний байт отличает ответ
	// ровно в лимит от превышения, а дальше тело не буферизуется.
	if left := b.limit + 1 - b.read; int64(len(p)) > left {
		p = p[:left]
	}
	n, err := b.ReadCloser.Read(p)
	b.read += int64(n)
	if b.read > b.limit {
		return n, b.tooBig()
	}
	return n, err
}

// tooBig — обычная ошибка, не net.Error и не EOF: io.ReadAll SDK отдаёт её
// вызывающему как ошибку чтения, а mcpserver не должен счесть это обрывом
// соединения и повторить вызов.
func (b *limitBody) tooBig() error {
	return fmt.Errorf("ответ слишком велик: %s прислал больше %d байт — предел тела HTTP-ответа даунстрима", b.addr, b.limit)
}
