# apigent

**Saved API requests your AI agents can run without ever seeing the keys.**

apigent is a local-first library of named HTTP requests, like Insomnia or Postman for the terminal, built so that AI agents can use your APIs safely. You save requests and keep secrets in environments. An agent runs a request by name, through the CLI or as an MCP tool, and gets back JSON with every secret masked. The agent gets the API, never the keys.

> **Formerly gurl.** The `gurl` command, `GURL_*` variables, `~/.local/share/gurl` and `.gurl/` projects all keep working. See [Coming from gurl](#coming-from-gurl).

[![Latest release](https://img.shields.io/github/v/release/bsreeram08/apigent)](https://github.com/bsreeram08/apigent/releases/latest)
[![Build](https://github.com/bsreeram08/apigent/actions/workflows/build.yml/badge.svg)](https://github.com/bsreeram08/apigent/actions/workflows/build.yml)
[![Container image](https://img.shields.io/badge/ghcr.io-bsreeram08%2Fapigent-blue?logo=docker)](https://github.com/bsreeram08/apigent/pkgs/container/apigent)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

**Docs:** <https://bsreeram08.github.io/apigent/>

## Why apigent

- **Agents get the request, not the key.** A saved request is the unit of permission: the agent can run the requests you saved, against the environment you chose, and nothing else. Secrets are filled in inside apigent and masked everywhere the agent can look, including response bodies that echo them back.
- **An MCP server in the binary.** `apigent mcp --env dev` turns every saved request into a tool for Claude, Cursor or any MCP client. A tool call can only fill placeholders your environment leaves empty, so an agent cannot point `BASE_URL` at another host and walk off with your token.
- **Fails loudly, not silently.** An unresolved `{{placeholder}}` stops the run instead of being sent. Every run is recorded, and `apigent diag <id>` shows what was sent and what changed since the last success.
- **Built for agents and scripts.** `apigent docs` is one compact reference generated from the binary. `--agent`, `--json` and stable exit codes make every command safe to drive.
- **Local-first and git-friendly.** One binary, no account, no hosted proxy. Collections and environments can live in a `.apigent/` directory next to your code.

## Give an agent your API in one minute

```bash
apigent env create dev --var BASE_URL=https://api.example.com --var API_KEY=- --secret API_KEY
apigent save get-user '{{BASE_URL}}/users/{{id}}' -H 'Authorization: Bearer {{API_KEY}}'
```

Then add the server to your MCP client:

```json
{ "mcpServers": { "my-api": { "command": "apigent", "args": ["mcp", "--env", "dev"] } } }
```

For Claude Code, run `claude mcp add --scope user apigent -- apigent mcp --env dev`.

The agent sees one tool, `get-user`, with a single argument, `id`. It never sees `API_KEY`, and it cannot change `BASE_URL`. Use `--collection <name>` to expose only part of your library.

## Install

### Homebrew (macOS, Linux)

```bash
brew tap bsreeram08/apigent https://github.com/bsreeram08/apigent
brew trust bsreeram08/apigent
brew install bsreeram08/apigent/apigent
```

Homebrew refuses formulae from third-party taps until you trust them, hence `brew trust`.

### Install script

```bash
curl -sL https://raw.githubusercontent.com/bsreeram08/apigent/master/scripts/install.sh | bash
```

This installs to `~/.local/bin` (set `INSTALL_DIR` to change it).

### Binary download

Each [release](https://github.com/bsreeram08/apigent/releases/latest) has binaries for `darwin-arm64`, `darwin-amd64`, `linux-amd64` and `linux-arm64`, plus `SHA256SUMS`:

```bash
curl -Lo apigent https://github.com/bsreeram08/apigent/releases/latest/download/apigent-darwin-arm64
chmod +x apigent && sudo mv apigent /usr/local/bin/apigent
```

### Docker

The public, multi-arch (`linux/amd64`, `linux/arm64`) image is published on every release. `latest` follows the newest stable release, and each release also has its own tag, such as `v0.7.0`.

```bash
docker run --rm ghcr.io/bsreeram08/apigent:latest --version
docker run --rm -v "$PWD:/work" -w /work ghcr.io/bsreeram08/apigent:latest list
```

To keep the request database and secret keys between runs, mount them:

```bash
docker run --rm \
  -v "$PWD:/work" -w /work \
  -v "$HOME/.local/share/apigent:/home/apigent/.local/share/apigent" \
  -v "$HOME/.config/apigent:/home/apigent/.config/apigent" \
  ghcr.io/bsreeram08/apigent:latest list
```

### Build from source

Requires Go 1.26 or newer.

```bash
git clone https://github.com/bsreeram08/apigent.git && cd apigent
go build -o apigent ./cmd/apigent
```

### Upgrade

```bash
apigent update
```

## Quickstart

```bash
# 1. Save a request and run it
apigent save health https://api.example.com/health
apigent run health

# 2. Create an environment. KEY=- reads the value from stdin (no echo on a terminal)
apigent env create dev --var BASE_URL=https://dev.example.com --var API_KEY=- --secret API_KEY

# 3. Save a request with placeholders and run it with the environment
apigent save get-user '{{BASE_URL}}/users/{{id}}' -H 'Authorization: Bearer {{API_KEY}}'
apigent run get-user --env dev --var id=42

# 4. Preview without sending (secrets masked)
apigent run get-user --env dev --var id=42 --dry-run

# 5. Group requests into a collection and run them all
apigent collection create users-api --var 'API={{BASE_URL}}/v1'
apigent save list-users '{{API}}/users' --collection users-api
apigent collection run users-api --env dev

# 6. When something fails, apigent prints a record id. Inspect it:
#    request failed: HTTP 500 (id: 078b9896) — inspect with: apigent diag 078b9896
apigent diag 078b9896
```

## Feature tour

### Environments and secrets

```bash
apigent env create prod --var BASE_URL=https://api.example.com --var API_KEY=- --secret API_KEY
apigent env show prod              # API_KEY = *****
apigent env show prod --reveal     # prints the value (refused in agent mode)
apigent env switch prod            # make it the active environment
apigent env import prod --file .env     # add variables from a .env file

# Alias: one set of requests works across environments that name keys differently
apigent env set partner-beta 'API_KEY={{SA_KEY}}'
```

Secret values are encrypted at rest with AES-256-GCM. `env show`, `show`, `list --json`, `cookies list`, `codegen` and `paste` mask secret values, credential headers and cookie values unless you pass `--reveal`.

### Per-run secrets

Some values should not be stored at all: a short-lived admin token, or a one-time password a request returns.

```bash
apigent save "create service account" -X POST '{{BASE_URL}}/merchants/{{MERCHANT_ID}}/service-accounts' \
  -H 'Authorization: Bearer {{CG_TOKEN}}' \
  --ask CG_TOKEN --redact 'jsonpath:$.data.password'

apigent run "create service account" --var MERCHANT_ID=m-42
# CG_TOKEN (hidden, asked every run): ****
# {"data":{"user":"sa-1","password":"Xk3..."}}     <- printed once
```

- `--ask NAME` (or `{{NAME:ask}}` in the request) asks for the value on every run, without echo. It is never read from or written to an environment or collection, and it is masked in execution records.
- On a terminal, `run` asks for any placeholder nothing fills, hidden when the variable is secret or its name looks like one (`*token*`, `*key*`, `*password*`). With `--no-input`, `--json`, `--agent` or a pipe it fails as before.
- `--redact jsonpath:$.data.password` (also `[n]`, `[*]`, `.*`) or `--redact header:Set-Cookie` masks a response value in history, `diag`, `timeline` and `diff`; it is printed once on stdout (masked in agent mode). `--no-record-body` keeps the whole response body out of records. `edit` has `--remove-ask`, `--remove-redact` and `--record-body`.
- `apigent run "create service account" --seal sa.zip --seal-var ENV=staging` hands the credentials over without printing them (see [Sealing credentials](#sealing-credentials)).
- `apigent collection redact payments 'jsonpath:$.data.token' header:Set-Cookie` applies the same rules to every request in a collection, including requests added later. Without rules it lists them; `--remove RULE` takes one away (refused in agent mode).
- `apigent history delete <id>` and `apigent history clear <request> --yes` remove records.
- In agent mode `--var` cannot set an ask variable. In `apigent mcp`, ask variables and placeholders named like secrets (ending in token, key, secret or password, such as `API_KEY` or `adminToken`) are not tool arguments: the server asks the user on a one-time page on `127.0.0.1` through MCP URL elicitation (protocol 2025-11-25), so the value never reaches the model. A client without URL elicitation gets a refusal that names the terminal command instead.
- `{{$jwt(TOKEN).sub}}` fills in a claim of the JWT in `TOKEN` (the signature is not checked).

### Sealing credentials

```bash
apigent edit "create service account" --extract user=jsonpath:$.data.user --extract password=jsonpath:$.data.password
apigent run "create service account" --var MERCHANT_ID=m-42 --seal sa-1.zip --seal-var ENV=staging
# Sealed ENV, password, user in sa-1.zip
# Zip password (shown once): ...
```

- On a 2xx response, the extracted variables and the `--seal-var` values go into `credentials.json` inside a new AES-256 zip with mode 0600. The plaintext is never written to disk. The password goes to stderr, or into the `sealed` object with `--json`.
- The sealed values are masked in the output and in history. A value shorter than 4 characters is masked where it was extracted, but not where the response repeats it; `--seal-var` refuses one that short.
- The file must not exist and its directory must be writable; both are checked before anything is sent.
- On any other status nothing is sealed, and the exit code is 1.
- If sealing fails after a 2xx response, for example because an extracted value is missing, no file is left, the values are shown once and the exit code is 1.
- Open the zip with 7-Zip, `bsdtar` or another tool that supports AES. The classic `unzip` does not. File name and size are visible without the password.
- `--seal-var` values are visible in your shell history and process list, like those of `--var`.
- `--seal` can't be combined with `--output`, `--persist`, `--chain`, `--data`, `--repeat` or `--dry-run`, and agent mode refuses it.

### Placeholders

```bash
# Typed placeholders keep a saved JSON body valid: "{{amount:num}}" sends 5, not "5"
apigent save create-order '{{BASE_URL}}/orders' -X POST \
  -d '{"amount":"{{amount:num}}","ref":"{{$uuid}}"}'
apigent run create-order --env dev --var amount=5
```

- `{{name}}` works in the URL, headers, body and auth params.
- Types: `num`, `bool`, `raw`.
- Dynamic values: `{{$uuid}}`, `{{$timestamp}}`, `{{$isoTimestamp}}`, `{{$randomInt(1,100)}}`, `{{$randomString(8)}}`, `{{$randomEmail}}`, and `{{$jwt(VAR).claim}}`.
- `{{name:ask}}` asks for the value on every run (see [Per-run secrets](#per-run-secrets)).
- An unresolved placeholder fails the run with a resolution problem instead of being sent.
- Scope precedence, lowest first: environment < collection < data row (`--data`) < CLI (`--var`) < runtime (values extracted or set by a script earlier in the run).

### Chaining, extract and `--persist`

```bash
apigent save login '{{BASE_URL}}/auth/login' -X POST -d '{"user":"{{user}}"}' \
  --extract token=jsonpath:$.token \
  --post-script "apigent.setNextRequest('profile')"

apigent run login --env dev --chain --persist --assert "status=200"

# Try extraction rules on a saved response without sending anything
apigent extract 'id=jsonpath:$.data.items[0].id' --file response.json
```

Extract methods are `jsonpath:`, `jq:` (an alias of jsonpath), `header:` and `regex:` (first capture group). Extracted values are dropped after the run unless you pass `--persist`, which writes each value back to its variable origin (the environment or the request's collection).

### Collections and data-driven runs

```bash
apigent collection run checkout --env staging --dry-run       # order and resolved URLs, nothing sent
apigent collection run checkout --env staging --data rows.csv  # one iteration per CSV/JSON row
apigent collection run checkout --env staging --bail --reporter junit --reporter-output out/

apigent init                          # create .apigent/ in this repo
apigent collection migrate checkout   # move the collection into .apigent/ to commit it
```

In a project, environments and collections (with their requests) live in `.apigent/`. A request saved without `--collection`, execution history and cookies stay in the global library, and lists show both. `--project-dir` (or `APIGENT_PROJECT_DIR`) pointing at a directory without `.apigent/` is an error, so nothing lands in the global library by mistake.

`.apigent/.gitignore` keeps the local `collection.key` files out of git. To share secrets, use `apigent collection export --passphrase` and `apigent collection import --passphrase`. In CI, set `APIGENT_IMPORT_PASSPHRASE` instead.

### Flows

A flow runs saved requests in order and passes values from one response to the next request. Write it as YAML and keep it in your repo:

```yaml
# checkout.yaml
name: checkout
steps:
  - id: login
    request: auth-login
  - id: order
    request: create-order
    vars:
      token: "{{login.body.access_token}}"
    assert: ["status=201"]
  - id: pay
    request: pay-order
    vars:
      orderId: "{{order.body.data.id}}"
      location: "{{order.header.Location}}"
```

```bash
apigent flow run checkout.yaml --env staging              # ✓/✗ per step, stops at the first failure
apigent flow run checkout.yaml --env staging --until order
apigent flow run checkout.yaml --dry-run                  # check the file and requests, send nothing
apigent flow run checkout.yaml --env staging --json       # {"flow","ok","steps":[{"step",...run --json fields}],"not_run"}
```

- A step's `vars` set the request's variables for that step, over `--var` values. They can use environment and collection variables and, from earlier steps, `{{STEP.status}}`, `{{STEP.header.NAME}}`, `{{STEP.body}}` or `{{STEP.body.PATH}}` (`{{order.body.items[0].id}}`).
- Steps run in file order. A reference to a step that runs later, or to a step that does not exist, is an error before anything is sent. A missing value fails the step and says which one.
- Values extracted by a request's own `--extract` rules are available to the steps after it, as in `collection run`.
- A value taken from a masked field (a `--redact` rule, a secret, a header such as `Set-Cookie`) stays secret in later steps and is masked in their records. The same saved request can appear in any number of flows.
- A protected environment is checked for every step before the first is sent.

### Diagnosing failures and history

Every `run`, `collection run` and shell send is recorded, including attempts that never got a response. Dry runs are not recorded.

```bash
apigent history get-user              # record ids, statuses and durations
apigent diag 078b9896                 # any unique id prefix works; --full, --json
apigent diff get-user                 # compare the last two responses
apigent timeline --since 24h
apigent history delete 078b9896       # remove a record
apigent history clear get-user --yes  # remove every record of a request
```

`diag` shows the request as sent, where each variable came from, the response, assertions, and what changed since the last successful run. Secret values are masked before records are saved.

### exec

```bash
apigent exec --env prod -- node e2e.mjs   # the environment's variables arrive as process.env.API_KEY etc.
```

apigent never prints the values, and the command's exit code is passed through.

### Code generation, import and export

```bash
apigent codegen get-user --lang python    # go, python, javascript, curl; secrets masked
apigent import ./postman_collection.json  # OpenAPI, Insomnia, Postman, Bruno, HAR, .gurl (auto-detected)
apigent export --collection users-api -o users-api.gurl
apigent share -c users-api --to github:alice -o users-api.gurl.age   # encrypted to alice's SSH keys
apigent receive users-api.gurl.age                                  # alice: decrypt, preview, import
echo 'curl -X POST https://api.example.com/x -d "{}"' | apigent detect --name x
```

### Other protocols

```bash
apigent graphql https://api.example.com/graphql --query '{ me { id } }'
apigent grpc localhost:50051 --list
apigent ws wss://echo.example.com --send '{"ping":1}'
apigent sse https://api.example.com/events --event update
apigent mqtt pub mqtts://broker.example.com -t devices/42/cmd -m '{"op":"ping"}' -u '{{MQTT_USER}}' -P '{{MQTT_PASSWORD}}'
apigent mqtt sub mqtts://broker.example.com -t 'devices/+/status' --count 1 --for 30s
```

`mqtt` fills `{{placeholders}}` in the broker, topic, message and credentials from the environment (`--env`, else the active one) and `--var`, so credentials stay out of the command line. It speaks MQTT 3.1.1 over `mqtt://`, `mqtts://`, `ws://` and `wss://`.

Authentication is saved with the request: `--auth basic|bearer|apikey|oauth1|oauth2|awsv4|digest|ntlm` plus repeated `--auth-param KEY=VALUE`. Run `apigent auth list` and `apigent auth info <type>` for the parameters.

## For AI agents

**Start with `apigent docs`.** It prints a compact reference of every command, flag and concept, generated from the binary (under 32KB). `apigent docs run` narrows it to one command, and `apigent docs --json` returns it as structured data.

Turn on agent mode in any of three ways:

```bash
apigent --agent run get-user --env dev       # flag, in any position
APIGENT_AGENT=1 apigent run get-user --env dev  # environment variable
ln -s "$(command -v apigent)" ~/.local/bin/agentapigent && agentapigent run get-user --env dev
```

Agent mode:

- turns on `--json` wherever a command supports it, and `--no-input`, so a command never prompts and instead fails naming what to pass;
- refuses `--reveal`, `paste` and `codegen --clipboard` (exit 2);
- masks secret values in response bodies, response headers and errors as well as in requests;
- prints every error on stdout as `{"ok":false,"error":"..."}`.

`run --json` prints one object per execution (NDJSON for `--chain` and `--data`):

```json
{"id":"77f8d53b-...","short_id":"77f8d53b","request":"get-user","environment":"dev","ok":true,
 "method":"GET","url":"https://dev.example.com/users/7","status":200,"duration_ms":4,
 "body":{"id":"u-123","auth":"Bearer *****"}}
```

To keep the output small, `--pick` returns only the parts you need instead of the body and response headers. Pass a JSON path or `header:NAME`, as often as needed; a missing key is `null`. Secrets are masked as in the body.

```bash
apigent run create-order --env dev --pick '$.data.orderId' --pick header:Location
# {"request":"create-order","ok":true,"status":201,...,"picked":{"$.data.orderId":"ord_9","header:Location":"/orders/ord_9"}}
```

Outside JSON mode, `--pick` prints just the values, one per line, so `id=$(apigent run create-order --pick '$.data.orderId')` works in scripts.

A failed run has `error`, `failure_phase` and, for resolution problems, a `problems` list (`missing`, `leftover_placeholder`, `bad_type`, `unknown_dynamic`, `auth`). Pass `short_id` to `apigent diag <id> --json`.

| Exit code | Meaning |
|-----------|---------|
| 0 | Success. A non-2xx response is still 0 unless `--fail` is passed (`ok` is false in JSON). |
| 1 | Error: not found, resolution problems, transport, script, extraction or assertion failure, non-2xx with `--fail`. |
| 2 | Usage: missing argument with `--no-input`, conflicting flags, `--reveal` in agent mode. |

`run --repeat N --concurrency C` sends a request N times, C at a time, and prints one summary instead of N bodies: runs that succeeded and failed, counts by status, latency (min, avg, p50, p95, max) and the first failed runs with their record ids. It exits 1 when any run failed; `--assert` applies to each run, so `--assert status=429` checks that a rate limit kicks in.

```bash
apigent run get-user --env staging --repeat 200 --concurrency 10 --json
# {"request":"get-user","ok":true,"repeat":200,"concurrency":10,"succeeded":200,"failed":0,"statuses":{"200":200},"duration_ms":{"min":12,"avg":31,"p50":28,"p95":64,"max":120},...}
```

`compare` runs one request in two environments and prints only the differences, so an agent can check beta against production, or production before and after a deploy, without reading two full responses:

```bash
apigent compare get-config --env beta --env prod --ignore '$.requestId' --json
# {"request":"get-config","ok":true,"same":false,"status_same":true,
#  "a":{"environment":"beta",...},"b":{"environment":"prod",...},
#  "body":{"format":"json","changes":[{"op":"replace","path":"/version","old_value":"1.4.2","value":"1.4.1"}]}}
```

Both runs are recorded, secrets of both environments are masked, and `--ignore` skips fields that always change (`$.items[*].updatedAt`). It exits 0 when the responses differ; add `--fail` to exit 1 instead.

`collection run` uses its own codes: 0 all passed, 1 a request failed (or was skipped, with `--ci`), 2 runtime error, 3 empty or missing collection. `exec` exits with the command's code.

Work with names, not secrets: have a human create environments with `KEY=-`, then let the agent run `apigent run <name> --env <env>`. Never pass live tokens through `--var`.

### Protected environments

Protect production so an agent can read from it but not change it:

```bash
apigent env protect prod            # or: apigent env create prod --protected
```

- Agent mode (and so `apigent mcp`) may only send GET, HEAD and OPTIONS requests to `prod`. Anything else, `--persist`, `env set`/`unset`/`delete` and `exec` against it fail with exit code 2 and nothing is sent.
- Outside agent mode, a request that changes data asks you to type the environment name first. In scripts and CI, pass `--confirm-env prod` instead (also on `collection run`).
- `apigent env unprotect prod` works only for a person at a terminal, who types the name to confirm.

This is a guardrail against mistakes, not a security boundary: an agent with a shell can still edit files directly.

## Commands

| Command | What it does |
|---------|--------------|
| `init` | Create a `.apigent/` project directory |
| `save` | Save a request (flags or a raw curl string) |
| `run` | Execute a saved request |
| `list` | List saved requests |
| `show` | Show a saved request (secrets masked) |
| `edit` | Edit a saved request |
| `rename` / `delete` | Rename or remove a saved request |
| `detect` | Parse a curl command from stdin or a file |
| `history` | Execution history for a request; `history delete` / `history clear` remove records |
| `timeline` | Execution timeline across all requests |
| `diff` | Compare responses for a request |
| `diag` | Inspect one execution and compare it with the last success |
| `env` | Manage environments |
| `exec` | Run a command with an environment's variables injected |
| `collection` | Manage and run collections |
| `flow run` | Run saved requests in order, passing values between them |
| `sequence` | Set execution order within a collection |
| `extract` | Test extraction rules against a sample response |
| `auth` | List authentication types and their parameters |
| `codegen` | Generate go, python, javascript or curl code |
| `import` / `export` | Import from OpenAPI, Insomnia, Postman, Bruno, HAR; export to the `.gurl` file format |
| `share` / `receive` | Encrypt requests to someone's public key (`github:<user>`, SSH, age) and import them |
| `paste` | Copy a request as curl to the clipboard |
| `graphql` / `grpc` / `ws` / `sse` | GraphQL, gRPC, WebSocket and Server-Sent Events |
| `mqtt pub` / `mqtt sub` | Publish and subscribe to MQTT topics |
| `cookies` | Manage stored cookies |
| `shell` | Interactive shell |
| `mcp` | Serve saved requests as MCP tools over stdio |
| `migrate` | Move data and projects from gurl locations to apigent ones |
| `docs` | Compact reference of every command and concept |
| `update` | Update apigent to the latest release |

Run `apigent <command> --help` or `apigent docs <command>` for flags.

## Coming from gurl

apigent is the new name of gurl (since v0.9.0). Your saved requests, environments and secrets carry over: apigent reads the gurl locations until you move them. Pick the steps for how you installed gurl.

**Install script or `gurl update`**

```bash
gurl update      # an old gurl installs the latest release, still named gurl
gurl migrate     # renames the binary to apigent (gurl stays as a link) and moves your data
apigent --version
```

Or run the [install script](#install-script) again: it installs `apigent` and turns your `gurl` into a link to it. Then run `apigent migrate`.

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

## Links

- Documentation: <https://bsreeram08.github.io/apigent/>
- [CHANGELOG](CHANGELOG.md)
- [Contributing](CONTRIBUTING.md)
- [Security policy](SECURITY.md)
- License: [MIT](LICENSE)
