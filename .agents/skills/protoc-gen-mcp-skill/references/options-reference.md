# MCP Proto Options Reference (`mcp.options.v1`)

Complete reference for all `mcp.options.v1` protobuf extension options shipped in `protoc-gen-mcp v1.2.0`.

Import in your `.proto` files:
```proto
import "mcp/options/v1/options.proto";
```

## Extension Tag Summary

| Extension | Target | Tag | Purpose |
|---|---|---|---|
| `mcp.options.v1.service` | `ServiceOptions` | `91001` | Tool namespace prefix, service description, default icons |
| `mcp.options.v1.method` | `MethodOptions` | `91002` | Tool name/title/description, `hidden`, hints, icons, execution, `app_ui`, `required_scopes` |
| `mcp.options.v1.field` | `FieldOptions` | `91003` | Field description, typed examples, default value, JSON Schema constraints, `read_only`, multimodal `content` |
| `mcp.options.v1.message` | `MessageOptions` | `91004` | Nested message title, description, typed object examples |
| `mcp.options.v1.enum` | `EnumOptions` | `91005` | Enum title and description |
| `mcp.options.v1.enum_value` | `EnumValueOptions` | `91006` | Per-value description and `hidden` (for `_NONE`/`_UNSPECIFIED` sentinels) |
| `mcp.options.v1.oneof` | `OneofOptions` | `91007` | Oneof group description and `required: true` |
| `mcp.options.v1.prompt` | `MessageOptions` | `91008` | Declares an MCP Prompt whose fields become prompt arguments |
| `mcp.options.v1.resource` | `MessageOptions` | `91009` | Declares a static or RFC 6570 templated MCP Resource (JSON, raw text/blob, embedded file, or MCP Apps HTML) |
| `mcp.options.v1.server` | `FileOptions` | `91010` | Declares file-scoped MCP server factory (`name`, `title`, `version`, `instructions` / `instructions_file`), MCP Apps capability, and OAuth 2.1 HTTP protection |

---

## ServiceOptions (`91001`)

Applied via `option (mcp.options.v1.service) = { ... };` inside a `service` block.

| Field | Type | Description |
|---|---|---|
| `namespace` | `string` | Prefix for all generated tool names (`weather` → `weather_GetForecast`; dots become `_`) |
| `description` | `string` | Overrides the service description inferred from leading proto comments |
| `icons` | `repeated Icon` | Default icon metadata for all tools in this service |

```proto
service WeatherAPI {
  option (mcp.options.v1.service) = {
    namespace: "weather"
    description: "Weather tools exposed as MCP tools."
    icons: [{
      src: "https://example.com/weather.png"
      mime_type: "image/png"
      sizes: ["48x48"]
      theme: "light"
    }]
  };
}
```

---

## MethodOptions (`91002`)

Applied via `option (mcp.options.v1.method) = { ... };` inside a unary `rpc` block. To mark a tool deprecated, use the standard protobuf option `option deprecated = true;` (propagates to `"deprecated": true`).

| Field | Type | Description |
|---|---|---|
| `name` | `string` | Override the RPC segment of the tool name (`{namespace}_{name}`) |
| `title` | `string` | Human-readable tool title |
| `description` | `string` | Override description inferred from leading proto comments |
| `hidden` | `bool` | Suppress tool generation for this RPC entirely |
| `annotations` | `ToolAnnotations` | Advisory behavioral hints for agents |
| `icons` | `repeated Icon` | Per-tool icons (overrides service default) |
| `execution` | `ExecutionOptions` | Task-augmented execution settings |
| `app_ui` | `AppUIOptions` | Link tool to an MCP Apps `ui://` resource (`Tool._meta.ui`) |
| `required_scopes` | `repeated string` | OAuth scopes required to invoke this tool (enforced via HTTP 403 step-up and in-call guard) |

```proto
rpc PublishReport(PublishReportRequest) returns (PublishReportResponse) {
  option (mcp.options.v1.method) = {
    name: "publish_report"
    title: "Publish report"
    description: "Publish a report and open its dashboard view."
    annotations: {
      read_only_hint: false
      destructive_hint: false
      idempotent_hint: false
      open_world_hint: false
    }
    required_scopes: ["reports:write"]
    app_ui: {
      resource_uri: "ui://reports/dashboard"
      visibility: ["model", "app"]
    }
  };
}
```

