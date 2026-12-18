package registry

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
)

// Skip is one import entry that did not make it in, with the reason.
type Skip struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// Import adds servers from a decoded MCPHub/lazy-mcp `mcpServers` object. Each
// value is a command string, an argv array or a server object. A bad entry is
// reported in skipped and does not stop the rest; existing names are skipped,
// not overwritten. A failed save is reported as a Skip with an empty name.
func (s *Store) Import(entries map[string]json.RawMessage) ([]string, []Skip) {
	s.mu.Lock()
	defer s.mu.Unlock()

	names := make([]string, 0, len(entries))
	for name := range entries {
		names = append(names, name)
	}
	sort.Strings(names)

	next := s.data.clone()
	var added []string
	var skipped []Skip
	for _, name := range names {
		if s.serverLocked(name) != nil {
			skipped = append(skipped, Skip{Name: name, Reason: "сервер уже есть в реестре"})
			continue
		}
		in, err := importObject(entries[name])
		if err != nil {
			skipped = append(skipped, Skip{Name: name, Reason: err.Error()})
			continue
		}
		srv, err := parseServer(name, in)
		if err != nil {
			skipped = append(skipped, Skip{Name: name, Reason: err.Error()})
			continue
		}
		next.Servers = append(next.Servers, srv)
		added = append(added, name)
	}
	if len(added) > 0 {
		if err := s.commitLocked(next); err != nil {
			return nil, append(skipped, Skip{Reason: err.Error()})
		}
	}
	return added, skipped
}

// importObject turns one import value into a server body: an argv array or an
// object as is. A bare string used to be split into argv, but a path with spaces
// broke silently; it is refused instead.
func importObject(raw json.RawMessage) (map[string]json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if isNull(trimmed) {
		return nil, errors.New("запись должна быть объектом или массивом команд")
	}
	switch trimmed[0] {
	case '{':
		return decodeObject(trimmed)
	case '"':
		return nil, errors.New("command: передайте массив строк, а не строку")
	case '[':
		var argv []string
		if err := json.Unmarshal(trimmed, &argv); err != nil {
			return nil, errors.New("command должен быть массивом строк")
		}
		encoded, err := json.Marshal(argv)
		if err != nil {
			return nil, err
		}
		return map[string]json.RawMessage{"command": encoded}, nil
	default:
		return nil, errors.New("запись должна быть объектом или массивом команд")
	}
}

// ExportSet renders one set as `{"mcpServers":{…}}`, keeping `${VAR}`
// references in env and headers unexpanded.
func (s *Store) ExportSet(id string) (map[string]any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	set := s.setLocked(id)
	if set == nil {
		return nil, fmt.Errorf("набор %s не найден", id)
	}
	servers := make(map[string]any, len(set.Servers))
	for _, name := range set.Servers {
		srv := s.serverLocked(name)
		if srv == nil {
			return nil, fmt.Errorf("набор %s ссылается на сервер %s, которого нет в реестре — экспорт неполон", id, name)
		}
		servers[name] = exportServer(srv)
	}
	return map[string]any{"mcpServers": servers}, nil
}

func exportServer(srv Server) map[string]any {
	out := map[string]any{"enabled": srv.Enabled}
	if len(srv.Command) > 0 {
		out["command"] = srv.Command
	}
	if srv.URL != "" {
		out["url"] = srv.URL
	}
	if len(srv.Env) > 0 {
		out["env"] = srv.Env
	}
	if len(srv.Headers) > 0 {
		out["headers"] = srv.Headers
	}
	if srv.Description != "" {
		out["description"] = srv.Description
	}
	if srv.Hint != "" {
		out["hint"] = srv.Hint
	}
	if srv.Cwd != "" {
		out["cwd"] = srv.Cwd
	}
	if len(srv.Tags) > 0 {
		out["tags"] = srv.Tags
	}
	// nil — поля не было; пустой массив — встроенные алиасы выключены явно.
	if srv.Aliases != nil {
		out["aliases"] = srv.Aliases
	}
	if len(srv.EnvAllow) > 0 {
		out["envAllow"] = srv.EnvAllow
	}
	if srv.Sandbox != nil {
		out["sandbox"] = srv.Sandbox
	}
	// permissions и expose импорт принимает; без них реимпорт молча снимал
	// deny-правила и выключенные поверхности. nil — поля не было.
	if srv.Permissions != nil {
		out["permissions"] = srv.Permissions
	}
	if srv.Expose != nil {
		out["expose"] = srv.Expose
	}
	// oauth импорт принимает; без него реимпорт терял блок целиком вместе с
	// clientSecret. nil — поля не было.
	if srv.OAuth != nil {
		out["oauth"] = srv.OAuth
	}
	// skillsDir — путь прокси, а не часть процесса сервера: без него экспорт →
	// реимпорт терял каталог скиллов.
	if srv.SkillsDir != "" {
		out["skillsDir"] = srv.SkillsDir
	}
	if srv.SkillsPriority != "" {
		out["skillsPriority"] = srv.SkillsPriority
	}
	return out
}
