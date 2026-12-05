# easyp-mcp

Standalone stdio Model Context Protocol (MCP) server shipping alongside the `easyp` CLI.

It exposes the `easyp_config_describe` tool so AI coding agents can query authoritative EasyP v1 JSON Schemas, `protobuf.mod` grammar, field documentation, and validated examples for `easyp.yaml`, `easyp.gen.yaml`, `protobuf.mod`, and `protobuf.lock` without reading local project files or executing plugins.

## Installation

`easyp-mcp` is bundled with every EasyP v1 release:

```sh
# Homebrew (macOS & Linux)
brew install easyp-tech/tap/easyp

# Release install script (SHA-256 verified)
curl -fsSL https://easyp.tech/install.sh | sh

# Go 1.26.6+
go install github.com/easyp-tech/easyp/cmd/easyp-mcp@latest
```

Verify the installation:

```sh
easyp-mcp --version
easyp-mcp --help
```

## Client Configuration

### Claude Code

```sh
claude mcp add easyp -- easyp-mcp
```

### Cursor / Windsurf / Claude Desktop / Antigravity

Add an `easyp` stdio entry to your MCP client configuration:

```json
{
  "mcpServers": {
    "easyp": {
      "command": "easyp-mcp"
    }
  }
}
```

## Protocol & Tool Reference

See [`mcp/easypconfig/README.md`](../../mcp/easypconfig/README.md) for the complete `easyp_config_describe` input/output contract, Go library embedding (`easypconfig.RegisterTool`), and verification details.
