# p-switch

p-switch collects the records of assets held in several accounts into one
place and shows the total value, the allocation, and the history on one
dashboard. It is a tool for one person and runs on a home server. It
replaces the stopped Python project `mkuri/finance`.

## Read first

All documents are in Japanese under `docs/ja/`. Start at `docs/ja/requirements/index.md`
and read every document that your task touches before you change code.

- `docs/ja/requirements/overview.md` holds the goal, scope, and phases.
- `docs/ja/requirements/technology.md` names each technology and why, and
  holds the rules of the code structure.
- `docs/ja/requirements/backlog.md` lists candidate features that are not in
  the current version. Do not build those things.
- `*.ref.md` files are reference drafts, not the source of truth. The
  Maintainer writes `overview.md` first; fill the other pages from it.
- Use the `cumin-trace-docs` skill before you write a requirement or design
  document.

## Rules that you must not break

- Do not change anything under `docs/ja/requirements/` without the
  Maintainer's approval in the conversation.
- Do not commit to `main`. Create a branch for every change.
- Do not read or print secret values: API keys, private keys, `.env` files.
- Never write real personal financial figures in documents, code, tests,
  fixtures, commits, issues, or pull requests: balances, quantities, income,
  costs, account numbers. Use made-up values in examples and tests.

## How we work

- Requirement first. Every behavior traces to a requirement such as
  `PSW-ASSET-001`. If no requirement covers a behavior, ask.
- Test first. A requirement verified by `test` gets a test that proves it.
- Verify external APIs (Binance, price sources) in their official
  documentation before use, and say which page you checked.

## Code

- Go, standard library first, and plain PostgreSQL features first. Module
  path: `github.com/mkuri/p-switch`.
- Feature packages under `internal/<feature>/` with `domain.go`,
  `service.go`, `store.go`, and `handler.go`; shared provider-neutral code in
  `internal/core/`; shared provider-specific code in `internal/platform/`;
  wiring in `cmd/`. Provider types stop at the adapter boundary.
- Quantities and amounts are PostgreSQL `NUMERIC`. Do not use floating point
  for them in Go.
- Code, comments, test names, commit messages, and pull request titles are in
  English. Documents under `docs/ja/` are in Japanese.
- In Japanese documents, put no space between Japanese text and English
  words, numbers, or code spans (`APIで`, `v0.1の`, `` `PSW`とする ``), and use
  full-width parentheses (`家のネットワーク（tailnet）`).
- Do not write requirement IDs in code, comments, test names, or
  configuration files. Name them in issues and pull requests.
