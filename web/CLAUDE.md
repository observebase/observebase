# Web app

Run `bun run dev` for a server on port 5173 that proxies to port 8080, and `bun run typecheck`, `bun run lint`, `bun run doctor` and `bun run test` to check a change.
[DESIGN.md](DESIGN.md) describes colors, type, spacing and motion; follow it for every change to the interface.

- Import `@/edition` and `@/routeTree.gen` by these names, never by a relative path, or the Enterprise build can't replace them.
- Keep at most two long-lived streams open on a page, because a browser allows six HTTP/1.1 connections to a server.

Tests don't catch every break of these safety rules:

- In an agent's answer or comment, never render HTML or load an image, because the image's address can carry data out.
- Keep a new API key or public link only in the state of the form that made it, never in the query cache, storage or the address.
