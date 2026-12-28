---
title: "apigent run"
description: "Execute a saved request"
---


Execute a previously saved request by name.

## Synopsis

```bash
apigent run <name> [flags]
```

The `run` command executes a request that was previously saved with `apigent save`. You can pick an environment, override variables, set timeouts, validate responses with assertions, iterate over a data file, and follow request chains.

Before anything is sent, apigent performs **request resolution**: every `{{placeholder}}` in the URL, headers, body and auth params is filled from the scopes (environment < collection < data row < CLI `--var` < runtime). If any placeholder cannot be filled, the request is not sent and every **resolution problem** is reported at once, for example `missing required variables: BASE, API_KEY`. See [Environments and variables]({{< relref "/guides/environments" >}}) for the placeholder rules.

If the saved request has auth settings, `apigent run` applies them after the placeholders are filled.

### Output streams

- The response body goes to stdout.
- Status lines, notes (for example `note: uid not saved; add --persist to use them in later runs`), persist summaries, assertion summaries and `Response saved` go to stderr, so `apigent run ... | jq .` sees only the body.
- With `--json`, stdout carries only JSON (see below).

### Execution records and the failure notice

Every execution is recorded, including attempts that never got a response (resolution problems, connection errors, timeouts, script errors), assertion failures and non-2xx responses. Dry runs are not recorded. When a run fails, apigent names the record on stderr:

```text
request failed: HTTP 500 (id: bbd47546) — inspect with: apigent diag bbd47546
```

Pass that id to [`apigent diag`]({{< relref "/cli/diag" >}}). Execution records never contain secrets; see [Header Redaction]({{< relref "/security/header-redaction" >}}).

### Timeouts

A request stops after the first of these that is set: `--timeout`, the timeout saved with the request, `timeout` under `[general]` in the [config file]({{< relref "/docs/installation" >}}), or 30 seconds. The limit covers the whole exchange, from connecting to reading the body. For an endpoint that takes longer, raise it, for example `--timeout 2m`.

## Flags

