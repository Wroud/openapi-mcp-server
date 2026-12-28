package proxy

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const refusalSchema = `{"openapi":"3.1.0","info":{"title":"API","version":"1"},"servers":[{"url":"/v1"}],"paths":{"/servers/{serverId}":{"parameters":[{"in":"path","name":"serverId","required":true,"schema":{"type":"string"}}],"put":{"operationId":"updateServer","requestBody":{"required":true,"content":{"application/json":{"schema":{"type":"object","additionalProperties":false,"required":["size"],"properties":{"size":{"type":"string","maxLength":4},"config":{"type":"object","additionalProperties":false,"properties":{"version":{"type":"string","pattern":"^[0-9.]+$"},"maxPlayers":{"type":["integer","null"],"maximum":100},"view distance":{"type":"integer","maximum":32},"difficulty":{"type":["string","null"],"enum":["easy","hard",null]},"modpack":{"type":"object","properties":{"version":{"type":"string"},"name":{"type":"string"}}},"world":{"type":"object","properties":{"name":{"type":"string"}}},"add":{"type":"array","items":{"anyOf":[{"type":"string"},{"type":"object","required":["coord"],"properties":{"coord":{"type":"string"},"id":{"type":"string"}}}]}}}}}}}}},"responses":{"200":{"description":"ok"}}}}}}`

func TestRefusalSaysWhereEachFieldBelongs(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("a refused call reached the backend") }))
	defer backend.Close()
	update := operationNamed(t, catalogFor(t, backend, refusalSchema), "updateServer")
	for _, tc := range []struct {
		name, args string
		want       []string
	}{
		{"beside config", `{"path":{"serverId":"a"},"body":{"size":"4gb","version":"1.21"}}`, []string{"body.version is in the wrong place: this tool takes it as body.config.version"}},
		{"fits in two places", `{"path":{"serverId":"a"},"body":{"size":"4gb","name":"x"}}`, []string{"body.name is in the wrong place: this tool takes it as body.config.modpack.name or body.config.world.name"}},
		{"beside the body", `{"path":{"serverId":"a"},"size":"4gb"}`, []string{"body is missing. Its fields are: config, size", "size is in the wrong place: this tool takes it as body.size"}},
		{"in the body instead of the path", `{"body":{"size":"4gb","serverId":"a"}}`, []string{"body has no field serverId. Its fields are: config, size", "path is missing. Its fields are: serverId"}},
		{"unknown field", `{"path":{"serverId":"a"},"body":{"size":"4gb","config":{"mods":[],"id":"x"}}}`, []string{"body.config has no field id, mods. Its fields are: add, difficulty, maxPlayers, modpack, version, view distance, world"}},
		{"wrong type", `{"path":{"serverId":"a"},"body":{"size":4,"config":"{}"}}`, []string{"body.config must be object, not string", "body.size must be string, not number"}},
		{"value out of bounds is not repeated", `{"path":{"serverId":"a"},"body":{"size":"4gb","config":{"difficulty":"secret","version":"secret","view distance":99}}}`, []string{
			`body.config.difficulty does not match enum ["easy","hard",null]`, `body.config.version does not match pattern "^[0-9.]+$"`, "body.config.view distance does not match maximum 32"}},
		{"list entry of a union", `{"path":{"serverId":"a"},"body":{"size":"4gb","config":{"add":["ok",{"id":"x"}]}}}`, []string{"body.config.add.1 must be string, not object, or body.config.add.1.coord is missing"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := Execute(context.Background(), backend.Client(), update, json.RawMessage(tc.args), nil)
			text := result.Content[0].(*mcp.TextContent).Text
			want := strings.Join(tc.want, ".\n") + ".\nNothing was sent. Correct this and call the tool again."
			if !result.IsError || text != want {
				t.Fatalf("got %s\nwant %s", text, want)
			}
		})
	}
}

func TestRefusalStaysShort(t *testing.T) {
	update := operationNamed(t, catalogFor(t, nil, refusalSchema), "updateServer")
	entries := strings.TrimSuffix(strings.Repeat("7,", 5000), ",")
	result := Execute(context.Background(), nil, update, json.RawMessage(`{"path":{"serverId":"a"},"body":{"size":"4gb","config":{"add":[`+entries+`]}}}`), nil)
	text := result.Content[0].(*mcp.TextContent).Text
	if len(text) > 5<<10 || !strings.HasSuffix(text, "call the tool again.") {
		t.Fatalf("got %d bytes", len(text))
	}
}
