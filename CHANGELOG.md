# Changelog

## [v0.9.13] - 2026-12-28

### Added

- `run --seal FILE` writes the request's extracted variables to a new AES-256 encrypted zip (`credentials.json`, mode 0600) on a 2xx response and shows the generated password once. `--seal-var KEY=VALUE` adds more values. The sealed values are masked in the output and in history; if they cannot be sealed after a 2xx response, they are shown once instead. The file must not exist yet, which is checked before anything is sent. Refused in agent mode.

## [v0.9.12] - 2026-12-24

### Changed

- `mcp` runs calls to GET, HEAD and OPTIONS requests in parallel, up to 8 at a time. Calls to other methods still run one at a time, in order. The two groups don't wait for each other: a client that needs a write to finish before a read must wait for the write's result.
- `[general] timeout` in the config file now takes effect, as documented: it is the default for requests without their own timeout. It was ignored before. `--timeout` and a request's saved timeout override it, and the default stays 30 seconds. A value that can't be used gives a warning.
- `--timeout` rejects zero, negative, empty and malformed durations (exit 2). `--timeout 0s` silently meant 30 seconds before. A saved request with a `0s` timeout keeps using the default; a malformed one is now an error in every command that sends it.

### Fixed

- One slow request no longer blocks an `mcp` server. Pings, tool listings and unrelated calls are answered while a call is running or waiting for the user to enter a secret.
- `mcp` stops a call when the client cancels it.
- Ctrl-C during `send` in `shell` stops the request and returns to the prompt. It had no effect until the request timed out.
- `update` stops when no data arrives for 30 seconds or when Ctrl-C is pressed. A stalled download could hang forever.

## [v0.9.11] - 2026-12-24

### Added

- `mqtt pub` and `mqtt sub` publish and subscribe on an MQTT 3.1.1 broker over `mqtt://`, `mqtts://`, `ws://` or `wss://`, with QoS 0-2, retained messages, client certificates and `--json`. The broker, topics, message, client ID and credentials take `{{placeholders}}` from the environment and `--var`; secrets are masked in errors, and in received messages in agent mode. `sub` stops at `--count` or `--for`; agent mode needs `--for`. Publishing with a protected environment asks for confirmation and is refused in agent mode.
- `ws --json` (and agent mode) prints each received message as one JSON object: `{"ok","type","body"}`, or `body_base64` for content that is not UTF-8.

### Changed

- Shorter help for many flags, to keep `apigent docs --json` under its 32KB budget.

### Fixed

- `mcp` lists tools much faster when the library has many requests in collections, so clients no longer time out: it reads each collection once per listing instead of once per request. A tool call prepares only the tool it calls.
- `ws` in interactive mode could not send anything until the server had sent a message, and could wait up to a minute to close.
- `ws` ignored `--insecure`, `--cacert`, `--cert`, `--key` and `--server-name`.
- `ws` hung when printing a binary message whose length was not a multiple of 16.
- `ws` sends each line of input as its own message, exactly as typed. JSON was reformatted before, which could change large numbers, and piped lines could be merged into one message. At the end of input it closes the connection after printing the replies already on their way.

## [v0.9.10] - 2026-12-23

### Fixed

