---
title: "apigent flow"
description: "Run saved requests in order, passing values between them"
---


A flow is a YAML file that runs saved requests in order and passes values from one response to the next request. Keep it in your repo and run it locally or in CI.

## Synopsis

```bash
apigent flow run <file> [flags]
```

## The file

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

| Step field | Description |
|------------|-------------|
| `id` | Name that later steps use to refer to this step |
| `request` | Name of the saved request to run |
| `vars` | Variables for this step, over `--var` values |
| `assert` | Assertions, as in [`run --assert`]({{< relref "/cli/run" >}}) |

`vars` can use environment and collection variables, and these values from earlier steps:

| Placeholder | Value |
|-------------|-------|
| `{{STEP.status}}` | Status code |
| `{{STEP.header.NAME}}` | Response header |
| `{{STEP.body}}` | Whole response body |
| `{{STEP.body.PATH}}` | Field of a JSON body, such as `{{order.body.items[0].id}}` |

- The flow stops at the first failed step.
- A reference to a later or unknown step is an error before anything is sent. A missing value fails the step and names it.
- Values that a request's own `--extract` rules produce are available to the steps after it.
- A value from a masked field (a `--redact` rule, a secret, a header such as `Set-Cookie`) stays masked in later steps' records.
- A [protected environment]({{< relref "/cli/env#protect" >}}) is checked for every step before the first is sent.

## Flags

| Flag | Short | Default | Description |
|------|-------|---------|-------------|
| `--env` | `-e` | the active one | Environment to use |
| `--var` | `-v` | none | Variable as `key=value` (repeatable) |
| `--until` | | none | Stop after this step |
| `--dry-run` | | `false` | Check the file and its requests; send nothing |
| `--timeout` | | none | Request timeout, such as `5s` |
| `--confirm-env` | | none | Name of the protected environment, to send writes without being asked |
| `--json` | `-j` | `false` | One JSON object: `{"flow","ok","steps":[...],"not_run"}`, each step with the [`run --json`]({{< relref "/ai/json-output" >}}) fields |

## Examples

```bash
apigent flow run checkout.yaml --env staging
apigent flow run checkout.yaml --env staging --until order
apigent flow run checkout.yaml --dry-run
```

## Related commands

- [`apigent run`]({{< relref "/cli/run" >}}) - Run one saved request
- [`apigent collection`]({{< relref "/cli/collection" >}}) - Run every request in a collection
- [Chaining and extraction]({{< relref "/guides/chaining" >}}) - Guide
