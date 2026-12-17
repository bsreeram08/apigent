---
title: "Coming from gurl"
description: "Move a gurl install, its data and projects to apigent."
weight: 3
---

apigent is the new name of gurl (since v0.9.0). Your saved requests, environments and secrets carry over: apigent reads the gurl locations until you move them. Pick the steps for how you installed gurl.

**Install script or `gurl update`**

```bash
gurl update      # an old gurl installs the latest release, still named gurl
gurl migrate     # renames the binary to apigent (gurl stays as a link) and moves your data
apigent --version
```

Or run the [install script]({{< relref "/docs/installation" >}}) again: it installs `apigent` and turns your `gurl` into a link to it. Then run `apigent migrate`.

**Homebrew**

Homebrew now refuses formulae from taps you have not trusted, and the old tap points at the renamed repository, so install from the new tap:

```bash
brew uninstall gurl              # your data in ~/.local/share/gurl is kept
brew untap bsreeram08/gurl
brew tap bsreeram08/apigent https://github.com/bsreeram08/apigent
brew trust bsreeram08/apigent
brew install bsreeram08/apigent/apigent
apigent migrate
```

`apigent migrate --dry-run` shows what would move first. It renames, never copies or deletes, and skips anything whose new name already exists. After migrating, releases older than v0.9.0 no longer find your data.

What keeps working under the old name:

| Before | Now | The old one still works? |
|--------|-----|--------------------------|
| `gurl`, `agentgurl` | `apigent`, `agentapigent` | Yes: Homebrew, `install.sh` and `migrate` keep `gurl` as a link to `apigent` |
| `GURL_AGENT`, `GURL_DB_PATH`, ... | `APIGENT_AGENT`, `APIGENT_DB_PATH`, ... | Yes, read when the new one is unset |
| `~/.local/share/gurl`, `~/.config/gurl`, `~/.gurl/plugins` | `~/.local/share/apigent`, `~/.config/apigent`, `~/.apigent/plugins` | Yes, used until you migrate |
| `.gurl/` project directory, `.gurlrc` | `.apigent/`, `.apigentrc` | Yes, discovered when there is no `.apigent/`; `migrate` run inside the project moves it |
| `gurl.setVar(...)` in scripts | `apigent.setVar(...)` | Yes, both names are the same object |
| `gurl mcp` in an MCP client config | `apigent mcp` | Yes, through the `gurl` link |
| `ghcr.io/bsreeram08/gurl` | `ghcr.io/bsreeram08/apigent` | Published under both names for now |

If you mount the data directory into the container, mount `~/.local/share/apigent` at `/home/apigent/.local/share/apigent`.

Unchanged on purpose: exported `.gurl` files, `gurl-share` bundles and their signatures, and encrypted values already on disk. They all keep working in both directions.
