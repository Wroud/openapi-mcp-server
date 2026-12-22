package proxy

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

const publicBackendDocument = `{"openapi":"3.1.0","info":{"title":"API","version":"1"},"security":[{"bearer":[]}],
"components":{"securitySchemes":{"bearer":{"type":"http","scheme":"bearer"}}},
"paths":{
"/api/public":{"get":{"operationId":"getPublic","security":[],"responses":{"200":{"description":"OK"}}},"post":{"operationId":"postPublic","security":[],"responses":{"200":{"description":"OK"}}}},
"/api/private":{"get":{"operationId":"getPrivate","responses":{"200":{"description":"OK"}}}}}}`

func TestPublicBackendServesOnlyUnprotectedReads(t *testing.T) {
	record := func(calls *[]string) *httptest.Server {
		host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/openapi.json" {
				fmt.Fprint(w, publicBackendDocument)
				return
			}
			*calls = append(*calls, fmt.Sprintf("%s %s %q", r.Method, r.URL.Path, r.Header.Get("Authorization")))
			fmt.Fprint(w, `{}`)
		}))
		t.Cleanup(host.Close)
		return host
	}
	var private, public []string
	backend, cdn := record(&private), record(&public)
	config := challengeConfig()
	config.SchemaURL = backend.URL + "/openapi.json"
	config.BackendURL = backend.URL
	config.PublicBackendURL = cdn.URL
	server, err := NewServer(config)
	if err != nil {
		t.Fatal(err)
	}
	handler := NewHTTPHandler(server)

	for _, name := range []string{"getPublic", "postPublic", "getPrivate"} {
		post(t, handler, callBody(name), http.Header{"Authorization": {"Bearer token"}})
	}

	if got, want := fmt.Sprint(public), `[GET /api/public ""]`; got != want {
		t.Errorf("public backend calls = %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(private), `[POST /api/public "Bearer token" GET /api/private "Bearer token"]`; got != want {
		t.Errorf("backend calls = %s, want %s", got, want)
	}
}

func TestInvalidPublicBackendIsRejected(t *testing.T) {
	if _, err := NewServer(Config{SchemaURL: "https://example.com/openapi.json", PublicBackendURL: "/relative"}); err == nil {
		t.Fatal("a relative PublicBackendURL was accepted")
	}
}
