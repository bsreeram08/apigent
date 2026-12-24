---
title: "apigent compare"
description: "Run a request in two environments and show the differences"
---


Run one saved request in two environments and print only what differs, for example to check beta against production, or production before and after a deploy.

## Synopsis

```bash
apigent compare <name> --env <a> --env <b> [flags]
```

Changes say what `b`, the second `--env`, has instead of `a`. Both runs are recorded, and the secrets of both environments are masked.

## Flags

| Flag | Short | Default | Description |
|------|-------|---------|-------------|
| `--env` | `-e` | none | Environment; pass exactly two |
| `--var` | `-v` | none | Variable for both runs, `key=value` (repeatable) |
| `--ignore` | | none | Body path to skip, such as `$.items[*].updatedAt` (repeatable) |
| `--fail` | | `false` | Exit 1 when the responses differ (they exit 0 otherwise) |
| `--timeout` | | none | Request timeout, such as `5s` |
| `--confirm-env` | | none | Name of the protected environment, to send writes without being asked |
| `--json` | `-j` | `false` | JSON output |

## Examples

```bash
apigent compare get-config --env beta --env prod --ignore '$.requestId' --json
```

```json
{"request":"get-config","ok":true,"same":false,"status_same":true,
 "a":{"environment":"beta",...},"b":{"environment":"prod",...},
 "body":{"format":"json","changes":[{"op":"replace","path":"/version","old_value":"1.4.2","value":"1.4.1"}]}}
```

(Wrapped and shortened here for reading.)

## Related commands

- [`apigent diff`]({{< relref "/cli/diff" >}}) - Compare the latest responses of one request
- [`apigent run`]({{< relref "/cli/run" >}}) - Execute a saved request
