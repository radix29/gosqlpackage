# CLAUDE.md

Context for Claude Code sessions on **gosqlpackage**. It routes to the other
docs rather than repeating them.

## What this is

gosqlpackage is a portable command-line reimplementation of Microsoft's
sqlpackage in Go 1.27. **The goal is a drop-in replacement**: the same
functionality, a working sqlpackage command line runs unchanged, and it is much
faster than the original. CLI only, no TUI, one executable for Linux, macOS and
Windows (amd64, arm64), no CGO, no build tags (but `livedb` in tests). Its
rules are those of gossms (`~/go/gossms`), its sibling.

- Depends on the author's sibling checkouts `~/go/gosmo` (SMO-style library) and
  `~/go/gokit` (stdlib-only helpers).
- `go.mod`'s `replace … => ../gosmo` and `../gokit` are deliberately **active**
  during development, so `HEAD` may depend on untagged library code. They are
  commented out only to tag a release, against already-pushed tags.
- The version resolves from the git tag (`internal/version/version.go`) — never
  hand-edited.
- There are no GitHub workflows yet: don't add one unless asked.

## Required reading by task

Read the named section, only when the task touches it.

| If touching… | Read first |
|---|---|
| User-facing behavior, the command line | `README.md`, `docs/cli.md` |
| A new action or feature | `docs/plan.md` |
| Anything about package files | `docs/format.md` |
| Anything spanning packages | `ARCHITECTURE.md` |
| Writing/running tests, or calling anything done | `docs/testing.md` |
| The test corpus | `dac/testdata/README.md` |
| gosmo or gokit changes / the `replace` directives | `~/go/gosmo/CLAUDE.md`, `~/go/gokit/CLAUDE.md` |
| Known bugs, deferred scope, release blockers | `docs/open-threads.md` — check before reporting something as new |
| Whether a question is already settled | `docs/decisions.md`, `docs/plan.md` § Settled questions |

## The one rule that matters most: verify against real source, don't guess

Never write `gosmo`/`gokit`/`go-mssqldb` calls from memory of similar APIs —
check `go doc`, the module cache (`go env GOMODCACHE`) or the sibling checkout
first. Standing gotchas:

- gosmo catalog state is exported *fields* (`Database.Name`, `.State`, …);
  only derivations (`IsSystem()`, `IsSnapshot()`) and back-pointers
  (`Server()`) are methods.
- **A gosmo method ending in `Ref` is a lookup-free handle**: `DatabaseRef(name)`
  issues no query and leaves every field but the name zero;
  `DatabaseByName(name)` reads the catalog. `~/go/gosmo/CLAUDE.md`
  § Conventions is the authority.
- **The file formats are what was observed, not what seems likely**
  (`docs/format.md`). Nothing comes from decompiling DacFx: the tool is a black
  box we feed and observe. Take no code from unlicensed projects.

## Build & verify

```sh
gofmt -w .  &&  go vet ./...  &&  go vet -tags livedb ./...
staticcheck ./...  &&  deadcode -test -tags livedb ./...   # must stay clean
go test -count=1 ./...
scripts/wintest.sh [go args]   # sync tree to win11cli over ssh and run go there (default: test ./...)
```

**Run lint, test and live-database jobs one after another**, never backgrounded
together: doing so swapped the dev VM to a standstill.

**Green tests are not verification** — drive the built binary. Read
`docs/testing.md` before writing a test or calling a change done.

## Scope and testing

- Do what was asked. Other work worth doing goes at the end of the reply (and
  in `docs/open-threads.md`), not into the change.
- Run the tests for what you changed once, and the full suite once at the end.
  Don't re-run passing tests.
- Treat another agent's report as a claim to check, not as fact.

## Changing gosmo or gokit

Add what gosqlpackage needs to the library rather than working around it.
Moving code there that makes sense for other programs too is allowed without
asking: read that repository's `CLAUDE.md` first, run its checks as well, and
name the library change in the reply.
**Never remove or narrow a library capability because gosqlpackage doesn't call
it** — they have other users. Dead code inside this repository is ordinary
cleanup.

## Coding conventions

- Match surrounding comment density. Long "why" comments each name a shipped
  bug or an observed behaviour; don't simplify them away. When editing one,
  check for drift.
- Context first, no `Foo`/`FooContext` pairs; `%w` errors.
- Go 1.27: `new(T{...})`, `slices`, `errors.AsType`.
- `displaywidth.String`, never `len(s)`, for column-position math.
- A secret never reaches a message or a log.
- Over ~900 non-test lines, consider splitting a file the change touches anyway.

## Repo hygiene

- Never commit, amend, rebase, push or tag: only the user does, or when the
  user says so.
- **Keep READMEs compact**: a new feature gets a line or table row linking to
  its owning doc, never a section.
- Don't edit `CHANGELOG.md`/`RELEASE.md` (when they exist) in a feature or fix
  unless asked.
- **Check a path exists before writing to it.**
- **Never `git checkout`/`git restore` a file to undo your own edit** — the tree
  often carries uncommitted work that goes with it.

## Self learning

When a step of `docs/plan.md` is finished and verified, mark it in the same
change: `Done.` after its `**Wnn (M)**`, and the Status paragraph at the top
(what is done, what is next).

Turn mistakes into rules where they will be loaded again: a one-line rule →
this file; longer → the owning doc. Work knowingly left undone, or a bug found
and not fixed → `docs/open-threads.md`. **Only actionable work goes there**: a
check that could not be run → `docs/unverified.md`; an accepted limitation →
`docs/decisions.md`. Delete an item when you fix it.