- A suspended apigent process no longer makes every other one fail with an unexplained lock error. Ctrl-Z during a database operation takes effect once the database is closed. If a process is stopped while it holds the lock anyway (`SIGSTOP`), the error names its PID and command and says how to resume or stop it. (#91)
- Commands no longer keep the cookie store locked while they run, so a long request or an idle `shell` doesn't make other apigent commands wait.

## [v0.9.9] - 2026-12-23

### Security

- New local encryption keys (environment machine key, collection keys and cookie key) are stored in the OS keychain under the existing `gurl` service, or in `0600` key files when the keychain is unavailable (e.g. headless Linux/CI). Existing key files stay in use and are not moved, so older versions keep reading them. When a key is in the keychain and the keychain can't be read, commands that need the key fail instead of creating a replacement. Older versions can't read secrets saved with a keychain key.
- `collection unlock` now fails closed when the OS keychain is unavailable instead of silently rewriting a passphrase-protected collection to a local `collection.key` file.
- Cookies are encrypted at rest with AES-256-GCM (`gurlenc:v1:`) in the cookie database. Existing plaintext cookies (including base64 values) remain readable. Versions before this one can't use cookies it saves; run `cookies clear` after a downgrade.
- `env import --file`, `collection import --file`, and `--persist` (for both environments and collections) now automatically mark sensitively named variables (matching `internal/redact.SensitiveName`) as secret so they are encrypted at rest.
- `export` and `collection export` now write output files with mode `0600` instead of `0644`, including when they overwrite an existing file.
- `save`, `export`, `collection export`, and `share` warn on stderr when requests contain literal secrets in headers, auth params, or query parameters (without printing the secret values).

### Fixed

- `EnvStorage.SaveEnv` no longer mutates the caller's environment struct in place and no longer double-encrypts already-encrypted secret values (fixed in `envForFileStorage` as well).

## [v0.9.8] - 2026-12-18

### Added

- `flow run FILE` runs a flow: saved requests in order, from a YAML file (`name`, `steps` with `id`, `request`, `vars`, `assert`). A step's vars can use values from earlier responses: `{{STEP.status}}`, `{{STEP.header.NAME}}`, `{{STEP.body}}`, `{{STEP.body.PATH}}`. Steps run in file order and the flow stops at the first failed step; `--until STEP` stops early and `--dry-run` checks the file and its requests without sending anything. References to unknown or later steps are errors before anything is sent. A value from a masked field stays masked in later steps' records and agent-mode output. Protected environments are checked for every step up front, and an agent cannot set an ask variable through a flow. `--json` prints one object with each step's `run --json` fields.

### Fixed

- `run --assert` (and `run --repeat --assert`) saved and printed assertion messages that quote a response value as received, so a value under a `--redact` rule or a secret showed up in the record and on stderr. They are now masked.
- A value an extraction writes over a secret variable stays secret, and an execution's secrets include its ask, secret CLI and secret runtime values as sent, not only as they stand after extraction. A secret echoed back by a later response is masked in its record and agent-mode output.

### Changed

- Shorter help for many flags, to keep `apigent docs --json` under its 32KB budget.

## [v0.9.7] - 2026-12-18

### Added

- `run --pick` returns only part of a response: a JSON path (`$.data.id`) or `header:NAME`, repeatable. JSON output gets a `picked` object in place of `body` and `response_headers`, masked like them; text output prints the values one per line. A path the response does not fit (not JSON) fails the run and keeps the body.
- `collection redact <collection> RULE...` masks response values (`jsonpath:$.data.token`, `header:Set-Cookie`) in the records and agent-mode output of every request in a collection, as `--redact` does for one request. Without rules it lists them; `--remove` takes one away and is refused in agent mode. `collection show` lists the rules.
- `run --repeat N --concurrency C` sends a request N times (at most 10000), C at a time (at most 50), and prints one summary: succeeded and failed runs, counts by status, latency (min, avg, p50, p95, max) and the first failed runs with record ids. Exit code 1 when any run failed. `--assert` applies to each run. Every run is recorded.
- `compare <request> --env a --env b` runs a request in two environments and prints only the differences: status, and the body as JSON changes (or a text diff). `--ignore $.path` skips fields that always change, `--fail` exits 1 when they differ, `--json` prints one object. Both runs are recorded and the secrets of both environments are masked. `same` is `null` when it cannot be told (a run failed, was skipped, or the bodies are not recorded), and a failed assertion fails the comparison; a non-2xx status is just a difference.
- Protected environments: `env protect <name>` (or `env create --protected`). Agent mode and `apigent mcp` may only send GET, HEAD and OPTIONS requests to a protected environment, and cannot `--persist` to it, change, delete or `exec` with it (exit 2, nothing sent). Outside agent mode, a request that changes data asks to type the environment name, or takes `--confirm-env <name>` (`run` and `collection run`). `env unprotect` needs a person at a terminal. `env list`/`env show` mark protected environments.

## [v0.9.6] - 2026-12-17

### Added

- `save --create-collection` creates the `--collection` when it does not exist, without a prompt.
- `collection run --json` (and agent mode) prints one JSON object: totals, `ok`, and per request `ok`, status, record id, error, failure phase and assertions. Reporter and persist messages go to stderr. Before, agent mode printed the text summary.
- `migrate` renames a binary still named `gurl` (as `gurl update` from a release before v0.9.0 leaves it) to `apigent` and keeps `gurl` as a link. A Homebrew binary is left alone.
- README and docs: step-by-step move from gurl for install-script, `gurl update` and Homebrew installs.

### Changed

- `edit --assert` takes the same syntax as `run --assert` (`status=401`, `body contains ok`, `status>=400`). Its help said `field=op=value`, which saved `status=eq=401` as an assertion that could never pass.

### Fixed

- `save --curl` (and piped curl) failed with "no URL found" when the URL starts with a placeholder, as in `'{{BASE_URL}}/users'`. Such URLs are now kept as written. `--url` and `--data-binary` are also understood.
- `run --json` printed a skip reason built from a secret (`apigent.skipRequest("..." + apigent.getVar("TOKEN"))`) unmasked. It is masked like the records, also in `collection run --json`.
- `run --assert status=401` reported `ok: false` with failure phase `status` although the assertion passed; a saved status assertion already worked. `--fail` no longer fails a status an assertion expected.

- `curl ... | bash` install failed on macOS with `BASH_SOURCE[0]: unbound variable` (bash 3.2) and installed nothing.
- The Homebrew formula had no Intel macOS build.
- Homebrew instructions now trust the tap first; current Homebrew refuses formulae from untrusted taps.

## [v0.9.5] - 2026-12-16

### Added

- `run` asks for placeholders nothing fills when it runs on a terminal, without echo for secret or secret-looking names. With `--no-input`, `--json`, `--agent` or without a terminal it fails as before.
- Ask variables: `save --ask NAME` or `{{NAME:ask}}`. The value is asked on every run, never taken from or written to an environment or collection, and masked in execution records. Values shorter than 4 characters are refused, because they can't be masked reliably. Agent mode refuses `--var` for one.
- `apigent mcp` asks the user for ask variables and secret-like placeholders through MCP URL elicitation (protocol 2025-11-25): a one-time page on 127.0.0.1 that sends the values to apigent, not to the model. They are no longer tool arguments. Clients without URL elicitation get a refusal naming the terminal command.
- `save --redact jsonpath:<path>|header:<name>` and `--no-record-body` keep response values out of execution records (history, `diag`, `timeline`, `diff`); the live response is still printed once. `edit` gains `--remove-ask`, `--remove-redact` and `--record-body`.
- `history delete <id>...` and `history clear <request>` (asks on a terminal, otherwise needs `--yes`).
- `{{$jwt(VAR).claim}}` fills in a claim of the JWT held in a variable (signature not checked).
- `env unset <env> KEY [KEY...]` takes keys as arguments, like `env set`. `env delete` asks for confirmation on a terminal when the environment has variables; `--yes` (`--force`) skips it.

### Changed

- `--project-dir` or `APIGENT_PROJECT_DIR` naming a directory without `.apigent/` is an error (exit 1) instead of silently using the global library. Run `apigent init --project-dir <dir>` first.
- `apigent mcp`: a fillable placeholder whose name ends in token, key, secret or password (`API_KEY`, `adminToken`, `LOGIN_PASSWORD`; not `KEY_ID` or `tokenId`) is no longer a tool argument: the user is asked for it through URL elicitation. Through a client without URL elicitation, such a tool now returns a refusal; define the value in the environment or run the request in a terminal.
- Values typed at a hidden prompt are masked in the stored response body and headers too, in case the server echoes them.

## [v0.9.4] - 2026-12-16

### Security

- Release binaries are built with Go 1.27.5 instead of 1.26.3, which fixes the standard-library vulnerabilities in 1.26.3 (net/http, HTTP/2, crypto and others). `govulncheck` found 63 vulnerabilities in the v0.9.3 binary and none in a build from this version.
- Dependencies updated to fixed versions: `golang.org/x/crypto` v0.60.0 (SSH key parsing used by `share`), `golang.org/x/net` v0.64.0, `golang.org/x/text` v0.44.0, `google.golang.org/grpc` v1.83.2 and `filippo.io/edwards25519` v1.1.1. No new modules were added.

### Changed

- Building from source needs Go 1.26 or newer (`golang.org/x/net` v0.64.0 requires it). gRPC v1.83.2 also fixes the build under Go 1.27, where v1.81.1 failed with `undefined: http2.TrailerPrefix`.

## [v0.9.3] - 2026-12-14

### Fixed

- Ctrl+C and SIGTERM stop `apigent mcp`. The server waited on stdin and ignored the signal until input arrived, so a server started by hand could only be suspended or killed. Run from a terminal, it now also says that an MCP client should start it.

## [v0.9.2] - 2026-12-14

### Fixed

- `list` shows requests in nested folders. The table looked them up by indentation instead of folder path, so only requests at the top level or one folder deep appeared: a library of 338 requests listed 164, while the count line still said 338.
- `list --format list` prints one request per line (name, method and collection, tab-separated) in `--sort` order, for `grep`, `fzf` or `cut -f1`. The flag was accepted and ignored. Any other format is a usage error (exit 2).
- A command run while another apigent process has the database open (an `apigent mcp` tool call, a `run` in another terminal) waits up to 5 seconds for it instead of failing with `failed to open database: resource temporarily unavailable`. If the database is still busy, the error says it is in use by another apigent process.

### Changed

- `list --pattern` ignores case and matches every word, in any field and any order: `-p "amex prod"` finds `amex PROD retake order`. It also searches the folder path.
- A filtered `list` shows only the folders that hold a matching request, not every folder in the library.

## [v0.9.1] - 2026-11-19

### Fixed

- `apigent mcp` lists its tools in under a second. It opened the database twice per saved request, so a library of a few hundred requests took several seconds and MCP clients timed out fetching the tool list.

## [v0.9.0] - 2026-11-19

gurl is now **apigent**: saved API requests your AI agents can run without ever seeing the keys. See `docs/adr/0001-rename-to-apigent.md`.

### Added

- `apigent mcp [--env NAME] [--collection NAME]` serves saved requests as MCP tools over stdio, one tool per request.
  - The environment is fixed when the server starts.
  - A tool's arguments are the placeholders that the environment and collection leave undefined. Any other argument, such as `BASE_URL`, is refused, so an agent can't send a request's secrets to another host.
  - Calls run as `run --agent`, so results are masked, recorded and can be inspected with `apigent diag`.
- `apigent migrate [--dry-run] [--json]` moves `~/.local/share/gurl`, `~/.config/gurl`, `~/.gurl/plugins` and the current project's `.gurl/` to their apigent names. It renames directories atomically and never overwrites an existing destination.
- Scripts can use `apigent.*` as well as `gurl.*`.
- `import --base-url <url>` replaces an OpenAPI spec's server URL, for example `--base-url '{{BASE_URL}}'` so the imported requests follow the environment.
- `import --collection <name>` puts the imported requests in that collection and creates it if needed; inside an `.apigent/` project it is created there, so the requests are written as files you can commit.

### Changed

- The binary, command tree, messages, User-Agent (`apigent/<version>`), release assets (`apigent-<os>-<arch>`), container image (`ghcr.io/bsreeram08/apigent`, which runs as user `apigent`) and Homebrew formula are now apigent.
- New names, read before the old ones:
  - `APIGENT_*` environment variables;
  - `~/.local/share/apigent`, `~/.config/apigent` and `~/.apigent/plugins`;
  - `.apigent/` projects and `.apigentrc`;
  - `agentapigent`.
- The Go module path is `github.com/bsreeram08/apigent`.

### Fixed

- `import` detects the format of a `.json` file from its content. OpenAPI, Postman, Insomnia, HAR and Yaak all use `.json`, and every `.json` file went to the importer registered last (Yaak), so an OpenAPI or Postman `.json` imported nothing ("No requests found to import"). A `.json` file of unknown shape now fails and asks for `--format`.
- OpenAPI imports produce requests that run as imported:
  - OpenAPI 3.1 specs with list types (`"type": ["string", "null"]`) import; they failed to parse.
  - Example bodies are valid JSON: string examples are quoted, `$ref`, `allOf`, `anyOf`/`oneOf` and `const` are followed, placeholder values respect `minimum`, `exclusiveMinimum`, `minLength` and `maxLength`, keys are sorted, and the request gets the `Content-Type` of the media type the body was built from (JSON first).
  - Path parameters become `{{name}}` placeholders. `{name}` was sent literally by `run`.
  - A required query or header parameter without an example becomes a `{{name}}` placeholder; an optional one without an example or default is left out instead of being sent empty.
  - Bearer and basic security schemes become an auth config with `{{token}}` or `{{username}}`/`{{password}}`, and an API key a `{{apiKey}}` header or query parameter, instead of the literal `Bearer <token>`. An operation with `security: []` (public) gets no auth.
  - The first tag becomes the request's folder, and requests are imported in path order with a stable sort order.
- `import --format` is honored (it was accepted and ignored) and takes an importer name: `openapi`, `postman`, `insomnia`, `har`, `bruno`, `yaak`, `gurl`.
- `collection run` and `run --chain`: a request that asserts its status (`status=402`, `status=404`) passes or fails on its assertions when the response is not 2xx. Before, every non-2xx response failed the request before its assertions ran, so a test could not expect an error status. The execution record (`history`, `diag`, the `[FAIL]` line) treats such an expected status as a success.
- Assertion fields and values fill `{{placeholders}}` from the run's variables, including values extracted by earlier requests: `body.data.id={{itemId}}` compares against the extracted `itemId` instead of the literal text, and `body.data.items.{{itemId}}.name` looks up the extracted key.
- In an `.apigent/` project, saving a request without an ID (as `import --force` does) replaces the request of the same name in its collection, as the database store does. Before, each re-import wrote a second file per request, so a collection imported twice listed every request twice.

### Compatibility

- Everything from gurl keeps working when the apigent equivalent is absent:
  - the `gurl` and `agentgurl` command names;
  - `GURL_*` variables;
  - the old data, config and plugin directories;
  - `.gurl/` projects and `.gurlrc`.
- `init` reuses an existing `.gurl/` rather than creating `.apigent/` next to it.
- Releases also publish each binary as `gurl-<os>-<arch>` (listed in `SHA256SUMS`), so `gurl update` from older releases still works.
- The image is also pushed as `ghcr.io/bsreeram08/gurl`.
- Homebrew moves `gurl` to `apigent` through `formula_renames.json` and keeps a `gurl` link. `install.sh` turns an existing gurl from this project into a link to apigent.
- These keep their names so existing data and bundles stay readable: encrypted values (`gurlenc:v1:`), share bundles and signatures (`gurl-share`), the `gurl` keychain entry, and `.gurl` export files.
- After `apigent migrate`, releases from before the rename no longer find the data.
- Docker users who mount `/home/gurl/...` should mount `/home/apigent/...`.

## [v0.8.1] - 2026-10-26

### Fixed

- `receive` replaces control and format characters (terminal escapes, bidi overrides, zero-width characters) in everything the sender controls (request names, URLs, methods, auth type, collection name, `from`) before printing the preview, so a crafted bundle can't use terminal escapes to fake a "✓ Signed by" line or hide the script warning. `github:` users must be valid GitHub usernames.

## [v0.8.0] - 2026-10-26

### Added

- `gurl share` encrypts a request (`<name>` / `--name`), a collection (`--collection`, with its variables) or everything (`--all`) to another person's public key, and `gurl receive` decrypts, previews and imports it. Recipients are `github:<user>` (the SSH keys GitHub publishes), an SSH `.pub` file or literal `ssh-ed25519` / `ssh-rsa` key, or an `age1...` key; several `--to` are allowed. Encryption is [age](https://age-encryption.org), ASCII-armored by default so a bundle can be pasted into chat; `--binary` writes raw age.
- Secret collection variables are shared as empty values unless `--with-secrets` is passed; received secrets are encrypted at rest with the receiver's local key. `share` warns when a sensitive header holds a literal value instead of a `{{variable}}`.
- Bundles are signed with the sender's SSH key (OpenSSH SSHSIG, namespace `gurl-share`, checkable with `ssh-keygen -Y verify`). With `--from github:<you>` the receiver checks the signing key against your GitHub keys; a forged claim or bad signature is refused, and `receive --require-signed` refuses anything unverified.
- Fingerprints of `github:<user>` keys are pinned in `~/.config/gurl/known_keys.json` on first use; a changed key set stops `share` / `receive` until `--update-keys` accepts it.

### Fixed

- A cookie set without a `Path` attribute is saved with the RFC 6265 default path (the request path up to its last `/`, so `/api` for a cookie from `/api/login`) instead of the full request path. After a reload it is sent to `/api/users` again, not only to `/api/login`.

## [v0.7.2] - 2026-10-21

### Fixed

- `run` (single, `--chain`, `--data`) and `collection run` store response cookies in the shared cookie jar and send them on later requests to the same host, so `cookies list` shows them (masked). Before, the runner used its own client without a jar and dropped every `Set-Cookie`.
- Stored cookies from a host with a port (`localhost:8080`, `127.0.0.1:3000`) are sent again by later gurl invocations. The jar rejected them when reloading from disk.
- The persistent cookie jar keeps each cookie's scope: a cookie set without a `Domain` attribute stays host-only after a reload instead of being sent to every subdomain, and cookies the jar rejects (a `Domain` of another site, or a public suffix such as `com` or `co.uk`) are no longer saved to disk and replayed later. Cookies saved by older versions load as host-only.
- `go test ./...` no longer overwrites the developer's clipboard. `paste` and `codegen --clipboard` write through one clipboard function that tests replace with a fake; the tests now check the copied text (including masking) and never run `pbcopy`, `xclip` or `wl-copy`.

## [v0.7.1] - 2026-10-21

### Fixed

- `cookies list` masks cookie values as `*****`. `--reveal` shows them (refused in agent mode), and the new `--json` follows the same rules.
- `show --format curl` (and `paste`) print each header as one shell argument, `-H 'Key: Value'`, instead of quoting key and value separately.
- `echo 'curl ...' | gurl save <name>` reads the curl command from stdin and saves it under that name, as the README documents, instead of failing with "name and URL arguments are required".
- `run --json` and agent mode no longer print the `note: ... not saved; add --persist` hint on stderr; the JSON object already lists the extracted values.
- `collection run --reporter-output <dir>` creates the directory, including missing parents, instead of failing to write the report.

## [v0.7.0] - 2026-10-20

### Added

- `gurl docs`: one compact reference of every command, subcommand, argument and flag (type, default, aliases), generated from the command tree at runtime, plus short sections on placeholders, scope precedence, extract rules, `--persist`, agent mode, the `run --json` shape, exit codes, `exec` and `diag`. `gurl docs <command>` narrows it to one command; `--json` returns `{commands, sections}`.
- Agent mode: `--agent` (any position), `GURL_AGENT=1`, or running the binary as `agentgurl` (e.g. a symlink). It turns on `--json` wherever supported and `--no-input`, refuses `--reveal`, `paste` and `codegen --clipboard`, and also masks secrets in response bodies, response headers and errors (`run`, `diag`, `diff`). Every error is printed on stdout as `{"ok":false,"error":"..."}`, usage errors included, and help text is not printed on a usage error.
- `run --json`: one JSON object per execution on stdout and nothing else (NDJSON for `--chain` steps and `--data` rows). It has the id, ok, method, URL, status, duration, size, response headers, body (parsed when valid JSON), error, failure phase, structured resolution problems, assertions, extracted values and the persisted variable names. Masking matches execution records.
- `run --dry-run --json`: the planned request with `"dry_run": true`, masked headers and body, planned extracts and structured problems.
- `--json` on `history`, `timeline`, `diff` (structured RFC 6902 changes, or a text diff), `collection list` and `collection show` (secret and credential-looking values masked).
- `--no-input` and `GURL_NO_INPUT=1` (implied by `--json` and `--agent`): commands never prompt. They fail and name the flag or argument to pass instead: run without a name, save into a missing collection, collection delete without `--force`, passphrases, `env set KEY=-` on a terminal. `gurl shell` refuses to start.
- With `--json`, errors before any execution (unknown request or environment, conflicting flags) print `{"ok":false,"error":"..."}` on stdout as well as the message on stderr.

### Changed

- `run --json` prints no failure notice, persist summary or assertion summary on stderr; the JSON object carries them.
- `diag --json` no longer escapes `<`, `>` and `&` as `\u003c`-style sequences, and neither do the new JSON outputs. The output is still valid JSON.

### Fixed

- In agent mode, `exec` masks injected secrets in the child's output, `run --output` is refused, and `diag`/`diff` mask with the secrets of both compared runs.
- Releases publish a multi-arch container image to `ghcr.io/bsreeram08/gurl` (version tag and `latest`).
- The Hound review workflow runs on pull requests again.

## [v0.6.0] - 2026-10-20

### Added

- `gurl diag <id>` (or `--id`) inspects one execution: the request as sent, variables with their origins, response, assertions, and what changed since the last successful run of the same request. `--json` and `--full` are supported.
- Every execution of `run` (single, `--chain` steps, `--data` rows), `collection run` and shell `send` is recorded, including failures before a response: resolution problems, connection errors and timeouts, script errors, assertion failures and non-2xx responses. Dry runs are not recorded.
- A failed `run` prints `request failed: <reason> (id: …) — inspect with: gurl diag …` to stderr; `collection run` prints the id next to each failed request on stderr.
- `gurl history` shows each record's short id, and the error for attempts without a response.

### Changed

- Execution records store the method, URL, headers, body, variables, response headers, error, failure phase and assertion results. Secrets are masked before saving; response bodies are stored as before. Older records still load.
- The masking rules used by `show`, `list --json`, `codegen`, `paste` and `run --dry-run` now live in one package (`internal/redact`), shared with execution records.
- Request resolution is one module (`internal/resolve`) used by `run`, `collection run`, the shell and the TUI. Errors list every problem at once, e.g. `missing required variables: a, b; body: …`.
- The shell and TUI resolve `{{$uuid}}`-style dynamic functions, as do auth params.
- `run --dry-run` shows the request after pre-request scripts run and never applies auth (which could contact a token endpoint).
- `--persist` returns an error for a locked collection instead of overwriting it.
- Collections and environments each sit behind one storage interface.

### Fixed

- Two runs of a request in the same second no longer overwrite each other's history.
- `history`, `diff` and `timeline` showed the oldest entries when a request had more than `--limit` entries; they now show the newest.
- Errors returned by `run` no longer print secrets (e.g. a transport error showing `?api_key=…`).
- Masking also catches URL- and JSON-escaped copies of secrets, and secrets overridden by a higher scope but reached through an alias in dry runs.
- Shell and TUI path parameters are filled from any scope; `{{baseUrl}}/users/:id` no longer fails.

## [v0.5.0] - 2026-10-19

### Added

- `gurl exec --env NAME -- <cmd>` runs a command with the environment's variables injected, without printing them.
- `gurl extract` tests `VAR=METHOD:EXPR` rules against a sample response from stdin or `--file`.
- `--json` on `env list`, `env show` and `show`; `--reveal` on `env show`, `show`, `list`, `codegen` and `paste`.
- `env set`/`env create` read a value from stdin with `KEY=-` (no-echo prompt on a terminal).
- Typed placeholders `{{name:num}}`, `{{name:bool}}`, `{{name:raw}}`; the quoted form `"{{amount:num}}"` keeps stored JSON bodies valid.
- Environment aliases: a value like `{{SA_KEY}}` resolves against the same environment.
- `run --fail` exits non-zero on non-2xx responses.
- `list --wide`, and full names whenever stdout is not a terminal.
- JSONPath extraction supports array indexes (`$.items[0].id`).
- `run --dry-run` for a single request: prints the resolved request with secrets masked and fails on unresolved variables.
- `list --pattern` also matches header values, so requests can be found by merchant ID or similar.

### Changed

- `show`, `list --json`, `codegen` and `paste` mask literal credential headers and auth params by default.
- `run` prints persist summaries and "Response saved" to stderr, and notes extracted variables dropped without `--persist`.
- A variable whose value still contains a `{{placeholder}}` now fails the request instead of sending it literally.
- `run --env` with an unknown environment now errors instead of running without variables.
- The ambiguous `d` alias is removed from `delete`, `diff` and `detect`.
- `env set <env> KEY -` is rejected in favour of `KEY=-`, because flags after a lone `-` are silently dropped by the parser.

### Fixed

- JSONPath extraction keeps large numbers exact (`1000000` instead of `1e+06`).
- Dynamic functions such as `{{$uuid}}` are resolved when sending, instead of failing as missing variables.
- `codegen -l curl` quotes each header as one argument (`-H 'Content-Type: application/json'`).
- Typed-placeholder errors no longer echo the offending value.

## [v0.4.0] - 2026-05-24

### Added

- First-class collections with scoped variables and encrypted collection secrets.
- Collection variable precedence: CLI variables override collection variables, which override environment variables.
- `gurl collection create`, `set-var`, `unset-var`, `show`, `delete`, `migrate`, `export`, `import`, and `unlock` workflows.
- Git-friendly project storage under `.gurl/collections/` and `.gurl/environments/`, with project discovery via parent-directory walk-up, `GURL_PROJECT_DIR`, or `--project-dir`.
- File-backed collections as one `collection.json` plus one JSON file per request for reviewable diffs.
- File-backed environment storage with encrypted secrets.
- Per-collection encryption keys for DB-backed and file-backed collections.
- Passphrase-protected collection export/import and passphrase-protected project migration.
- OS keychain caching for passphrase-protected file-backed collections, with local-key fallback when keychain storage is unavailable.
- Collection directory import and native top-level collection export/import.
- `.env` import into collection variables with `gurl collection import <name> --file <path>`.
- File watching for long-running file-backed collection runs and shell sessions.
- GitHub Container Registry packaging via `ghcr.io/bsreeram08/gurl`.
- README guidance for AI agents using gurl safely without exposing credentials.

### Fixed

- `gurl save --collection` now guards against typo-created collections and preserves real storage lookup failures.
- `--persist` routes dirty variables back to their origin: environment variables to environments, collection variables to collections, and new variables to the active collection when present.
- Cross-collection chains refresh collection variable context on each request step.
- File-backed deletion removes migrated DB shadow records instead of allowing deleted requests to reappear.
- Locked collection handling now fails with actionable errors instead of silently consuming ciphertext.
- Encrypted-value detection now validates ciphertext payloads before skipping encryption.

## [v0.3.1] - 2026-05-23

### Fixed

- Digest auth handler now rejects unsupported algorithm values instead of silently falling back to MD5.
- OAuth 1.0a handler now propagates URL parse errors instead of producing incorrect signatures silently.
- Auth plugin dispatch now has panic recovery, matching the existing middleware plugin safety pattern.

### Added

- `Description()` method on all auth handlers, enabling `gurl auth list` to show one-line descriptions alongside type names.
- `ApplyAuth` dispatch method on plugin registry with panic recovery for third-party auth plugins.
- Tests for duplicate handler registration, `type=none` no-op, explicit-none inheritance prevention, and plugin panic recovery.

## [v0.3.0] - 2026-05-23

### Added

- `gurl auth list` and `gurl auth info <type>` now help you discover the built-in auth handlers and their parameters without leaving the terminal.
- `gurl save` and `gurl edit` can persist auth settings with `--auth` and repeated `--auth-param key=value` flags, so saved requests can run later without resupplying credentials.
- Built-in auth handlers now cover Basic, Bearer, API key, OAuth 1, OAuth 2 client credentials, AWS SigV4, Digest, and NTLM request signing flows.

### Changed

- Saved auth parameters are template-aware. Values like `{{token}}`, `{{AWS_SECRET_ACCESS_KEY}}`, or `{{client_secret}}` are substituted at execution time before auth is applied.
- The plugin system now has an `AuthPlugin` interface and auth registry support for handlers that apply credentials to outgoing requests.

## [v0.2.2] - 2026-05-22

### Fixed

- `gurl update` now falls back to GitHub's public latest-release redirect when release metadata is temporarily unavailable, so current installs can report `Already up to date!` instead of a transient HTTP error.

## [v0.2.1] - 2026-05-22

### Fixed

- `gurl update` now validates the latest release metadata before it downloads anything, so malformed release tags fail safely instead of producing broken asset URLs.
- The latest release includes the full macOS and Linux asset set for amd64 and arm64, with raw binaries, tarballs, and `SHA256SUMS`.

## [v0.2.0] - 2026-05-22

### Added

- **Request chaining and flow control**
  - `gurl run <name> --chain` now follows post-response `gurl.setNextRequest(...)` decisions through the same lifecycle used by collection runs.
  - Saved requests can use `run-if` expressions to skip work when a variable does not match the current flow state.
  - Extracted variables and script-set variables flow into later requests in the same chain or collection run.
- **Saved extraction and scripts**
  - `gurl save` and `gurl edit` can persist `--extract`, `--pre-script`, and `--post-script` metadata on a request.
  - `gurl edit` can add `--run-if` conditions and remove extraction rules.
- **Flow variable persistence**
  - `gurl run --persist` and `gurl collection run --persist` can write extracted and script-set variables back to the selected environment.
  - Input variables from CLI flags, data rows, and environments are not persisted unless extraction or a script changes them.
- **Collection dry runs**
  - `gurl collection run --dry-run` previews request order, variable sources, planned extractions, and unresolved placeholders without sending requests.
- **Assertion bail mode**
  - `gurl collection run --assert-bail` stops only on assertion failures, while normal `--bail` still stops on any request failure.

### Fixed

- Chained runs now execute pre-scripts, extraction, post-scripts, assertions, history writes, and persistence in the same order as collection runs.
- Chained `setNextRequest` routing is honored before assertion bail handling, so intentional cleanup or follow-up requests can still run.
- Dirty variables are preserved across terminal errors where persistence still needs to happen.

## [v0.1.23] - 2026-05-21

### Added
- **P0: Response Variable Extraction** (`--extract`)
  - New `Extract` type and `SavedRequest.Extracts` field
  - `internal/extract` package with support for `jsonpath:`, `header:`, `regex:`, and `jq:`
- **P2: Assertions on Extracted Values**
  - New `extract:varName` syntax in `--assert` (e.g. `--assert "extract:orderId != ''"`)
  - Works with all existing operators
- **Collection environment/secret foundation**
  - Extended `types.Collection` with `Variables` + `SecretKeys`

### Changed
- `assertions.Evaluator.Evaluate()` now accepts `extractedVars` map

### Docs
- Updated README.md and AGENT.md

Refs: API flow testing PRD

## [v0.1.22] - 2026-04-18

### Bug Fixes

- **storage schema version** (`internal/storage/db.go`) — Schema version now initialized on fresh DB; iterator in ListRequests no longer skips the first key
- **SSE stream body close race** (`internal/protocols/sse/sse.go`) — Removed `defer resp.Body.Close()` that killed the goroutine's body read; moved close into goroutine. Removed over-aggressive event ID deduplication. Fixed event dispatch for type-only events (SSE spec compliance)
- **SSE test channel races** (`internal/protocols/sse/sse_test.go`) — Fixed 3 tests with broken select patterns across events/errors channels
- **gRPC error messages** (`internal/protocols/grpc/grpc.go`) — Error messages now contain "descriptor source" substring expected by tests
- **gRPC test expectations** (`internal/protocols/grpc/grpc_test.go`) — Dead connection tests now correctly expect errors
- **Path validation on macOS** (`internal/cli/commands/pathutil.go`) — Resolves symlinks on both path and allowed directory before comparing (fixes /var → /private/var)
- **Importers auth encoding** (`internal/importers/bruno.go`, `postman.go`) — basicAuth returns plaintext per test contract instead of base64
- **Postman URL building** (`internal/importers/postman.go`) — Fixed extra space in urlToString path construction; fixed basic auth to use plaintext
- **OpenAPI body/schema extraction** (`internal/importers/openapi.go`) — extractBody now falls back to text/plain content types. schemaToExample uses raw values for string examples. Path parameters preserved as templates instead of substituted
- **Cookie jar init order** (`internal/cookies/jar.go`) — loadFromDB runs before cleanExpired so correct error message is returned
- **Cookie DeleteCookie iterator** (`internal/cookies/jar.go`) — Same Seek+Next iterator bug as storage — first cookie was skipped
- **GraphQL error handling** (`internal/protocols/graphql/graphql.go`) — Errors returned in response struct, not as Go error return
- **TLS insecure flag** (`internal/client/client.go`) — Removed GURL_TLS_INSECURE_OK env var gate that blocked legitimate Insecure: true config
- **Scripting sandbox** (`internal/scripting/sandbox.go`) — eval blocked via vm.Set() with Go panic; Function blocked via JS-level override for goja constructor compatibility

### Test Suite

- **1339/1339 tests passing** across 25 packages (was 1320 passed, 27 failed before this release)

## [v0.1.19] - 2026-04-11

### TUI Upgrade

- **Bubbletea v2** (`internal/tui/`) — Upgraded from Bubbletea v1 to v2 (charm.land/bubbletea/v2). The TUI now uses the Cursed Renderer for better performance and stability
- **Viewport API fix** — `viewport.New()` now uses functional options (`WithWidth`/`WithHeight`) per Bubbletea v2 API
- **Key handling fix** — `tea.KeyRunes` replaced with `msg.Text != ""` for printable character detection; `tea.KeyCtrlJ` replaced with string matching (`keyStr == "ctrl+j"`)
- **View model change** — All `View()` methods now return `tea.View` (struct) instead of `string`
- **Alt screen/mouse API** — `tea.WithAltScreen()` option removed; set `v.AltScreen = true` and `v.MouseMode` directly on the `tea.View` struct
- **SearchModal mutation bug** — Fixed `View()` method mutating live state (`sm.results` truncation moved to local `displayResults` variable)
- **Test updates** — All tests updated for Bubbletea v2 API (`KeyMsg` → `KeyPressMsg`, view content accessed via `.Content` field)

## Security hardening (released in v0.1.19, 2026-04-11)

Full codebase audit fixing 21 critical issues and 30+ robustness improvements across 35 files.

### Security Fixes

- **Shell injection in code generation** (`internal/codegen/`) — All string values are now properly escaped for their target language (POSIX shell, Python, JavaScript, Go) before being interpolated into generated code
- **Shell injection in `show` command** (`internal/cli/commands/show.go`) — Curl format output now escapes header values and body
- **Path traversal in `export`** (`internal/cli/commands/export.go`) — Output paths are validated to reject `..` sequences and prevent writing outside intended directories
- **Path traversal in `import`** (`internal/cli/commands/import.go`) — Import paths are sanitized before reading
- **Predictable temp file in `update`** (`internal/cli/commands/update.go`) — Replaced `os.Create` with `os.CreateTemp` for unique temp files
- **Secret access in scripting** (`internal/scripting/globals.go`) — `jsGetVar` now denies access to secret variables by default; `AllowSecretAccess` flag controls access

### Concurrency Fixes

- **WebSocket I/O race** (`internal/protocols/websocket/ws.go`) — Added `ioMu sync.Mutex` wrapping all conn I/O operations (Send, Receive, Close) to prevent concurrent write panics
- **TUI data races** (`internal/tui/app.go`, `internal/tui/responseviewer.go`) — Added `sync.Mutex` to RunnerModal and StreamingViewer for concurrent result/message appends
- **Cookie jar concurrent modification** (`internal/cookies/jar.go`) — Changed from modify-during-iterate to collect-then-delete pattern

### Resource Leak Fixes

- **WebSocket timer leak** (`internal/protocols/websocket/ws.go`) — Replaced `time.After(backoff)` with `time.NewTimer` + proper `Stop()` cleanup on context cancellation
- **Scripting engine deadlock** (`internal/scripting/engine.go`) — Added secondary 5s timeout after `vm.Interrupt()` to prevent indefinite hangs on timeout

### Error Handling Fixes

- **Regex argument swap** (`internal/assertions/engine.go`) — Fixed reversed arguments in `regexp.MatchString` calls
- **URL parse error** (`internal/auth/awsv4.go`) — Early return on `url.Parse` failure instead of nil dereference
- **Template substitution error** (`internal/runner/runner.go`) — Error from `template.Substitute` on body now propagated instead of discarded
- **Duration parse error** (`internal/runner/runner.go`) — `time.ParseDuration` error now checked before using the result
- **Context propagation** (`internal/runner/runner.go`) — `client.Execute` replaced with `ExecuteWithContext(ctx, ...)` so cancellations reach the HTTP layer
- **SSE blocking send** (`internal/protocols/sse/sse.go`) — Error channel send now uses non-blocking select/default pattern

### Correctness Fixes

- **SOCKS5 proxy auth** (`internal/client/proxy.go`) — Proxy URL credentials now extracted and passed to SOCKS5 dialer (previously always `nil`)
- **WebSocket stale connection** (`internal/protocols/websocket/ws.go`) — Local `conn` variable updated after reconnect in `ReceiveMultiple`
- **OAuth2 HTTP client** (`internal/auth/oauth2.go`) — Replaced bare `http.Post` with `&http.Client{Timeout: 30s}`
- **Formatter backslash counting** (`internal/formatter/formatter.go`) — Fixed off-by-one in escaped quote detection during JSON colorization
- **API key unknown `in` value** (`internal/auth/apikey.go`) — Added default case for unknown credential locations
- **Mock crypto** (`internal/scripting/sandbox.go`) — `crypto.createHash().digest()` now panics instead of returning fake "mockdigest" value
- **Plugin type validation** (`internal/plugins/loader.go`) — Loaded plugins are validated to implement at least one plugin interface

### Robustness Improvements

- **Package-level regex compilation** (`internal/auth/digest.go`, `internal/core/curl/detector.go`) — `regexp.MustCompile` calls moved to package-level vars to avoid recompilation on every call
- **Deterministic template substitution** (`internal/runner/datadriven.go`) — Map iteration in `substituteTemplate` now sorted by key for consistent output
- **Environment lookup warning** (`internal/runner/runner.go`) — Logs warning when referenced environment variable is not found
- **String escaping in all generators** (`internal/codegen/*.go`) — Python, JavaScript, and Go generators now escape special characters in interpolated values
- **URL validation in scripting** (`internal/scripting/globals.go`) — `jsSetRequestURL` validates URL scheme is http/https
- **Variables() returns copy** (`internal/scripting/chaining.go`) — Prevents external mutation of internal state
- **Stack traces in plugin recovery** (`internal/plugins/registry.go`) — Panic recovery now includes `debug.Stack()` for debugging
- **WebSocket signal buffer** (`internal/protocols/websocket/interactive.go`) — Signal channel buffer increased from 1 to 2
- **TLS cert error propagation** (`internal/protocols/websocket/cli.go`) — `NewDialerWithTLS` now returns TLS errors instead of silently failing
- **Blocked array JSON encoding** (`internal/scripting/sandbox.go`) — Replaced manual string concatenation with `json.Marshal`
- **Dead code removal** (`internal/cli/commands/env.go`) — Removed unused `isSecretVariable` function
- **Custom contains replaced** (`internal/cli/commands/timeline.go`) — Replaced hand-rolled `contains()` with `strings.Contains`