### ToolAnnotations

Omitted hints remain omitted in generated descriptors. Because the MCP spec assumes `destructiveHint: true` and `openWorldHint: true` when absent, `destructive_hint` and `open_world_hint` use `optional bool` — explicitly set `destructive_hint: false` for additive mutations.

| Field | Type | Default (MCP spec) | Description |
|---|---|---|---|
| `read_only_hint` | `bool` | `false` | Tool only reads data, no side effects |
| `destructive_hint` | `optional bool` | `true` (when unset) | Tool may delete or irreversibly modify data (meaningful when `read_only_hint` is `false`) |
| `idempotent_hint` | `bool` | `false` | Repeated calls with identical arguments have no extra effect |
| `open_world_hint` | `optional bool` | `true` (when unset) | Tool interacts with external/open-world systems |
| `title` | `string` | — | Alternative human-readable title (`MethodOptions.title` takes precedence if set). Supported across all 6 targets (Go, Python, Java, Kotlin, TypeScript, Swift). |

### Icon

| Field | Type | Description |
|---|---|---|
| `src` | `string` | Required HTTPS URL or `data:` URI with base64 image data |
| `mime_type` | `string` | Optional MIME type (e.g. `image/png`, `image/svg+xml`, `image/webp`) |
| `sizes` | `repeated string` | Optional size hints (e.g. `["48x48"]`, `["any"]`, `["48x48", "96x96"]`) |
| `theme` | `string` | Optional background theme: `"light"` or `"dark"` only (other non-empty values fail generation) |

### ExecutionOptions & TaskSupport

| Value | Enum Number | Behavior |
|---|---|---|
| `TASK_SUPPORT_NONE` | `0` | Default (`forbidden`) — tool runs synchronously, must not be invoked as a task |
| `TASK_SUPPORT_OPTIONAL` | `1` | Clients may invoke synchronously or as a task (Go and Swift keep tools synchronous) |
| `TASK_SUPPORT_REQUIRED` | `2` | Clients must invoke as a task. **Rejected at generation time on Go and Swift targets.** |

### AppUIOptions (Tool-Level)

| Field | Type | Description |
|---|---|---|
| `resource_uri` | `string` | `ui://` URI matching an HTML resource (`mime_type: "text/html;profile=mcp-app"`) |
| `visibility` | `repeated string` | Client surface visibility: `"model"`, `"app"`, or both (empty = default) |

---

## FieldOptions (`91003`)

Applied via `[(mcp.options.v1.field) = { ... }]` on a message field. **Requiredness is strictly proto3-driven** — `FieldOptions` has no `optional` or `required` field.

| Field | Type | Description |
|---|---|---|
| `description` | `string` | Override description inferred from leading proto comments |
| `examples` | `repeated ExampleValue` | Typed example values emitted as `"examples": [...]` |
| `default_value` | `ExampleValue` | Typed default value emitted as `"default": ...` |
| `pattern` | `string` | Regex pattern for string fields |
| `format` | `string` | JSON Schema format (built-in like `email`, `uri`, `date-time`, `uuid`, or custom semantic hints like `cron-expression`) |
| `min_length` | `optional uint32` | Minimum string length (inclusive) |
| `max_length` | `optional uint32` | Maximum string length (inclusive) |
| `minimum` | `optional double` | Minimum numeric value (inclusive; `optional` distinguishes `0` from unset) |
| `maximum` | `optional double` | Maximum numeric value (inclusive) |
| `exclusive_minimum` | `optional double` | Strictly greater-than lower bound |
| `exclusive_maximum` | `optional double` | Strictly less-than upper bound |
| `multiple_of` | `optional double` | Value must be a multiple of this number |
| `min_items` | `optional uint32` | Minimum array length |
| `max_items` | `optional uint32` | Maximum array length |
| `unique_items` | `bool` | Array items must be unique |
| `read_only` | `bool` | Emits `"readOnly": true` (agents should omit in tool call arguments) |
| `content` | `ContentOptions` | Projects a top-level tool response `bytes` or `repeated bytes` field as native MCP `ImageContent` / `AudioContent` blocks instead of ProtoJSON base64 |

