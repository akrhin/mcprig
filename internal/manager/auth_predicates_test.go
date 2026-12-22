package manager

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// SEC: в proxy-режиме верный секрет без непустого заголовка пользователя не
// пускает: прокси обязан назвать пользователя, иначе панель открыта любому,
// кто знает секрет прокси.
func TestProxyOKRequiresUserHeader(t *testing.T) {
	secret := strings.Repeat("s", 32)
	cases := []struct {
		name   string
		auth   AuthOptions
		header string
		value  string
		set    bool
		want   int
	}{
		{"proxy: нет Remote-User", AuthOptions{ProxySecret: secret}, "Remote-User", "", false, http.StatusUnauthorized},
		{"proxy: пустой Remote-User", AuthOptions{ProxySecret: secret}, "Remote-User", "", true, http.StatusUnauthorized},
		{"proxy: Remote-User есть", AuthOptions{ProxySecret: secret}, "Remote-User", "alice", true, http.StatusOK},
		{"proxy: неверный секрет с Remote-User", AuthOptions{ProxySecret: secret}, "Remote-User", "alice", true, http.StatusUnauthorized},
		{"proxy+password: нет Remote-User", AuthOptions{Password: "pw", ProxySecret: secret}, "Remote-User", "", false, http.StatusUnauthorized},
		{"proxy+password: Remote-User есть", AuthOptions{Password: "pw", ProxySecret: secret}, "Remote-User", "alice", true, http.StatusOK},
		{"свой UserHeader: старый Remote-User не считается", AuthOptions{ProxySecret: secret, UserHeader: "X-Auth-User"}, "Remote-User", "alice", true, http.StatusUnauthorized},
		{"свой UserHeader: заданный заголовок есть", AuthOptions{ProxySecret: secret, UserHeader: "X-Auth-User"}, "X-Auth-User", "bob", true, http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t, tc.auth)
			r := httptest.NewRequest(http.MethodGet, "/api/state", nil)
			gotSecret := secret
			if strings.HasPrefix(tc.name, "proxy: неверный секрет") {
				gotSecret = "wrong"
			}
			r.Header.Set("X-MCP-Proxy-Secret", gotSecret)
			if tc.set {
				r.Header.Set(tc.header, tc.value)
			}
			w := httptest.NewRecorder()
			e.m.ServeHTTP(w, r)
			if w.Code != tc.want {
				t.Fatalf("код %d, ожидался %d: %s", w.Code, tc.want, w.Body.String())
			}
		})
	}
}

// SEC: вход сверяет имя пользователя, а не только пароль; дефолт — admin,
// MCPRIG_USER/логин из формы тоже участвуют.
func TestLoginChecksUsername(t *testing.T) {
	t.Run("кастомный пользователь", func(t *testing.T) {
		e := newEnv(t, AuthOptions{Password: "right", User: "operator"})
		if w := e.do(t, http.MethodPost, "/api/login", map[string]any{"user": "admin", "password": "right"}); w.Code != http.StatusUnauthorized {
			t.Fatalf("чужое имя с верным паролем: код %d, ждали 401", w.Code)
		}
		if w := e.do(t, http.MethodPost, "/api/login", map[string]any{"user": "operator", "password": "wrong"}); w.Code != http.StatusUnauthorized {
			t.Fatalf("свой пользователь с неверным паролем: код %d, ждали 401", w.Code)
		}
		if w := e.do(t, http.MethodPost, "/api/login", map[string]any{"user": "operator", "password": "right"}); w.Code != http.StatusOK {
			t.Fatalf("верная пара: код %d, ждали 200: %s", w.Code, w.Body.String())
		}
	})
	t.Run("дефолтный admin", func(t *testing.T) {
		e := newEnv(t, AuthOptions{Password: "right"})
		if w := e.do(t, http.MethodPost, "/api/login", map[string]any{"user": "root", "password": "right"}); w.Code != http.StatusUnauthorized {
			t.Fatalf("чужое имя по умолчанию: код %d, ждали 401", w.Code)
		}
		if w := e.do(t, http.MethodPost, "/api/login", map[string]any{"user": "admin", "password": "right"}); w.Code != http.StatusOK {
			t.Fatalf("admin по умолчанию: код %d, ждали 200: %s", w.Code, w.Body.String())
		}
	})
	t.Run("форма", func(t *testing.T) {
		e := newEnv(t, AuthOptions{Password: "right", User: "operator"})
		postForm := func(user string) int {
			form := url.Values{"user": {user}, "password": {"right"}}.Encode()
			r := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(form))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			w := httptest.NewRecorder()
			e.m.ServeHTTP(w, r)
			return w.Code
		}
		if code := postForm("admin"); code != http.StatusUnauthorized {
			t.Fatalf("форма с чужим именем: код %d, ждали 401", code)
		}
		if code := postForm("operator"); code != http.StatusSeeOther {
			t.Fatalf("форма с верной парой: код %d, ждали 303", code)
		}
	})
}

func TestFromEnvAuthUsernameAndHeader(t *testing.T) {
	t.Setenv("MCPRIG_USER", "operator")
	t.Setenv("MCPRIG_USER_HEADER", "X-User")
	t.Setenv("MCPRIG_PASSWORD", "pw")
	t.Setenv("MCPRIG_PROXY_SECRET", "")
	opts := FromEnv("test")
	if opts.Auth.User != "operator" || opts.Auth.UserHeader != "X-User" || opts.Auth.Password != "pw" {
		t.Fatalf("FromEnv auth = user:%q header:%q password-set:%v", opts.Auth.User, opts.Auth.UserHeader, opts.Auth.Password != "")
	}
	a, err := newAuth(AuthOptions{Password: "pw"})
	if err != nil {
		t.Fatalf("newAuth: %v", err)
	}
	if a.user != "admin" || a.userHeader != "Remote-User" {
		t.Fatalf("дефолты newAuth: user=%q header=%q", a.user, a.userHeader)
	}
}
