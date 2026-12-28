package proxy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func captureLogs(t *testing.T, message ...string) func() []map[string]any {
	t.Helper()
	if len(message) == 0 {
		message = []string{"MCP tool call"}
	}
	var buffer bytes.Buffer
	var lock sync.Mutex
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(lockedWriter{&buffer, &lock}, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return func() []map[string]any {
		lock.Lock()
		defer lock.Unlock()
		var lines []map[string]any
		for _, line := range strings.Split(strings.TrimSpace(buffer.String()), "\n") {
			var entry map[string]any
			if json.Unmarshal([]byte(line), &entry) == nil && slices.Contains(message, fmt.Sprint(entry["msg"])) {
				lines = append(lines, entry)
			}
		}
		return lines
	}
}

func TestToolCallsAreLogged(t *testing.T) {
	logs := captureLogs(t)
	config := challengeConfig()
	config.LogMetaKeys = []string{"openai/session", "openai/subject"}
	fixture := newProtectedFixture(t, config)
	public := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"getPublic","arguments":{},"_meta":{"openai/session":"conversation-1","openai/userLocation":{"city":"Hidden"}}}}`
	post(t, fixture.handler, public, http.Header{"User-Agent": {chatGPTAgent}})
	post(t, fixture.handler, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"getPublic","arguments":{"query":{"secret":"hunter2"}}}}`, nil)
	post(t, fixture.handler, callBody("getPrivate"), http.Header{"User-Agent": {"claude-code/2.1"}})
	fixture.status.Store(400)
	post(t, fixture.handler, callBody("getPrivate"), http.Header{"Authorization": {"Bearer secret-token"}})
	post(t, fixture.handler, callBody("missingTool"), nil)

	want := []map[string]any{
		{"gen_ai.tool.name": "getPublic", "authenticated": false, "user_agent": chatGPTAgent, "error.type": nil, "meta": map[string]any{"openai/session": "conversation-1"}},
		{"gen_ai.tool.name": "getPublic", "error.type": "tool_error", "arguments": []any{"query.secret"}, "error.message": "The call has no field query.\nNothing was sent. Correct this and call the tool again."},
		{"gen_ai.tool.name": "getPrivate", "error.type": "tool_error", "authenticated": false, "error.message": "Sign in to use this tool"},
		{"gen_ai.tool.name": "getPrivate", "error.type": "400", "authenticated": true, "http.response.status_code": 400, "error.message": `{"ok":true}`},
		{"gen_ai.tool.name": "missingTool", "error.type": "jsonrpc_error"},
	}
	lines := logs()
	if len(lines) != len(want) {
		t.Fatalf("want %d tool call lines, got %v", len(want), lines)
	}
	for i, fields := range want {
		fields["metric_name"] = "McpToolCall"
		for key, value := range fields {
			got, _ := json.Marshal(lines[i][key])
			expected, _ := json.Marshal(value)
			if string(got) != string(expected) {
				t.Fatalf("line %d %s = %s, want %s: %v", i, key, got, expected, lines[i])
			}
		}
		if _, ok := lines[i]["duration_ms"].(float64); !ok {
			t.Fatalf("line %d has no duration: %v", i, lines[i])
		}
	}
	encoded, _ := json.Marshal(lines)
	for _, secret := range []string{"hunter2", "secret-token", "Hidden"} {
		if strings.Contains(string(encoded), secret) {
			t.Fatalf("%s logged: %s", secret, encoded)
		}
	}
}

func TestToolCallErrorMessageIsBounded(t *testing.T) {
	message := toolCallErrorMessage(&mcp.CallToolResult{IsError: true, StructuredContent: map[string]any{"status": 500, "body": strings.Repeat("x", 5000)}})
	if len(message) != maxLoggedErrorBytes {
		t.Fatalf("length %d", len(message))
	}
}

func TestToolCallsLogSelectedResponseHeaders(t *testing.T) {
	logs := captureLogs(t)
	config := challengeConfig()
	config.LogResponseHeaders = []string{" apigw-requestid", "X-Missing"}
	fixture := newProtectedFixture(t, config)
	post(t, fixture.handler, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"getPublic","arguments":{}}}`, nil)
	post(t, fixture.handler, callBody("getPrivate"), nil)

	lines := logs()
	if len(lines) != 2 {
		t.Fatalf("want 2 tool call lines, got %v", lines)
	}
	if got := lines[0]["http.response.header.apigw-requestid"]; got != "backend-request-1" {
		t.Fatalf("backend request id = %v: %v", got, lines[0])
	}
	if _, ok := lines[1]["http.response.header.apigw-requestid"]; ok {
		t.Fatalf("challenge without a backend call logged a response header: %v", lines[1])
	}
	encoded, _ := json.Marshal(lines)
	for _, unwanted := range []string{"do-not-log", "x-missing"} {
		if strings.Contains(string(encoded), unwanted) {
			t.Fatalf("%s logged: %s", unwanted, encoded)
		}
	}
}

func TestToolCallsLogLeafArgumentNamesAndSelectedValues(t *testing.T) {
	logs := captureLogs(t)
	config := challengeConfig()
	config.LogArgumentValues = []string{"body.config.version", " query.type", "body.config.projects", "path.missing"}
	fixture := newProtectedFixture(t, config)
	call := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"getPublic","arguments":{"query":{"type":"PAPER","note":"hunter2"},"body":{"name":"Private name","config":{"version":"26.3.0","motd":"hunter2","projects":["a"]}}}}}`
	post(t, fixture.handler, call, nil)

	lines := logs()
	if len(lines) != 1 {
		t.Fatalf("want 1 tool call line, got %v", lines)
	}
	names, _ := json.Marshal(lines[0]["arguments"])
	if string(names) != `["body.config.motd","body.config.projects","body.config.version","body.name","query.note","query.type"]` {
		t.Fatalf("arguments = %s", names)
	}
	values, _ := json.Marshal(lines[0]["argument_values"])
	if string(values) != `{"body.config.version":"26.3.0","query.type":"PAPER"}` {
		t.Fatalf("argument_values = %s", values)
	}
	encoded, _ := json.Marshal(lines)
	for _, secret := range []string{"hunter2", "Private name"} {
		if strings.Contains(string(encoded), secret) {
			t.Fatalf("%s logged: %s", secret, encoded)
		}
	}
}
