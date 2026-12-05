# Swift MCP Server Example

Targets **Swift 6.2+** on the official `modelcontextprotocol/swift-sdk` and `apple/swift-protobuf` (`protoc-gen-swift` `1.39+`). The runtime ships directly from `github.com/easyp-tech/protoc-gen-mcp` as a SwiftPM package (`from: "1.2.0"`) — no external registry needed.

## Prerequisites

Install `protoc-gen-swift` so `easyp generate` can run `name: swift`:

```bash
brew install swift-protobuf
```

## Proto Definition

Save as `proto/myapi.proto`:

```proto
syntax = "proto3";

package myapi.v1;

import "mcp/options/v1/options.proto";

option (mcp.options.v1.server) = {
  name: "myapi-mcp"
  version: "1.0.0"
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
        read_only_hint: false
        destructive_hint: false
      }
    };
  }

  rpc Health(HealthRequest) returns (HealthResponse) {
    option (mcp.options.v1.method) = {
      title: "Health check"
      description: "Verify the server is alive."
      annotations: {
        read_only_hint: true
        idempotent_hint: true
      }
    };
  }
}

message CreateItemRequest {
  option (mcp.options.v1.message) = {
    title: "Create Item Request"
    examples: [{
      properties: [
        { key: "name" value: { string_value: "Widget" } },
        { key: "tags" value: { array_value: { items: [{ string_value: "featured" }] } } }
      ]
    }]
  };

  string name = 1 [(mcp.options.v1.field) = {
    description: "Item name."
    min_length: 1
    max_length: 200
  }];

  repeated string tags = 2 [(mcp.options.v1.field) = {
    unique_items: true
    max_items: 20
  }];

  optional string note = 3;
}

message CreateItemResponse { string id = 1; }
message HealthRequest {}
message HealthResponse { string status = 1; }

message Item {
  option (mcp.options.v1.resource) = {
    uri_template: "myapi://items/{id}"
    name: "item"
    description: "Read a stored item by ID."
  };
  string id = 1;
  string name = 2;
}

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
  enable: [PACKAGE_LOWER_SNAKE_CASE, PACKAGE_VERSION_SUFFIX, UNARY_RPC]
  disable: [DIRECTORY_SAME_PACKAGE, PACKAGE_DIRECTORY_MATCH, PACKAGE_SAME_DIRECTORY]
```

`easyp.gen.yaml`:

```yaml
version: v1

generate:
  paths: [proto]

plugins:
  - name: swift
    out: Sources/MyServer/Generated
  - command: ["go", "run", "github.com/easyp-tech/protoc-gen-mcp/cmd/protoc-gen-mcp@v1.2.0"]
    out: Sources/MyServer/Generated
    opts:
      paths: source_relative
      lang: swift
```

Run `easyp mod tidy && easyp lint && easyp generate`.

> **Note:** After running `swift build`, SwiftPM checks out `protoc-gen-mcp` under `.build/checkouts/` (which includes legacy v0 `easyp.yaml` files). To re-validate your config post-build, pass explicit paths: `easyp validate-config --config easyp.yaml && easyp validate-config --config easyp.gen.yaml`.

## Generated Files

| File | Description |
|---|---|
| `Sources/MyServer/Generated/proto/myapi.pb.swift` | Standard `swift-protobuf` message types (`Myapi_V1_*`) |
| `Sources/MyServer/Generated/proto/myapi.mcp.swift` | `Sendable` handler protocols (`<Service>ToolHandler`, `<File>PromptHandler`, `<File>ResourceHandler`), `<File>MCPHandlers`, `new<File>MCPServer()`, `new<File>MCPHTTPHandler()`, and `ProtoJSONShapes` default tables |

## `Package.swift`

