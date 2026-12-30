package main

// mcprig approve — одобрение текущего дескриптора инструмента (или манифеста
// скилла с --skill). Файл карантина принадлежит набору, но пишет его процесс
// набора, поэтому одобрение идёт через панель: она тот же файл читает и
// перезаписывает.

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/akrhin/mcprig/internal/toollock"
)

// approveConfig — что нужно одобрению; в тестах подставляется целиком.
type approveConfig struct {
	Set   string
	All   bool
	Skill bool
	Panel string
	panelCreds
}

func newApproveFlags() (*flag.FlagSet, *approveConfig) {
	c := &approveConfig{}
	fs := flag.NewFlagSet("approve", flag.ContinueOnError)
	fs.StringVar(&c.Set, "set", "main", "имя набора, в котором одобряется инструмент или скилл")
	fs.BoolVar(&c.All, "all", false, "одобрить все изменившиеся инструменты (со --skill — скиллы) набора")
	fs.BoolVar(&c.Skill, "skill", false, "одобрять скиллы: цели вида server/skill, путь /skills/approve")
	panelFlags(fs, &c.Panel, panelHelp, &c.panelCreds)
	return fs, c
}

// runApprove разбирает флаги сам, а не через parseFlags: у команды есть
// позиционные аргументы (server/tool), которые parseFlags отбивает как лишние.
// Так же разбирает свои аргументы runAuth.
func runApprove(args []string) error {
	fs, o := newApproveFlags()
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return flag.ErrHelp
		}
		return &usageError{err.Error()}
	}
	targets := fs.Args()
	kind, targetForm, noun := "tools", "server/tool", "инструменты"
	if o.Skill {
		kind, targetForm, noun = "skills", "server/skill", "скиллы"
	}
	switch {
	case o.All && len(targets) > 0:
		return &usageError{"--all и список целей несовместимы: выберите одно"}
	case !o.All && len(targets) == 0:
		return &usageError{"укажите " + targetForm + " или --all"}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := resolvePanelCreds(&o.panelCreds); err != nil {
		return err
	}
	base := strings.TrimRight(panelBaseURL(o.Panel), "/")
	creds := o.panelCreds
	client, err := newPanelClient(ctx, base, creds)
	if err != nil {
		return err
	}

	if o.All {
		approved, err := panelApprove(ctx, client, base, creds, o.Set, kind, map[string]any{"all": true})
		if err != nil {
			return err
		}
		if len(approved) == 0 {
			fmt.Printf("набор %s: одобрять нечего — все %s совпадают с одобренными\n", o.Set, noun)
			return nil
		}
		fmt.Printf("набор %s: одобрено %d\n", o.Set, len(approved))
		for _, key := range approved {
			fmt.Println("  " + key)
		}
		return nil
	}
	for _, target := range targets {
		server, tool := toollock.Split(target)
		if server == "" || tool == "" {
			return &usageError{fmt.Sprintf("%q: нужен вид %s", target, targetForm)}
		}
		// Автора записи называет панель: CLI идёт тем же API, и поле by в
		// теле не принимается — иначе одобрение выдаёт себя за чужое.
		field := "tool"
		if o.Skill {
			field = "skill"
		}
		body := map[string]any{"server": server, field: tool}
		approved, err := panelApprove(ctx, client, base, creds, o.Set, kind, body)
		if err != nil {
			return err
		}
		// Панель вправе ответить 200 с пустым списком: процесс набора успел
		// записать новое изменение. «Одобрен» тогда было бы неправдой.
		if len(approved) == 0 {
			return fmt.Errorf("набор %s: %s не одобрен — прокси успел увидеть новое изменение", o.Set, target)
		}
		fmt.Printf("набор %s: одобрен %s\n", o.Set, target)
	}
	return nil
}

// approveSkillClientTimeout — таймаут клиента запроса одобрения скилла: ответ
// ждёт подтверждения reload под замком набора (approveReloadBudget =
// reloadBudget+7s), а ctx runApprove даёт 30 с. Дефолт newPanelClient в 10 с
// обрывал бы ожидание раньше бюджета сервера.
const approveSkillClientTimeout = 30 * time.Second

// approveClientForKind — клиент запроса approve: скиллы идут копией с
// клиентским таймаутом approveSkillClientTimeout (30s), инструменты —
// переданным клиентом без изменений.
func approveClientForKind(client *http.Client, kind string) *http.Client {
	if kind != "skills" || client == nil {
		return client
	}
	c := *client
	c.Timeout = approveSkillClientTimeout
	return &c
}

// panelApprove отправляет одно одобрение и возвращает одобренные ключи.
// kind — tools или skills: маршрут одобрения у них общий по форме.
func panelApprove(ctx context.Context, client *http.Client, base string, c panelCreds, set, kind string, body any) ([]string, error) {
	path := "/api/sets/" + set + "/" + kind + "/approve"
	raw, err := panelPost(ctx, approveClientForKind(client, kind), base, c, path, body)
	if err != nil {
		return nil, err
	}
	var out struct {
		Approved    []string `json:"approved"`
		ReloadError string   `json:"reloadError"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("панель %s: %s: %w", base, path, err)
	}
	if out.ReloadError != "" {
		return nil, fmt.Errorf("панель %s: %s: одобрение записано, но набор не применил перезагрузку: %s", base, path, out.ReloadError)
	}
	return out.Approved, nil
}
