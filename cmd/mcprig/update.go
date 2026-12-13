package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/akrhin/mcprig/internal/selfupdate"
)

// errUpdateAvailable — обновление есть; main выходит с кодом 1 без лишней
// строки об ошибке: текст уже напечатан.
var errUpdateAvailable = errors.New("доступно обновление")

// updateTimeout — бюджет всей операции: проверка плюс скачивание сборки.
const updateTimeout = 5 * time.Minute

// runSystemctl — вызов systemd; переменная, чтобы тесты не трогали живой
// systemd.
var runSystemctl = func(ctx context.Context, args ...string) error {
	return exec.CommandContext(ctx, "systemctl", args...).Run()
}

// updateCmd — разобранные флаги update; в тестах заполняется целиком.
type updateCmd struct {
	check   bool
	force   bool
	restart bool
	json    bool
	repo    string
	api     string
	target  string
	version string
}

// updateReport — одна строка JSON вместо текста.
type updateReport struct {
	Current   string `json:"current"`
	Latest    string `json:"latest"`
	Available bool   `json:"available"`
	Updated   bool   `json:"updated"`
	Path      string `json:"path,omitempty"`
}

// newUpdateFlags описывает флаги update. --api и --target скрыты: они для
// тестов и стенда, а не для пользователя.
func newUpdateFlags(u *updateCmd) *flag.FlagSet {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	fs.BoolVar(&u.check, "check", false, "только проверить: код 1, когда обновление доступно")
	fs.BoolVar(&u.force, "force", false, "ставить последний релиз, даже если версии совпадают")
	fs.BoolVar(&u.restart, "restart", false, "перезапустить панель через systemd после установки")
	fs.BoolVar(&u.json, "json", false, "машинный вывод")
	fs.StringVar(&u.repo, "repo", selfupdate.DefaultRepo, "репозиторий GitHub owner/name")
	fs.StringVar(&u.api, "api", "https://api.github.com", "адрес GitHub API")
	fs.StringVar(&u.target, "target", "", "файл, который заменяется (по умолчанию текущий бинарник)")
	fs.Usage = func() {
		out := fs.Output()
		fmt.Fprintln(out, "usage: mcprig update [--check] [--force] [--restart] [--json] [--repo owner/name]")
		fmt.Fprintln(out, "проверяет последний релиз GitHub и заменяет текущий бинарник")
		fmt.Fprintln(out, "  --check    только проверить: код 1, когда обновление доступно")
		fmt.Fprintln(out, "  --force    ставить последний релиз, даже если версии совпадают")
		fmt.Fprintln(out, "  --restart  перезапустить панель через systemd после установки")
		fmt.Fprintln(out, "  --json     одна строка JSON вместо текста")
		fmt.Fprintf(out, "  --repo     репозиторий GitHub owner/name (по умолчанию %s)\n", selfupdate.DefaultRepo)
	}
	return fs
}

// runUpdate разбирает флаги и выполняет обновление. Позиционных аргументов нет.
func runUpdate(args []string) error {
	u := &updateCmd{version: version}
	fs := newUpdateFlags(u)
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), updateTimeout)
	defer cancel()
	return u.run(ctx)
}

