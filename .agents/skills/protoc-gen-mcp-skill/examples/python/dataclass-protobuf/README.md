# Python MCP Server — Dataclass + Protobuf Handler Mode

Set `python_handler: dataclass+protobuf` to emit both surfaces in one generation pass: dataclass API in `*_mcp.py` and raw `*_pb2` API in `*_mcp_pb.py`.

## Proto Definition

Save as `proto/tasks.proto`:

```proto
syntax = "proto3";

package tasks.v1;

import "mcp/options/v1/options.proto";
import "google/protobuf/timestamp.proto";

option (mcp.options.v1.server) = {
  name: "tasks-mcp"
  version: "0.1.0"
};

service TaskAPI {
  option (mcp.options.v1.service) = {
    namespace: "tasks"
    description: "Task management tools."
  };

  rpc CreateTask(CreateTaskRequest) returns (CreateTaskResponse) {
    option (mcp.options.v1.method) = {
      title: "Create task"
      description: "Create a new task."
      annotations: {
        read_only_hint: false
        destructive_hint: false
      }
    };
  }

  rpc ListTasks(ListTasksRequest) returns (ListTasksResponse) {
    option (mcp.options.v1.method) = {
      title: "List tasks"
      description: "List tasks with optional filters."
      annotations: { read_only_hint: true }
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

message CreateTaskRequest {
  string title = 1 [(mcp.options.v1.field) = {
    description: "Task title."
    examples: [{ string_value: "Buy groceries" }]
    min_length: 1
    max_length: 200
  }];

  repeated string tags = 2 [(mcp.options.v1.field) = {
    max_items: 10
    unique_items: true
  }];
}

message CreateTaskResponse { Task task = 1; }

message ListTasksRequest {
  optional bool include_completed = 1 [(mcp.options.v1.field) = {
    default_value: { bool_value: true }
  }];

  optional int32 limit = 2 [(mcp.options.v1.field) = {
    default_value: { number_value: 10 }
    minimum: 1
    maximum: 100
  }];

  repeated string tags = 3;
}

message ListTasksResponse { repeated Task tasks = 1; }
message HealthRequest {}
message HealthResponse {
  bool ok = 1;
  int32 task_count = 2;
}

message Task {
  string id = 1 [(mcp.options.v1.field) = { read_only: true }];
  string title = 2;
  bool completed = 3;
  repeated string tags = 4;
  google.protobuf.Timestamp created_at = 5;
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
      python_handler: dataclass+protobuf
```

Install the runtime wheel (`v1.1.0` — not on PyPI yet):

```bash
python3 -m venv .venv
.venv/bin/pip install "anyio>=4,<5" "jsonschema>=4,<5" "mcp>=1.30,<2" "protobuf>=6,<7" \
  https://github.com/easyp-tech/protoc-gen-mcp/releases/download/v1.1.0/protoc_gen_mcp_runtime-1.1.0-py3-none-any.whl
```

## Generated Files

| File | Description |
|---|---|
| `proto/tasks_pb2.py` | Standard protobuf Python types |
| `proto/tasks_mcp.py` | Dataclass sidecar (`CreateTaskRequest`, `Task`, `UNSET`, `create_tasks_mcp_server()`, `register_task_api_tools()`) |
| `proto/tasks_mcp_pb.py` | Raw protobuf sidecar (`TaskAPIToolHandler`, `create_tasks_mcp_server()`, `register_task_api_tools()` typed with `*_pb2`) |
| `mcp/__init__.py` | Bridge so `mcp.options.*` coexists with the official `mcp` SDK package |

## Handler Implementation — Raw Protobuf Sidecar (`tasks_mcp_pb`)

```python
from __future__ import annotations

from datetime import datetime, timezone

import anyio
import mcp.server.lowlevel
import mcp.server.stdio
from google.protobuf import timestamp_pb2

from proto import tasks_mcp_pb, tasks_pb2


def _now_timestamp() -> timestamp_pb2.Timestamp:
    ts = timestamp_pb2.Timestamp()
    ts.FromDatetime(datetime.now(timezone.utc))
    return ts


class TaskStore(tasks_mcp_pb.TaskAPIToolHandler):
    def __init__(self) -> None:
        self._next_id = 1
        self._tasks: dict[str, tasks_pb2.Task] = {}

    def create_task(
        self,
        _ctx: tasks_mcp_pb.ToolRequestContext,
        req: tasks_pb2.CreateTaskRequest,
    ) -> tasks_pb2.CreateTaskResponse:
        task_id = f"task-{self._next_id}"
        self._next_id += 1
        task = tasks_pb2.Task(id=task_id, title=req.title, completed=False, tags=list(req.tags))
        task.created_at.CopyFrom(_now_timestamp())
        self._tasks[task.id] = task
        return tasks_pb2.CreateTaskResponse(task=task)

    def list_tasks(
        self,
        _ctx: tasks_mcp_pb.ToolRequestContext,
        req: tasks_pb2.ListTasksRequest,
    ) -> tasks_pb2.ListTasksResponse:
        include_completed = req.include_completed if req.HasField("include_completed") else True
        limit = req.limit if req.HasField("limit") else 10
        required_tags = set(req.tags)
        matches = [
            t for t in self._tasks.values()
            if (include_completed or not t.completed)
            and (not required_tags or required_tags.issubset(set(t.tags)))
        ][:limit]
        return tasks_pb2.ListTasksResponse(tasks=matches)

    def health(
        self,
        _ctx: tasks_mcp_pb.ToolRequestContext,
        _req: tasks_pb2.HealthRequest,
    ) -> tasks_pb2.HealthResponse:
        return tasks_pb2.HealthResponse(ok=True, task_count=len(self._tasks))


def new_server() -> mcp.server.lowlevel.Server:
    return tasks_mcp_pb.create_tasks_mcp_server(
        tasks_mcp_pb.TasksMCPHandlers(task_api=TaskStore())
    )


async def run_stdio_server() -> None:
    server = new_server()
    async with mcp.server.stdio.stdio_server() as (read_stream, write_stream):
        await server.run(read_stream, write_stream, server.create_initialization_options())


if __name__ == "__main__":
    anyio.run(run_stdio_server)
```

## Handler Implementation — Dataclass Sidecar (`tasks_mcp`)

```python
from proto import tasks_mcp

class DataclassTaskStore:
    def create_task(
        self,
        _ctx: tasks_mcp.ToolRequestContext,
        req: tasks_mcp.CreateTaskRequest,
    ) -> tasks_mcp.CreateTaskResponse:
        return tasks_mcp.CreateTaskResponse(
            task=tasks_mcp.Task(id="task-1", title=req.title, completed=False, tags=list(req.tags))
        )
```

Generated tool names: `tasks_CreateTask`, `tasks_ListTasks`, `tasks_Health`.
