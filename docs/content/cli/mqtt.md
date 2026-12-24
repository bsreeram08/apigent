---
title: "apigent mqtt"
description: "Publish and subscribe to MQTT topics"
---


Publish a message to an MQTT broker, or print the messages of one or more topics. The broker, topics, message, client ID and credentials can hold `{{placeholders}}`, filled from an environment, so credentials stay out of the command line.

Added in v0.9.11. It speaks MQTT 3.1.1; MQTT 5 is not supported. Messages are not recorded in the execution history.

## Synopsis

```bash
apigent mqtt pub <broker> --topic <topic> (--message <text> | --file <path>) [flags]
apigent mqtt sub <broker> --topic <filter> [--count N] [--for DURATION] [flags]
```

The broker is one of:

| URL | Default port | Connection |
|-----|--------------|------------|
| `mqtt://host` or just `host` | 1883 | Plain TCP |
| `mqtts://host` | 8883 | TLS |
| `ws://host/path` | 80 | WebSocket |
| `wss://host/path` | 443 | WebSocket over TLS |

Credentials in the URL are refused; use `--username` and `--password`.

## Subcommands

### pub

Publish one message. With QoS 1 or 2, it succeeds only once the broker has confirmed the message.

| Flag | Short | Default | Description |
|------|-------|---------|-------------|
| `--topic` | `-t` | none | Topic to publish to (required, no wildcards) |
| `--message` | `-m` | none | Message text |
| `--file` | `-f` | none | Send a file as is, without filling placeholders (`-` for stdin) |
| `--retain` | `-r` | `false` | Ask the broker to keep the message for later subscribers |

### sub

Print messages until `--count`, `--for` or Ctrl-C ends it.

| Flag | Short | Default | Description |
|------|-------|---------|-------------|
| `--topic` | `-t` | none | Topic or filter, such as `a/+/b` or `a/#` (repeatable, required) |
| `--count` | `-n` | none | Stop after this many messages; exit 1 if fewer came |
| `--for` | | none | Stop after this long, such as `30s`. Required in [agent mode]({{< relref "/ai/agent-mode" >}}), so that the command always ends. |
| `--pretty` | `-p` | `false` | Indent JSON messages |

If the connection drops, `sub` fails instead of reconnecting, because it may have missed messages.

### Shared flags

| Flag | Short | Default | Description |
|------|-------|---------|-------------|
| `--env` | `-e` | the active one | Environment that fills the placeholders |
| `--var` | | none | `KEY=VALUE` for a placeholder (repeatable) |
| `--username` | `-u` | none | User name |
| `--password` | `-P` | none | Password (needs `--username`) |
| `--client-id` | | random | Client ID. The broker disconnects any other client already using it. |
| `--qos` | `-q` | `0` | Quality of service: `0`, `1` or `2` |
| `--timeout` | `-T` | `30` | Seconds to wait for the broker to connect and to confirm |
| `--json` | `-j` | `false` | JSON output |
| `--confirm-env` | | none | Name of the protected environment, to publish without being asked |
| `--insecure` | `-k` | `false` | Skip TLS verification (testing only) |
| `--cacert` | | none | CA certificate file, used instead of the system's CAs |
| `--cert` | | none | Client certificate file (needs `--key`) |
| `--key` | | none | Client key file (needs `--cert`) |
| `--server-name` | | none | Server name for SNI |

The TLS flags need an `mqtts://` or `wss://` broker.

## Examples

### Keep the login in an environment

```bash
apigent env create staging --var MQTT_HOST=broker.example.com --var MQTT_USER=terminal \
  --var MQTT_PASSWORD=- --secret MQTT_PASSWORD

apigent mqtt pub 'mqtts://{{MQTT_HOST}}' --env staging \
  -u '{{MQTT_USER}}' -P '{{MQTT_PASSWORD}}' \
  -t devices/42/cmd -m '{"op":"ping"}' --qos 1
```

```text
Published 13 bytes to devices/42/cmd (QoS 1)
```

### Wait for one message

```bash
apigent mqtt sub 'mqtts://{{MQTT_HOST}}' -u '{{MQTT_USER}}' -P '{{MQTT_PASSWORD}}' \
  -t 'devices/+/status' --count 1 --for 30s
```

It exits 0 when a message came within 30 seconds and 1 when none did, so it can be used as a check in CI.

### JSON output

`sub --json` prints one object per line. `body` is the parsed value when the message is JSON, otherwise a string; content that is not UTF-8 is in `body_base64` instead. `retained` is present only when true.

```json
{"ok":true,"topic":"devices/42/status","qos":1,"retained":true,"body":{"online":true}}
```

`pub --json` prints what was sent:

```json
{"ok":true,"topic":"devices/42/cmd","qos":1,"size_bytes":13}
```

## Secrets and protected environments

- Secret values are masked in topics and errors. Received messages are printed as they came, except in agent mode, which masks secrets in them too.
- A [protected environment]({{< relref "/cli/env#protect" >}}) asks for confirmation before publishing, and refuses it in agent mode. The same goes for subscriptions that take something from another client: a shared subscription (`$share/...`) or an explicit `--client-id`.

## Related commands

- [`apigent ws`]({{< relref "/cli/ws" >}}) - WebSocket connections
- [`apigent env`]({{< relref "/cli/env" >}}) - Manage environments
- [`apigent sse`]({{< relref "/cli/sse" >}}) - Server-Sent Events
