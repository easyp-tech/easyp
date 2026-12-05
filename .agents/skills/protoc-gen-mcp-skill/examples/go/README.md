# Go MCP Server Example

## Proto Definition

Save as `proto/myapi/v1/myapi.proto`:

```proto
syntax = "proto3";

package myapi.v1;

option go_package = "github.com/you/myproject/proto/myapi/v1;myapiv1";

import "mcp/options/v1/options.proto";

// File-level server config generates NewMyapiMCPServer and NewMyapiMCPHTTPHandler.
option (mcp.options.v1.server) = {
  name: "myapi-mcp"
  title: "My API Server"
  version: "v1.2.0"
  instructions: "Check myapi_Health before calling write tools; use myapi_GetItemPreview to inspect item images."
  oauth: {
    resource_url: "https://mcp.example.com/mcp"
    authorization_servers: ["https://auth.example.com"]
    scopes: ["myapi:read"]
    issuer: "https://auth.example.com"
    jwks_uri: "https://auth.example.com/.well-known/jwks.json"
    audience: "https://mcp.example.com/mcp"
    mcp_path: "/mcp"
  }
};

service MyServiceAPI {
  option (mcp.options.v1.service) = {
    namespace: "myapi"
    description: "My tools exposed as MCP tools."
  };

  rpc CreateItem(CreateItemRequest) returns (CreateItemResponse) {
    option (mcp.options.v1.method) = {
      title: "Create item"
      description: "Create a new item with validation."
      annotations: {
        title: "Create item"
        read_only_hint: false
        destructive_hint: false
      }
      required_scopes: ["myapi:write"]
    };
  }

  rpc Health(HealthRequest) returns (HealthResponse) {
    option (mcp.options.v1.method) = {
      title: "Health check"
      description: "Verify the server is alive."
      annotations: {
        title: "Health status"
        read_only_hint: true
        idempotent_hint: true
      }
    };
  }

  rpc GetItemPreview(GetItemPreviewRequest) returns (GetItemPreviewResponse) {
    option (mcp.options.v1.method) = {
      title: "Get item preview"
      description: "Return item metadata plus a preview image as MCP ImageContent."
      annotations: {
        title: "View item preview"
        read_only_hint: true
        idempotent_hint: true
      }
    };
  }
}

message CreateItemRequest {
  string name = 1 [(mcp.options.v1.field) = {
    description: "Item name."
    examples: [{ string_value: "Widget" }]
    min_length: 1
    max_length: 200
  }];

  int32 count = 2 [(mcp.options.v1.field) = {
    default_value: { integer_value: 1 }
    minimum: 1
    maximum: 1000
  }];

  repeated string tags = 3 [(mcp.options.v1.field) = {
    max_items: 20
    unique_items: true
  }];

  optional string note = 4;
}

message CreateItemResponse { string id = 1; }
message HealthRequest {}
message HealthResponse { string status = 1; }
message GetItemPreviewRequest { string id = 1; }
message GetItemPreviewResponse {
  string id = 1;
  bytes image = 2 [(mcp.options.v1.field).content = {
    kind: CONTENT_KIND_IMAGE
    mime_type_field: "mime_type"
  }];
  string mime_type = 3;
}

// Dynamic ProtoJSON template resource
message Item {
  option (mcp.options.v1.resource) = {
    uri_template: "myapi://items/{id}"
    name: "item"
    description: "Read an item by ID."
  };
  string id = 1;
  string name = 2;
}

// Static Markdown resource using content_field (or set source_file for go:embed)
message Runbook {
  option (mcp.options.v1.resource) = {
    uri: "myapi://runbook"
    name: "runbook"
    description: "Service runbook."
    mime_type: "text/markdown"
    content_field: "markdown"
  };
  string markdown = 1;
}

// Prompt (flat scalar / optional fields only)
message ReviewItem {
  option (mcp.options.v1.prompt) = {
    name: "review_item"
    title: "Review item"
    description: "Review an item by ID."
  };
  string item_id = 1;
  optional string focus = 2;
}
```

## EasyP Configuration (v1)

`protobuf.mod`:

```text
module github.com/you/myproject

require github.com/easyp-tech/protoc-gen-mcp v1.2.0
```

`easyp.yaml`:

```yaml
version: v1

linters:
  default: MINIMAL
  enable: [PACKAGE_VERSION_SUFFIX, UNARY_RPC]
  disable: [DIRECTORY_SAME_PACKAGE, PACKAGE_DIRECTORY_MATCH, PACKAGE_SAME_DIRECTORY]
```

`easyp.gen.yaml`:

```yaml
version: v1

generate:
  paths: [proto]

plugins:
  - name: go
    out: .
    opts:
      paths: source_relative
  - command: ["go", "run", "github.com/easyp-tech/protoc-gen-mcp/cmd/protoc-gen-mcp@v1.2.0"]
    out: .
    opts:
      paths: source_relative
```

Run `easyp mod tidy && easyp lint && easyp generate`, and add the Go SDK + runtime to `go.mod` (**Go 1.26+**):

```bash
go get github.com/easyp-tech/protoc-gen-mcp@v1.2.0 github.com/modelcontextprotocol/go-sdk@v1.8.0
```

## Generated Files

| File | Description |
|---|---|
| `proto/myapi/v1/myapi.pb.go` | Standard protobuf Go types |
| `proto/myapi/v1/myapi.mcp.go` | `<Service>ToolHandler`, `<File>PromptHandler`, `<File>ResourceHandler`, `<File>MCPHandlers`, `New<File>MCPServer`, `New<File>MCPHTTPHandler`, and individual `Register*` helpers |

