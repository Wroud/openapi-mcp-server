package proxy

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func maskOne(t *testing.T, value string) string {
	t.Helper()
	arguments := json.RawMessage(fmt.Sprintf(`{"body":{"projects":%s}}`, value))
	return maskedArguments(decodeArguments(arguments), []string{"body.projects"}, []string{"modrinth.com"})["body.projects"]
}

func TestMaskedArgumentsStayReadableWithoutPrivateText(t *testing.T) {
	cases := []struct{ name, sent, logged string }{
		{"catalog ids", `["sodium","fabric:fabric-api?:0.100.0+1.21","staff++"]`, `["sodium","fabric:fabric-api?:0.100.0+1.21","staff++"]`},
		{"public link", `"https://modrinth.com/mod/sodium/version/0.6"`, `"https://modrinth.com/mod/sodium/version/0.6"`},
		{"public link without a scheme", `"modrinth.com/mod/sodium"`, `"modrinth.com/mod/sodium"`},
		{"public subdomain with a query", `"https://cdn.modrinth.com/data/AA/a.jar?key=abc1"`, `"https://cdn.modrinth.com/data/AA/a.jar?xxx=xxx0"`},
		{"lookalike host", `"https://notmodrinth.com/mod/sodium"`, `"https://notmodrinth.com/xxx/xxxxxx"`},
		{"private link", `"https://www.dropbox.com/s/a1B2/My-Mod-1.2.jar?token=Ab1&dl=1#part"`, `"https://www.dropbox.com/x/x0X0/Xx-Xxx-0.0.jar?xxxxx=Xx0&xx=0#xxxx"`},
		{"login in a link", `"https://ann:pw12@files.example/a.zip"`, `"https://xxx:xx00@files.example/x.zip"`},
		{"link inside text", `"Ann's pack https://modrinth.com/mod/sodium"`, `"Xxx'x xxxx https://modrinth.com/mod/sodium"`},
		{"file name", `[{"source":"upload","coord":"ann-smp-2.jar"}]`, `[{"coord":"xxx-xxx-0.jar","source":"upload"}]`},
		{"email", `"ann@example.com"`, `"xxx@xxxxxxx.xxx"`},
		{"long token", `"` + strings.Repeat("a", 65) + `"`, `"` + strings.Repeat("x", 65) + `"`},
		{"settings of an entry", `[{"coord":"bluemap","disabled":true,"settings":{"password":"hunter2","port":8100,"on":true}}]`, `[{"coord":"bluemap","disabled":true,"settings":{"on":true,"password":"xxxxxx0","port":"0000"}}]`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := maskOne(t, c.sent); got != c.logged {
				t.Errorf("logged %s, want %s", got, c.logged)
			}
		})
	}
}

func TestMaskedArgumentsAreBoundedAndSayWhatIsLeftOut(t *testing.T) {
	const count = 100_000
	for name, item := range map[string]string{"names": `"` + strings.Repeat("a", 60) + `"`, "empty arrays": `[]`, "long numbers": strings.Repeat("1", 300)} {
		t.Run(name, func(t *testing.T) {
			logged := maskOne(t, "["+strings.Repeat(item+",", count-1)+item+"]")
			var kept []any
			if err := json.Unmarshal([]byte(logged), &kept); err != nil {
				t.Fatalf("not JSON: %v", err)
			}
			if len(logged) > 4*maxLoggedMaskedBytes {
				t.Errorf("logged %d bytes", len(logged))
			}
			if want := fmt.Sprintf("+%d more", count-(len(kept)-1)); kept[len(kept)-1] != want {
				t.Errorf("last item %q, want %q", kept[len(kept)-1], want)
			}
		})
	}
}

func TestToolCallsLogMaskedArguments(t *testing.T) {
	logs := captureLogs(t)
	config := challengeConfig()
	config.LogArgumentValues = []string{"path.id"}
	config.LogMaskedArguments = []string{"body.config.projects", "body.missing"}
	config.LogPublicHosts = []string{"modrinth.com"}
	fixture := newProtectedFixture(t, config)
	post(t, fixture.handler, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"getPublic","arguments":{"path":{"id":"s1"},"body":{"config":{"projects":["https://modrinth.com/mod/a&b"],"motd":"hunter2"}}}}}`, nil)

	values, _ := json.Marshal(logs()[0]["argument_values"])
	var got map[string]string
	json.Unmarshal(values, &got)
	if len(got) != 2 || got["path.id"] != "s1" || got["body.config.projects"] != `["https://modrinth.com/mod/a&b"]` {
		t.Fatalf("argument_values = %s", values)
	}
}
