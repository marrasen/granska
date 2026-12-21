# granska

A native app for reviewing GitLab merge requests. Read the diff, ctrl+click into the code, ask Claude about some lines, and
mark a merge request as reviewed by hand, also after it has merged. Built in Go on [gunim](https://github.com/marrasen/gunim).

"granska" is Swedish for "to review".

## What it does

- **A list you can empty.** Open and merged merge requests you haven't marked as reviewed, your own included. If new commits
  come after your mark, the merge request comes back, and *Since your review* shows only what is new.
- **Projects in tabs.** Your projects, grouped as in GitLab. Double-click one for its merge requests, recent activity and
  issues, the issues as a table or a board. Drag a tab out for a window of its own. Each merge request opens in its own window.
- **Look back in a calendar.** What you, someone else or everyone did in a project, a group or all projects, by day, week or
  month.
- **Go into the code from the diff.** Go to definition, usages, callers, implementations and hover, for Go, TypeScript,
  JavaScript and PHP. `Alt+Left` takes you back.
- **Files in tabs.** Every file opens at the merge request's own commit, in gunim's dock: drag tabs, split panes. Inline or
  side by side diff. Who changed each line, a file's history, and a Markdown preview that looks like GitHub's.
- **Comments, answers, resolving and approving,** without leaving the diff.
- **Read issues beside the board.** An issue opens in a split to the right, with its child items under its title.
- **Write issues.** Create and edit them in place, beside the board or in their tab, with labels, assignee and milestone.
- **Talk in issues.** Comment, reply, mention and react as in a chat, in the issue's tab.
- **Ask Claude** about selected lines, or put the question as a draft in the T3 Code thread that made the change.
- **Light.** It is made for a laptop where a full IDE is too heavy.

Code in a merge request is treated as hostile: opening one never runs its code, its build scripts or its tools.

Press `F1` or `?` in the app for the keys and how to use it.

## Getting it

Download the program for your system from [Releases](https://github.com/marrasen/granska/releases), as
`granska_0.5.0_windows_amd64.exe` or `granska_0.5.0_linux_amd64` (X11), and run it. It installs itself for you alone, with
no administrator, and offers to keep itself up to date. Updates are signed, and granska runs only those signed with its
own key. Then it asks for your GitLab's address and a token.

It needs `git`. Looking things up in Go needs Go, and asking needs the `claude` program, logged in. granska downloads
the TypeScript and PHP language servers itself the first time you need them, at fixed versions with checked sums.

Or build it with Go 1.27:

```sh
CGO_ENABLED=0 go build .
```

## The token

Use a fine-grained personal access token. For the projects you review it needs *Read* for Project, Merge request, Commit,
Event and Work item, and *Code: Download*. For yourself it needs *User: Read* and *Event: Read*. That is enough to read.

| To | It also needs |
| --- | --- |
| mark as reviewed | Work Item: Create, Update and Delete |
| create and edit issues, comment on them, edit and delete those comments, and react | Work Item: Create, Update and Delete |
| comment and answer on merge requests | Merge Request: Create |
| resolve threads | Merge Request: Update |
| approve | Merge Request: Approve |
| show the issue boards | Label: Read and Member: Read |
| move issues on a board | Work Item: Update, and Create and Delete to add and take away its lists |

granska tells you what a token you paste is missing, and two weeks before it runs out it offers *Create new token*, which opens
GitLab's page with everything ticked already. It can't push and can't merge. On Windows the token is sealed so only you, on that computer, can read it. On Linux it is a
file only you may read. It is only sent to your GitLab.

## Status

Early. Made for one self-hosted GitLab 19.6 on the Free tier, and used on Windows 11. On Linux it has only been tried against
a made-up GitLab. macOS is untested.
[PLAN.md](PLAN.md) has the design and what is left.

## Working on it

`make check` runs the tests, the linter and the cross builds. [CLAUDE.md](CLAUDE.md) has the rules the code keeps.

A tag as `v1.2.0` makes a release: the workflow builds the programs, signs their checksums with the repository's
`GUNIM_SIGN_KEY` secret, and publishes them.

## License

[Apache 2.0](LICENSE), like gunim.