### ContentOptions & ContentKind (`FieldOptions.content`)

Marks a top-level RPC response `bytes` or `repeated bytes` field to be emitted as native MCP media content blocks instead of base64 inside `TextContent` / `structuredContent`.

| Field | Type | Description |
|---|---|---|
| `kind` | `ContentKind` | `CONTENT_KIND_IMAGE` (`1`) or `CONTENT_KIND_AUDIO` (`2`). `CONTENT_KIND_NONE` (`0`) fails generation. |
| `mime_type` | `string` | Static MIME type (e.g., `"image/png"`, `"audio/wav"`). Mutually exclusive with `mime_type_field`. |
| `mime_type_field` | `string` | Protobuf field name (not JSON name) of a singular `string` sibling field on the same response message supplying the MIME type at runtime. Mutually exclusive with `mime_type`. |

```proto
message GetPageImageResponse {
  string record_id = 1;
  int32 page = 2;
  bytes image = 3 [(mcp.options.v1.field).content = {
    kind: CONTENT_KIND_IMAGE
    mime_type_field: "mime_type"
  }];
  string mime_type = 4;
  int32 width = 5;
  int32 height = 6;
  optional string url = 7;
}
```

Generation validation rules (fail-fast):
- Allowed **only** on top-level `bytes` or `repeated bytes` fields of RPC response messages (`proto3 optional` is allowed; real `oneof`, requests, nested messages, prompts, resources, and non-`bytes` fields are rejected).
- Exactly one of `mime_type` (valid `type/subtype`) or `mime_type_field` (existing singular `string` sibling field not inside a real `oneof`) must be set.
- At runtime: media fields are omitted from `outputSchema`, `structuredContent`, and `content[0]` (`TextContent`); each non-empty byte slice appends an `ImageContent` or `AudioContent` block in field order; empty `bytes` omit the block; non-empty bytes with an empty dynamic `mime_type_field` return an MCP tool error (`isError: true`).

### ExampleValue, ExampleObject, ExampleArray

| Oneof Field | Type | Proto Text Example |
|---|---|---|
| `string_value` | `string` | `{ string_value: "Paris" }` |
| `number_value` | `double` | `{ number_value: 42.5 }` |
| `integer_value` | `int64` | `{ integer_value: 42 }` or `{ integer_value: 9007199254740993 }` — emits an exact JSON integer without float64 precision loss |
| `bool_value` | `bool` | `{ bool_value: true }` |
| `null_value` | `bool` | `{ null_value: true }` |
| `array_value` | `ExampleArray` | `{ array_value: { items: [{ string_value: "a" }, { string_value: "b" }] } }` |
| `object_value` | `ExampleObject` | `{ object_value: { properties: [{ key: "k" value: { string_value: "val" } }] } }` |

Notes:
- `ExampleObject` uses `map<string, ExampleValue> properties = 1` (not `fields`). In protobuf text-format options, maps MUST be written as repeated `{ key: ... value: ... }` entries (`properties: [{ key: "k" value: { ... } }]`), **never** JSON-brace syntax (`properties: { "k": ... }`, which fails proto parsing).
- `null_value` is a `bool` (`true`), not an enum.
- `integer_value` works in top-level `default_value` and `examples` as well as nested `object_value` and `array_value`, preserving exact 64-bit integers (`int64`) in generated JSON Schema literals and Go `tools/list` wire output. Note: TypeScript `tools/list` parses schema strings with `JSON.parse`, so integers beyond `Number.MAX_SAFE_INTEGER` (`2^53 - 1`) round to IEEE-754 float64 on TypeScript.

---

## MessageOptions (`91004`), OneofOptions (`91007`), EnumOptions (`91005`), EnumValueOptions (`91006`)

