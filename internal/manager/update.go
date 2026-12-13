package manager

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/akrhin/mcprig/internal/safelog"
	"github.com/akrhin/mcprig/internal/selfupdate"
)

// updateCheckTimeout — бюджет одной проверки релиза: GitHub отвечает быстро,
// а зависший запрос не должен держать горутину проверки.
const updateCheckTimeout = 30 * time.Second

// updateApplyTimeout — бюджет скачивания и установки сборки.
const updateApplyTimeout = 5 * time.Minute

// updateApplyDelay — пауза перед установкой: ответ 200 должен дойти до
// клиента раньше, чем панель начнёт заменять свой бинарник.
const updateApplyDelay = 200 * time.Millisecond

// parseUpdateCheck разбирает MCPRIG_UPDATE_CHECK: "" — сутки, off/false/0 —
// выключено, иначе период; неразборчивое значение — сутки.
func parseUpdateCheck(v string) time.Duration {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "":
		return 24 * time.Hour
	case "off", "false", "0":
		return 0
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return 24 * time.Hour
	}
	return d
}

// parseUpdateMode разбирает MCPRIG_UPDATE_MODE: off|notify|auto; пустое и
// неизвестное значение — notify: проверять, но не ставить без человека.
func parseUpdateMode(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "off":
		return "off"
	case "auto":
		return "auto"
	default:
		return "notify"
	}
}

// updateStatus — тело GET /api/update. Ключи фиксированы: по ним читает
// панель.
type updateStatus struct {
	Current   string `json:"current"`
	Latest    string `json:"latest"`
	Available bool   `json:"available"`
	CheckedAt string `json:"checkedAt,omitempty"`
	Error     string `json:"error,omitempty"`
	Mode      string `json:"mode"`
	Applying  bool   `json:"applying"`
}

// updateStatus собирает текущее состояние. Сети не касается: панель может
// спросить статус сколько угодно раз.
func (m *Manager) updateStatus() updateStatus {
	m.updateMu.Lock()
	defer m.updateMu.Unlock()
	st := updateStatus{
		Current:  m.version,
		Mode:     m.opts.UpdateMode,
		Applying: m.applying,
		Error:    m.lastErr,
	}
	if m.lastRelease != nil {
		st.Latest = m.lastRelease.Version
		if m.versionOlderLocked(m.lastRelease.Version) {
			st.Available = true
		}
	}
	if !m.checkedAt.IsZero() {
		st.CheckedAt = m.checkedAt.UTC().Format(time.RFC3339)
	}
	return st
}

// versionOlderLocked сравнивает latest с текущей сборкой. Вызывается под
// updateMu. Несравнимая версия (dev и подобные) обновлением не считается.
func (m *Manager) versionOlderLocked(latest string) bool {
	cmp, err := selfupdate.CompareVersions(latest, m.version)
	return err == nil && cmp > 0
}

// checkUpdate запрашивает последний релиз и запоминает результат. Ошибка
// ложится в состояние, чтобы её увидела панель, и возвращается вызывающему.
func (m *Manager) checkUpdate(ctx context.Context) (*selfupdate.Release, error) {
	ctx, cancel := context.WithTimeout(ctx, updateCheckTimeout)
	defer cancel()
	rel, err := m.update.Latest(ctx)
	m.updateMu.Lock()
	m.checkedAt = time.Now()
	if err != nil {
		m.lastErr = err.Error()
	} else {
		m.lastErr = ""
		m.lastRelease = rel
	}
	m.updateMu.Unlock()
	return rel, err
}

// updateLoop — ежедневная проверка релиза. Первая — скоро после старта
// (min(5m, interval/10)), дальше — по тикеру; в режиме auto доступный релиз
// ставится сразу и панель перезапускается.
func (m *Manager) updateLoop(ctx context.Context) {
	interval := m.opts.UpdateCheck
	first := interval / 10
	if first > 5*time.Minute {
		first = 5 * time.Minute
	}
	if first <= 0 {
		first = time.Minute
	}
	timer := time.NewTimer(first)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		m.loopOnce(ctx)
		timer.Reset(interval)
	}
}

// loopOnce — одна итерация проверки. Ошибка только в лог: следующий тик
// повторит.
func (m *Manager) loopOnce(ctx context.Context) {
	rel, err := m.checkUpdate(ctx)
	if err != nil {
		m.log.Warn("проверка обновлений не удалась", "err", err)
		return
	}
	m.updateMu.Lock()
	available := m.versionOlderLocked(rel.Version)
	m.updateMu.Unlock()
	if !available {
		return
	}
	m.log.Info(fmt.Sprintf("проверка обновлений: доступна версия %s", safelog.Value(rel.Version)))
	if m.opts.UpdateMode != "auto" {
		return
	}
	if !m.beginApply() {
		return
	}
	m.applyRelease(ctx, rel)
}

