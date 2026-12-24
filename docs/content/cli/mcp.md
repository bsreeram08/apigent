---
title: "apigent mcp"
description: "Serve saved requests as MCP tools"
---


Start a [Model Context Protocol](https://modelcontextprotocol.io) server on stdin/stdout that exposes every saved request as a tool. An MCP client such as Claude Code starts it; you don't run it by hand. The [MCP server guide]({{< relref "/ai/mcp" >}}) covers setup and what an agent can and cannot do.

## Synopsis

```bash
apigent mcp [flags]
```

## Flags

| Flag | Short | Default | Description |
|------|-------|---------|-------------|
| `--env` | `-e` | the active one | Environment for every call, fixed while the server runs |
| `--collection` | `-c` | none | Expose only the requests in this collection |

## Examples

### Add it to Claude Code

```bash
claude mcp add --scope user my-api -- apigent mcp --env dev
```

### Expose one collection

```json
{ "mcpServers": { "payments": { "command": "apigent", "args": ["mcp", "--env", "dev", "--collection", "payments"] } } }
```

## Related commands

- [`apigent run`]({{< relref "/cli/run" >}}) - What each tool call runs, in agent mode
- [`apigent save`]({{< relref "/cli/save" >}}) - Save the requests to expose
- [MCP server]({{< relref "/ai/mcp" >}}) - Guide
