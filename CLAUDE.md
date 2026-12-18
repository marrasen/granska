# Rules for working on granska

granska reviews GitLab merge requests in a native window. It is built on gunim. `PLAN.md` says what is built, in which order,
and why.

## Check your work

- `make check` runs the tests, lint and the Windows and macOS builds. It takes seconds. Run it before you say you are done.
- While working: `make test PKG=./internal/diff`.
- `make e2e` starts real language servers and claude. Run it only when you changed `lsp`, `gocheck`, `servers`, `claude`, `proc` or `repo`.

## Tests

Few and fast. Most changes need no new test.

- Write a test for a bug you fixed, for parsing of outside input, and for anything that could lose a review or leak the token.
- Don't test getters, wiring, wording, colours, or what another test already covers. Don't chase coverage.
- Before you add a test, look for one to extend. A new case in a table beats a new function.
- One test may take 0.5 s, all together 10 s. `make test` fails over that. At most 1 line of test for every 2 lines of code.
- Never wait for a real clock: no `time.Sleep`, no polling until something is true. Use `testing/synctest`, and
  `httptest.NewTestServer` for HTTP.
- Use real git in `t.TempDir()`. Never start a language server, claude or a browser outside `internal/app/change/e2e_test.go`, which has a build tag of its own.
- Embed test data with `//go:embed`, so Go can reuse the result.
- A test that fails now and then is fixed at its cause or deleted. Don't add a retry or a longer wait.

## Packages

- `internal/arch/arch_test.go` holds who may import whom. Read its table before you add a package.
- `model` holds plain values. Parts (`gitlab`, `repo`, `lsp` ...) never import each other, except `proc` and the pure ones.
  Flows do the work and own the state a screen shows. Screens draw it and send intents. `PLAN.md`, section 8, has the list.
- Only `proc` may import `os/exec`. Code in an MR is hostile: nothing we start may run it. See `PLAN.md`, section 6.
- A screen never imports another screen, GitLab, git, a language server or an agent.
- `app` only connects parts. If you write an `if` about merge requests there, it belongs in a flow.
- A package has at most 3,000 lines of code. Split by subject before that.
- Add an interface only where a process, the network or the disk is behind it.

## Limits

The limits in `arch_test.go`, `testbudget` and `ci.yml` are the owner's. Don't raise them, add exceptions or skip a
check. If one is in your way, make the code or the test smaller, or ask.

## gunim

- Use gunim's widgets. If one is missing, add it to gunim, following its `WIDGETS.md`. Except `codeview` and `tsx`, which
  start here. See `PLAN.md`, section 3.
- Nothing slow on the window's goroutine: no file, process or network. That work belongs in a flow.
- Everything that changes on screen moves to its new state.

## Dependencies

Ask before adding a module. Everything builds with `CGO_ENABLED=0`.
