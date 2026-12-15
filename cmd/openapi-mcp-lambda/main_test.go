package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-lambda-go/lambdacontext"
	"github.com/wroud/openapi-mcp-server/proxy"
)

const document = `{"openapi":"3.1.0","info":{"title":"API","version":"1"},"security":[{"bearer":[]}],
"components":{"securitySchemes":{"bearer":{"type":"http","scheme":"bearer"}}},
"paths":{"/api/private":{"get":{"operationId":"getPrivate","responses":{"200":{"description":"OK"}}}}}}`

const toolCall = `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"getPrivate","arguments":{}}}`

func TestRequestLogLinesCarryInvocationIdentity(t *testing.T) {
	var buffer bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(requestLogHandler{slog.NewJSONHandler(&buffer, nil)}))
	t.Cleanup(func() { slog.SetDefault(previous) })

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/openapi.json" {
			fmt.Fprint(w, document)
			return
		}
		fmt.Fprint(w, `{"ok":true}`)
	}))
	t.Cleanup(upstream.Close)
	server, err := proxy.NewServer(proxy.Config{SchemaURL: upstream.URL + "/openapi.json", ResourceMetadataURL: "https://example.com/.well-known/oauth-protected-resource", ChallengeScope: "pixly"})
	if err != nil {
		t.Fatal(err)
	}
	handler := newHandler(server, "/mcp")

	cases := []struct {
		message       string
		body          string
		authorization string
	}{
		{"MCP client initialized", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`, ""},
		{"Sign-in challenge", toolCall, ""},
		{"MCP tool call", toolCall, "Bearer token"},
	}
	for _, c := range cases {
		t.Run(c.message, func(t *testing.T) {
			buffer.Reset()
			headers := map[string]string{"content-type": "application/json", "accept": "application/json, text/event-stream", "mcp-protocol-version": "2025-03-26"}
			if c.authorization != "" {
				headers["authorization"] = c.authorization
			}
			event := events.APIGatewayV2HTTPRequest{
				Version: "2.0", RawPath: "/mcp", Headers: headers, Body: c.body,
				RequestContext: events.APIGatewayV2HTTPRequestContext{RequestID: "apigw-1", HTTP: events.APIGatewayV2HTTPRequestContextHTTPDescription{Method: "POST", Path: "/mcp", SourceIP: "203.0.113.7"}},
			}
			ctx := lambdacontext.NewContext(context.Background(), &lambdacontext.LambdaContext{AwsRequestID: "lambda-1"})

			if _, err := handler(ctx, event); err != nil {
				t.Fatal(err)
			}

			entry := logLine(t, buffer.String(), c.message)
			if entry["aws.apigateway.request_id"] != "apigw-1" || entry["faas.invocation_id"] != "lambda-1" || entry["client.address"] != "203.0.113.7" {
				t.Errorf("line lacks the invocation identity: %v", entry)
			}
		})
	}
}

func logLine(t *testing.T, output string, message string) map[string]any {
	t.Helper()
	for _, line := range strings.Split(strings.TrimSpace(output), "\n") {
		var entry map[string]any
		if json.Unmarshal([]byte(line), &entry) == nil && entry["msg"] == message {
			return entry
		}
	}
	t.Fatalf("no %q line in %s", message, output)
	return nil
}
