# Proto3 → JSON Schema & ProtoJSON Mapping

## Scalar Types

| Proto Type | JSON Schema Type | Notes |
|---|---|---|
| `int32`, `sint32`, `sfixed32` | `integer` | — |
| `uint32`, `fixed32` | `integer` | No automatic `minimum: 0`; add `minimum: 0` via `FieldOptions` if needed |
| `int64`, `sint64`, `sfixed64` | `string` | ProtoJSON encodes 64-bit integers as JSON strings |
| `uint64`, `fixed64` | `string` | ProtoJSON encodes 64-bit unsigned integers as JSON strings |
| `float`, `double` | `number` | Also accepts `"NaN"`, `"Infinity"`, `"-Infinity"` strings |
| `bool` | `boolean` | — |
| `string` | `string` | — |
| `bytes` | `string` | Standard base64 encoding (unless marked with `FieldOptions.content` on a top-level tool response — see below) |
| `enum` | `string` | ProtoJSON enum value names; values with `enum_value.hidden: true` are excluded |

## Compound Types

| Proto Type | JSON Schema Type | Notes |
|---|---|---|
| `message` | `object` | Nested schema; recursive messages use `$defs` / `$ref` |
| `repeated T` | `array` of `T` | — |
| `map<K, V>` | `object` with `additionalProperties` | Key type determines `propertyNames` (`pattern` or `enum`) |
| `oneof` | `oneOf` constraints | Optional by default; set `mcp.options.v1.oneof.required: true` to require a variant |

## Supported Well-Known Types (17 Total)

Any `google.protobuf.*` message outside this table is **rejected at generation time**.

| Proto Type | JSON Schema | ProtoJSON Shape |
|---|---|---|
| `google.protobuf.Timestamp` | `string` (`format: "date-time"`) | `"2024-01-01T00:00:00Z"` |
| `google.protobuf.Duration` | `string` | `"3.5s"` |
| `google.protobuf.FieldMask` | `string` | `"field1,field2"` |
| `google.protobuf.Struct` | `object` (free-form) | `{ "key": value }` |
| `google.protobuf.Value` | any JSON value | `true`, `1.0`, `"str"`, `null`, `[]`, `{}` |
| `google.protobuf.ListValue` | `array` | `[value, ...]` |
| `google.protobuf.Any` | `object` with `@type` | `{"@type": "type.googleapis.com/...", ...}` |
| `google.protobuf.Empty` | `object` (empty) | `{}` |
| `google.protobuf.*Value` (9 wrappers) | unwrapped scalar type | `42`, `"str"`, `true`, `"123456789"` (`Int64Value`/`UInt64Value`) |

Supported wrapper types: `BoolValue`, `StringValue`, `BytesValue`, `Int32Value`, `UInt32Value`, `Int64Value`, `UInt64Value`, `FloatValue`, `DoubleValue`.

## Map Key Constraints

| Key Type | `propertyNames` |
|---|---|
| `string` | `{"type": "string"}` *(no pattern/enum constraint)* |
| `int32`, `sint32`, `sfixed32`, `int64`, `sint64`, `sfixed64` | `{"type": "string", "pattern": "^-?(0\|[1-9][0-9]*)$"}` |
| `uint32`, `fixed32`, `uint64`, `fixed64` | `{"type": "string", "pattern": "^(0\|[1-9][0-9]*)$"}` |
| `bool` | `{"type": "string", "enum": ["true", "false"]}` |

## Requiredness Decision Tree

Field requiredness is determined **entirely by `proto3` syntax** (plus `OneofOptions.required` on a `oneof` block). `mcp.options.v1.FieldOptions` does **not** have an `optional` or `required` override field.

```text
Is the field...
├── proto3 `optional`?   → NOT required, nullable
├── `repeated`?          → NOT required, nullable
├── `map`?               → NOT required, nullable
├── Inside a `oneof`?    → NOT required (set `oneof.required = true` to require choosing one variant)
└── Singular (none of above)? → REQUIRED
```

## Nullability Rules

For every field NOT in the schema's `required` array:
- Simple types allow `null` (e.g., `"type": ["string", "null"]`).
- Complex types wrap with `"anyOf"` / `"oneOf"` permitting `{"type": "null"}`.
- At runtime, explicit JSON `null` is treated as unset in ProtoJSON.

This keeps MCP clients that pre-validate cached `inputSchema` compatible with ProtoJSON unset semantics.

## Recursive Messages & Default Value Emission

- Recursive nested messages emit their schema once under `$defs` and reference it via `$ref: "#/$defs/<full.proto.MessageName>"` (a self-recursive root message references `"#"`).
- Tool responses include default proto3 field values (`EmitDefaultValues` semantics) across all 6 languages so responses satisfy `outputSchema` required fields (in Swift, generated `<file>ProtoJSONShapes` tables complete defaults because `swift-protobuf` omits zero defaults by default).

## Media Content Fields (`FieldOptions.content`)

When a top-level RPC response `bytes` or `repeated bytes` field carries `[(mcp.options.v1.field).content = { ... }]`:
- The field is **excluded** from the tool's generated `outputSchema`, `structuredContent`, and `content[0]` (`TextContent` ProtoJSON), keeping `structuredContent` valid against `outputSchema` without wasting tokens on base64 JSON blobs.
- Every non-empty byte slice is appended to `CallToolResult.content` after `content[0]` in protobuf field order as a native MCP `ImageContent` (`CONTENT_KIND_IMAGE`) or `AudioContent` (`CONTENT_KIND_AUDIO`) block.
- Empty `bytes` (and empty items in `repeated bytes`) produce no media block.
- If non-empty bytes are paired with an empty runtime `mime_type_field`, the runtime returns a tool error (`isError: true`) explaining which field was missing its MIME type.

## Exact 64-Bit Integer Examples & Defaults

`ExampleValue.integer_value` (`int64`) emits exact JSON integers without float64 rounding (for example, `9007199254740993` stays `9007199254740993`, not `9007199254740992`) across top-level fields, `repeated` / `map` defaults, nullable wrappers, nested `object_value` / `array_value`, and Go `tools/list` wire output. On TypeScript, `tools/list` parses the schema JSON string via `JSON.parse`, so values above `Number.MAX_SAFE_INTEGER` (`2^53 - 1`) round to IEEE-754 float64.

## ProtoJSON Wire Encodings Quick Check

| Type | Wire Encoding | Example |
|---|---|---|
| `int64` / `uint64` | JSON string | `"123456789"` |
| `float` / `double` non-finite | JSON string | `"NaN"`, `"Infinity"`, `"-Infinity"` |
| `bytes` | base64 string | `"SGVsbG8="` |
| `enum` | string value name | `"REPORT_STATUS_OK"` |
| `Timestamp` | RFC 3339 string | `"2024-01-01T00:00:00Z"` |
| `Duration` | seconds with `s` suffix | `"3.5s"` |
| `FieldMask` | comma-separated camelCase paths | `"field1,field2"` |
