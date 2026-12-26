package manager

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/akrhin/mcprig/internal/safelog"
)

// skillReloadDelay — пауза тишины после последнего одобрения скилла: панель
// одобряет пачкой, и каждому одобрению отдельный SIGHUP не нужен.
const skillReloadDelay = 250 * time.Millisecond

// reloadDebouncer — trailing debounce по ключу: серия trigger(id) подряд даёт
// один run(id) после паузы, новый trigger перезапускает ожидание.
type reloadDebouncer struct {
	mu     sync.Mutex
	delay  time.Duration
	run    func(id string)
	timers map[string]*time.Timer
	gen    map[string]int
	closed bool
}

func newReloadDebouncer(delay time.Duration, run func(id string)) *reloadDebouncer {
	return &reloadDebouncer{
		delay:  delay,
		run:    run,
		timers: make(map[string]*time.Timer),
		gen:    make(map[string]int),
	}
}

// trigger планирует run(id) после паузы. Вызывается из обработчика HTTP и не
// ждёт перезагрузки набора.
func (d *reloadDebouncer) trigger(id string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return
	}
	if t := d.timers[id]; t != nil {
		t.Stop()
	}
	d.gen[id]++
	gen := d.gen[id]
	d.timers[id] = time.AfterFunc(d.delay, func() {
		d.mu.Lock()
		// Таймер уже сработавшего trigger не должен обогнать следующий.
		if d.closed || d.gen[id] != gen {
			d.mu.Unlock()
			return
		}
		delete(d.timers, id)
		delete(d.gen, id)
		d.mu.Unlock()
		d.run(id)
	})
}

// close останавливает все таймеры: после Close ни один reload не начнётся.
func (d *reloadDebouncer) close() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.closed = true
	for id, t := range d.timers {
		t.Stop()
		delete(d.timers, id)
	}
}

// reloadOutcomeReason — почему Reload не применил правку при err == nil:
// отказ процесса или неподдержанный живьём restart-needed. Пусто — применено.
func reloadOutcomeReason(out ReloadOutcome) string {
	if out.Error != "" {
		return out.Error
	}
	if len(out.RestartNeeded) > 0 {
		return "нужен перезапуск: " + strings.Join(out.RestartNeeded, ", ")
	}
	return ""
}

// reloadSkillsForSet перечитывает каталог скиллов запущенного набора после
// одобрения в панели. Остановленный набор не поднимаем: его reload некому
// применить, а при следующем старте он прочитает каталог сам.
func (m *Manager) reloadSkillsForSet(id string) {
	set, servers := m.rt.reload(id)
	if set == nil {
		return
	}
	ctx, cancel := context.WithTimeout(m.ctx, reloadBudget+2*time.Second)
	defer cancel()
	out, err := m.rt.Reload(ctx, set, servers)
	if err != nil {
		switch {
		case errors.Is(err, errManagerClosed), errors.Is(err, errSetNotRunning), errors.Is(err, context.Canceled):
			return
		}
		m.log.Warn("skills: перезагрузка набора не удалась", "set", safelog.Value(id), "err", safelog.Value(m.rt.scrubReloadSecrets(err.Error(), set, servers)))
		return
	}
	if reason := reloadOutcomeReason(out); reason != "" {
		m.log.Warn("skills: перезагрузка набора не применена", "set", safelog.Value(id), "err", safelog.Value(m.rt.scrubReloadSecrets(reason, set, servers)))
	}
}