| Flag | Short | Default | Description |
|------|-------|---------|-------------|
| `--env` | `-e` | none | Environment to use for variable substitution. An unknown environment is an error. |
| `--var` | `-v` | none | Variable as `key=value` (repeatable). Highest scope except runtime values. |
| `--format` | `-f` | `auto` | Output format: `auto`, `json`, or `table` |
| `--output` | `-o` | none | Write the response to a file (`-` for stdout). Refused in agent mode. |
| `--force` | | `false` | Overwrite the output file if it exists |
| `--timeout` | | see [Timeouts](#timeouts) | Request timeout (e.g., `5s`, `1m`). Must be positive. |
| `--chain` | `--ch` | `false` | Enable request chaining via `setNextRequest` |
| `--persist` | | `false` | Write extracted and script-set variables back to their variable origin |
| `--dry-run` | | `false` | Resolve the request and print it without sending it |
| `--assert` | `-a` | none | Assertion to evaluate (repeatable), e.g. `status=200` |
| `--fail` | | `false` | Exit non-zero when the response status is not 2xx (the body is still printed) |
| `--data` | `-d` | none | CSV or JSON data file for data-driven iteration |
| `--json` | `-j` | `false` | One JSON object per execution (NDJSON for `--chain`/`--data`), nothing else on stdout |
| `--pick` | | none | Print only this part of the response: `$.json.path` or `header:NAME` (repeatable). With `--json`, the object has `picked` instead of `body`. |
| `--repeat` | | none | Send the request this many times (at most 10000) and print one summary |
| `--concurrency` | | `1` | Requests in flight with `--repeat` (at most 50) |
| `--seal` | | none | On a 2xx response, write the extracted variables to this new AES-256 zip instead of showing them. See [Seal credentials](#seal-credentials-in-an-encrypted-zip). Refused in agent mode. |
| `--seal-var` | | none | Also seal this `KEY=VALUE` (repeatable). Needs `--seal`. |
| `--confirm-env` | | none | Name of the [protected environment]({{< relref "/cli/env#protect" >}}), to send writes without being asked |

`--persist` and `--dry-run` cannot be used together (exit code 2).

## Aliases

- `r`
- `execute`

## Examples

### Basic run

```bash
apigent run "users"
```

### Run with an environment and variables

```bash
apigent run "users" --env production
apigent run "users" --var "page=2" --var "limit=50"
```

### Run a request with saved auth

```bash
apigent save "profile" https://api.example.com/me \
  --auth bearer \
  --auth-param token='{{token}}'

apigent run "profile" --var token=abc123
```

The saved `bearer` auth handler adds the `Authorization: Bearer abc123` header during execution. You don't need to resupply `--auth` when running the request.

### Fail on non-2xx responses

```bash
apigent run "create-order" --env prod --fail | jq .
```

By default a non-2xx response still exits 0. With `--fail` it exits 1; the body is still printed to stdout.

### Preview without sending (dry run)

```bash
apigent run "get-user" --env dev --dry-run
```

```text
GET http://127.0.0.1:18731/users?api_key=*****
Authorization: *****
X-Merchant: M-4242
extract: uid <- jsonpath:$.id
```

The dry run shows the request after pre-request scripts run, with secrets masked. It never applies auth (applying auth could contact a token endpoint), leaves `{{$uuid}}`-style dynamic functions in place, sends nothing, records nothing, and exits 1 when the request has resolution problems.

### Machine-readable output

```bash
apigent run "get-user" --env dev --json
```

stdout gets one JSON object per execution (one line). Empty fields are omitted:

```json
{"id":"50488e65-9cb3-4cbe-a5b2-769258964b6e","short_id":"50488e65","request":"get-user","environment":"dev",
 "ok":true,"method":"GET","url":"http://127.0.0.1:18731/users?api_key=*****","status":200,"status_text":"OK",
 "duration_ms":4,"size_bytes":89,"response_headers":{"Content-Type":"application/json","Set-Cookie":"*****"},
 "body":{"id":"u-123"},"extracted":{"uid":"u-123"}}
```

(Wrapped here for reading; the real output is one line.)

The full set of fields is:

```text
id short_id request collection environment row ok skipped skip_reason method url
status status_text duration_ms size_bytes response_headers body error failure_phase
problems[{kind,variable,location,message}] assertions[{name,passed,message}]
extracted persisted{environment,variables,collections[{name,variables}]}
sealed{file,variables,password,error,values}
```

- `ok` is true when there was no error, no failed assertion and the status was 2xx.
- `body` is the parsed JSON value when the body is valid JSON, otherwise a string.
- A failed attempt has `error` and `failure_phase`: `request_build`, `http`, `extraction`, `assertion`, `status`, `pre_request_script`, `post_response_script`, `run_if` or `next_request`.
- Requests that cannot be resolved list structured `problems`. Problem kinds are `missing`, `leftover_placeholder`, `bad_type`, `unknown_dynamic` and `auth`:

```json
{"ok":false,"failure_phase":"request_build","error":"variable substitution failed: missing required variables: BASE, API_KEY",
 "problems":[{"kind":"missing","variable":"BASE","location":"url","message":"missing required variable \"BASE\""}, ...]}
```

- `--chain` steps and `--data` rows each print one line (NDJSON). With `--persist`, `persisted` is on the last line.
- Masking matches execution records: secret values are masked in the URL, request data, response headers and errors. The body is shown as received, except in [agent mode]({{< relref "/ai/agent-mode" >}}), where secrets are masked in the body too.
- The failure notice is not printed with `--json`; the record id is in the object (`id`, `short_id`).
- With `--json`, errors before any execution (unknown request or environment, conflicting flags) print `{"ok":false,"error":"..."}` on stdout, as well as the message on stderr.

`--dry-run --json` prints the planned request instead:

```json
{"dry_run":true,"request":"get-user","environment":"dev","ok":true,"method":"GET",
 "url":"http://127.0.0.1:18731/users?api_key=*****",
 "headers":[{"key":"Authorization","value":"*****"},{"key":"X-Merchant","value":"M-4242"}],
 "extracts":[{"name":"uid","source":"jsonpath:$.id"}]}
```

### Run with timeout and assertion

```bash
apigent run "create-user" --timeout 10s --assert "status=201"
```

### Send a request many times

```bash
apigent run "get-user" --env staging --repeat 200 --concurrency 10 --json
```

```json
{"request":"get-user","ok":true,"repeat":200,"concurrency":10,"succeeded":200,"failed":0,"statuses":{"200":200},
 "duration_ms":{"min":12,"avg":31,"p50":28,"p95":64,"max":120},...}
```

It exits 1 when any run failed. `--assert` applies to each run, so `--assert status=429` checks that a rate limit works.

### Run a chained request

```bash
apigent run "login" --chain --env staging
```

Enables request chaining for saved post-response scripts that call `apigent.setNextRequest(...)`. Extracted variables and variables set by scripts become available to later requests in the chain.

### Persist flow variables

```bash
apigent run "login" --chain --persist --env staging
```

Without `--persist`, extracted and script-set variables are dropped at the end of the run and `run` prints a note naming them. With `--persist`, each one is written back to its variable origin: values that came from the environment go to the environment (`--env` or the active one), others to the request's collection, otherwise to the environment. CLI variables and data-row values are not written back unless extraction or a script changes them.

`--persist` refuses to write a value that contains `{{` (for example `refusing to persist "tpl": value contains "{{"`), and returns an error for a locked collection instead of overwriting it.

### Seal credentials in an encrypted zip

For a request that returns credentials you have to hand to someone, `--seal` puts them in an encrypted file without showing them:

```bash
apigent save "create service account" -X POST '{{BASE_URL}}/service-accounts' \
  --extract user=jsonpath:$.data.user --extract password=jsonpath:$.data.password

apigent run "create service account" --env staging --seal sa-1.zip --seal-var ENV=staging
```

```text
Sealed ENV, password, user in sa-1.zip
Zip password (shown once): <generated password>
```

The zip holds one file, `credentials.json`, with the variables the request [extracts]({{< relref "/cli/extract" >}}) and the `--seal-var` values. It is encrypted with AES-256 and has mode 0600. The plaintext is never written to disk.

- The password is generated, printed once and stored nowhere. It goes to stderr, or into the `sealed` object with `--json`. Send it separately from the file.
- The sealed values are masked in the output and in history. A value shorter than 4 characters is masked where it was extracted, but not where the response repeats it. `--seal-var` refuses a value that short.
- Before anything is sent, `run` checks that the file does not exist, that it can be created, and that there is something to seal.
- If the response is not 2xx, or a script skips the request, nothing is sealed and the exit code is 1.
- If sealing fails after a 2xx response, for example because an extracted value is missing, no file is written, the values are shown once so they aren't lost, and the exit code is 1. When a value is missing, the response body is not recorded either.
- A failed assertion on a 2xx response still seals the values, then exits 1.
- `--seal` can't be combined with `--output`, `--persist`, `--chain`, `--data`, `--repeat` or `--dry-run`.

`--seal-var` values are visible in your shell history and process list, like those of `--var`.

To open the file, use a tool that supports AES zips, such as 7-Zip or `bsdtar`. The classic `unzip` does not. The file name and size are visible without the password.

```bash
7zz x sa-1.zip    # asks for the password
```

## Exit codes

| Code | Meaning |
|------|---------|
| 0 | Success. A non-2xx response is still 0 unless `--fail` is passed. |
| 1 | Request or environment not found, resolution problems, transport error, script or extraction error, failed assertion, non-2xx with `--fail`, dry run with problems, nothing sealed with `--seal` |
| 2 | Usage: missing request name with `--no-input`, conflicting flags (`--persist --dry-run`), `--reveal`, `--output` or `--seal` in agent mode |

## Related commands

- [`apigent diag`]({{< relref "/cli/diag" >}}) - Inspect a recorded execution
- [`apigent save`]({{< relref "/cli/save" >}}) - Save a new request
- [`apigent extract`]({{< relref "/cli/extract" >}}) - Test extraction rules offline
- [`apigent history`]({{< relref "/cli/history" >}}) - View execution history
- [`apigent env`]({{< relref "/cli/env" >}}) - Manage environments
- [Agent mode]({{< relref "/ai/agent-mode" >}}) - JSON output and strict masking for AI agents
