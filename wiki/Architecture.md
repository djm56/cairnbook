# Architecture

_Status as of 2026-12-30 (main d84528d, schema 18): M5 (Plugin) is current, and its exit check is not yet run. The exit checks for M1 (the MCP stdio flow test), M2 (the live run, #19) and M3 (the web UI exit-check test) have passed. M4 (hooks and CLI) passed its /compact hand check by operator ruling, recorded 2026-11-06; sections 4 and 5 of the [hand-check guide](https://github.com/djm56/cairnbook/blob/main/docs/M4-HAND-CHECK.md) have not been run, and #206 was closed on 2026-11-21 with PR #229. The web UI is restyled in Carbon 3 (M5b), and the milestones M6 to M6.7 are built; M6.8 (add-ons and AI review) is partly merged. Phases 0 to 2 are done. Live progress is on the [milestones](https://github.com/djm56/cairnbook/milestones) and the [Cairnbook Roadmap board](https://github.com/djm56/cairnbook/projects)._

Parts that are not built yet are marked in the [Roadmap](Roadmap), and each part's commands are in [CLI-Reference](CLI-Reference) and [MCP-Tools](MCP-Tools).

This page summarises [DESIGN.md](https://github.com/djm56/cairnbook/blob/main/docs/DESIGN.md). Each section links to the part of the design it comes from. DESIGN.md and PLAN.md are the contract for this repository ([CONTRIBUTING.md](https://github.com/djm56/cairnbook/blob/main/CONTRIBUTING.md#changes-to-the-design)), so where this page and the design differ, the design is right and this page needs fixing.

## One binary

`cairnbook` is the only binary. It serves as the MCP server, the HTTP server with the web UI, the hook helper and the admin tool. It is written in Go, uses SQLite with full-text search, and needs no C toolchain.

_Design: [DESIGN.md §1.1](https://github.com/djm56/cairnbook/blob/main/docs/DESIGN.md#11-principles)._

## One server

Clients open no database. `cairnbook mcp` and the CLI send each call over HTTP to `cairnbook serve`, with an API key. One server suits a home server, a team, or several machines (decision D11). `cairnbook mcp` refuses to start without a `server` in `.cairnbook.toml` or `CAIRNBOOK_SERVER` (M1).

The local database path that decision D2 designed was cut before it was built.

_Design: [DESIGN.md §5.3](https://github.com/djm56/cairnbook/blob/main/docs/DESIGN.md#53-the-server)._

## Layers

An MCP client talks to `cairnbook mcp` over stdio. The adapter calls the `Service` interface through `internal/client`, which sends each call over HTTP to `cairnbook serve`. `cairnbook serve` calls core, and core writes to the store. The packages:

- `internal/core`: the `Service` interface and every rule, including the close policy, status moves and operator-only changes.
- `internal/store`: SQLite access, migrations and full-text search. It is the only package with SQL.
- `internal/api`: HTTP handlers. They decode the request, call core and encode the result.
- `internal/client`: a `Service` over HTTP, the way every client reaches `cairnbook serve`.
- `internal/mcp`: the MCP tools. Each one calls `Service` through `internal/client`.
- `internal/identity`: finds the project, agent and session for a call.
- `internal/auth`: API keys and scopes in server mode.
- `internal/ui`: the web pages, embedded in the binary.
- `cmd/cairnbook`: the one binary and its sub-commands.

`internal/conformance` holds the test suite that checks any `Service`. It is covered below.

_Design: [DESIGN.md §5.1](https://github.com/djm56/cairnbook/blob/main/docs/DESIGN.md#51-packages)._

## Data model

SQLite, through `modernc.org/sqlite`. Every table carries the project. Times are UTC and set by the server. Schema changes are numbered migrations. They run when the server starts, and when a key command opens the database, so an upgrade can change the schema. See [Upgrade](Upgrade).

_Design: [DESIGN.md §3](https://github.com/djm56/cairnbook/blob/main/docs/DESIGN.md#3-data-model)._

## Tool surface (MCP)

Tool names are short and have no prefix. The client adds the server prefix. Agents write and read through these tools. The operator decides on what agents propose.

The list of tools is in the design. The fields, errors and rules of each tool are in the contract.

_Design: [DESIGN.md §4](https://github.com/djm56/cairnbook/blob/main/docs/DESIGN.md#4-tool-surface-mcp) and [CONTRACT.md](https://github.com/djm56/cairnbook/blob/main/docs/CONTRACT.md)._

## The contract and the conformance suite

`docs/CONTRACT.md` is the call-level contract. `internal/core` is its Go form. `internal/conformance` is a test suite that takes any `Service` and checks the behaviour the contract describes. A behaviour exists when the suite says so. The three change together.

_Design: [DESIGN.md §5.1](https://github.com/djm56/cairnbook/blob/main/docs/DESIGN.md#51-packages) and [CONTRACT.md](https://github.com/djm56/cairnbook/blob/main/docs/CONTRACT.md)._

## Clients

Claude Code comes first, as a plugin in M5. Other clients use the CLI over the same HTTP API, built in M4. Any MCP client can run `cairnbook mcp` over stdio, against a server. Bishop will become a crew pack in its own repository.

_Design: [DESIGN.md §6](https://github.com/djm56/cairnbook/blob/main/docs/DESIGN.md#6-clients)._

## Security

Clients open no database and listen on nothing. `cairnbook serve` binds to loopback by default. It refuses any other address unless the address has TLS files or sits behind a proxy (`--behind-proxy`), and unless at least one API key exists. Keys are stored hashed. An agent key cannot reach operator routes. The setup is in [Install-Server](Install-Server), and the rules for keys are in [Operations](Operations).

_Design: [DESIGN.md §8](https://github.com/djm56/cairnbook/blob/main/docs/DESIGN.md#8-security)._

## The review loop (later)

The review loop is optional and comes later (PLAN.md, Later). Scheduled agents classify findings and grade finished tasks. The operator decides on their recommendations.

_Design: [DESIGN.md §7](https://github.com/djm56/cairnbook/blob/main/docs/DESIGN.md#7-review-loop-optional-later)._

## Engineering rules

These come from [CONTRIBUTING.md](https://github.com/djm56/cairnbook/blob/main/CONTRIBUTING.md#engineering-rules) and [PLAN.md §6](https://github.com/djm56/cairnbook/blob/main/docs/PLAN.md#6-engineering-rules). The short form:

- Rules live in `internal/core`. The conformance suite is the gate.
- SQL lives only in `internal/store`.
- Every tool result is read by a model, so results stay small and paged.
- Tests come before code for each tool, through the conformance suite.
- Mutation testing covers `core` and `store` from phase 2.
- A missing project is an error that says how to fix it. There is no default.
- Docs are dated, and their claims carry evidence.
