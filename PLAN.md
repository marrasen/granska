# granska: plan

A native app for reviewing GitLab merge requests. Read the diff, ctrl+click into the code, ask an AI about it, and mark
the MR as reviewed by hand, also after it has merged. Built in Go on [gunim](https://github.com/marrasen/gunim).
"granska" is Swedish for "to review" and a working name.

Status, 2026-12-17: steps 1 to 7 are written, and the whole has been reviewed twice, with the findings fixed. **Used on the
laptop with the real GitLab:** opening an MR, reading its diff, looking things up in Go, and a first look at the list of MRs.
**Not yet:** the tabs, TypeScript and PHP, search, the mark, comments, approvals, callers and implementations, the help, and
asking an AI. Those have been used in a window on the server, against a made-up GitLab, and with the real language servers and
the real `claude`.

Known to be left: the TypeScript and PHP servers read what an MR's own settings name. On Windows such a path may lead to another
computer, where Windows logs in with the user's name. Go's files are checked for that, and the others aren't.

Known about the setup: the laptop runs Windows with 32 GB, of which about 6 GB is free on a normal day. GitLab is 19.6, Free
tier, self-hosted, and its hostname has no part that is exactly `gitlab`. Projects are in Go, TypeScript/React and PHP.

## 1. What it must do well

1. **Merged but not reviewed is a list you can empty.** AI-written MRs merge before anyone has looked. Nothing in GitLab
   keeps track of that.
2. **Ctrl+click works in the diff, and Esc takes you back to the same line.** No editor, no checkout, no second tool.
3. **It is light.** It exists because GoLand is too heavy for the laptop. The budgets in section 7 are requirements.
4. **A question is one key away,** either in the app or in the chat that made the change.

Not goals: editing code, merging, running pipelines, reviewing automatically, being a general GitLab client.

## 2. How a review goes

**Home** is one keyboard list. *Continue* (the MR and line you left), *To review* (open and merged MRs that you have
not marked, or that changed since, your own included, since an AI wrote many of them), and *Recent activity* with links to projects and MRs.
Filters: project, mine or others', open or merged. Opening a project is Home filtered to it.

**Review** shows one MR, open or merged. The changed files are on the left, and the diff on the right, with the threads under
their lines. The *Overview* is a tab beside the diff, with the description, commits and all threads.

```
REVIEW   !412 Split the dock   merged 2 d ago   7/23 files viewed  [======------]     Ask ^J
+------------------------+---------------------------------------------------------------+
| Changed files  Project | Overview | Diff | bar.go x                                    |
| v widget/dock      3/5 |  943        - func (b *Bar) onCross(i int) bool {             |
|   x dock.go    +12 -3  |       943   + func (b *Bar) onCross(i int, p Point) bool {    |
|   > bar.go     +29 -29 |  944  944       return b.crossShown(i) && ...                 |
| > app/             0/9 |     | anna: should this take the bar's padding too?           |
| generated (6)   folded |  945  945   }                                                 |
+------------------------+---------------------------------------------------------------+
```

While an MR is open the window is gunim's dock: every part of it is a tab, to drag along its bar, to another bar, or to the
edge of a pane to split it. The diff, the changed files, the project and the usages each have one, and so does **every file
opened**, at the MR's head commit with the lines this MR changed marked. How the tabs stand is kept for each MR, and a new MR
starts with the panes of the last one, without its files. The project tree has every file at the head commit.

**Ask** is one more tab, and so is **Search**.

Main keys. `Enter` or ctrl+click: go to definition. `p`: the definition between the lines. `u`: usages, and `j` and `k` go through them. `Shift+U`: callers, each in its function, and again on one of them to climb. `i`: implementations. `Alt+Left` and `Alt+Right`:
back and forward, also into tabs that were closed. `o`: the same line in the diff, or in the whole file. `s`: the tab beside
the others. `Ctrl+P`: a file by name. `Ctrl+T`: a symbol by name. `Ctrl+Shift+F`: text in the project. `Ctrl+W`: close the tab.
`Alt+1` to `Alt+6`: project, changed files, usages, search, overview, ask. `n`: next change. `v`: file viewed, go to the next.
`a`: ask about the selection. `y`: copy a reference. `d`: the diff side by side, or in one column. In the list, `/` filters, or takes an MR's address, and `F5` asks GitLab again.

Side by side, a file that is all new or all gone takes the whole width, a selection stays on one side, and the arrow keys left and
right change sides. The choice is kept for every MR.

"Viewed" is stored per file *content* (path, old blob, new blob). After a push, only files that changed become unviewed.

## 3. Decisions

| # | Decision | Why, and what was rejected |
|-|-|-|
| 1 | **Mark = one comment with a hidden marker, plus one emoji reaction** | GitLab refuses approvals on merged MRs on every tier, so Premium doesn't change this. The comment holds the SHA. The emoji makes "merged, not marked by me" one request. |
| 2 | **Local git makes every diff** | GitLab's API drops large files. With `--find-renames=30%`, 12 of 12 sampled MRs matched GitLab's own diff. |
| 3 | **Fetch by exact SHA into our own bare clone** | GitLab deletes `refs/merge-requests/N/head` 14 days after merge, but the SHA can still be fetched (measured on gitlab.com). **git gets in with the GitLab token over https**, so no SSH key or passphrase is needed. The clones live in a folder you choose, as `<folder>/<server>/<project>.git`, and a project is cloned the first time one of its MRs is opened. Your own checkouts are never touched. |
| 4 | **One folder per opened MR**, with a fixed path: `head/`, `base/` (made on the first jump from a removed line, or the first question) and `mr.diff` | Language servers and the AI need real files. A worktree takes 0.1 s and 29 MB for a 400k-line repo. Keep the 10 last used. |
| 5 | **Language servers: gopls, and TypeScript 7's own `tsc --lsp`**, through one small client | TS 7 is a native binary, needs no Node, and takes 0.2 to 0.3 GB on a 267k-line repo. vtsls took 3 times that or more. typescript-language-server ran code from the repo. All servers are pinned versions, fetched once after asking: `tsc` and PHPantom by checksum, gopls built with your Go, which fetches Go 1.27 for that build if yours is older. gopls starts in the folder of the nearest `go.mod` or `go.work`, since from the top of a repo with `backend/` and `frontend/` it found nothing. |
| 6 | **PHP: PHPantom**, the same way | One Rust binary with a Windows build, MIT, needs no PHP or Node. On a 200k-line Laravel app: first jump 0.05 s, usages 0.2 s, 135 MB. On Symfony (2 million lines): 0.25 s, 1.5 s, 0.7 GB. Intelephense needs Node and charges for some features; Phpactor needs PHP. |
| 7 | **A small regex symbol index answers first or last** | It reads 400k lines in 0.1 s. Used while a server starts, or when it has no answer. Shown as "best match by name". |
| 8 | **A new read-only `codeview` widget** for diffs and files | gunim's `CodeEditor` has one gutter, nothing between lines, and takes 188 ms to open a 30,000-line file. A 470-line spike drew 62,820 rows at 0.05 to 0.75 ms a frame. |
| 9 | **Hand-written TSX tokenizer**. Go, PHP and the rest use gunim's | 0 of 513 Excalidraw files wrong, 25 of 19,516 in an unseen set. chroma got 162 of the 513 wrong and was 100 times slower. |
| 10 | **Chat runs the installed `claude` CLI, locked to reading** | Uses your existing login. The API needs a key and our own tool loop. ACP needs Node. |
| 11 | **Own GitLab client, about 350 lines** | The official one adds 2.3 MB and released 89 versions in 100 days. |
| 12 | **Runs on the laptop. No remote mode in version 1** | Servers are started from an argument list and the UI never opens repo files itself, so `ssh host …` can be added later. |

### Two decisions that may change

- **gopls or our own engine: our own, in step 2.** On the laptop gopls took 6.0 s to the first jump in a newly opened MR, over
  the limit of 2.5 s set below. Ours is written (`internal/gocheck`, 800 lines, run as `granska goserver`): definition, usages, hover, `go.work`,
  and files for another system or behind a build tag, which gopls has no answer for. On 2,700 names in two repos it led where
  gopls did, save that a package's name leads to the package instead of to the import line. On 1,200 names it missed no usage gopls has,
  and it also counts calls through an interface such as `testing.TB`. Whole packages' usages are left out.

  | First jump | gopls on the server, 400k lines | gopls on the laptop, your own repo | Own engine, on the server, 4 processors | Own engine, on the laptop |
  |-|-|-|-|-|
  | Repo never seen before | 6 s, peak 0.8 to 1.1 GB | 10.2 s | 0.2 to 0.6 s | 5.8 s, with everything new to Windows |
  | Newly opened MR | 2.0 s | **6.0 s** | 0.2 to 0.6 s | **0.5 s** |
  | MR opened before | 0.6 s | 1.2 s | 0.2 to 0.6 s | 0.45 s |
  | Memory, settled | 0.4 to 0.6 GB | 0.3 to 0.4 GB | 0.1 GB, 0.4 GB after a thousand lookups | 0.13 GB |

  The limit was: switch if a newly opened MR takes over 2.5 s on the laptop, or gopls settles above 700 MB. Later
  jumps take about 1 ms on the laptop and usages 0.2 to 0.8 s (`granska measure go <MR URL>`). Ours speaks LSP as well, so
  gopls stays as the fallback and nothing else changes.
- **Where `codeview` and the tokenizer live.** They belong in gunim, but gunim is public and its API would be pinned while
  it still moves. They start here as packages that import only gunim and the standard library, and move when the API has
  been still for a while.

### When an MR gets new commits while you read

The version on screen stays until you press *Show new version*. Then `head/`, `base/` and `mr.diff` move together, and the
servers and the chat are told. The mark always carries the SHA that was on screen. A jump from a removed line looks in
`base/`, and Code then says *before this MR* at the top.

## 4. The reviewed mark

```
Manually reviewed at `eddc845a8bef`.

<!-- granska:v1 reviewed sha=eddc845a8bef42dbae6cc3d38fba13b91b18f8ba base=d897385bd2a4151708f11abdf74f3a3d462c704e tested=yes -->
```

- Post the comment first (`/notes`, since a discussion can block merging), then the reaction. If the second fails, the next
  sync repairs it. The comment is the truth.
- `tested` is a tick beside the button, since "read" and "tried it" are different claims.
- **If the head moves after your mark, the MR returns to *To review*** as *changed since your review*, with that diff one
  click away. This holds also when it has since merged: the reaction alone would hide it, so sync compares the marked SHA with
  the head. An MR that was only rebased, with the same diff against its own base, keeps its mark.
- A new review edits the same comment. Only the first one sends mail to the MR's participants.
- Only a marker written by the person shown counts. Maintainers can edit comments, so this is a work note, not an audit log.
- The *To review* list for merged MRs starts 14 days before setup, with "clear everything older", so it doesn't begin as
  a wall of hundreds.

**Token.** One fine-grained token, limited to the projects you review. GitLab has them on every tier since 19.2. It needs:

| Where | Permission | For |
|-|-|-|
| Projects | Project, Merge Request, Commit: Read | lists, MRs, threads |
| Projects | Code: Download | git clone and fetch |
| Projects | Work Item: Read, Create, Update, Delete | the mark: a comment and a reaction on the MR live here |
| Projects | Merge Request: Create, Update | comments on lines and answers; resolving a thread |
| Projects | Merge Request: Approve | approving open MRs |
| User | User, Project, Merge Request, Event, Personal Access Token: Read | who you are, activity, when the token expires |
| Instance | Metadata: Read | the server's version |

Without Work Item: Create, Update and Delete you can read everything but not mark, and without Merge Request: Create not comment;
granska names the one that is missing. It can't push or merge. An older kind of token needs `read_api` and `read_repository`
to read, or `api`. The token is stored with Windows' own encryption (DPAPI), in pure Go code you already have in another app.

With such a token, a missing permission makes GitLab's GraphQL return an empty list *without an error*. So the lists come
from REST, one project at a time, every 2 minutes, and **a project that could not be read says so in red instead of looking empty.**

## 5. Asking about a change

**In the app.** One `claude` process for the open chat, started in the MR's folder, so it can read the new code, the old
code and the whole diff. The first question carries the title, description, file list and selected hunk:

```
claude -p --input-format stream-json --output-format stream-json --verbose --include-partial-messages
  --restricted --strict-mcp-config --tools Read,Grep,Glob --permission-mode dontAsk --disable-slash-commands
```

Needs claude 2.1.248 or newer. On every start the app checks that the tools are exactly those three and that no MCP server
runs. A repo's hook can run *before* that check, so a claude version not seen before is first started in a planted folder with
a hook and an MCP server, and sent one message to a closed local port, which costs nothing. If either ran, chat is refused.
With today's version neither did, also with hostile settings in `head/`.

First text took 0.8 to 2.1 s with Haiku. The process takes about 130 MB, so it stops after 2 idle minutes and resumes when
needed. You pick Sonnet (the default), Opus or Haiku. `path:line` in an answer becomes a link if the file exists. The chat can't
read your Go modules or `node_modules`, and it ignores the repo's `CLAUDE.md`.

**In the chat that made the change.** Each level works without the next one:
1. **Copy reference.** Plain text with the MR, full SHA, file, line range, the code, and the git commands that show that
   version (`git fetch origin <sha>`, since the MR's own ref disappears). Works in any tool on any machine.
2. **Open in T3 Code.** T3's simple link, `t3code://new?pr=<MR URL>`, is refused for your hostname (read in its source). So you
   paste the thread's link once for each MR (*Copy thread* in T3 Code), and the app opens it with the reference and your question
   as an unsent draft. The whole link is kept under 2,000 characters. Opening one has not been tried. Finding the thread with `t3 thread list` over
   ssh was cut, since your SSH key asks for a passphrase.
3. **Claude CLI.** Copy `claude --from-pr <MR URL>`. Not tried with GitLab.

The app never sends to another chat by itself. That chat can write files, and the reference carries code you haven't
vetted.

## 6. Opening an MR must never run its code

Much of the code is unreviewed, so it is treated as hostile. What you will notice: some jumps are marked as guesses, and
downloading modules or installing packages is a button, never automatic. In tests, a planted repo got commands started
through plain `claude -p` (hooks, `.mcp.json`), Go (`toolchain` line, cgo), pnpm, typescript-language-server and PHPantom.

**One package, `proc`, starts every program,** from one table: program, variables let through, variables set. No other package
may import `os/exec`. The GitLab token reaches two child processes, through their environment, never their arguments or a file: `git` while it
clones or fetches, and `go mod download`, on a click, for modules that are kept on GitLab. Both send it to GitLab's own address only. Redirects to another server are refused. The rows that matter:

| Program | Rule |
|-|-|
| Go lookups, gopls | A Go that is new enough, first on `PATH`. `GOTOOLCHAIN=local CGO_ENABLED=0 GOPROXY=off GOENV=off GOFLAGS=`, plus `PATH`, `HOME` and the module cache's path |
| Go downloads, on a click | Your own `GOPROXY`, `GOPRIVATE` and SSH, read with `go env` outside the MR's folder, and GitLab's host counted as private. Otherwise private module names would go to the public proxy. For modules on GitLab, go and its git log in with the token (`GOAUTH` runs `granska goauth`), also where a rule of yours turns https into SSH |
| Every program on Windows | `SystemRoot`, `USERPROFILE`, `LOCALAPPDATA` and `TEMP` take the place of `HOME` |
| PHPantom | Empty `PATH`, and **`.phpantom.toml` is deleted from `head/` and `base/`**. A planted one ran its own commands without any file being opened. Without it, nothing ran |
| TypeScript | Empty `PATH`. Its "don't install types" setting did not stop it from starting `npm` |
| git clone and fetch | Your config and `HOME`, for proxies and certificates. The token as a header for the one server, and no other saved password |
| git checkout | None of your config, since a hook and a filter from it did run. Symlinks become text files. Long paths on |
| claude | `PATH`, `CLAUDE_CONFIG_DIR`, proxies and certificates. No API key from the environment, no GitLab token, and no updating itself |
| Opening a `t3code://` link | The system's own opener, with the link as its only argument |
| npm, pnpm, yarn, on a click | `--ignore-scripts`, and `--ignore-pnpmfile` for pnpm |

- **Guesses are said to be guesses.** gopls doesn't load files that use cgo, are for another OS, or need a build tag. They get
  matches by name, and *usages* adds those, marked. If the repo needs a newer Go than
  yours, the app offers to fetch it. Only the version number is taken from the repo's `go.mod`, never its `toolchain` line, and
  Go checks the download.
- **Missing Go modules make usages wrong, not only incomplete.** In a test, gopls said 0 where the answer was 1, with no error.
  So when a module is missing, the app says so beside every list of usages, and offers the download once for each question.
  What Go knows no place to get, such as generated code that isn't checked in, is named without the offer.
- **npm packages.** The repo's own workspace packages are always linked into `head/`, or a jump from one to another stops at
  the import line. Outside packages are linked one by one from a checkout you name in settings, if its lockfile matches.
  Linking a whole `node_modules` folder opened files from the wrong checkout. A package name that would place a link outside
  `node_modules` is refused.
- **Composer packages** work the same way, matched by `composer.lock`. Without `vendor/`, jumps into Laravel itself say that
  the package is missing. Not tested yet.
- Answers from the AI can't mark, comment or approve.

## 7. Budgets

| | Measured on the server | Measured on the laptop | Limit on the laptop |
|-|-|-|-|
| Start to first paint | 65 to 200 ms | 164 ms after the diff was made | 400 ms |
| Click on a downloaded MR to readable diff | 0.25 s for 300 files and 18,800 changed lines, colours 0.3 s later | not yet | 150 ms, 600 ms for 300 files |
| Frame, scrolling a 56,000-row diff | 0.05 ms average, 27 ms worst | 0.2 to 0.8 ms average, 3.4 ms worst | 2 ms average, 8 ms worst |
| Memory without language servers | 265 to 287 MB, of which an empty window is 184 | **344 to 372 MB**, of which an empty window is 315. Go's part is 21 to 33 | 400 MB, was 200 |
| gopls, settled | 0.4 to 0.6 GB | 0.3 to 0.4 GB | 700 MB |
| PHPantom, tsc | 0.14 GB, 0.2 to 0.3 GB | not yet, 0.12 GB | 400 MB each |
| **Everything while reviewing one Go MR, chat open** | about 1 GB, added up | not yet | **1.2 GB** |
| Idle CPU | 0.02% | 0.0% | 0.5% |

The laptop's window is over its memory limit, and not because of what granska keeps: an empty window has 262 MB of its own, 30
of it Go's. An MR of 25 files and 816 changed lines adds 22 MB, and scrolling through it 27 more. The rest isn't Direct3D, which gunim also starts on Windows: without it (`GUNIM_PRESENT=gl`) the empty window takes 311 MB
instead of 315. Most likely it is the OpenGL driver, which granska can't do without, so the limit went from 200 to 400 MB. Reading 300
files took 92 ms through git there, 1.9 s from a new checkout and 13 ms from the checkout again, probably because a virus
scanner looks at each file first. So **a diff's text is read through git, never from the checkout.**

The 27 ms frames came from colouring a 30,000-line file on the window's goroutine. That is now done in the background.
Servers start on the first ctrl+hover or jump, not when an MR opens, and stop after 5 idle minutes. With 6 GB free, that
matters more than speed.

## 8. Code layout

```
main.go              flags, calls app
internal/app         connects the parts. No decisions.
internal/model       MR, Project, Place, Thread: plain values
internal/probe       step 0's report. May import any part

  pure parts: no files, network or programs. Import only model
diff  mark  reference  filelink  logo

  parts that touch the world: import model, pure parts and proc, never each other
proc  gitlab  keyseal  store  repo (git, worktrees)  lsp  symbols  nodelinks  servers (fetches the language servers)  t3  claude

  flows: the work behind each screen, and the state it shows. Import model and pure parts. Never another flow
flow/home (the lists, syncing and the mark)  flow/review  flow/browse  flow/ask

  to move to gunim later: import only gunim and the standard library
codeview  tsx

  screens: import gunim, model, pure parts, codeview, tsx, ui/kit and the flow of the same name (code uses browse).
  Never each other
ui/kit  ui/start (first setup, settings)  ui/home  ui/review  ui/code  ui/project  ui/ask  ui/shell (the dock, and the only one that imports screens)
```

- A flow says what it needs from the world as a small interface, and `app` hands it the real part. So a change in `gitlab` or
  `lsp` doesn't rerun the tests of flows or screens.
- `model.Place` is a commit, path, line and column, or a file outside the repo (standard library, a Go module, a type
  file). Never a bare path on disk.
- Storage is JSON files, one per MR, written atomically. No database.
- One test (2 ms) checks the import rules, the size limit and the `os/exec` rule by reading the source.

## 9. Tests and CI

Two earlier apps show what went wrong. Not the number of tests: **in one, 87% of the tests take 21 s together and the other
13% take 515 s.** Those wait for real timers, start a server or browser each, or sit in one package that imports everything
and reruns in 85% of commits.

- **Limits:** 0.5 s per test, 10 s for all tests added up, 3,000 lines of code per package, and at most 1 line of test for
  every 2 lines of code (counted from 5,000 lines on; the two earlier apps have 0.87 and 1.11 for every 1). `make check`
  fails over them. Only you raise them.
- **No real clock in tests.** Timeouts run in `testing/synctest`. No sleeping, no polling.
- **Real git, yes** (13 commands in 17 ms). **Language servers, claude, GitLab, never** in normal tests: recorded messages instead.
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

**0. Skeleton and probe** (done). Repo, `make check`, rules. `granska probe <MR URL>`
runs on the laptop and prints a report:
- GitLab: version, scopes, fetch by SHA of an old merged MR. It changes nothing, except with `--write`, which tries the mark
  on an MR you name.
- Language servers: time and memory of tsc and PHPantom, and of gopls for a new repo, a new MR and one opened before. On
  your largest repos, and on one with Go in a subfolder.
- What is installed: git, Go, claude, T3, and whether git gets in to GitLab.
- Window: frame time and memory. Now done by `granska measure`, on a real MR.
- Windows: folder links, a 260-character path, deleting a worktree a server runs in, and that deleting an MR's folder
  leaves the packages it links to alone.

*Done when:* the report from your laptop is in, and the decisions in section 3 stand or have been changed.

**1. Read a merge request** (written, and first used on the laptop 2026-12-17). `granska <MR URL>` opens a real MR, open or merged: file list, coloured unified diff,
changed words, expandable context, viewed files, find in file, copy reference. A read token is asked for once.
`granska diff <repo> <base> <head>` does the same for any local repo.
*Done when:* you have read three real MRs in it, and a 300-file change meets section 7 on the laptop.

**2. Look around** (written; the Go part used on the laptop). Definition, usages, hover, back and forward, symbol and text search, for Go, TypeScript and PHP, from
added and removed lines, and on into dependencies. The tabs and the project tree.
*Done when:* from 20 places in one Go, one TypeScript and one PHP repo of yours, every jump lands right or says it is a guess. From here on it can
replace the detour through GoLand.

**3. GitLab** (written). Projects, Home, activity, threads shown in the diff, background sync.
*Done when:* you do a day of reviews without opening GitLab's diff page or GoLand.

**4. Mark as reviewed** (written). The mark, tested or not, the *merged, not reviewed* list, changed since your review.
*Done when:* the list is empty for one project, and the same on a second machine.

**5. Ask** (written). The chat panel, and *Open in T3 Code*.
*Done when:* you ask about a selection and follow a link in the answer without touching the mouse.

**6. Help** (written). A help window, opened with `F1`, `?` or a button on every screen. It has two parts: every shortcut, with those for the screen
you are on first and a field to filter them, and short how-tos: reviewing an MR from the list to the mark, looking things up, the
tabs, asking Claude, handing a question to a T3 Code thread, and what the token needs. The shortcuts are listed in one place in the code, which
the help and the buttons' tips both read, so the help can't fall behind.
*Done when:* you find out how to ask Claude about some lines from the app alone.

**7. Beyond reading** (written). Comments on lines, answers and resolving; approving open MRs; a definition between the lines;
callers and implementations. `make e2e` and the CI workflow.
*Done when:* you have answered a thread and approved an MR from granska on the real server.

**8. The first wishes** (written, from issue #1). Blame beside a file and its history; the current file shown and chosen
with a click; *Open* on a heading; a menu on tabs; a comment button by the line under the pointer; a Markdown preview;
Fable and the effort Claude puts in; gunim's installer, with signed updates from GitHub's releases.

**9. Issues** (written). A project's issues as a list, or as a board: one of its GitLab boards, with a lane for each
label, or granska's own by assignee or by milestone. A drag between lanes changes the label, person or milestone in
GitLab, a drag to *Closed* closes it, and a drag up or down changes GitLab's own order, which every board shares. A
label's lane is a list on the GitLab board; the others are kept on this computer, since GitLab has them only on paid
tiers. An issue opens beside the board, with its child items; tasks aren't on the board, as in GitLab.
Issues are created and edited where they show, beside the board or in their tab. What GitLab answers and shows afterwards is compared with what was
asked for, as it leaves changes out without an error, and the user is told. It asks again every 30 seconds, and waits as long as GitLab says when asked too often.
*Done when:* a card moved in granska is in the same place on GitLab's board, and on a colleague's granska.

**10. The second wishes** (written). An icon. Lists open on a double click. The main window is a dock: the projects
grouped as in GitLab at the left, and per project, tabs of tables of its merge requests, what happened, and its issues;
an issue opens in a tab with its comments. Tabs of the main window can be dragged out into windows of their own. Each
merge request opens in a window of its own. Right-click menus in the code, the diff, its gutter and the tables. A file's
history is a table: a commit, or several, open what they changed, every file, in a window of their own.
*Done when:* two merge requests and the issues of another project are open at once, each in its own window.

Not yet: tabs of a merge request's window dragged out into windows of their own.

Cut for good unless you miss it: completion and rename, merging, automatic AI review.

## 11. Risks

| Risk | How we find out early |
|-|-|
| The laptop's graphics driver takes a lot of memory. Speed is fine: 60 frames a second | `granska measure`, with an empty window first |
| 26 of the laptop's 32 GB are taken already | The 1.2 GB limit in section 7. Our own Go engine helps too |
| TypeScript 7 ignores `baseUrl`, so `import "components/Button"` stops at the import line (tested). `@/…` aliases work | `symbols` follows the import itself. About 100 lines, in step 2 |
| GitLab can't fetch an old merged SHA. Not tested on yours yet | Opening an old merged MR in step 1. Fallback: the API's diff |
| Windows: folder links, long paths, files locked by a running server | All passed on the laptop |
| Go modules take space on the laptop: 570 MB for one project in a test | They are only downloaded on a click |
| PHPantom is young (1.0 came out in November 2026) | Pinned version; the symbol index answers without it |
| claude changes its flags | Checked in a planted folder for each new version, and on every start |
| `codeview` grows into an editor | It stays read-only, and has the 3,000-line limit |

## 12. Still open

Answered on 2026-12-17: Windows with 32 GB, GitLab 19.6, one mail per reviewed MR is fine, TypeScript repos are mid-size, and git uses
the GitLab token instead of SSH.
Work goes on with the defaults in brackets.

1. May the Markdown in descriptions and answers use gunim's own view? It adds a module, goldmark, and makes the text selectable. [no, a small one of our own]
2. Are the PHP projects Laravel, and do they use Blade templates? [yes]
3. Does a tsconfig of yours use `baseUrl`? [no]
5. Do you want the limit of 1 line of test for every 2 lines of code enforced? [yes]
