---
title: "apigent ws"
description: "Open a WebSocket connection"
---


Connect to a WebSocket endpoint, either interactively (stdin to the socket, messages to stdout) or to send one message and exit.

## Synopsis

```bash
apigent ws <url> [flags]
apigent ws <url> --send '<message>'
```

The URL is required. Without `--send`, the connection is interactive:

- Each line of input is sent as one message, exactly as typed.
- At the end of input (Ctrl-D, or the end of a pipe) apigent closes the connection, after printing the replies already on their way.

## Flags

| Flag | Short | Default | Description |
|------|-------|---------|-------------|
| `--header` | `-H` | none | Custom header (`key:value` format) |
| `--send` | `-s` | none | Send one message, print the first reply and exit |
| `--interactive` | `-i` | `false` | Interactive mode (stdin/stdout); the default when `--send` is not given |
| `--pretty` | `-p` | `false` | Pretty-print JSON messages |
| `--color` | `-c` | `false` | Enable syntax highlighting |
| `--timestamp` | `-t` | `false` | Show timestamps in output |
| `--json` | `-j` | `false` | Print each received message as one JSON object (also in agent mode) |
| `--timeout` | `-T` | `30` | Connection timeout in seconds |
| `--reconnect` | `-r` | `false` | Retry when the first connection fails. A connection that drops later is not reopened. |
| `--max-retries` | | `3` | Number of retries with `--reconnect` |
| `--insecure` | `-k` | `false` | Skip TLS verification (testing only) |
| `--cacert` | | none | CA certificate file, used instead of the system's CAs |
| `--cert` | | none | Client certificate file (needs `--key`) |
| `--key` | | none | Client key file (needs `--cert`) |
| `--server-name` | | none | Server name for SNI |

Before v0.9.11 the TLS flags had no effect.

## Aliases

- `websocket`

## Examples

### Interactive session

```bash
apigent ws wss://echo.example.com/socket --pretty --timestamp
```

### Send one message and exit

```bash
apigent ws wss://api.example.com/ws --send '{"type":"ping"}'
```

### JSON output

```bash
apigent ws wss://api.example.com/ws --send '{"type":"ping"}' --json
```

```json
{"ok":true,"type":"text","body":{"type":"pong"}}
```

`body` is the parsed value when the message is JSON, otherwise a string. Content that is not UTF-8 is in `body_base64` instead. Interactive mode prints one object per received message.

### Authenticated connection, retried until the server is up

```bash
apigent ws wss://api.example.com/stream -H 'Authorization:Bearer dev-token' --reconnect --max-retries 5
```

## Related commands

- [`apigent mqtt`]({{< relref "/cli/mqtt" >}}) - MQTT topics
- [`apigent sse`]({{< relref "/cli/sse" >}}) - Server-Sent Events
- [`apigent grpc`]({{< relref "/cli/grpc" >}}) - gRPC requests
- [`apigent graphql`]({{< relref "/cli/graphql" >}}) - GraphQL queries
