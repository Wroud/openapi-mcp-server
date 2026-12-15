package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"strings"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-lambda-go/lambdacontext"
	"github.com/awslabs/aws-lambda-go-api-proxy/core"
	"github.com/awslabs/aws-lambda-go-api-proxy/httpadapter"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/wroud/openapi-mcp-server/proxy"
)

type requestLogHandler struct{ slog.Handler }

func (h requestLogHandler) Handle(ctx context.Context, record slog.Record) error {
	if request, ok := core.GetAPIGatewayV2ContextFromContext(ctx); ok {
		record.AddAttrs(slog.String("aws.apigateway.request_id", request.RequestID), slog.String("client.address", request.HTTP.SourceIP))
	}
	if invocation, ok := lambdacontext.FromContext(ctx); ok {
		record.AddAttrs(slog.String("faas.invocation_id", invocation.AwsRequestID))
	}
	return h.Handler.Handle(ctx, record)
}

func (h requestLogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return requestLogHandler{h.Handler.WithAttrs(attrs)}
}

func (h requestLogHandler) WithGroup(name string) slog.Handler {
	return requestLogHandler{h.Handler.WithGroup(name)}
}

func newHandler(server *mcp.Server, endpoint string) func(context.Context, events.APIGatewayV2HTTPRequest) (events.APIGatewayV2HTTPResponse, error) {
	mux := http.NewServeMux()
	mux.Handle(endpoint, proxy.NewHTTPHandler(server))
	return httpadapter.NewV2(mux).ProxyWithContext
}

func main() {
	slog.SetDefault(slog.New(requestLogHandler{slog.NewJSONHandler(os.Stderr, nil)}))
	config, err := proxy.ConfigFromEnv()
	if err != nil {
		slog.Error("Invalid configuration", "error", err)
		os.Exit(1)
	}
	server, err := proxy.NewServer(config)
	if err != nil {
		slog.Error("Invalid configuration", "error", err)
		os.Exit(1)
	}
	endpoint := os.Getenv("MCP_PATH")
	if endpoint == "" {
		endpoint = "/mcp"
	}
	if !strings.HasPrefix(endpoint, "/") || strings.ContainsAny(endpoint, "{}?# ") {
		slog.Error("MCP_PATH must be an absolute URL path")
		os.Exit(1)
	}
	lambda.Start(newHandler(server, endpoint))
}
