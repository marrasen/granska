# The main window

On the left are the projects you follow, in folders for their GitLab groups. The + at the top follows another project. Double-click a project to open its merge requests, recent activity and issues in tabs. Right-click it to open just one of them, or to stop following it. *To review* shows the merge requests of all projects.

The tabs are tables. Click a column heading to sort by it. Right-click a row to open it in GitLab or copy its link. Tabs from several projects can be open at once: drag a tab to the edge of another to see them side by side, or out of the window to open it in a window of its own. Right-click a tab to close it, the others, or all of them.

# Recent activity

*Recent activity* on the left shows what happened in all your projects. Right-click a group or a project to see only that one's. The list has the newest. Switch to *Day*, *Week* or *Month* to look back in a calendar, as far as GitLab remembers, and use the arrows or pick a date to go to another time.

Choose whose activity to show: everyone's, your own, or one person's. *Me* in all projects also includes projects you don't follow, though GitLab may leave out merge requests there. With *Everyone*, each person has a colour. With one person, each project has.

In a day or a week, what someone did in a project without a longer break is one block. In a month, it's one line per day. Click it to see each thing with its time, and click one to open the merge request, the issue or the commit. Click a day's heading or number to see that day.

# Reviewing a merge request

Double-click one in a table, or select it and press `Enter`. It opens in a window of its own, so you can have several open at once. The first time you open a merge request from a project, granska clones the project, which may take a while. After that, opening is quick.

Read the diff. `n` goes to the next change. The file you're in has a coloured edge on its heading, and so does its row in *Changed files*. Click in a file to move into it. When you're done with a file, press `v`: the file collapses and you move on to the next one. *Open* on a file heading, or `o`, opens the whole file in a tab. If someone changes a file later, only that file is marked as unviewed again.

To comment on a line, hover over it and click the button next to its line number, or select lines and press `c`. `r` replies to the thread you're on.

Click *Mark as reviewed* when you've read everything. Check *Tested* first if you also tested it. This adds a comment and a reaction in GitLab, and also works on merged merge requests. If new commits are pushed after your review, the merge request comes back to the list, and *Since your review* shows only what's new.

The reviewed mark is for you. To approve an open merge request in GitLab, click the thumbs-up button next to it.

# Looking things up

Hold `Ctrl` and click a name to go to its declaration. On the declaration itself, you get its usages instead, just as with `u` on any name. Hover over a name to see what it is, or press `p` to peek at its code below the line without leaving.

`Shift+U` lists the functions that call this one. Press it again on one of those to see what calls that. `i` lists the implementations of an interface.

`Alt+Left` takes you back to where you came from, even if you've closed that tab.

When granska can only match by name, it says the result is a guess. Lookup works for Go, TypeScript, JavaScript and PHP.

# Files and tabs

Every file you open gets a tab. Drag a tab to the edge of a pane to split it, or press `s` to move the tab to the side. Right-click a tab to close it, the other tabs, the tabs to one side of it, or all of them. The project's files are in the *Project* tab on the left.

The next time you open the merge request, the tabs are as you left them.

In a file, `b` shows who last changed each line, when and why. Press `b` again to hide it. `h` lists the commits that changed the file. Double-click one to see everything that commit changed, in a window of its own. Select several to see what they changed together, from before the oldest to the newest.

Right-click in a file or the diff for what you can do there: look up a name, copy, comment, ask Claude, show blame or history. Right-click a line number while blame shows to see the commit that last changed the line.

In a Markdown file, `m` shows a rendered preview in a *Preview* tab beside it. The preview follows you to the next Markdown file you open. Click a link in it to go to a heading, open another file in the project, or open a web page. Drag its tab wherever you want it.

# Asking Claude about some lines

Select lines in the diff or in any file, and press `a`. Type your question and press `Enter`. With nothing selected in the diff, the question is about the whole change. Next to *Ask* you can choose the model (Sonnet, Opus, Fable or Haiku) and the effort. Higher effort takes longer and uses more of your plan.

Claude can read the code before and after the change, and nothing else. It can't change, mark or comment on anything. You can click the files and lines it mentions in an answer.

This uses the `claude` program on this computer, with your own login. Your questions and the code Claude reads are sent to Anthropic.

# Asking in the chat that created the change

In the *Ask* tab, type your question and open the menu next to *New conversation*. Choose *Ask in the T3 Code thread that created this*. The first time, granska asks for the thread's link, which you get in T3 Code with *Copy thread*. The question is added there as a draft. Nothing is sent until you send it.

For any other chat, select lines and press `y`. This copies the lines, their location, and the git commands to get that version.

# Token permissions

Create a *Fine-grained token* in GitLab. For the projects you review, it needs *Read* for Project, Merge request, Commit, Event and Work item, and *Code: Download*. For your user, it needs *User: Read* and *Event: Read*. That's enough for reading.

To mark merge requests as reviewed, and to create, edit and comment on issues, it also needs *Work item: Create, Update and Delete*. To comment and reply in merge requests, it needs *Merge request: Create*, and *Merge request: Update* to resolve threads. To approve, it needs *Merge request: Approve*. For issue boards, it needs *Label: Read* and *Member: Read*, and *Work item: Update* to move issues. It can't push or merge.

When you paste a token, granska shows which permissions are missing. When the token expires within two weeks, granska warns you, and *Create new token* opens GitLab's page with the same permissions already selected. Paste the new token in the settings (the gear at the top right).

You can change the token in the settings (the gear at the top right). It's stored on this computer, encrypted on Windows.

# Issues and boards

Double-click a project, or right-click it and choose *Open issues*. The issues are shown as a table, in the order of GitLab's
boards, or press *b* to show them as a board. Double-click an issue to read it and its comments. From the board it opens in a split to the right, and while it's open there, a click on another card shows that one instead. To open it in a tab of its own, right-click the card and choose *Open in new tab*. From the table, issues always open in their own tab, also with `Enter`.

An issue's child items are listed under its title. Double-click one to open it. The link above a child item's title goes back to its parent. Tasks aren't shown on the board, as in GitLab, but they are in the table.

*New issue* above the issues, or `n`, creates an issue. It opens beside the board, or in a tab from the table, and once it's created the issue takes its place. On a board, the + on a list creates it in that list. To edit an issue, click the pencil in it, right-click it and choose *Edit*, or press `e` on its row in the table. It is edited where it shows, in place of its comments. `Ctrl+Enter` saves, and *Cancel* or `Escape` goes back without saving, after asking if you changed anything. If you close the tab without saving, what you wrote is still there when you open the issue again, until you quit granska.

If a moved issue goes back, granska tells you what GitLab didn't save. GitLab ignores label, assignee and milestone changes from people who have the *Guest* role in the project.

Write a comment at the bottom of the issue, and press `Ctrl+Enter` to send it. Markdown works, and `@` suggests people to mention. Point at a comment to reply to it or react to it, or to edit or delete it if it's yours. New comments from others show up within a minute. A comment that couldn't be sent stays, marked in red, until you send it again or delete it.

A board can be one of the project's boards in GitLab, with a list for each of its labels, or a board by assignee or by
milestone. Drag a card to another list to give it that label, assignee or milestone, to *Closed* to close it, or up and
down to reorder it. The change is made in GitLab, so everyone's boards, including GitLab's own, show the same. granska
refreshes from GitLab every 30 seconds to pick up what others changed.

The + button adds a list. A label list is added to the board in GitLab, for everyone, and the eye button on a list
removes it again. Assignee and milestone lists are only stored on this computer. GitLab only supports assignee and
milestone lists on paid tiers, so granska provides them itself.
