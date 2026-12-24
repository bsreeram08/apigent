---
title: "apigent cookies"
description: "Manage stored cookies"
---


List, delete and clear the cookies apigent has stored from responses.

## Synopsis

```bash
apigent cookies <subcommand> [arguments]
```

## Subcommands

### list

List all stored cookies. Values are masked unless you pass `--reveal`.

```bash
apigent cookies list [--json] [--reveal]
```

| Flag | Short | Default | Description |
|------|-------|---------|-------------|
| `--json` | `-j` | `false` | JSON output |
| `--reveal` | | `false` | Show cookie values instead of masking them (refused in agent mode) |

Aliases: `ls`, `l`

### clear

Delete every stored cookie.

```bash
apigent cookies clear
```

None.

Aliases: `cl`, `clean`

### delete

Delete one cookie by domain and name.

```bash
apigent cookies delete <domain> <name>
```

None.

Aliases: `rm`, `del`

## Aliases

- `cookie`
- `ck`

## Examples

### See what is stored

```bash
apigent cookies list
```

### Drop a session cookie

```bash
apigent cookies delete api.example.com sid
```

### Start fresh

```bash
apigent cookies clear
```

## Related commands

- [`apigent run`]({{< relref "/cli/run" >}}) - Execute a saved request
- [Credential storage]({{< relref "/security/credential-storage#cookies-encrypted" >}}) - How cookies are encrypted
- [Header redaction]({{< relref "/security/header-redaction" >}}) - `Cookie` and `Set-Cookie` masking
