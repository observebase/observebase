# Enterprise edition

This folder is its own Go module under [its own license](LICENSE), and it imports only `pkg/` from the core.
`make ee` builds the Enterprise server, `make test-ee` tests it and `make lint-ee` lints it.

- Declare every route in the core's `api/` with `x-edition: enterprise`.
- Ask `Status.ReadOnly` before you change an Enterprise setting, but never in sign-in, roles, deactivation or loading a license.

Tests don't catch every break of these safety rules:

- Never remove a key from `licensing/keys.json` while a license that it signed is in use, because that license stops working at once.
- Never commit a test key or add a software signer to `cmd/observebase-license`.
- Never change the bytes that the audit record hashes or signs, or the core's canonical form of an event in `internal/audit/trail`; add a new format version instead.
