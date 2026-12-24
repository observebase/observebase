# Database

Migrations are in `migrations/` and queries in `queries/`; run `make generate` after you change either.

- Never edit a merged migration; add a file with the next number.
- Build an index on a large table with `CREATE INDEX CONCURRENTLY` in a `-- +goose NO TRANSACTION` file.
- After you change a function that an index uses, run `REINDEX INDEX` in the same migration.
- When you add a column to `dashboards`, `observations` or `observation_rcas`, recreate its `live_` view.
- Add a column to `audit_events` only as nullable, and leave it null on old rows, because signed audit records cover them.

Tests don't catch every break of these safety rules:

- `InOwnerTx`, `ReadAcrossWithin` and `ExecOutsideTransaction` bypass row-level security; use them only for work that can't run inside one workspace.
- Never set the ID of a deleted dashboard, observation, folder or agent to null on a run, an answer or an activity entry, because null shows the row to more people.
- When you store a secret in a new column, add it to `columns` in `internal/secretkeys/reseal.go`, or a key rotation leaves it under the old key.
- Match the run's `claim_epoch` in every write by the worker that holds the run, or a worker that lost it overwrites the next one's work.
- Never call a datasource, a model or another server inside a transaction, because it holds locks and a connection while it waits.
- Build an advisory lock key from a name with `workspace.LockKey`.
- Write or lock the changed row before you append its activity entry, never after.
- In a run session's transaction, write the run's row only in the last statement, or the session waits on itself.
