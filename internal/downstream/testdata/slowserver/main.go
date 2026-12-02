// Command slowserver — stdio MCP-сервер, который после закрытия stdin живёт ещё
// долго. Так проверяется, что закрытие живой сессии даёт серверу closeGrace, а
// не шлёт SIGTERM сразу.
package main

import (
	"bufio"
	"encoding/json"
	"os"
	"time"
)

func main() {
	in := bufio.NewReader(os.Stdin)
	out := json.NewEncoder(os.Stdout)
	for {
		line, err := in.ReadBytes('\n')
		if err != nil {
			// stdin закрыт: как настоящий сервер, выходим сами, но не сразу —
			// быстрее closeGrace тест не отличит ожидание от SIGTERM.
			time.Sleep(10 * time.Second)
			return
		}
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if json.Unmarshal(line, &req) != nil || req.ID == nil {
			continue // уведомление
		}
		if req.Method == "initialize" {
			_ = out.Encode(map[string]any{
				"jsonrpc": "2.0", "id": req.ID,
				"result": map[string]any{
					"protocolVersion": "2025-03-26",
					"capabilities":    map[string]any{},
					"serverInfo":      map[string]any{"name": "slowserver", "version": "test"},
				},
			})
			continue
		}
		_ = out.Encode(map[string]any{
			"jsonrpc": "2.0", "id": req.ID,
			"error": map[string]any{"code": -32601, "message": "Method not found"},
		})
	}
}
