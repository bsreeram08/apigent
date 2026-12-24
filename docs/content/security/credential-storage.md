---
title: "Credential storage"
description: "How apigent stores and encrypts your API credentials"
weight: 1
---

apigent separates secret storage from general configuration. Secrets are encrypted at rest using AES-256-GCM with a machine-specific key. General settings live in a plain TOML config file with no credentials.

## Environment Secrets (Encrypted)

Environment variables marked `--secret` are encrypted before storage in both the default database and file-backed project environments under `.apigent/environments/`. This applies to API keys, OAuth tokens, passwords, and any other value you want protected.

Enter secrets without putting them on the command line: `KEY=-` reads the value from stdin, with a no-echo prompt on a terminal.

```bash
apigent env set prod API_KEY=- --secret API_KEY
```

**Algorithm**: AES-256-GCM

**Machine key**: 256-bit key generated via `crypto/rand`, stored in the OS keychain or in a local file (see [Where keys are stored](#where-keys-are-stored))

**Nonce**: 12 bytes, randomly generated per encryption operation

> [!IMPORTANT]
> Only values marked secret get encrypted. Regular environment variables are stored as plaintext. `env import --file` and `--persist` mark variables with sensitive names (such as `API_KEY` or `authToken`) as secret for you; with `env create` and `env set`, mark them yourself with `--secret`.

**How it works**:

1. The first time a secret is saved, apigent generates the machine key
2. The value is encrypted with that key and stored in the environment
3. At request execution time, the key is loaded, the value is decrypted, and templates such as `{{API_KEY}}` can be used by request fields or auth parameters
4. The decrypted value lives only in memory during the request

**Machine dependency**: Because the key stays on the machine that created it, encrypted values cannot be decrypted on a different one. If you copy your apigent data to another machine, secrets are unreadable.

## Where Keys Are Stored

Since v0.9.9, new encryption keys go to the OS keychain: Keychain on macOS, the Secret Service on Linux, Credential Manager on Windows. The entries are listed under the service name `gurl`, apigent's former name. If the keychain can't store the key, as on a headless Linux server or in CI, the key is written to a file with permissions 0600 (owner read/write only) instead.

| Key for | Key file |
|---------|----------|
| Environment secrets | `~/.local/share/apigent/.secret-key` |
| Secrets of a database collection | `~/.local/share/apigent/keys/<collection-id>.key` |
| Secrets of a project collection | `.apigent/collections/<collection>/collection.key` |
| Cookies | `.cookie-key`, next to the cookie database |

- **Existing key files stay in use.** Keys created before v0.9.9 are not moved to the keychain.
- **A key in the keychain leaves a `.ref` file** where the key file would be, such as `.secret-key.ref`. It names the keychain entry and is not secret, but don't delete it: without it, apigent can't find the key.
- **An unreadable key is never replaced.** If the keychain is locked or its entry is missing, commands that need the key fail, because a new key could not decrypt your existing secrets. Unlock the keychain and try again.
- **Versions before v0.9.9 can't read secrets** that were saved with a key in the keychain.

## Collection Secrets (Encrypted)

Collection variables marked as secrets are encrypted with a per-collection AES-256-GCM key before they are written.

**Git behavior**: `apigent init` writes `.apigent/.gitignore` so `collection.key` and `collection.key.ref` files stay local. Commit `collection.json` and request files, but do not commit local collection keys.

**Clone/share behavior**:

1. The key is created automatically when a collection secret is first saved, and stored as described in [Where keys are stored](#where-keys-are-stored).
2. A clone without the key can read non-secret collection variables and request files, but encrypted collection secrets remain locked.
3. To share secrets, export the collection with a passphrase: `apigent collection export <name> --passphrase ... --output team.gurl`.
4. To migrate straight into shared project files, use `apigent collection migrate <name> --passphrase ...`. This writes passphrase-protected `collection.json` data and leaves no local key.
5. The receiver imports with the passphrase to re-encrypt secrets with a key of that machine, or unlocks a passphrase-protected file collection to cache the derived key in the OS keychain.

Passphrase exports use PBKDF2-SHA256 with a per-export salt and AES-256-GCM for secret values. `apigent collection unlock` stores the derived key in the OS keychain so later commands can decrypt passphrase-protected collections without prompting again; it fails if the keychain is unavailable. `--passphrase` is available for interactive use, and `APIGENT_IMPORT_PASSPHRASE` can provide the passphrase in CI.

## Cookies (Encrypted)

Since v0.9.9, stored cookies are encrypted with AES-256-GCM too. Cookies saved by earlier versions stay readable. Earlier versions can't use cookies saved by newer ones: run `apigent cookies clear` after a downgrade.

## Auth Credentials in Requests

Saved requests store auth configuration in a goleveldb database at `~/.local/share/apigent/apigent.db`. Save or edit auth with `--auth` and repeated `--auth-param key=value` flags.

**Database**: goleveldb (LevelDB port, memory-mapped, transactional)

**Auth params**: Values are stored as JSON in `SavedRequest.AuthConfig`. If you put a literal password or token in `--auth-param` (or a literal `Authorization` header, or `?api_key=…` in the URL), it is saved in the request database in plaintext. apigent masks such literals in `show`, `list --json`, `codegen`, `paste` and dry runs (see [Secret masking]({{< relref "/security/header-redaction" >}})), but masking is not encryption. Prefer placeholders that point at encrypted secrets, such as `--auth-param token='{{API_TOKEN}}'`.

**Permissions**: Database file has owner-only permissions by default

At execution time, apigent substitutes templates in auth parameters before the auth handler applies credentials to the outgoing request. Saved auth can be replaced with `apigent edit <name> --auth ...` or cleared with `apigent edit <name> --auth none`.

## Execution Records (No Secrets)

Every run is recorded in the same database so failures can be inspected with `apigent diag`. Records never contain secrets: secret and credential-looking values, literal credential headers and sensitive query parameters are masked before the record is written, as are their URL- and JSON-escaped copies in the URL, headers, body, errors and assertion messages. Response bodies are stored as received, except values covered by a `--redact` rule; `--no-record-body` keeps them out of records. See [Secret masking]({{< relref "/security/header-redaction#execution-records-never-store-secrets" >}}).

## Config File

The TOML config file at `~/.config/apigent/config.toml` or `~/.apigentrc` contains general settings only.

**Stored settings**:

- `history_depth` (number of requests to keep in history)
- `output_format` (default output format)
- `timeout` (default request timeout, a duration such as `"30s"`)
- `log_level` (logging verbosity)

**Never stored in config**:

- API keys
- OAuth tokens
- Passwords
- Any credential values

**Custom path**: Set `APIGENT_CONFIG_PATH` environment variable to use a different location.

## Security Comparison

| Concern | apigent CLI | AI Agent Direct Handling |
|---------|----------|-------------------------|
| Credentials at rest | Env secrets encrypted AES-256-GCM | AI might store in plaintext context |
| Credentials in transit | Applied to headers by auth handlers | AI might log/expose in prompts |
| Output and records | Secrets masked as `*****` (bodies too in agent mode) | AI might output full headers |
| Machine key | Per-machine 256-bit key in the OS keychain, or in a 0600 file | AI has no equivalent |
| Token caching | OAuth2 tokens cached in memory with TTL | AI might expose cached tokens |

The key difference is that apigent treats credential handling as a separate concern from request execution. Auth handlers apply credentials at the HTTP request layer, and templated auth params let saved requests refer to encrypted environment secrets instead of storing raw secret values in the request.
