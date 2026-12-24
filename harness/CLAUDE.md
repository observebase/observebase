# Harness

The harness runs the built-in agent: it claims runs from the server over MCP and calls the model.
Run `bun run typecheck`, `bun run lint` and `bun test` to check a change.

- Change the claim protocol in the server first; other agents use it too, so never require something that only the harness sends.
- The prompts are in `internal/agent/prompts/`; after you change one, run `UPDATE_GOLDENS=1 bun test` and read the diff.
- Keep `process.on` for the stop signals, because a second signal on a one-time listener ends the process before it releases its runs.

Tests don't catch every break of these safety rules:

- Never log a key, a prompt, a tool's input or result, or model text.
- Pass text from people, agents and tools through `escapeTags` before it enters the brief, or it can pose as an instruction.
