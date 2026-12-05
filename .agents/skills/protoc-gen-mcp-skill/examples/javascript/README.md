# JavaScript MCP Server Example

There is no `lang=javascript`. JavaScript projects consume compiled TypeScript output — the `.js` files and `.d.ts` declarations emitted by building the TypeScript target.

## Prerequisites

1. Build the TypeScript project first (see [examples/typescript](../typescript/README.md)) so `dist/generated/proto/myapi_pb.js`, `myapi_mcp.js`, and their `.d.ts` files exist.
2. Install the matching `@easyp-tech/protoc-gen-mcp-runtime` `1.1.0` tarball (not published to npm yet) plus its peer dependencies.

## `package.json`

```json
{
  "name": "myapi-mcp-js",
  "type": "module",
  "scripts": {
    "start": "node src/server.js"
  },
  "dependencies": {
    "@bufbuild/protobuf": "2.12.0",
    "@easyp-tech/protoc-gen-mcp-runtime": "https://github.com/easyp-tech/protoc-gen-mcp/releases/download/v1.1.0/easyp-tech-protoc-gen-mcp-runtime-1.1.0.tgz",
    "@modelcontextprotocol/sdk": "1.29.0",
    "ajv": "8.20.0"
  }
}
```

## JavaScript Server Implementation (`src/server.js`)

```js
// @ts-check

import { create } from "@bufbuild/protobuf";
import { StdioServerTransport } from "@modelcontextprotocol/sdk/server/stdio.js";

import {
  CreateItemResponseSchema,
  HealthResponseSchema,
  ItemSchema,
} from "../typescript/dist/generated/proto/myapi_pb.js";
import { createMyapiMCPServer } from "../typescript/dist/generated/proto/myapi_mcp.js";

/**
 * @typedef {import("../typescript/dist/generated/proto/myapi_mcp.js").MyServiceAPIToolHandler} MyServiceAPIToolHandler
 * @typedef {import("../typescript/dist/generated/proto/myapi_mcp.js").MyapiResourceHandler} MyapiResourceHandler
 * @typedef {import("../typescript/dist/generated/proto/myapi_mcp.js").MyapiPromptHandler} MyapiPromptHandler
 * @typedef {import("../typescript/dist/generated/proto/myapi_mcp.js").ToolRequestContext} ToolRequestContext
 * @typedef {import("../typescript/dist/generated/proto/myapi_pb.js").CreateItemRequest} CreateItemRequest
 * @typedef {import("../typescript/dist/generated/proto/myapi_pb.js").CreateItemResponse} CreateItemResponse
 * @typedef {import("../typescript/dist/generated/proto/myapi_pb.js").HealthRequest} HealthRequest
 * @typedef {import("../typescript/dist/generated/proto/myapi_pb.js").HealthResponse} HealthResponse
 * @typedef {import("../typescript/dist/generated/proto/myapi_pb.js").Item} Item
 */

/** @implements {MyServiceAPIToolHandler} */
class MyServiceAPI {
  /**
   * @param {ToolRequestContext} _ctx
   * @param {CreateItemRequest} _req
   * @returns {CreateItemResponse}
   */
  createItem(_ctx, _req) {
    return create(CreateItemResponseSchema, { id: "item-1" });
  }

  /**
   * @param {ToolRequestContext} _ctx
   * @param {HealthRequest} _req
   * @returns {HealthResponse}
   */
  health(_ctx, _req) {
    return create(HealthResponseSchema, { status: "ok" });
  }

  listItems() {
    return [{ name: "item", uri: "myapi://items/item-1", title: "Widget" }];
  }

  /**
   * @param {string} id
   * @returns {Item}
   */
  readItem(id) {
    return create(ItemSchema, { id, name: "Widget" });
  }

  /**
   * @param {Record<string, string>} args
   */
  reviewItem(args) {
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
await createMyapiMCPServer({ myServiceAPI: impl, prompts: impl, resources: impl })
  .connect(new StdioServerTransport());
```

## Run

```bash
npm install
npm start
```

Generated tool names: `myapi_CreateItem`, `myapi_Health`.
