# AGENTS.md

This guide is for AI coding agents working **on** the apigent repository (formerly gurl). To **use** apigent, run `apigent docs`.

Read [CONTEXT.md](CONTEXT.md) first. It defines the terms used everywhere: saved request, placeholder, scope, variable origin, request resolution, resolution problem, alias, dry run, persist. Use those words, not "template" or "substitution".

## Commands

```bash
go test -race ./internal/<pkg>/...      # on every package you touched
APIGENT_DB_PATH=/tmp/v.db APIGENT_COOKIE_DB_PATH=/tmp/vc.db ./apigent ...   # manual runs without touching real data
```

Don't edit the Hugo site in `docs/` as a side effect of code changes unless asked.

## Invariants

1. **Secrets are never logged, printed, stored in plain text or exported.** Mask through `internal/redact`. Execution records are masked before saving. Only `--reveal` shows secrets, and agent mode refuses it.
2. **One resolution module.** All placeholder filling, scope merging and problem detection go through `internal/resolve`. Don't add string replacement of `{{...}}` anywhere else. Fill in a single pass; a leftover placeholder is a resolution problem.
3. **Storage through interfaces.** Commands receive `storage.DB` and `env.Store` and never open the database themselves. Tests use `memstore.New()` and `env.NewMemoryStore()`.
4. **Agent mode holds for every output path.** Use `jsonOutput(c)`, `canPrompt(c, ...)` / `noInput(c)` and `rejectReveal(c)` from `agent.go`. In JSON mode stdout carries only JSON, and errors are `{"ok":false,"error":"..."}`.
5. **Exit codes:** 0 success, 1 error, 2 usage (`cli.Exit(msg, 2)`, as in `agent.go`). `collection run` maps results through `runner.DetermineExitCode` (3 means an empty collection). Changing a code breaks scripts, so treat it as a breaking change.
6. **Names go through `internal/brand`.** Don't hard-code `apigent`, `gurl`, `APIGENT_`/`GURL_` or data paths; use `brand.Getenv`, `brand.DataDir` and friends so legacy installs keep working. These identifiers are frozen and must not change: `gurlenc:v1:` (secret prefix), `gurl-share` (bundle kind and SSH signature namespace), the `gurl` keychain service, and the `.gurl` export format.
7. **MCP tools can't override defined values.** A tool call may only set fillable placeholders; it runs through `run --agent` in a child process. Keep it that way.
8. **No real secrets in fixtures.** Use fakes like `sk-test-123` and assert that they don't appear in output.

## Adding a command

1. If it prints data, add `--json` (`-j`) and honor `jsonOutput(c)`. If it can prompt, gate the prompt with `canPrompt`. If it can show secrets, call `rejectReveal`. Give every flag a clear `Usage`.
2. `apigent docs` is generated from the command tree. Only add to `docs_sections.go` for a concept the flags can't describe, and keep it short.
3. Keep `apigent docs --json` under the **32KB budget**. `TestDocsJSONListsEveryCommandCompactly` in `cmd/apigent/agent_test.go` enforces it and checks that every visible command is listed. Hidden commands (`Hidden: true`) are left out.
4. Add tests, an entry under `## [Unreleased]` in `CHANGELOG.md`, and README updates if users will notice the change.

## Commits

Conventional prefixes (`feat(scope):`, `fix:`, `docs:`, `test:`, `refactor:`, `ci:`, `chore:`). **No `Co-Authored-By` trailers.** See [CONTRIBUTING.md](CONTRIBUTING.md) for the PR checklist and release process.

## Agent skills

- Issues: GitHub Issues for bsreeram08/apigent via `gh`. See `docs/agents/issue-tracker.md`.
- Triage labels: needs-triage, needs-info, ready-for-agent, ready-for-human, wontfix. See `docs/agents/triage-labels.md`.
- Domain docs: single-context, `CONTEXT.md` and `docs/adr/` at the repo root. See `docs/agents/domain.md`.
