package manager

// История вызовов на диске: разрез по периодам для панели.

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/akrhin/mcprig/internal/safelog"
	"github.com/akrhin/mcprig/internal/safepath"
	"github.com/akrhin/mcprig/internal/stats"
)

// statsPeriods — допустимые значения period.
var statsPeriods = map[string]bool{
	stats.PeriodToday:   true,
	stats.Period7d:      true,
	stats.Period30d:     true,
	stats.PeriodArchive: true,
}

// apiStats отвечает разрезом истории вызовов одного набора или всех сразу.
// Каталог удалённого или ещё не работавшего набора — пустой ответ с
// unreachable, как у /api/calls.
func (m *Manager) apiStats(req *request) error {
	q := req.r.URL.Query()
	period := q.Get("period")
	if period == "" {
		period = stats.Period7d
	}
	if !statsPeriods[period] {
		return badRequest("period: today, 7d, 30d или archive")
	}

	id := q.Get("set")
	// bySet нужен таблице наборов: он считается тем же проходом, что и итоги.
	sources := []stats.Source{}
	unreachable := []string{}
	var dirErrs []string
	secrets := m.envSecrets()
	addDir := func(setID, dir string, single bool) {
		exists, err := dirExists(dir)
		if err != nil {
			m.log.Warn("stats: каталог истории недоступен", "set", safelog.Value(setID), "err", safelog.Value(err.Error()))
			dirErrs = append(dirErrs, setID+": "+m.scrubClientError(err, secrets))
			return
		}
		if !exists {
			unreachable = append(unreachable, setID)
			return
		}
		src := stats.Source{Dir: dir}
		if !single {
			src.Set = setID
		}
		sources = append(sources, src)
	}
	// "*", пустой id и "all" — всегда общий срез по всем наборам. Старый
	// существующий набор с id all выбирается только явным селектором id:all;
	// остальные id: адресуют конкретный набор. Голый id (кроме all/*) сохранён
	// для совместимости со старыми клиентами.
	switch {
	case strings.HasPrefix(id, "id:"):
		target := strings.TrimPrefix(id, "id:")
		if m.store.Set(target) == nil {
			return notFound("набор не найден")
		}
		addDir(target, m.statsDir(target), true)
	case id == "" || id == "*" || id == "all":
		for _, set := range m.store.Sets() {
			// Документ обещает назвать набор без каталога и здесь.
			addDir(set.ID, m.statsDir(set.ID), false)
		}
	default:
		if m.store.Set(id) == nil {
			return notFound("набор не найден")
		}
		addDir(id, m.statsDir(id), true)
	}

	bucket := q.Get("bucket")
	if bucket != "" && bucket != "hour" && bucket != "day" && bucket != "month" {
		return badRequest("bucket: hour, day или month")
	}

	res := stats.QuerySets(sources, stats.Query{
		Period: period,
		Bucket: bucket,
		Server: q.Get("server"),
		Tool:   q.Get("tool"),
		Client: q.Get("client"),
	}, time.Now())
	res.Unreachable = unreachable
	res.Errors = append(res.Errors, dirErrs...)
	res.Errors = m.scrubErrors(res.Errors, secrets)
	writeJSON(req.w, http.StatusOK, res)
	return nil
}

// scrubErrors убирает из клиентских строк ошибок абсолютный путь каталога
// данных и секреты; полный текст ошибки остаётся в логе.
func (m *Manager) scrubErrors(errs []string, secrets []string) []string {
	if len(errs) == 0 {
		return errs
	}
	out := make([]string, len(errs))
	for i, s := range errs {
		out[i] = m.scrubClientError(errors.New(s), secrets)
	}
	return out
}

// statsDir — каталог истории набора: его пишет сам процесс набора рядом со
// своим конфигом. Имя набора — сегмент пути, и в него годится только форма
// реестра: иначе «..» из запроса увёл бы чтение за пределы dataDir. Пустой
// каталог значит «читать нечего» — вызывающие к этому готовы.
func (m *Manager) statsDir(id string) string {
	if !safepath.Name(id) {
		m.log.Warn("stats: имя набора не годится в сегмент пути", "set", safelog.Value(id))
		return ""
	}
	return filepath.Join(m.rt.dataDir, "sets", id, "stats")
}

func dirExists(dir string) (bool, error) {
	if dir == "" {
		return false, nil
	}
	_, err := os.Stat(dir)
	if os.IsNotExist(err) {
		return false, nil
	}
	return err == nil, err
}
