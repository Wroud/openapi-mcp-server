package proxy

import (
	"net/http"
	"testing"
)

func TestConnectionStepsLogTheCaller(t *testing.T) {
	const hash = "930bbdc51b6aed5c"
	for _, hashed := range []bool{true, false} {
		config := challengeConfig()
		config.LogCredentialHash = hashed
		fixture := newProtectedFixture(t, config)
		for message, body := range map[string]string{
			"MCP client initialized": `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`,
			"MCP tools listed":       `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`,
			"MCP tool call":          callBody("getPrivate"),
		} {
			logs := captureLogs(t, message)
			post(t, fixture.handler, body, http.Header{"Authorization": {"Bearer secret-token"}, "User-Agent": {"claude-code/2.1"}})
			post(t, fixture.handler, body, nil)
			lines := logs()
			if len(lines) != 2 {
				t.Fatalf("%s: want 2 lines, got %v", message, lines)
			}
			signedIn, anonymous := lines[0], lines[1]
			if signedIn["authenticated"] != true || anonymous["authenticated"] != false || signedIn["user_agent"] != "claude-code/2.1" {
				t.Errorf("%s: caller not described: %v", message, lines)
			}
			if got := signedIn["credential.hash"]; hashed && got != hash || !hashed && got != nil {
				t.Errorf("%s: credential.hash = %v with hashing %v", message, got, hashed)
			}
			if anonymous["credential.hash"] != nil {
				t.Errorf("%s: a call without credentials has a hash", message)
			}
		}
	}
}
