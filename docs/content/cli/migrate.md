---
title: "apigent migrate"
description: "Move data and projects from gurl to apigent names"
---


apigent used to be called gurl. `migrate` moves `~/.local/share/gurl`, `~/.config/gurl`, `~/.gurl/plugins` and the current project's `.gurl` directory to their apigent names. A binary still named `gurl` becomes `apigent`, with `gurl` kept as a link to it.

It is optional: apigent reads the old locations until you migrate. Nothing is copied or deleted, and a location whose new name already exists is left alone.

## Synopsis

```bash
apigent migrate [flags]
```

## Flags

| Flag | Short | Default | Description |
|------|-------|---------|-------------|
| `--dry-run` | | `false` | Show what would move without moving it |
| `--json` | `-j` | `false` | JSON output |

## Related

- [Migrating from gurl]({{< relref "/docs/migrating-from-gurl" >}}) - What changed and what still works