- **MessageOptions** (`option (mcp.options.v1.message) = { ... };`):
  - `title` (`string`), `description` (`string`), `examples` (`repeated ExampleObject` — note: `ExampleObject`, not `ExampleValue`!):
    ```proto
    message ReportParams {
      option (mcp.options.v1.message) = {
        title: "Report Parameters"
        description: "Controls report generation."
        examples: [{
          properties: [
            { key: "name" value: { string_value: "Q4 Report" } }
          ]
        }]
      };
      string name = 1;
    }
    ```
- **OneofOptions** (`option (mcp.options.v1.oneof) = { ... };`):
  - `description` (`string`), `required` (`bool`, default `false` — when `true`, exactly one variant must be provided).
- **EnumOptions** (`option (mcp.options.v1.enum) = { ... };`):
  - `title` (`string`), `description` (`string`).
- **EnumValueOptions** (`[(mcp.options.v1.enum_value) = { ... }]`):
  - `description` (`string`), `hidden` (`bool` — excludes sentinel zero values such as `STATUS_NONE = 0` or `STATUS_UNSPECIFIED = 0` from JSON Schema `enum`).

---

## PromptOptions (`91008`)

Applied via `option (mcp.options.v1.prompt) = { ... };` inside a top-level `message`. Each field of the message becomes a prompt argument (`singular` → required, `optional` → optional). **Nested messages, `repeated`, `map`, and `oneof` fields are rejected at generation time.**

| Field | Type | Description |
|---|---|---|
| `name` | `string` | Overrides prompt name (default: `snake_case` of message name; prefixed with namespace if set) |
| `title` | `string` | Human-readable prompt title |
| `description` | `string` | Prompt description shown to clients and agents |
| `icons` | `repeated Icon` | Prompt icons |

```proto
message TriageIncident {
  option (mcp.options.v1.prompt) = {
    name: "triage_incident"
    title: "Triage incident"
    description: "Produce an incident triage checklist."
  };
  string incident_id = 1;
  optional string severity = 2;
}
```

---

## ResourceOptions (`91009`)

Applied via `option (mcp.options.v1.resource) = { ... };` inside a `message`. **Set exactly one of `uri` or `uri_template`.**

| Field | Type | Description |
|---|---|---|
| `uri` | `string` | Fixed URI for a static resource (mutually exclusive with `uri_template`) |
| `uri_template` | `string` | Parameterized RFC 6570 simple-string URI with at least one `{param}` (no repeated parameter names; values are percent-decoded before reaching handlers) |
| `name` | `string` | Display name override (default: `snake_case` of message name) |
| `description` | `string` | Resource description |
| `mime_type` | `string` | MIME type (default: `"application/json"`) |
| `annotations` | `ResourceAnnotations` | `audience` (`repeated ResourceAudience`: `RESOURCE_AUDIENCE_USER`, `RESOURCE_AUDIENCE_ASSISTANT`) and `optional double priority` (`0.0`–`1.0`) |
| `icons` | `repeated Icon` | Resource icons |
| `content_field` | `string` | Protobuf field name (not JSON name) of a singular `string` (MCP text) or `bytes` (MCP blob) field to emit as raw body instead of ProtoJSON. Required for non-JSON MIME types (`text/plain`, `text/markdown`, `application/octet-stream`, `text/html;profile=mcp-app`). |
| `source_file` | `string` | Relative path (no `..`) to a static asset file. Static `uri` only; mutually exclusive with `content_field`. Go embeds it via `go:embed` (no handler needed); other targets read it through a generated handler method returning the body. |
| `app_ui` | `AppResourceOptions` | MCP Apps resource `_meta.ui`: `csp` (`AppResourceCSP`: `connect_domains`, `resource_domains`, `frame_domains`, `base_uri_domains`), `permissions` (`AppResourcePermissions`: `camera`, `microphone`, `geolocation`, `clipboard_write`), `domain` (`string`), `prefers_border` (`optional bool`). |

