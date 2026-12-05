# Python MCP Server — Dataclass Handler Mode

Default handler mode (`python_handler=dataclass`). Implement against generated dataclasses from `*_mcp.py`.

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

message CreateItemResponse {
  string id = 1;
  Item item = 2;
}
message HealthRequest {}
message HealthResponse { string status = 1; }

// In python_handler=dataclass (v1.1.0), resource messages must also be referenced by at least one RPC message.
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

require github.com/easyp-tech/protoc-gen-mcp v1.1.0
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
  - name: python
    with_imports: true
    out: .
  - command: ["go", "run", "github.com/easyp-tech/protoc-gen-mcp/cmd/protoc-gen-mcp@v1.1.0"]
    out: .
    opts:
      paths: source_relative
      lang: python
      python_runtime: google.protobuf
      # python_handler: dataclass  (default — can be omitted)
```

Run `easyp mod tidy && easyp lint && easyp generate` and ensure `proto/__init__.py` exists so `from proto import myapi_mcp` imports cleanly.

## Dependencies (`pyproject.toml` & Runtime Wheel)

`protoc-gen-mcp-runtime` is **not published on PyPI yet** — install the `1.1.0` wheel straight from the GitHub Release alongside the official Python MCP SDK:

```toml
[project]
name = "myapi-mcp-server"
version = "0.1.0"
requires-python = ">=3.10"
dependencies = [
    "anyio>=4,<5",
    "jsonschema>=4,<5",
    "mcp>=1.30,<2",
    "protobuf>=6,<7",
    "protoc-gen-mcp-runtime>=1.1,<2",
    "uvicorn>=0.31,<1", # only needed when serving HTTP
]
```

```bash
python3 -m venv .venv
.venv/bin/pip install "anyio>=4,<5" "jsonschema>=4,<5" "mcp>=1.30,<2" "protobuf>=6,<7" "uvicorn>=0.31,<1" \
  https://github.com/easyp-tech/protoc-gen-mcp/releases/download/v1.1.0/protoc_gen_mcp_runtime-1.1.0-py3-none-any.whl
```

## Generated Files

| File | Description |
|---|---|
| `proto/myapi_pb2.py` | Standard protobuf Python types |
| `proto/myapi_mcp.py` | Dataclass sidecar — dataclasses, `UNSET`, `<Service>ToolHandler`, `<File>PromptHandler`, `<File>ResourceHandler`, `<File>MCPHandlers`, `create_<file>_mcp_server()`, `create_<file>_mcp_http_app()`, and `register_*()` |
| `mcp/__init__.py` | Bridge so `mcp.options.*` coexists with the official `mcp` SDK package |

## Server Implementation (`server.py`)

```python
from __future__ import annotations

import anyio
import mcp.server.lowlevel
import mcp.server.stdio
import mcp.shared.exceptions
import mcp.types

from proto import myapi_mcp


class MyServiceAPI:
    def create_item(
        self,
        _ctx: myapi_mcp.ToolRequestContext,
        req: myapi_mcp.CreateItemRequest,
    ) -> myapi_mcp.CreateItemResponse:
        note = "" if req.note is myapi_mcp.UNSET else req.note
        item_id = f"item-{req.name}-{len(note)}"
        return myapi_mcp.CreateItemResponse(
            id=item_id,
            item=myapi_mcp.Item(id=item_id, name=req.name),
        )

    def health(
        self,
        _ctx: myapi_mcp.ToolRequestContext,
        _req: myapi_mcp.HealthRequest,
    ) -> myapi_mcp.HealthResponse:
        return myapi_mcp.HealthResponse(status="ok")

    def list_items(self) -> list[mcp.types.Resource]:
        return [mcp.types.Resource(name="item", uri="myapi://items/item-1", title="Widget")]

    def read_item(self, id: str) -> myapi_mcp.Item:
        if id != "item-1":
            raise mcp.shared.exceptions.McpError(
                mcp.types.ErrorData(code=mcp.types.INVALID_PARAMS, message=f"unknown item {id!r}")
            )
        return myapi_mcp.Item(id=id, name="Widget")

    def review_item(self, arguments: dict[str, str]) -> mcp.types.GetPromptResult:
        item_id = arguments["itemId"]
        focus = arguments.get("focus") or "general"
        return mcp.types.GetPromptResult(
            messages=[
                mcp.types.PromptMessage(
                    role="user",
                    content=mcp.types.TextContent(type="text", text=f"Review {item_id} for {focus}."),
                )
            ]
        )


def new_server() -> mcp.server.lowlevel.Server:
    impl = MyServiceAPI()
    return myapi_mcp.create_myapi_mcp_server(
        myapi_mcp.MyapiMCPHandlers(my_service_api=impl, prompts=impl, resources=impl)
    )


async def run_stdio_server() -> None:
    server = new_server()
    async with mcp.server.stdio.stdio_server() as (read_stream, write_stream):
        await server.run(read_stream, write_stream, server.create_initialization_options())


def main() -> None:
    anyio.run(run_stdio_server)


if __name__ == "__main__":
    main()
```

### Stateless Streamable HTTP & OAuth (ASGI)

When `option (mcp.options.v1.server)` is declared, `myapi_mcp.create_myapi_mcp_http_app(new_server(), verifier=None)` returns an ASGI app ready for `uvicorn`. With `oauth:` configured in `.proto`, pass `verifier=None` to use the built-in RS256 JWKS verifier (requires `PyJWT` + `httpx`), or pass a custom SDK `TokenVerifier` for loopback dev/opaque tokens.

### Manual Registration (Without `option (mcp.options.v1.server)`)

```python
server = mcp.server.lowlevel.Server("myapi-mcp", version="0.1.0")
myapi_mcp.register_my_service_api_tools(server, impl)
myapi_mcp.register_myapi_prompts(server, impl)
myapi_mcp.register_myapi_resources(server, impl)
```

## Key Notes

- For `optional` fields and `oneof` groups, the absence sentinel is `myapi_mcp.UNSET`, **never `None`**.
- Generated `oneof` fields use explicit wrapper types (e.g., `SearchRequestFilterSkuPrefixVariant`).
- Prompt argument dictionary keys use **camelCase** proto JSON names (e.g., `item_id` → `arguments["itemId"]`).
- Enable `with_imports: true` on the `python` plugin so `mcp/options/v1` and well-known imports resolve at runtime.
- `protoc-gen-mcp-runtime` checks `GENCODE_VERSION` at import time; keep its version aligned with `@v1.1.0`.

## Run

```bash
.venv/bin/python server.py
```

Generated tool names: `myapi_CreateItem`, `myapi_Health`.
