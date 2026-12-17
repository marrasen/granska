# granska: plan

A native app for reviewing GitLab merge requests. Read the diff, ctrl+click into the code, ask an AI about it, and mark
the MR as reviewed by hand, also after it has merged. Built in Go on [gunim](https://github.com/marrasen/gunim).
"granska" is Swedish for "to review" and a working name.

Status: plan, 2026-12-17. No code yet. "Measured" means measured on a 32-thread server, often limited to 4 cores. The
laptop has not been tested, and neither has the real GitLab server. Step 0 does both.

## 1. What it must do well

1. **Merged but not reviewed is a list you can empty.** AI-written MRs merge before anyone has looked. Nothing in GitLab
   keeps track of that.
2. **Ctrl+click works in the diff, and Esc takes you back to the same line.** No editor, no checkout, no second tool.
3. **It is light.** It exists because GoLand is too heavy for the laptop. The budgets in section 7 are requirements.
4. **A question is one key away,** either in the app or in the chat that made the change.

Not goals: editing code, merging, running pipelines, reviewing automatically, being a general GitLab client.

## 2. How a review goes

**Home** is one keyboard list. *Continue* (the MR and line you left), *To review* (open MRs, and merged ones you have
not marked), *Yours*, and *Recent activity* with links to projects and MRs. Filters: project, mine or others', open or
merged.

**Review** shows one MR, open or merged. The file list is on the left, with the description, commits and threads as its
first entry. The diff is on the right.

```
REVIEW   !412 Split the dock   merged 2 d ago   7/23 files viewed  [======------]     Ask ^J
+------------------------+---------------------------------------------------------------+
| Overview   2 threads   | widget/dock/bar.go  +29 -29                       [ ] viewed v |
| v widget/dock      3/5 |  943        - func (b *Bar) onCross(i int) bool {             |
|   x dock.go    +12 -3  |       943   + func (b *Bar) onCross(i int, p Point) bool {    |
|   > bar.go     +29 -29 |  944  944       return b.crossShown(i) && ...                 |
| > app/             0/9 |     | anna: should this take the bar's padding too?           |
| generated (6)   folded |  945  945   }                                                 |
+------------------------+---------------------------------------------------------------+
```

**Code** shows any file at the MR's head commit, with the lines this MR changed marked. A trail at the top shows the way
you came: `bar.go:943 > dock.go:210 Locked > geom.go:55 Contains`.

**Ask** is a panel beside either screen.

Main keys. `Enter` or ctrl+click: go to definition. `p`: peek at it between the lines. `u`: usages. `Alt+Left`: back.
`Esc`: back to the review line. `n`: next change. `v`: file viewed, go to the next. `a`: ask about the selection.
`y`: copy a reference. `Ctrl+P`: file or symbol. After the last file, the app offers to mark the MR.

"Viewed" is stored per file *content* (path, old blob, new blob). After a push, only files that changed become unviewed.

## 3. Decisions

| # | Decision | Why, and what was rejected |
|-|-|-|
| 1 | **Mark = one comment with a hidden marker, plus one emoji reaction** | GitLab refuses approvals on merged MRs on every tier, so Premium doesn't change this. The comment holds the SHA. The emoji makes "merged, not marked by me" one request. |
| 2 | **Local git makes every diff** | GitLab's API drops large files. With `--find-renames=30%`, 12 of 12 sampled MRs matched GitLab's own diff. |
| 3 | **Fetch by exact SHA into our own bare clone** | GitLab deletes `refs/merge-requests/N/head` 14 days after merge, but the SHA can still be fetched (measured on gitlab.com). Your checkouts are never touched. |
| 4 | **One worktree folder per opened MR**, with a fixed path | Language servers and the AI need real files. Takes 0.1 s and 29 MB for a 400k-line repo. Keep the 10 last used. |
| 5 | **Language servers: gopls, and TypeScript 7's own `tsc --lsp`**, through one small client | TS 7 is a native binary, needs no Node, and takes 0.2 to 0.3 GB on a 267k-line repo. vtsls took 3 times that or more. typescript-language-server ran code from the repo. |
| 6 | **A small regex symbol index answers first or last** | It reads 400k lines in 0.1 s. Used while a server starts, or when it has no answer. Shown as "best match by name". |
| 7 | **A new read-only `codeview` widget** for diffs and files | gunim's `CodeEditor` has one gutter, nothing between lines, and takes 188 ms to open a 30,000-line file. A 470-line spike drew 62,820 rows at 0.05 to 0.75 ms a frame. |
| 8 | **Hand-written TSX tokenizer** | 0 of 513 Excalidraw files wrong, 25 of 19,516 in an unseen set. chroma got 162 of the 513 wrong and was 100 times slower. |
| 9 | **Chat runs the installed `claude` CLI, locked to reading** | Uses your existing login. The API needs a key and our own tool loop. ACP needs Node. |
| 10 | **Own GitLab client, about 350 lines** | The official one adds 2.3 MB and released 89 versions in 100 days. |
| 11 | **Runs on the laptop. No remote mode in version 1** | Servers are started from an argument list and the UI never opens repo files itself, so `ssh host …` can be added later. |

### Two decisions that may change

- **gopls or our own engine.** A 300-line spike on `go/types` gave the same answer as gopls for 5,000 of 5,000 sampled
  identifiers, in 1 s and under 200 MB, with no cache. gopls, limited to 500 MiB and never told that a file is open, needs
  6 s and 0.8 to 1.1 GB the first time, then 0.6 s and 0.4 GB. We start with gopls: it exists, and it also handles cgo,
  `go.work` and hover. **Switch if step 0 shows, on your largest Go repo, more than 10 s cold, 1.5 s warm, or
  700 MB settled.** Our engine would speak LSP too, so nothing else changes.
- **Where `codeview` and the tokenizer live.** They belong in gunim, but gunim is public and its API would be pinned while
  it still moves. They start here as packages that import only gunim and the standard library, and move when the API has
  been still for a while.

## 4. The reviewed mark

```
Manually reviewed at `eddc845a8bef`.

<!-- granska:v1 reviewed sha=eddc845a8bef42dbae6cc3d38fba13b91b18f8ba base=d897385bd2a4151708f11abdf74f3a3d462c704e tested=yes -->
```

- Post the comment first (`/notes`, since a discussion can block merging), then the reaction. If the second fails, the next
  sync repairs it. The comment is the truth.
- `tested` is a tick beside the button, since "read" and "tried it" are different claims.
- If the head moves, the MR shows *changed since your review* with that diff one click away. If the patch is the same
  after a rebase, it shows *reviewed, rebased since*.
- A new review edits the same comment. Only the first one sends mail to the MR's participants.
- Only a marker written by the person shown counts. Maintainers can edit comments, so this is a work note, not an audit log.
- The *To review* list for merged MRs starts 14 days before setup, with "clear everything older", so it doesn't begin as
  a wall of hundreds.

**Token.** Read-only by default: `read_api` + `read_user`. The first time you mark something, the app asks for a second
token for writing. On GitLab 19.2 or newer, one fine-grained token limited to your projects replaces both (Free tier too).
Older versions have no scope narrower than `api` for comments. Git uses your SSH key. Tokens are stored with the
system's own key store (DPAPI, Secret Service, macOS Keychain), in pure Go code you already have in another app.

## 5. Asking about a change

**In the app.** One `claude` process for the open chat, started in the MR's worktree:

```
claude -p --input-format stream-json --output-format stream-json --verbose --include-partial-messages
  --restricted --strict-mcp-config --tools Read,Grep,Glob --permission-mode dontAsk --disable-slash-commands
```

Needs claude 2.1.248 or newer. The app checks the tool list in the first event, and stops the process if it is not exactly
those three. First text took 0.8 to 2.1 s with Haiku. The process takes about 130 MB, so it stops after 2 idle minutes and
resumes when needed. `path:line` in an answer becomes a link if the file exists.

**In the chat that made the change.** Each level works without the next one:
1. **Copy reference.** Plain text with the MR, full SHA, file, line range, the code, and the git command that shows that
   version. Works in any tool on any machine.
2. **Open in T3 Code.** `t3code://new?pr=<MR URL>&prompt=<reference>` opens the thread linked to that MR with the text as
   an unsent draft. Read in T3's source, not tried. It requires a GitLab hostname with a part that is exactly `gitlab`.
3. **Claude CLI.** Copy `claude --from-pr <MR URL>`. Not tried with GitLab.

The app never sends to another chat by itself. That chat can write files, and the reference carries code you haven't
vetted.

## 6. Opening an MR must never run its code

Much of the code is unreviewed, so it is treated as hostile. In tests, a planted repo ran commands through plain
`claude -p` (hooks, `.mcp.json`), git (hooks, filters), Go (`toolchain` line, cgo), pnpm and typescript-language-server.

- **One package, `proc`, starts every program** and builds its environment from nothing. No other package may import `os/exec`.
  The GitLab token never reaches a child process.
- Go: `GOTOOLCHAIN=local CGO_ENABLED=0 GOPROXY=off GOFLAGS=-mod=readonly`. Downloading modules is a button.
- TypeScript: empty `PATH`, since its "don't install types" setting did not stop it from starting `npm`.
- git: fetch uses your config (SSH). Checkout ignores it, with hooks off, and symlinks become text files.
- Packages from npm are never installed automatically. If your own checkout has the same lockfile, its packages are linked
  one by one. Linking the whole `node_modules` folder opened files from the wrong checkout.
- Answers from the AI can't mark, comment or approve.

## 7. Budgets

| | Measured on the server | Limit on the laptop |
|-|-|-|
| Start to first paint | 65 to 200 ms | 400 ms |
| Click on a downloaded MR to readable diff | about 50 ms | 150 ms |
| Frame, scrolling a 60,000-row diff | 0.05 ms average, 27 ms worst | 2 ms average, 8 ms worst |
| Memory without language servers | 220 to 278 MB, about 170 of it software graphics | 200 MB |
| Memory with gopls settled | 0.4 GB more | 700 MB in all |
| Idle CPU | 0.02% | 0.5% |

The 27 ms frames come from colouring a 30,000-line file on the window's goroutine. Colouring moves to the background.
Servers start on the first ctrl+hover or jump, not when an MR opens, and stop after 5 idle minutes.

## 8. Code layout

```
main.go              flags, calls app
internal/app         connects the parts. No decisions.
internal/model       MR, Project, Place, Thread: plain values

  parts: import model (and proc where they start programs), never each other
gitlab  keyseal  store  proc  repo (git, worktrees)  lsp  symbols  claude  diff  mark  reference  filelink  tsx

  flows: the work behind each screen, and the state it shows. Import model and the pure parts; declare what else they need
flow/home  flow/review  flow/browse  flow/ask  flow/sync

  window: imports gunim, its own flow's state, ui/kit. Screens never import each other.
codeview  ui/kit  ui/home  ui/review  ui/code  ui/ask  ui/settings  ui/shell (the only one that imports screens)
```

- A flow says what it needs as a small interface, and `app` hands it the real part. So a change in `gitlab` or `lsp` doesn't
  rerun the tests of flows or screens.
- `model.Place` is a commit, path, line and column, or a file outside the repo (standard library, a Go module, a type
  file). Never a bare path on disk.
- Storage is JSON files, one per MR, written atomically. No database.
- One test (2 ms) checks the import rules, the size limit and the `os/exec` rule by reading the source.

## 9. Tests and CI

Two earlier apps show what went wrong. Not the number of tests: **in one, 87% of the tests take 21 s together and the other
13% take 515 s.** Those wait for real timers, start a server or browser each, or sit in one package that imports everything
and reruns in 85% of commits.

- **Limits:** 0.5 s per test, 10 s for all tests added up, 3,000 lines of code per package, test code at most half of
  all code (counted once there are 5,000 lines). `make check` fails over them. Only you raise them.
- **No real clock in tests.** Timeouts run in `testing/synctest`. No sleeping, no polling.
- **Real git, yes** (13 commands in 17 ms). **gopls, tsc, claude, GitLab, never** in normal tests: recorded messages instead.
  At most 5 end-to-end checks behind `make e2e`, run by hand.
- **A test needs a reason:** a bug that happened, parsing something from outside, losing a review, leaking the token,
  or one walk through a screen. About 35 tests for version 1.
- **`make check`** runs tests, lint, and the Windows and macOS builds. On a 24-package skeleton it took 1 s, or 2 to 6 s on
  2 cores.
- **CI comes with GitHub, not before.** Two parallel jobs (tests; lint and cross-builds), since setup costs about 12 s a job.
  `main` saves the Go cache under a new key each time and branches read the newest. A newer push cancels the older run.
  Changes to Markdown alone skip it. Target: under 1 minute warm. Split a job when it passes 60 s.

`CLAUDE.md` carries these rules, since agents will write most of the code.

## 10. Steps

Each step ends in something you can use. Sizes are guesses in lines of code.

**0. Skeleton and probe** (500). Repo, `make check`, rules. `granska probe <MR URL>` runs on the laptop and prints a
report: GitLab version, scopes, fetch by SHA of an old merged MR, time and memory of gopls and tsc on your largest repos,
and frame time and memory of a window with a large diff. It only reads, except for `--write`, which tries the mark on an MR you name.
*Done when:* the report from your laptop is in, and the decisions in section 3 stand or have been changed.

**1. Read a diff** (3,500). `granska diff <repo> <base> <head>` on any local repo: file list, coloured unified diff, changed
words, expandable context, viewed files, find in file, copy reference. No GitLab, no token.
*Done when:* a 300-file change meets section 7 on the laptop.

**2. Look around** (2,500). Definition, usages, hover, peek, the trail, symbol and text search, for Go and TypeScript, from
added and removed lines, and on into dependencies.
*Done when:* from 20 places in two of your own repos, every jump lands right or says it is a guess.

**3. GitLab** (2,500). Settings with token and projects, Home, activity, open an MR by click or pasted link, threads shown
in the diff, background sync, reading offline.
*Done when:* you do a day of reviews without opening GitLab's diff page or GoLand.

**4. Mark as reviewed** (800). The mark, tested or not, the *merged, not reviewed* list, changed since your review.
*Done when:* the list is empty for one project, and the same on a second machine.

**5. Ask** (1,500). The chat panel, and *Open in T3 Code*.
*Done when:* you ask about a selection and follow a link in the answer without touching the mouse.

That is version 1, about 11,000 lines. Then: GitHub repo and CI, replying to threads and line comments, side by side,
implementations and callers, approve on open MRs, our own Go engine if the numbers ask for it.

Cut for good unless you miss it: tabs and docking, completion and rename, merging, automatic AI review.

## 11. Risks

| Risk | How we find out early |
|-|-|
| The laptop is much slower, or its graphics driver takes a lot of memory | Step 0 |
| Your TypeScript repo is huge. A 1.76M-line repo took 2 GB, and no setting lowered it much | Step 0. Then the answer is remote or a symbol index only |
| TypeScript 7 ignores `baseUrl`, so `import "components/Button"` stops at the import line (tested). `@/…` aliases work | `symbols` follows the import itself. About 100 lines, in step 2 |
| GitLab can't fetch an old merged SHA, or is too old for the filter (needs about 17.3) | Step 0. Fallback: the API's diff; the mark found from your own comments |
| Colleagues dislike the mail from the mark | Ask one. Fallback: reaction only, without the SHA |
| claude changes its flags | Checked on every start; the chat refuses rather than running unlocked |
| `codeview` grows into an editor | It stays read-only, and has the 3,000-line limit |

## 12. Questions for you

Work can start on the defaults in brackets.

1. Which OS is the laptop, with how much memory? [Windows or Linux, 16 GB]
2. Which GitLab version, and is the hostname `gitlab.something`? [17.3 or newer, yes]
3. Is one mail to the participants per reviewed MR all right? [yes]
4. How large is your largest TypeScript repo, and is it pnpm, npm or yarn? [mid-size, pnpm]
5. Are Go, `claude` and your GitLab SSH key set up on the laptop? [yes]
6. Do you use T3 Code as the desktop app or in the browser? [desktop]
7. Is "test code at most half of all code" a limit you want enforced? [yes]