// run — проверка релиза и, когда он нужен, установка. Всё, что должно быть
// видно в итоге, печатается здесь: main добавит только строку ошибки.
func (u *updateCmd) run(ctx context.Context) error {
	target, err := u.targetPath()
	if err != nil {
		return err
	}
	client := selfupdate.New(selfupdate.Client{
		Repo:    u.repo,
		API:     u.api,
		Token:   updateToken(),
		Version: u.version,
	})
	rel, err := client.Latest(ctx)
	if err != nil {
		return fmt.Errorf("проверка обновлений: %w", err)
	}

	// Сравнивать нечего у сборки "dev" и подобных: без --force это ошибка, с
	// ним ставим последний релиз не спрашивая.
	available := true
	cmp, cmpErr := selfupdate.CompareVersions(u.version, rel.Version)
	switch {
	case cmpErr != nil && !u.force:
		return fmt.Errorf("локальная версия %q не сравнивается с релизом %s: обновитесь вручную или с --force", u.version, rel.Version)
	case cmpErr == nil && cmp >= 0 && !u.force:
		available = false
	}

	if !available {
		return u.print(updateReport{Current: u.version, Latest: rel.Version}, nil,
			fmt.Sprintf("Обновлений нет: %s — последняя версия", u.version))
	}

	if u.check {
		return u.print(updateReport{Current: u.version, Latest: rel.Version, Available: true}, errUpdateAvailable,
			fmt.Sprintf("Доступна версия %s (текущая %s)", rel.Version, u.version))
	}

	res, err := client.Apply(ctx, rel, target)
	if err != nil {
		return fmt.Errorf("установка: %w", err)
	}
	rep := updateReport{Current: u.version, Latest: rel.Version, Available: true, Updated: true, Path: res.Path}
	if err := u.print(rep, nil, fmt.Sprintf("Обновлено %s → %s: %s", res.From, res.To, res.Path)); err != nil {
		return err
	}
	if u.restart {
		return u.restartPanel(ctx)
	}
	return nil
}

// targetPath — файл, который заменяется: --target, иначе текущий бинарник со
// снятыми символическими ссылками (Apply сам отверг бы ссылку).
func (u *updateCmd) targetPath() (string, error) {
	if u.target != "" {
		return u.target, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("путь текущего бинарника: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		return resolved, nil
	}
	return exe, nil
}

// print печатает одну строку JSON или фразу и возвращает ret: у --check
// печать удачна только вместе с errUpdateAvailable.
func (u *updateCmd) print(rep updateReport, ret error, prose string) error {
	if u.json {
		body, err := json.Marshal(rep)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintln(os.Stdout, string(body)); err != nil {
			return err
		}
		return ret
	}
	if _, err := fmt.Fprintln(os.Stdout, prose); err != nil {
		return err
	}
	return ret
}

// restartPanel перезапускает панель: сначала пользовательский юнит, затем
// системный. Панели в systemd нет — подсказка и успех: обновление уже стоит.
func (u *updateCmd) restartPanel(ctx context.Context) error {
	if err := runSystemctl(ctx, "--user", "is-active", "--quiet", "mcprig.service"); err == nil {
		if err := runSystemctl(ctx, "--user", "restart", "mcprig.service"); err != nil {
			return fmt.Errorf("перезапуск: %w", err)
		}
		u.say("Перезапуск: systemctl --user restart mcprig.service")
		return nil
	}
	if err := runSystemctl(ctx, "is-active", "--quiet", "mcprig.service"); err == nil {
		if err := runSystemctl(ctx, "restart", "mcprig.service"); err != nil {
			return fmt.Errorf("перезапуск: %w", err)
		}
		u.say("Перезапуск: systemctl restart mcprig.service")
		return nil
	}
	u.say("панель не найдена в systemd: перезапустите mcprig вручную")
	return nil
}

// say печатает строку о перезапуске. В режиме --json она уходит в stderr:
// stdout остаётся одной строкой JSON, которую читает машина.
func (u *updateCmd) say(msg string) {
	if u.json {
		fmt.Fprintln(os.Stderr, msg)
		return
	}
	fmt.Fprintln(os.Stdout, msg)
}

// updateToken — токен GitHub: высокий лимит запросов (анонимно 60 в час).
// Первое заданное имя выигрывает.
func updateToken() string {
	for _, name := range []string{"MCPRIG_UPDATE_TOKEN", "GITHUB_TOKEN", "GH_TOKEN"} {
		if v := strings.TrimSpace(os.Getenv(name)); v != "" {
			return v
		}
	}
	return ""
}
