package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	maxLoggedErrorBytes    = 1024
	maxLoggedArgumentNames = 64
	maxLoggedArgumentName  = 96
	maxLoggedHeaderBytes   = 256
	maxLoggedValueBytes    = 256
)

type responseHeadersKey struct{}

type responseHeaderRecorder struct {
	names      []string
	attributes []any
}

func recordResponseHeaders(ctx context.Context, headers http.Header) {
	recorder, ok := ctx.Value(responseHeadersKey{}).(*responseHeaderRecorder)
	if !ok {
		return
	}
	for _, name := range recorder.names {
		if value := headers.Get(name); value != "" {
			recorder.attributes = append(recorder.attributes, "http.response.header."+strings.ToLower(name), truncateUTF8(value, maxLoggedHeaderBytes))
		}
	}
}

func uniqueTrimmed(values []string, normalize func(string) string) []string {
	var unique []string
	for _, value := range values {
		if value = normalize(strings.TrimSpace(value)); value != "" && !slices.Contains(unique, value) {
			unique = append(unique, value)
		}
	}
	return unique
}

func identity(value string) string { return value }

func toolCallLogging(authHeaders []string, metaKeys []string, responseHeaders []string, valuePaths []string) mcp.Middleware {
	responseHeaders = uniqueTrimmed(responseHeaders, http.CanonicalHeaderKey)
	valuePaths = uniqueTrimmed(valuePaths, identity)
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			call, ok := req.GetParams().(*mcp.CallToolParamsRaw)
			if method != "tools/call" || !ok {
				return next(ctx, method, req)
			}
			var recorder *responseHeaderRecorder
			if len(responseHeaders) > 0 {
				recorder = &responseHeaderRecorder{names: responseHeaders}
				ctx = context.WithValue(ctx, responseHeadersKey{}, recorder)
			}
			started := time.Now()
			result, err := next(ctx, method, req)
			headers := requestHeaders(ctx, req)
			attributes := []any{
				"metric_name", "McpToolCall",
				"mcp.method.name", method,
				"gen_ai.tool.name", call.Name,
				"authenticated", slices.ContainsFunc(authHeaders, func(name string) bool { return headers.Get(name) != "" }),
				"user_agent", headers.Get("User-Agent"),
				"duration_ms", time.Since(started).Milliseconds(),
			}
			leaves := argumentLeaves(call.Arguments)
			if names := argumentNames(leaves); len(names) > 0 {
				attributes = append(attributes, "arguments", names)
			}
			if values := selectedArgumentValues(leaves, valuePaths); values != nil {
				attributes = append(attributes, "argument_values", values)
			}
			if meta := selectedMeta(call.Meta, metaKeys); meta != nil {
				attributes = append(attributes, "meta", meta)
			}
			if recorder != nil {
				attributes = append(attributes, recorder.attributes...)
			}
			slog.InfoContext(ctx, "MCP tool call", append(attributes, outcomeAttributes(result, err)...)...)
			return result, err
		}
	}
}

func outcomeAttributes(result mcp.Result, err error) []any {
	if err != nil {
		return []any{"error.type", "jsonrpc_error", "error.message", truncateUTF8(err.Error(), maxLoggedErrorBytes)}
	}
	tool, ok := result.(*mcp.CallToolResult)
	if !ok || !tool.IsError {
		return nil
	}
	errorType := "tool_error"
	attributes := []any{}
	if structured, ok := tool.StructuredContent.(map[string]any); ok {
		if status, ok := structured["status"].(int); ok {
			errorType = strconv.Itoa(status)
			attributes = append(attributes, "http.response.status_code", status)
		}
	}
	return append(attributes, "error.type", errorType, "error.message", toolCallErrorMessage(tool))
}

func toolCallErrorMessage(result *mcp.CallToolResult) string {
	message := ""
	if structured, ok := result.StructuredContent.(map[string]any); ok {
		message, _ = structured["body"].(string)
	}
	if message == "" && len(result.Content) > 0 {
		if text, ok := result.Content[0].(*mcp.TextContent); ok {
			message = text.Text
		}
	}
	return truncateUTF8(message, maxLoggedErrorBytes)
}

func argumentLeaves(arguments json.RawMessage) map[string]any {
	leaves := map[string]any{}
	decoder := json.NewDecoder(bytes.NewReader(arguments))
	decoder.UseNumber()
	var groups map[string]any
	if decoder.Decode(&groups) != nil {
		return leaves
	}
	for group, value := range groups {
		collectLeaves(leaves, group, value)
	}
	return leaves
}

func collectLeaves(leaves map[string]any, path string, value any) {
	fields, ok := value.(map[string]any)
	if !ok || len(fields) == 0 {
		leaves[path] = value
		return
	}
	for field, child := range fields {
		collectLeaves(leaves, path+"."+field, child)
	}
}

func argumentNames(leaves map[string]any) []string {
	names := make([]string, 0, len(leaves))
	for name := range leaves {
		names = append(names, truncateUTF8(name, maxLoggedArgumentName))
	}
	slices.Sort(names)
	if len(names) > maxLoggedArgumentNames {
		names = names[:maxLoggedArgumentNames]
	}
	return names
}

func selectedArgumentValues(leaves map[string]any, paths []string) map[string]any {
	var selected map[string]any
	for _, path := range paths {
		var value any
		switch typed := leaves[path].(type) {
		case string:
			value = truncateUTF8(typed, maxLoggedValueBytes)
		case json.Number, bool:
			value = typed
		default:
			continue
		}
		if selected == nil {
			selected = make(map[string]any)
		}
		selected[path] = value
	}
	return selected
}

func selectedMeta(meta mcp.Meta, keys []string) map[string]any {
	var selected map[string]any
	for _, key := range keys {
		if value, ok := meta[key]; ok {
			if selected == nil {
				selected = make(map[string]any)
			}
			selected[key] = value
		}
	}
	return selected
}

func truncateUTF8(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	return strings.ToValidUTF8(text[:limit], "")
}
