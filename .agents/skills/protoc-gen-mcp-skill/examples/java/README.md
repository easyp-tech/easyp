# Java MCP Server Example

## Proto Definition

Save as `proto/myapi.proto`:

```proto
syntax = "proto3";

package myapi.v1;

option java_package = "com.example.myapi.v1";
option java_outer_classname = "MyapiProto";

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
  - name: java
    with_imports: true
    out: src/generated/main/java
  - command: ["go", "run", "github.com/easyp-tech/protoc-gen-mcp/cmd/protoc-gen-mcp@v1.2.0"]
    out: src/generated/main/java
    opts:
      paths: source_relative
      lang: java
```

Run `easyp mod tidy && easyp lint && easyp generate`.

## Runtime Artifact & `build.gradle.kts`

`tech.easyp:protoc-gen-mcp-runtime` is **not published to Maven Central yet**. Build it to your local Maven repository from the `v1.2.0` tag first, then include `mavenLocal()`:

```bash
git clone --branch v1.2.0 --depth 1 https://github.com/easyp-tech/protoc-gen-mcp.git /tmp/protoc-gen-mcp
gradle -p /tmp/protoc-gen-mcp/runtime/jvm publishToMavenLocal
```

```kotlin
plugins {
    application
    java
}

repositories {
    mavenLocal()
    mavenCentral()
}

dependencies {
    implementation("tech.easyp:protoc-gen-mcp-runtime:1.2.0")
    implementation("io.modelcontextprotocol.sdk:mcp:1.1.1")
    implementation("com.google.protobuf:protobuf-java:4.34.1")
    implementation("com.google.protobuf:protobuf-java-util:4.34.1")
    // Needed when serving Stateless Streamable HTTP via newMyapiMCPHttpServlet:
    implementation("org.eclipse.jetty.ee10:jetty-ee10-servlet:12.1.12")
}

java {
    sourceCompatibility = JavaVersion.VERSION_17
    targetCompatibility = JavaVersion.VERSION_17
}

sourceSets {
    named("main") {
        java {
            srcDir("src/generated/main/java")
        }
    }
}

application {
    mainClass.set("com.example.MyServiceServer")
}
```

## Generated Files

| File | Description |
|---|---|
| `src/generated/main/java/com/example/myapi/v1/MyapiProto.java` | Protobuf Java types |
| `src/generated/main/java/com/example/myapi/v1/MyapiMcp.java` | Sidecar with nested `<Service>ToolHandler`, `<File>PromptHandler`, `<File>ResourceHandler`, `<File>MCPHandlers`, `install<File>MCPServer`, `new<File>MCPHttpServlet`, and `register*` helpers |

## Handler Implementation (`MyServiceServer.java`)

```java
package com.example;

import com.example.myapi.v1.MyapiMcp;
import com.example.myapi.v1.MyapiProto;
import io.modelcontextprotocol.json.McpJsonDefaults;
import io.modelcontextprotocol.server.McpAsyncServerExchange;
import io.modelcontextprotocol.server.transport.StdioServerTransportProvider;
import io.modelcontextprotocol.spec.McpSchema;
import java.util.List;
import java.util.Map;

public final class MyServiceServer {
  public static void main(String[] args) {
    Handler handler = new Handler();
    MyapiMcp.MyapiMCPHandlers handlers = new MyapiMcp.MyapiMCPHandlers(
        handler, new Prompts(), new Resources());
    MyapiMcp.installMyapiMCPServer(
        new StdioServerTransportProvider(McpJsonDefaults.getMapper()),
        handlers);
  }

  private static final class Handler implements MyapiMcp.MyServiceAPIToolHandler {
    @Override
    public MyapiProto.CreateItemResponse createItem(
        McpAsyncServerExchange ctx,
        MyapiProto.CreateItemRequest req
    ) {
      return MyapiProto.CreateItemResponse.newBuilder().setId("item-1").build();
    }

    @Override
    public MyapiProto.HealthResponse health(
        McpAsyncServerExchange ctx,
        MyapiProto.HealthRequest req
    ) {
      return MyapiProto.HealthResponse.newBuilder().setStatus("ok").build();
    }
  }

  private static final class Resources implements MyapiMcp.MyapiResourceHandler {
    @Override
    public List<McpSchema.Resource> listItems() {
      return List.of(McpSchema.Resource.builder()
          .name("item")
          .uri("myapi://items/item-1")
          .title("Widget")
          .build());
    }

    @Override
    public MyapiProto.Item readItem(String id) {
      return MyapiProto.Item.newBuilder().setId(id).setName("Widget").build();
    }
  }

  private static final class Prompts implements MyapiMcp.MyapiPromptHandler {
    @Override
    public List<Map<String, Object>> reviewItem(Map<String, String> arguments) {
      String text = "Review item " + arguments.get("itemId");
      return List.of(Map.of("role", "user", "content", Map.of("type", "text", "text", text)));
    }
  }
}
```

### Stateless Streamable HTTP & OAuth (Jakarta Servlet 6)

```java
McpHttpServer httpServer = new McpHttpServer();
MyapiMcp.installMyapiMCPServer(httpServer, handlers);
// Without oauth in option (mcp.options.v1.server):
var servlet = MyapiMcp.newMyapiMCPHttpServlet(httpServer);
// When oauth: { ... } is declared in option (mcp.options.v1.server), a second verifier parameter is generated:
// pass null to use the built-in RS256 JWKS verifier (nimbus-jose-jwt), or supply a custom TokenVerifier.
// var servlet = MyapiMcp.newMyapiMCPHttpServlet(httpServer, null);
// Mount `servlet` at "/*" in Jetty 12 / Tomcat 11 / any Jakarta Servlet 6 container.
```

## Key Notes

- Generated handlers take `io.modelcontextprotocol.server.McpAsyncServerExchange ctx` (which is `null` over stateless HTTP; read the verified bearer token via `McpRuntime.currentAccessToken()`).
- Multiple generated proto sidecars installed on the same transport share one `McpRuntime` registry and compose cleanly.
- Over stdio, Java SDK 1.1 advertises MCP Apps under `capabilities.experimental`; over HTTP (`new<File>MCPHttpServlet`), it advertises `capabilities.extensions`.
- Protos used only for Java do not need `option go_package`.

## Build and Run

```bash
gradle installDist
./build/install/myserver/bin/myserver
```

Generated tool names: `myapi_CreateItem`, `myapi_Health`.
