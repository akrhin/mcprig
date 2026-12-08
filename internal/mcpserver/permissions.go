// Policy answers for invoke_command: lazy-mcp's `permissions` block and, after
// it, the calling key's profile. The gate itself lives in internal/config so
// the panel's browse path can apply the same permission rules.
package mcpserver

import (
	"context"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/stats"
)

// denyReason applies lazy-mcp's resolution order and reports whether the call
// is denied, together with the rule's message.
func denyReason(global, server *config.Permissions, serverName, command string) (string, bool) {
	return config.DenyReason(global, server, serverName, command)
}

// callerProfile resolves the access key's profile from the request context. The
// key is found by its fingerprint, not by the display label: a label is a note
// the owner or the client chose. An empty name means no key (open set, stdio)
// or a key without a profile, which is unrestricted by profile.
//
// Отсутствие записи — это ключ без профиля (keyProfiles их не пишет), а не
// устаревшая строка: keepLiveTransport откатывает таблицу вместе с транспортом.
//
// cfg is the caller's snapshot: a reload between two reads could otherwise
// answer with one generation's token table and another's profiles.
func callerProfile(ctx context.Context, cfg *config.Config) (string, *config.Profile) {
	fp := stats.ClientKey(ctx)
	if fp == "" || cfg.Transport == nil {
		return "", nil
	}
	name := cfg.Transport.KeyProfiles[fp]
	if name == "" {
		return "", nil
	}
	return name, cfg.Profiles[name]
}

// gate applies permissions first, then the caller's profile: a profile narrows
// what permissions allowed and never widens it, so a denied call keeps the
// permissions message. A name without a matching block denies everything —
// deleting a profile must not silently widen a key that still refers to it.
//
// Одно решение читает один снимок конфига: глобальные правила и профиль идут
// из него, серверное правило — из снимка самой записи (perms). Два чтения
// m.config() давали окно, где решение смешивало два поколения.
func (m *Manager) gate(ctx context.Context, serverName, command string, perms *config.Permissions) (string, bool) {
	cfg := m.config()
	if message, denied := denyReason(cfg.Permissions, perms, serverName, command); denied {
		return message, true
	}
	name, profile := callerProfile(ctx, cfg)
	if name == "" {
		return "", false
	}
	if profile == nil || !profile.Allows(serverName, command) {
		return "профиль " + name + " не разрешает " + serverName + "/" + command, true
	}
	return "", false
}

// gatePath applies the two policy layers to a call inside a nested set: the
// root's own rules see "<rest>/<tool>", global rules and the profile see the
// full path with the bare tool. The inner set re-checks its own rules.
func (m *Manager) gatePath(ctx context.Context, e *entry, rest, command string, perms *config.Permissions) (string, bool) {
	cfg := m.config()
	full := e.server().Name + "/" + rest
	if message, denied := config.DenyReasonFor(cfg.Permissions, perms, e.server().Name, rest+"/"+command, full, command); denied {
		return message, true
	}
	name, profile := callerProfile(ctx, cfg)
	if name == "" {
		return "", false
	}
	if profile == nil || !profile.Allows(full, command) {
		return "профиль " + name + " не разрешает " + full + "/" + command, true
	}
	return "", false
}

// blockedResult is the lazy-mcp policy shape host hooks look for.
func blockedResult(serverName, command, message string) *mcp.CallToolResult {
	if message == "" {
		message = "tool '" + serverName + ":" + command + "' is denied"
	}
	return &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{&mcp.TextContent{Text: "🚫 Blocked by mcprig policy: " + message}},
		Meta:    mcp.Meta{"lazyMcpPolicy": "blocked"},
	}
}

// catalogPermissionsPath filters a catalog whose rows may address a path inside
// a nested set: the server layer is the root's rules with "<rest>/<name>", the
// global layer sees the full path with the bare name. Local rows keep the old
// single-layer check.
func (m *Manager) catalogPermissionsPath(cmds []commandInfo) []commandInfo {
	global := m.config().Permissions
	perServer := make(map[string]*config.Permissions, 2)
	permsOf := func(server string) *config.Permissions {
		if p, ok := perServer[server]; ok {
			return p
		}
		var p *config.Permissions
		if e := m.find(server); e != nil {
			p = e.server().Permissions
		}
		perServer[server] = p
		return p
	}
	out := make([]commandInfo, 0, len(cmds))
	for _, cmd := range cmds {
		root, rest, isPath := m.pathRoot(cmd.Server)
		if isPath {
			if _, denied := config.DenyReasonFor(global, permsOf(root), root, rest+"/"+cmd.Name, cmd.Server, cmd.Name); denied {
				continue
			}
			out = append(out, cmd)
			continue
		}
		if _, denied := denyReason(global, permsOf(cmd.Server), cmd.Server, cmd.Name); denied {
			continue
		}
		out = append(out, cmd)
	}
	return out
}

// pathRoot splits a nested path into the root server nobody named exactly and
// the rest handed to it. An exact server name always wins, as in resolveServer.
func (m *Manager) pathRoot(server string) (root, rest string, ok bool) {
	if m.find(server) != nil {
		return "", "", false
	}
	root, rest, ok = strings.Cut(server, "/")
	if !ok || m.find(root) == nil {
		return "", "", false
	}
	return root, rest, true
}

// catalogPermissions drops the commands permissions deny, so the catalog never
// offers a name invoke_command refuses: a rule or a profile that hides a call
// must hide it everywhere the key can look. Paths get the two-layer check of
// catalogPermissionsPath.
func (m *Manager) catalogPermissions(cmds []commandInfo) []commandInfo {
	return m.catalogPermissionsPath(cmds)
}