```swift
// swift-tools-version:6.2
import PackageDescription

let package = Package(
    name: "myapi-mcp-server",
    platforms: [.macOS(.v13)],
    dependencies: [
        .package(url: "https://github.com/easyp-tech/protoc-gen-mcp.git", from: "1.2.0"),
        .package(url: "https://github.com/modelcontextprotocol/swift-sdk.git", .upToNextMinor(from: "0.12.1")),
        .package(url: "https://github.com/apple/swift-protobuf.git", from: "1.39.0"),
    ],
    targets: [
        .executableTarget(
            name: "MyServer",
            dependencies: [
                .product(name: "ProtocGenMCPRuntime", package: "protoc-gen-mcp"),
                // Add ProtocGenMCPHTTP whenever the .proto file declares option (mcp.options.v1.server):
                .product(name: "ProtocGenMCPHTTP", package: "protoc-gen-mcp"),
                .product(name: "MCP", package: "swift-sdk"),
                .product(name: "SwiftProtobuf", package: "swift-protobuf"),
            ]
        ),
    ]
)
```

> **Note:** If you mount `MCPHTTPHandler` in Hummingbird 2, set `platforms: [.macOS(.v14)]` and add `hummingbird` + `swift-http-types`.

## Handler & Entrypoint (`Sources/MyServer/main.swift`)

```swift
import Foundation
import MCP
import ProtocGenMCPHTTP
import ProtocGenMCPRuntime
import SwiftProtobuf

struct MyService: MyServiceAPIToolHandler, MyapiPromptHandler, MyapiResourceHandler {
    func createItem(
        _ context: ToolContext,
        _ request: Myapi_V1_CreateItemRequest
    ) async throws -> Myapi_V1_CreateItemResponse {
        var response = Myapi_V1_CreateItemResponse()
        response.id = "item-1"
        return response
    }

    func health(
        _ context: ToolContext,
        _ request: Myapi_V1_HealthRequest
    ) async throws -> Myapi_V1_HealthResponse {
        var response = Myapi_V1_HealthResponse()
        response.status = "ok"
        return response
    }

    func listItems() async throws -> [Resource] {
        [Resource(name: "item", uri: "myapi://items/item-1", title: "Widget")]
    }

    func readItem(id: String) async throws -> Myapi_V1_Item {
        guard id == "item-1" else {
            throw MCPError.invalidParams("unknown item '\(id)'")
        }
        var item = Myapi_V1_Item()
        item.id = id
        item.name = "Widget"
        return item
    }

    func reviewItem(_ arguments: [String: String]) async throws -> GetPrompt.Result {
        let itemID = arguments["itemId"] ?? ""
        let focus = arguments["focus"] ?? "general"
        return GetPrompt.Result(
            description: nil,
            messages: [Prompt.Message(role: .user, content: .text(text: "Review \(itemID) for \(focus)."))]
        )
    }
}

let service = MyService()
let handlers = MyapiMCPHandlers(myServiceAPI: service, prompts: service, resources: service)
let server = try await newMyapiMCPServer(handlers)
try await serve(server, transport: StdioTransport())
await server.waitUntilCompleted()
```

### Stateless Streamable HTTP & OAuth

With `option (mcp.options.v1.server)` (without `oauth:`), `try newMyapiMCPHTTPHandler(handlers)` returns a framework-neutral `MCPHTTPHandler` (accepting SDK `HTTPRequest` and returning `MCPHTTPResponse`) that mounts in Hummingbird, Vapor, or SwiftNIO. When `oauth:` is declared in `option (mcp.options.v1.server)`, the generated helper takes an optional verifier parameter: `try newMyapiMCPHTTPHandler(handlers, verifier: nil)` uses the built-in RS256 JWKS verifier on `vapor/jwt-kit`, or pass a custom `TokenVerifier`.

## Key Notes

- Generated `.pb.swift` and `.mcp.swift` must live in the **same Swift target**.
- Always start Swift servers via `serve(server, transport:)` from `ProtocGenMCPRuntime` (not bare `server.start`), so MCP Apps capabilities are advertised under `capabilities.extensions`.
- Generated handler protocols conform to `Sendable` with `async throws` methods; keep shared mutable state inside a Swift `actor`.
- Generated `<file>ProtoJSONShapes` tables automatically fill default proto3 values on responses because `swift-protobuf` omits zero defaults by default.
- `TASK_SUPPORT_REQUIRED` is rejected at generation time on Swift.
- Protos used only for Swift do not need `option go_package`.

## Build and Run

```bash
swift build
swift run MyServer
```

Generated tool names: `myapi_CreateItem`, `myapi_Health`.