```proto
// Dynamic ProtoJSON template resource
message UserProfile {
  option (mcp.options.v1.resource) = {
    uri_template: "users://{user_id}/profile"
    name: "user_profile"
    description: "User profile JSON."
    annotations: {
      audience: [RESOURCE_AUDIENCE_ASSISTANT]
      priority: 0.8
    }
  };
  string user_id = 1;
  string display_name = 2;
}

// Dynamic Markdown text resource
message Runbook {
  option (mcp.options.v1.resource) = {
    uri: "ops://runbook"
    name: "runbook"
    description: "Operations runbook."
    mime_type: "text/markdown"
    content_field: "markdown"
  };
  string markdown = 1;
}

// Static MCP Apps UI resource (embedded in Go; handler-backed in Python/JVM/TS/Swift)
message Dashboard {
  option (mcp.options.v1.resource) = {
    uri: "ui://ops/dashboard"
    name: "ops_dashboard"
    description: "Interactive dashboard UI."
    mime_type: "text/html;profile=mcp-app"
    source_file: "assets/dashboard.html"
    app_ui: {
      csp: {
        connect_domains: ["https://api.example.com"]
        resource_domains: ["https://cdn.example.com"]
      }
      permissions: { clipboard_write: true }
      prefers_border: true
    }
  };
}
```

---

## ServerConfig (`91010`)

Applied at file scope via `option (mcp.options.v1.server) = { ... };`. Generates a typed `<File>MCPHandlers` struct/interface, server constructor, and Stateless Streamable HTTP handler (+ OAuth resource server when `oauth` is present).

| Field | Type | Description |
|---|---|---|
| `name` | `string` | MCP implementation name reported during initialization |
| `title` | `string` | Optional human-readable `serverInfo.title` reported during initialization |
| `version` | `string` | MCP implementation version reported during initialization |
| `instructions` | `string` | Optional inline `InitializeResult.instructions` sent to clients. Mutually exclusive with `instructions_file`. |
| `instructions_file` | `string` | Relative UTF-8 file path (no `..`, same embed rules as `ResourceOptions.source_file`) for `InitializeResult.instructions`. Mutually exclusive with `instructions`. Embedded via `go:embed` in Go; supplied through `<File>MCPHandlers.instructions` on other targets. |
| `apps` | `AppsConfig` | `optional bool enabled` — when omitted, auto-enabled if any tool has `app_ui` or any resource has `mime_type: "text/html;profile=mcp-app"` |
| `oauth` | `OAuthConfig` | Public OAuth 2.1 protected-resource configuration (never put tokens or secrets here) |

### OAuthConfig

All URLs (`resource_url`, `authorization_servers`, `issuer`, `jwks_uri`) must be valid **HTTPS** URLs. `mcp_path` must be a non-root path not under `/.well-known/`.

| Field | Type | Description |
|---|---|---|
| `resource_url` | `string` | Public HTTPS identifier of this protected MCP resource (e.g. `"https://mcp.example.com/mcp"`) |
| `authorization_servers` | `repeated string` | HTTPS authorization servers advertised in RFC 9728 metadata |
| `scopes` | `repeated string` | Baseline scopes required on every authenticated MCP HTTP request |
| `issuer` | `string` | Expected JWT `iss` claim for RS256 JWKS verification |
| `jwks_uri` | `string` | HTTPS JWKS endpoint with public RSA keys |
| `audience` | `string` | Expected JWT `aud` claim |
| `mcp_path` | `string` | HTTP route exposing the Streamable HTTP endpoint (e.g. `"/mcp"`) |

```proto
option (mcp.options.v1.server) = {
  name: "incidents-mcp"
  version: "v1.0.0"
  oauth: {
    resource_url: "https://mcp.example.com/mcp"
    authorization_servers: ["https://auth.example.com"]
    scopes: ["incidents:read"]
    issuer: "https://auth.example.com"
    jwks_uri: "https://auth.example.com/.well-known/jwks.json"
    audience: "https://mcp.example.com/mcp"
    mcp_path: "/mcp"
  }
};
```

---

## Comment-Based Metadata

Proto leading comments also feed generated metadata:
- Plain comment lines become `description` (unless overridden by an explicit option).
- `Example: <value>` adds a single JSON Schema example (materialized as a JSON literal when valid JSON).
- `Examples: a | b` adds multiple pipe-separated schema examples.

Explicit `mcp.options.v1` annotations take precedence over comments when both are set.
