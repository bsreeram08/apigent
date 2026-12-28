# apigent

A terminal library of named HTTP requests that are run against environments and collections, with variables filled in at send time. People and AI agents run them by name; agents never see the secrets. Formerly gurl (see `docs/adr/0001-rename-to-apigent.md`).

## Language

### Requests and variables

**Saved request**:
A named, stored HTTP request whose URL, headers, body and auth may contain placeholders.
_Avoid_: request template, entry

**Placeholder**:
A `{{name}}` marker in a saved request, optionally typed (`{{name:num}}`) or dynamic (`{{$uuid}}`), replaced by a value at send time.
_Avoid_: template variable, token

**Scope**:
One source of variable values: environment, collection, data row, or CLI. Scopes override each other in that order, lowest first.
_Avoid_: layer, context

**Variable origin**:
The scope a variable's final value came from; it decides where `--persist` writes the value back.

**Request resolution**:
Turning a saved request plus its scopes into the exact request that will be sent, or into the list of problems that stop it from being sent.
_Avoid_: substitution, templating, rendering

**Resolution problem**:
A reason a saved request cannot be resolved: a missing variable, a leftover placeholder inside a value, a badly typed value, or an unknown dynamic function.

**Ask variable**:
A placeholder whose value is asked from a person on every run (`--ask NAME` or `{{NAME:ask}}`), never taken from or written to an environment or collection, and masked in execution records. An agent cannot set one; through `apigent mcp` the user enters it via URL elicitation.
_Avoid_: prompt variable, one-time secret

**Alias**:
An environment value that refers to another key of the same environment (`API_KEY={{SA_KEY}}`).

### Running

**Dry run**:
Resolving a saved request and showing the result without sending it.

**Persist**:
Writing variables extracted from a response, or set by a script, back to their variable origin.

**Seal**:
Writing a run's extracted variables (and `--seal-var` values) as `credentials.json` into a new AES-256 zip after a 2xx response, instead of printing or storing them. The generated password is shown once.
_Avoid_: export, archive

**Flow**:
A YAML file of ordered steps, each running a saved request by name with its own vars, that can use values from earlier steps' responses. It stops at the first failed step.
_Avoid_: workflow, scenario, pipeline

**Step reference**:
A placeholder in a flow step's vars that names part of an earlier step's response: `{{STEP.status}}`, `{{STEP.header.NAME}}`, `{{STEP.body}}` or `{{STEP.body.PATH}}`. It is filled through request resolution; a value that cannot be found is a resolution problem.

**Execution record**:
What `history`, `diag`, `timeline` and `diff` read: one run of a saved request as sent and received, with secrets, ask variables and the request's redacted response values masked before it is saved.

### Agents

**Agent mode**:
The mode an AI agent runs in: JSON output, no prompts, `--reveal` refused, and secrets masked in response bodies, headers and errors too.

**Tool**:
A saved request served to an MCP client by `apigent mcp`. Its arguments are its fillable placeholders.
_Avoid_: endpoint, action

**Fillable placeholder**:
A placeholder that neither the pinned environment nor the request's collection defines: the only values a tool call may supply.

**Legacy location**:
A pre-rename path or name (`gurl`, `GURL_*`, `~/.local/share/gurl`, `.gurl/`) that is still read when the apigent one is absent. Resolved only in `internal/brand`.
