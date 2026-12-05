# Kotlin MCP Server Example

Kotlin uses a three-plugin generation flow: Java protobuf output + Kotlin protobuf output + `lang=kotlin` MCP sidecar.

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
  - name: kotlin
    out: src/generated/main/kotlin
  - command: ["go", "run", "github.com/easyp-tech/protoc-gen-mcp/cmd/protoc-gen-mcp@v1.2.0"]
    out: src/generated/main/kotlin
    opts:
      paths: source_relative
      lang: kotlin
```

Run `easyp mod tidy && easyp lint && easyp generate`.

## Runtime Artifact & `build.gradle.kts`

`tech.easyp:protoc-gen-mcp-runtime-kotlin` is **not published to Maven Central yet**. Publish it locally from the `v1.2.0` tag first, then add `mavenLocal()`:

```bash
git clone --branch v1.2.0 --depth 1 https://github.com/easyp-tech/protoc-gen-mcp.git /tmp/protoc-gen-mcp
gradle -p /tmp/protoc-gen-mcp/runtime/jvm publishToMavenLocal
```

```kotlin
plugins {
    application
    kotlin("jvm") version "2.3.10"
    java
}

repositories {
    mavenLocal()
    mavenCentral()
}

dependencies {
    implementation("tech.easyp:protoc-gen-mcp-runtime-kotlin:1.2.0")
    implementation("io.modelcontextprotocol:kotlin-sdk-server:0.11.1")
    implementation("com.google.protobuf:protobuf-java:4.34.1")
    implementation("com.google.protobuf:protobuf-kotlin:4.34.1")
    implementation("com.google.protobuf:protobuf-java-util:4.34.1")
    implementation("com.networknt:json-schema-validator:1.5.9")
    // Needed when serving Stateless Streamable HTTP via installMyapiMCPHttp:
    implementation("io.ktor:ktor-server-cio:3.3.3")
    runtimeOnly("org.slf4j:slf4j-nop:2.0.17")
}

java {
    sourceCompatibility = JavaVersion.VERSION_17
    targetCompatibility = JavaVersion.VERSION_17
}

kotlin {
    jvmToolchain(17)
    sourceSets.named("main") {
        kotlin.srcDir("src/generated/main/kotlin")
    }
}

sourceSets {
    named("main") {
        java {
            srcDir("src/generated/main/java")
        }
    }
}

application {
    mainClass.set("com.example.MyServiceServerKt")
}
```

## Handler Implementation (`MyServiceServer.kt`)

```kotlin
package com.example

import com.example.myapi.v1.MyServiceAPIToolHandler
import com.example.myapi.v1.MyapiMCPHandlers
import com.example.myapi.v1.MyapiPromptHandler
import com.example.myapi.v1.MyapiProto
import com.example.myapi.v1.MyapiResourceHandler
import com.example.myapi.v1.installMyapiMCPHttp
import com.example.myapi.v1.newMyapiMCPServer
import io.ktor.server.cio.CIO
import io.ktor.server.engine.embeddedServer
import io.modelcontextprotocol.kotlin.sdk.server.ClientConnection
import io.modelcontextprotocol.kotlin.sdk.server.StdioServerTransport
import io.modelcontextprotocol.kotlin.sdk.types.PromptMessage
import io.modelcontextprotocol.kotlin.sdk.types.Resource
import io.modelcontextprotocol.kotlin.sdk.types.Role
import io.modelcontextprotocol.kotlin.sdk.types.TextContent
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.runBlocking
import kotlinx.io.asSink
import kotlinx.io.asSource
import kotlinx.io.buffered

private class Handler : MyServiceAPIToolHandler {
    override suspend fun createItem(
        ctx: ClientConnection,
        request: MyapiProto.CreateItemRequest,
    ): MyapiProto.CreateItemResponse =
        MyapiProto.CreateItemResponse.newBuilder().setId("item-1").build()

    override suspend fun health(
        ctx: ClientConnection,
        request: MyapiProto.HealthRequest,
    ): MyapiProto.HealthResponse =
        MyapiProto.HealthResponse.newBuilder().setStatus("ok").build()
}

private class Resources : MyapiResourceHandler {
    override suspend fun listItems(): List<Resource> =
        listOf(Resource(uri = "myapi://items/item-1", name = "item", title = "Widget"))

    override suspend fun readItem(id: String): MyapiProto.Item =
        MyapiProto.Item.newBuilder().setId(id).setName("Widget").build()
}

private class Prompts : MyapiPromptHandler {
    override suspend fun reviewItem(arguments: Map<String, String>): List<PromptMessage> =
        listOf(
            PromptMessage(
                role = Role.User,
                content = TextContent(text = "Review item ${arguments["itemId"]}"),
            )
        )
}

fun main() = runBlocking {
    val handlers = MyapiMCPHandlers(
        myServiceAPI = Handler(),
        prompts = Prompts(),
        resources = Resources(),
    )
    val closed = CompletableDeferred<Unit>()
    val server = newMyapiMCPServer(handlers)
    server.onClose { closed.complete(Unit) }

    val transport = StdioServerTransport(
        System.`in`.asSource().buffered(),
        System.out.asSink().buffered(),
    )
    server.createSession(transport)
    closed.await()
}
```

### Stateless Streamable HTTP & OAuth (Ktor)

```kotlin
embeddedServer(CIO, host = "127.0.0.1", port = 8080) {
    // Without oauth in option (mcp.options.v1.server):
    installMyapiMCPHttp(handlers)
    // When oauth: { ... } is declared in option (mcp.options.v1.server), a verifier parameter is generated:
    // pass verifier = null (the default) for the built-in RS256 JWKS verifier, or a custom TokenVerifier.
    // installMyapiMCPHttp(handlers, verifier = null)
}.start(wait = true)
```

## Key Notes

- All generated handler methods are **`override suspend fun`** taking `ctx: ClientConnection`. Over HTTP, read the verified bearer token in suspend handlers with `currentAccessToken()`.
- `kotlin-sdk-server` `0.11.1` advertises MCP Apps under `capabilities.experimental` (tools/resources still carry `_meta.ui`).
- Protos used only for Kotlin do not need `option go_package`.

## Build and Run

```bash
gradle installDist
./build/install/myserver/bin/myserver
```

Generated tool names: `myapi_CreateItem`, `myapi_Health`.
