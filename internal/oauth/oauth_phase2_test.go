package oauth

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// MED: запись {"key":null} в oauth.json не должна паниковать в Load.
func TestPhase2StoreLoadNullToken(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "oauth.json"), []byte(`{"k":null}`), 0o600); err != nil {
		t.Fatalf("write oauth.json: %v", err)
	}
	s, err := OpenStore(dir)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	if tok, ok := s.Load("k"); ok || tok != nil {
		t.Fatalf("null-токен прочитан как токен: tok=%+v ok=%v", tok, ok)
	}
	if tok, ok := s.Load("missing"); ok || tok != nil {
		t.Fatalf("отсутствующий ключ: tok=%+v ok=%v", tok, ok)
	}
}

// Issue 21: нештатная ошибка Serve будит Wait, а не оставляет его ждать таймаута.
func TestPhase2CallbackServeErrorWakesWait(t *testing.T) {
	c := &Callback{
		srv:      &http.Server{},
		done:     make(chan struct{}),
		res:      make(chan *Result, 1),
		errs:     make(chan error, 1),
		expected: "st-1",
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	_ = ln.Close()
	go c.serve(ln)

	ch := make(chan error, 1)
	go func() {
		_, err := c.Wait(context.Background())
		ch <- err
	}()
	select {
	case err := <-ch:
		if err == nil || !strings.Contains(err.Error(), "HTTP-приёмник кода остановился") {
			t.Fatalf("Wait err = %v, want ошибку Serve", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Wait не проснулся после ошибки Serve")
	}
}

// Issue 21 (paladin 2 / arbiter 5): детерминированно закрывает оба окна гонки.
// 1) Wait выбрал ctx.Done(), но ещё не завершился: доставка не должна дать
// браузеру 200 при возвращённой отмене; Wait обязан вернуть доставленный код.
// 2) Второй redirect после первой доставки, пока Wait ещё не вышел, — 409.
func TestPhase2CallbackRaceNoFalseSuccess(t *testing.T) {
	type outcome struct {
		res *Result
		err error
	}
	t.Run("delivery between ctx.Done and Wait finish", func(t *testing.T) {
		cb := newTestCallback(t, "st-1")
		entered := make(chan struct{})
		release := make(chan struct{})
		var once sync.Once
		unblock := func() { once.Do(func() { close(release) }) }
		defer unblock()
		cb.testHookAfterSelect = func() {
			close(entered)
			<-release
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()
		ch := make(chan outcome, 1)
		go func() {
			res, err := cb.Wait(ctx)
			ch <- outcome{res, err}
		}()
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatal("Wait не дошёл до отмены ctx")
		}
		code, body := get(t, cb.url+"?code=late&state=st-1")
		if code != http.StatusOK || !strings.Contains(body, "Авторизация завершена") {
			t.Fatalf("редирект во время отмены: status=%d body=%q", code, body)
		}
		unblock()
		select {
		case o := <-ch:
			if o.err != nil || o.res == nil || o.res.Code != "late" {
				t.Fatalf("браузер увидел успех, а Wait вернул %+v: %v", o.res, o.err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("Wait не завершился")
		}
	})

	t.Run("second redirect before Wait returns", func(t *testing.T) {
		cb := newTestCallback(t, "st-1")
		entered := make(chan struct{})
		release := make(chan struct{})
		var once sync.Once
		unblock := func() { once.Do(func() { close(release) }) }
		defer unblock()
		cb.testHookAfterSelect = func() {
			close(entered)
			<-release
		}
		ch := make(chan outcome, 1)
		go func() {
			res, err := cb.Wait(context.Background())
			ch <- outcome{res, err}
		}()
		waitUntilWaiting(t, cb)
		if code, _ := get(t, cb.url+"?code=first&state=st-1"); code != http.StatusOK {
			t.Fatalf("первый редирект: status=%d", code)
		}
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatal("Wait не получил результат")
		}
		code, body := get(t, cb.url+"?code=second&state=st-1")
		if code != http.StatusConflict || strings.Contains(body, "Авторизация завершена") {
			t.Fatalf("второй редирект до выхода Wait получил успех: status=%d body=%q", code, body)
		}
		unblock()
		select {
		case o := <-ch:
			if o.err != nil || o.res == nil || o.res.Code != "first" {
				t.Fatalf("Wait вернул %+v: %v", o.res, o.err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("Wait не завершился")
		}
	})
}

// Issue 21: если Wait уже завершился (таймаут/отмена) или результат уже принят,
// повторный редирект не получает ложную страницу успеха.
func TestPhase2CallbackNoFalseSuccess(t *testing.T) {
	t.Run("after wait timeout", func(t *testing.T) {
		cb := newTestCallback(t, "st-1")
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()
		if _, err := cb.Wait(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Wait: %v", err)
		}
		code, body := get(t, cb.url+"?code=late&state=st-1")
		if code != http.StatusConflict || strings.Contains(body, "Авторизация завершена") {
			t.Fatalf("поздний редирект получил успех: status=%d body=%q", code, body)
		}
	})

	t.Run("second redirect after success", func(t *testing.T) {
		cb := newTestCallback(t, "st-1")
		ch := make(chan error, 1)
		go func() {
			_, err := cb.Wait(context.Background())
			ch <- err
		}()
		waitUntilWaiting(t, cb)
		if code, _ := get(t, cb.url+"?code=first&state=st-1"); code != http.StatusOK {
			t.Fatalf("первый редирект: status=%d", code)
		}
		if err := <-ch; err != nil {
			t.Fatalf("Wait: %v", err)
		}
		code, body := get(t, cb.url+"?code=second&state=st-1")
		if code != http.StatusConflict || strings.Contains(body, "Авторизация завершена") {
			t.Fatalf("второй редирект получил успех: status=%d body=%q", code, body)
		}
	})
}
