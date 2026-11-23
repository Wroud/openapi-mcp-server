package proxy

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	maxLoggedErrorBytes    = 1024
	maxLoggedArgumentNames = 32
	maxLoggedArgumentName  = 64
)

func toolCallLogging(authHeaders []string, metaKeys []string) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			call, ok := req.GetParams().(*mcp.CallToolParamsRaw)
			if method != "tools/call" || !ok {
				return next(ctx, method, req)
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
			if names := argumentNames(call.Arguments); len(names) > 0 {
				attributes = append(attributes, "arguments", names)
			}
			if meta := selectedMeta(call.Meta, metaKeys); meta != nil {
				attributes = append(attributes, "meta", meta)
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

func argumentNames(arguments json.RawMessage) []string {
	var groups map[string]json.RawMessage
	if json.Unmarshal(arguments, &groups) != nil {
		return nil
	}
	var names []string
	for group, raw := range groups {
		var fields map[string]json.RawMessage
		if json.Unmarshal(raw, &fields) != nil || len(fields) == 0 {
			names = append(names, truncateUTF8(group, maxLoggedArgumentName))
			continue
		}
		for field := range fields {
			names = append(names, truncateUTF8(group+"."+field, maxLoggedArgumentName))
		}
	}
	slices.Sort(names)
	if len(names) > maxLoggedArgumentNames {
		names = names[:maxLoggedArgumentNames]
	}
	return names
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