// beginApply занимает флаг установки. false — обновление уже идёт.
func (m *Manager) beginApply() bool {
	m.updateMu.Lock()
	defer m.updateMu.Unlock()
	if m.applying {
		return false
	}
	m.applying = true
	return true
}

// applyRelease скачивает и ставит релиз, затем перезапускает панель. Ошибка
// снимает флаг и ложится в состояние: панель узнает её из GET /api/update.
func (m *Manager) applyRelease(ctx context.Context, rel *selfupdate.Release) {
	target, err := m.updateTarget()
	if err == nil {
		ctx, cancel := context.WithTimeout(ctx, updateApplyTimeout)
		defer cancel()
		var res selfupdate.Result
		res, err = m.update.Apply(ctx, rel, target)
		if err == nil {
			m.updateMu.Lock()
			m.applying = false
			m.lastErr = ""
			m.updateMu.Unlock()
			m.restartForUpdate(res.To, res.Path)
			return
		}
	}
	m.updateMu.Lock()
	m.applying = false
	m.lastErr = err.Error()
	m.updateMu.Unlock()
	m.log.Error("обновление не удалось", "err", err)
}

// restartForUpdate гасит наборы и заменяет текущий процесс установленным
// файлом. Path, а не os.Executable(): на Linux /proc/self/exe после замены
// файла всё ещё указывает на старый (уже удалённый) inode, и exec по нему
// запустил бы прежний бинарник. Лок каталога данных не отпускается: он
// переживает exec вместе с процессом.
func (m *Manager) restartForUpdate(to, path string) {
	m.log.Info("обновление установлено, перезапуск панели", "version", safelog.Value(to))
	m.stopRuntime()
	if err := m.reExec(path); err != nil {
		// systemd с Restart=on-failure поднимет панель заново.
		m.log.Error("перезапуск панели не удался", "err", err)
		os.Exit(1)
	}
}

// reExecSelf заменяет текущий процесс файлом path с теми же аргументами и
// окружением. Наборы вернутся через Autostart.
func reExecSelf(path string) error {
	return syscall.Exec(path, os.Args, os.Environ())
}

// stopRuntime останавливает наборы один раз: после успешной установки их уже
// никто не поднимет в этом процессе.
func (m *Manager) stopRuntime() {
	m.stopOnce.Do(m.rt.Close)
}

// ─── обработчики ────────────────────────────────────────────────────────────

// apiUpdateGet отдаёт состояние без сети.
func (m *Manager) apiUpdateGet(req *request) error {
	writeJSON(req.w, http.StatusOK, m.updateStatus())
	return nil
}

// apiUpdateCheck запрашивает GitHub и отдаёт состояние. Ошибка сети — 502 с
// тем же телом статуса: панель читает причину из поля error.
func (m *Manager) apiUpdateCheck(req *request) error {
	_, err := m.checkUpdate(req.r.Context())
	st := m.updateStatus()
	if err != nil {
		m.log.Warn("проверка обновлений не удалась", "err", err)
		writeJSON(req.w, http.StatusBadGateway, st)
		return nil
	}
	writeJSON(req.w, http.StatusOK, st)
	return nil
}

// apiUpdateApply ставит доступный релиз. Ответ уходит до установки, поэтому
// панель не ждёт скачивания; итог виден в GET /api/update.
func (m *Manager) apiUpdateApply(req *request) error {
	m.updateMu.Lock()
	if m.applying {
		m.updateMu.Unlock()
		return conflict("обновление уже идёт")
	}
	rel := m.lastRelease
	if rel == nil || !m.versionOlderLocked(rel.Version) {
		m.updateMu.Unlock()
		return conflict("обновлений нет")
	}
	m.applying = true
	m.updateMu.Unlock()

	writeJSON(req.w, http.StatusOK, map[string]any{"status": "applying", "latest": rel.Version})
	go func() {
		select {
		case <-time.After(updateApplyDelay):
		case <-m.ctx.Done():
			m.updateMu.Lock()
			m.applying = false
			m.updateMu.Unlock()
			return
		}
		m.applyRelease(m.ctx, rel)
	}()
	return nil
}
