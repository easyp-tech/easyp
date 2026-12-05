# Python MCP Server — Protobuf Handler Mode

Set `python_handler: protobuf` to implement handlers directly against raw `*_pb2` message classes instead of generated dataclasses.

Use this when you already have server logic written against standard `google.protobuf` classes and do not want an extra dataclass layer.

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
  - name: python
    with_imports: true
    out: .
  - command: ["go", "run", "github.com/easyp-tech/protoc-gen-mcp/cmd/protoc-gen-mcp@v1.2.0"]
    out: .
    opts:
      paths: source_relative
      lang: python
      python_runtime: google.protobuf
      python_handler: protobuf
```

Run `easyp mod tidy && easyp lint && easyp generate`, and install dependencies + the `v1.2.0` runtime wheel (not on PyPI yet):

```bash
python3 -m venv .venv
.venv/bin/pip install "anyio>=4,<5" "jsonschema>=4,<5" "mcp>=1.30,<2" "protobuf>=6,<7" \
  https://github.com/easyp-tech/protoc-gen-mcp/releases/download/v1.2.0/protoc_gen_mcp_runtime-1.2.0-py3-none-any.whl
```

## Generated Files

| File | Description |
|---|---|
| `proto/myapi_pb2.py` | Standard protobuf Python types |
| `proto/myapi_mcp.py` | Raw protobuf handler sidecar — `MyServiceAPIToolHandler`, `create_myapi_mcp_server()`, `register_my_service_api_tools()` typed with `*_pb2` messages |
| `mcp/__init__.py` | Bridge so `mcp.options.*` coexists with the official `mcp` SDK package |

## Handler Implementation (`server.py`)

```python
from __future__ import annotations

import anyio
import mcp.server.lowlevel
import mcp.server.stdio

from proto import myapi_mcp, myapi_pb2


class MyServiceAPI(myapi_mcp.MyServiceAPIToolHandler):
    def create_item(
        self,
        _ctx: myapi_mcp.ToolRequestContext,
        req: myapi_pb2.CreateItemRequest,
    ) -> myapi_pb2.CreateItemResponse:
        return myapi_pb2.CreateItemResponse(id="item-1")

    def health(
        self,
        _ctx: myapi_mcp.ToolRequestContext,
        _req: myapi_pb2.HealthRequest,
    ) -> myapi_pb2.HealthResponse:
        return myapi_pb2.HealthResponse(status="ok")


def new_server() -> mcp.server.lowlevel.Server:
    return myapi_mcp.create_myapi_mcp_server(
        myapi_mcp.MyapiMCPHandlers(my_service_api=MyServiceAPI())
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

## Key Notes

- In `protobuf` mode, generated dataclasses, `UNSET`, and dataclass mapper helpers are omitted; check optional presence via `req.HasField("note")`.
- Input/output JSON Schema validation, ProtoJSON conversion, `structuredContent`, prompts, resources, server factory, and HTTP/OAuth remain identical.
- `python_handler: protobuf` writes directly to `*_mcp.py`.

## Run

```bash
.venv/bin/python server.py
```

Generated tool names: `myapi_CreateItem`, `myapi_Health`.
