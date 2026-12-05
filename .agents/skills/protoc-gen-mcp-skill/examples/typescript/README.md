# TypeScript MCP Server Example

## Proto Definition

Save as `proto/myapi.proto`:

```proto
syntax = "proto3";

package myapi.v1;

import "mcp/options/v1/options.proto";

option (mcp.options.v1.server) = {
  name: "myapi-mcp"
  version: "0.1.0"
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
  string name = 1 [(mcp.options.v1.field) = {
    description: "Item name."
    examples: [{ string_value: "Widget" }]
    min_length: 1
    max_length: 200
  }];

  int32 count = 2 [(mcp.options.v1.field) = {
    default_value: { number_value: 1 }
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

TypeScript generates Protobuf-ES `*_pb.ts` files alongside the `lang=typescript` MCP sidecar.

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
  - command: ["./node_modules/.bin/protoc-gen-es"]
    with_imports: true
    out: src/generated
    opts:
      target: ts
      import_extension: js
  - command: ["go", "run", "github.com/easyp-tech/protoc-gen-mcp/cmd/protoc-gen-mcp@v1.2.0"]
    out: src/generated
    opts:
      paths: source_relative
      lang: typescript
```

## `package.json` & Runtime Tarball

`@easyp-tech/protoc-gen-mcp-runtime` is **not published to npm yet** — install the `1.2.0` tarball directly from the GitHub Release:

```json
{
  "name": "myapi-mcp-server",
  "type": "module",
  "scripts": {
    "build": "tsc",
    "start": "node dist/server.js"
  },
  "dependencies": {
    "@bufbuild/protobuf": "2.12.0",
    "@easyp-tech/protoc-gen-mcp-runtime": "https://github.com/easyp-tech/protoc-gen-mcp/releases/download/v1.2.0/easyp-tech-protoc-gen-mcp-runtime-1.2.0.tgz",
    "@modelcontextprotocol/sdk": "1.29.0",
    "ajv": "8.20.0"
  },
  "devDependencies": {
    "@bufbuild/protoc-gen-es": "2.12.0",
    "@types/node": "24.12.2",
    "typescript": "6.0.3"
  }
}
```

## `tsconfig.json`

```json
{
  "compilerOptions": {
    "target": "ES2022",
    "module": "NodeNext",
    "moduleResolution": "NodeNext",
    "outDir": "dist",
    "rootDir": "src",
    "strict": true,
    "esModuleInterop": true,
    "skipLibCheck": true
  },
  "include": ["src"]
}
```

## Generated Files

| File | Description |
|---|---|
| `src/generated/proto/myapi_pb.ts` | Protobuf-ES message types and schemas |
| `src/generated/proto/myapi_mcp.ts` | Sidecar with `<Service>ToolHandler`, `<File>PromptHandler`, `<File>ResourceHandler`, `<File>MCPHandlers`, `create<File>MCPServer()`, `create<File>MCPHttpHandler()`, and `register*()` |

## Server Implementation (`src/server.ts`)

```typescript
import { createServer } from "node:http";

import { create } from "@bufbuild/protobuf";
import { StdioServerTransport } from "@modelcontextprotocol/sdk/server/stdio.js";
import { ErrorCode, McpError, type GetPromptResult, type Resource } from "@modelcontextprotocol/sdk/types.js";

import {
  createMyapiMCPHttpHandler,
  createMyapiMCPServer,
  type MyServiceAPIToolHandler,
  type MyapiMCPHandlers,
  type MyapiPromptHandler,
  type MyapiResourceHandler,
  type ToolRequestContext,
} from "./generated/proto/myapi_mcp.js";
import {
  CreateItemResponseSchema,
  HealthResponseSchema,
  ItemSchema,
  type CreateItemRequest,
  type CreateItemResponse,
  type HealthRequest,
  type HealthResponse,
  type Item,
} from "./generated/proto/myapi_pb.js";

class MyServiceAPI implements MyServiceAPIToolHandler, MyapiPromptHandler, MyapiResourceHandler {
  createItem(_ctx: ToolRequestContext, _req: CreateItemRequest): CreateItemResponse {
    return create(CreateItemResponseSchema, { id: "item-1" });
  }

  health(_ctx: ToolRequestContext, _req: HealthRequest): HealthResponse {
    return create(HealthResponseSchema, { status: "ok" });
  }

  listItems(): Resource[] {
    return [{ name: "item", uri: "myapi://items/item-1", title: "Widget" }];
  }

  readItem(id: string): Item {
    if (id !== "item-1") {
      throw new McpError(ErrorCode.InvalidParams, `unknown item '${id}'`);
    }
    return create(ItemSchema, { id, name: "Widget" });
  }

  reviewItem(args: Record<string, string>): GetPromptResult {
    return {
      messages: [
        {
          role: "user",
          content: { type: "text", text: `Review item ${args.itemId ?? ""}` },
        },
      ],
    };
  }
}

const impl = new MyServiceAPI();
const handlers: MyapiMCPHandlers = { myServiceAPI: impl, prompts: impl, resources: impl };

if (process.argv.includes("--http")) {
  // Pass verifier = undefined to use the built-in RS256 JWKS verifier (jose), or supply a custom verifier.
  const handler = createMyapiMCPHttpHandler(handlers);
  createServer(handler).listen(8080, "127.0.0.1");
} else {
  await createMyapiMCPServer(handlers).connect(new StdioServerTransport());
}
```

## Key Notes

- Keep `import_extension: js` on `protoc-gen-es` so imports resolve cleanly under Node ESM (`moduleResolution: NodeNext`).
- `@modelcontextprotocol/sdk`, `@bufbuild/protobuf`, and `ajv` are peer dependencies of `@easyp-tech/protoc-gen-mcp-runtime` so server and runtime share a single SDK instance.
- Protos used only for TypeScript do not need `option go_package`.

## Build and Run

```bash
npm install
easyp mod tidy && easyp lint && easyp generate
npm run build
npm start
```

Generated tool names: `myapi_CreateItem`, `myapi_Health`.
