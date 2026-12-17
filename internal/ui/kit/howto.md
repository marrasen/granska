# Reviewing a merge request

Pick one in the list with a click or `Enter`. The first time you open one of a project, granska downloads the project, which may take a while. After that it is quick.

Read the diff. `n` goes to the next change. When you are done with a file, press `v`: the file folds, and you come to the next one. If somebody changes a file later, only that file is unviewed again.

Press *Mark as reviewed* when you have read it all. Tick *Tested* first if you also tried it. That writes a comment and a reaction in GitLab, and works on merged ones too. If new commits come after your mark, the merge request comes back in the list, and *Since your review* shows only what is new.

The mark is for you. To approve an open merge request in GitLab, press the thumb beside it.

# Looking things up

Hold `Ctrl` and click a name to go to where it is declared. At the declaration itself you get its usages instead, as you do with `u` on any name. Rest the pointer on a name to see what it is, or press `p` to see its code between the lines without leaving.

`Shift+U` lists the functions that call this one, and again on one of those, what calls that. `i` lists what implements an interface.

`Alt+Left` takes you back to the line you came from, also when you have closed its tab.

Where granska can only go by the name, it says that it is a guess. It works for Go, TypeScript, JavaScript and PHP.

# Files and tabs

Every file you open gets a tab. Drag a tab to the edge of a pane to split the pane, or press `s` to put the tab beside the others. The project's files are in the *Project* tab at the left.

Next time you open the merge request, the tabs stand as you left them.

# Asking Claude about some lines

Select the lines, in the diff or in any file, and press `a`. Type your question and press `Enter`. With nothing selected in the diff, the question is about the whole change.

Claude can read the code before and after the change, and nothing else. It can't change, mark or comment on anything. You can click on the files and lines it names in an answer.

This uses the `claude` program on this computer, with your own login. What you ask and the code it reads go to Anthropic.

# Asking in the chat that made the change

In the *Ask* tab, type your question and open the menu next to *Begin a new conversation*. Choose *Write it in the T3 Code thread that made this*. The first time, granska asks for the thread's link, which you get in T3 Code with *Copy thread*. The question is put there as a draft. Nothing is sent until you send it.

For any other chat, select some lines and press `y`. That copies the lines, where they are, and how to get that version with git.

# What the token may do

A fine-grained token needs *Read* for Project, Merge Request, Commit, Event, User and Work Item, and *Code: Download*. That is enough to read.

To mark merge requests as reviewed it also needs *Work Item: Create, Update and Delete*. To comment and answer it needs *Merge Request: Create*, and *Merge Request: Update* to resolve. To approve it needs *Merge Request: Approve*. What it lacks granska says when you try. It can't push, and can't merge.

Change the token with the gear above the list. It is kept sealed on this computer.