## Server Implementation (Stdio + Stateless HTTP/OAuth)

```go
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"
	"time"

	myapiv1 "github.com/you/myproject/proto/myapi/v1"
	"github.com/easyp-tech/protoc-gen-mcp/mcpruntime"
	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type impl struct{}

func (impl) CreateItem(_ context.Context, req *myapiv1.CreateItemRequest) (*myapiv1.CreateItemResponse, error) {
	return &myapiv1.CreateItemResponse{Id: "item-1"}, nil
}

func (impl) Health(_ context.Context, _ *myapiv1.HealthRequest) (*myapiv1.HealthResponse, error) {
	return &myapiv1.HealthResponse{Status: "ok"}, nil
}

func (impl) GetItemPreview(_ context.Context, req *myapiv1.GetItemPreviewRequest) (*myapiv1.GetItemPreviewResponse, error) {
	return &myapiv1.GetItemPreviewResponse{
		Id:       req.GetId(),
		Image:    []byte{0x89, 0x50, 0x4E, 0x47}, // PNG bytes emitted as MCP ImageContent
		MimeType: "image/png",
	}, nil
}

func (impl) ListItems(_ context.Context) ([]mcp.Resource, error) {
	return []mcp.Resource{{Name: "item", URI: "myapi://items/item-1", MIMEType: "application/json"}}, nil
}

func (impl) ReadItem(_ context.Context, id string) (*myapiv1.Item, error) {
	return &myapiv1.Item{Id: id, Name: "Widget"}, nil
}

func (impl) ReadRunbook(_ context.Context) (*myapiv1.Runbook, error) {
	return &myapiv1.Runbook{Markdown: "# Runbook\nAll systems operational."}, nil
}

func (impl) ReviewItem(_ context.Context, req *myapiv1.ReviewItem) ([]*mcp.PromptMessage, error) {
	return []*mcp.PromptMessage{{
		Role:    mcp.Role("user"),
		Content: &mcp.TextContent{Text: fmt.Sprintf("Review item %s (focus: %s)", req.GetItemId(), req.GetFocus())},
	}}, nil
}

func main() {
	httpMode := flag.Bool("http", false, "serve stateless Streamable HTTP instead of stdio")
	addr := flag.String("addr", "127.0.0.1:8080", "HTTP listen address")
	flag.Parse()

	ctx := context.Background()
	h := impl{}

	// Built via the generated server factory (wires tools, prompts, resources, title,
	// instructions, and Apps capabilities). Pass mcpruntime.ServerOption helpers to
	// attach a logger or SDK middleware without losing protobuf-declared instructions.
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	server, err := myapiv1.NewMyapiMCPServer(
		ctx,
		myapiv1.MyapiMCPHandlers{
			MyServiceAPI: h,
			Prompts:      h,
			Resources:    h,
		},
		mcpruntime.WithLogger(logger),
	)
	if err != nil {
		log.Fatal(err)
	}

	if !*httpMode {
		if err := server.Run(ctx, &mcp.StdioTransport{}); err != nil {
			log.Fatal(err)
		}
		return
	}

	// Pass nil verifier to use the built-in RS256 JWKS verifier declared in option (mcp.options.v1.server).oauth,
	// or supply a custom auth.TokenVerifier (for loopback development or opaque tokens).
	var verifier auth.TokenVerifier
	httpHandler, err := myapiv1.NewMyapiMCPHTTPHandler(server, verifier)
	if err != nil {
		log.Fatal(err)
	}
	srv := &http.Server{Addr: *addr, Handler: httpHandler, ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(srv.ListenAndServe())
}
```

### Manual Registration & Namespace Override (Without `option (mcp.options.v1.server)`)

If you omit `option (mcp.options.v1.server)`, construct `*mcp.Server` yourself and call individual helpers:

```go
server := mcp.NewServer(&mcp.Implementation{Name: "myapi-mcp", Version: "v1.0.0"}, nil)
_ = myapiv1.RegisterMyServiceAPITools(server, impl{}, mcpruntime.WithNamespace("custom_prefix"))
_ = myapiv1.RegisterMyapiPrompts(server, impl{})
_ = myapiv1.RegisterMyapiResources(ctx, server, impl{})
```

## Key Notes

- **Go 1.26+** and `github.com/modelcontextprotocol/go-sdk v1.8.0` are required.
- File-scoped names (`NewMyapiMCPServer`, `MyapiMCPHandlers`, `RegisterMyapiPrompts`, `RegisterMyapiResources`) derive from the CamelCase `.proto` basename (`myapi.proto` → `Myapi`), independent of directory path.
- Static `source_file` resources and `ServerConfig.instructions_file` are embedded at compile time with `go:embed` and need no Go handler method.
- `New<File>MCPServer` accepts variadic `mcpruntime.ServerOption` (`WithLogger`, `WithServerOptions`, `WithReceivingMiddleware`, `WithSendingMiddleware`, `WithTitle`, `WithInstructions`).
- `TASK_SUPPORT_REQUIRED` is rejected at generation time on Go; `NONE` and `OPTIONAL` generate synchronous tools.
- Over stdio, tools with `required_scopes` still run the in-call scope guard (rejecting calls with no verified token).

Generated tool names: `myapi_CreateItem`, `myapi_Health`, `myapi_GetItemPreview`.
