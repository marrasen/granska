# Reviewing a merge request

Pick one in the list with a click or `Enter`. The first time you open one of a project, granska downloads the project, which may take a while. After that it is quick.

Read the diff. `n` goes to the next change. The file you are in has a coloured edge on its heading, and so does its line in *Changed files*. Click in a file to go into it. When you are done with it, press `v`: the file folds, and you come to the next one. *Open* on a heading, or `o`, opens the whole file in a tab. If somebody changes a file later, only that file is unviewed again.

To comment on a line, rest the pointer on it and click the button by its number, or select some lines and press `c`. `r` answers the thread you are on.

Press *Mark as reviewed* when you have read it all. Tick *Tested* first if you also tried it. That writes a comment and a reaction in GitLab, and works on merged ones too. If new commits come after your mark, the merge request comes back in the list, and *Since your review* shows only what is new.

The mark is for you. To approve an open merge request in GitLab, press the thumb beside it.

# Looking things up

Hold `Ctrl` and click a name to go to where it is declared. At the declaration itself you get its usages instead, as you do with `u` on any name. Rest the pointer on a name to see what it is, or press `p` to see its code between the lines without leaving.

`Shift+U` lists the functions that call this one, and again on one of those, what calls that. `i` lists what implements an interface.

`Alt+Left` takes you back to the line you came from, also when you have closed its tab.

Where granska can only go by the name, it says that it is a guess. It works for Go, TypeScript, JavaScript and PHP.

# Files and tabs

Every file you open gets a tab. Drag a tab to the edge of a pane to split the pane, or press `s` to put the tab beside the others. Right-click a tab to close it, the others, or those to one side of it. The project's files are in the *Project* tab at the left.

Next time you open the merge request, the tabs stand as you left them.

In a file, `b` shows beside each line who changed it last, when and why. Press `b` again to take it away. `h` lists the commits that changed the file. Click one to see it in GitLab.

In a Markdown file, `m` shows it as it reads in a *Preview* tab beside it. The preview follows you to the next Markdown file you read. Drag its tab where you want it.

# Asking Claude about some lines

Select the lines, in the diff or in any file, and press `a`. Type your question and press `Enter`. With nothing selected in the diff, the question is about the whole change. Beside *Ask* you choose who answers, Sonnet, Opus, Fable or Haiku, and how hard it thinks. More effort takes longer and uses more of your plan.

Claude can read the code before and after the change, and nothing else. It can't change, mark or comment on anything. You can click on the files and lines it names in an answer.

This uses the `claude` program on this computer, with your own login. What you ask and the code it reads go to Anthropic.

# Asking in the chat that made the change

In the *Ask* tab, type your question and open the menu next to *Begin a new conversation*. Choose *Write it in the T3 Code thread that made this*. The first time, granska asks for the thread's link, which you get in T3 Code with *Copy thread*. The question is put there as a draft. Nothing is sent until you send it.

For any other chat, select some lines and press `y`. That copies the lines, where they are, and how to get that version with git.

# What the token may do

Choose *Fine-grained token* in GitLab. For the projects you review it needs *Read* for Project, Merge request, Commit, Event and Work item, and *Code: Download*. For yourself it needs *User: Read* and *Event: Read*. That is enough to read.

To mark merge requests as reviewed it also needs *Work item: Create, Update and Delete*. To comment and answer it needs *Merge request: Create*, and *Merge request: Update* to resolve. To approve it needs *Merge request: Approve*. For the issue boards it needs *Label: Read* and *Member: Read*, and *Work item: Update* to move issues on them. It can't push, and can't merge.

When you paste a token, granska tells you what it is missing. When it runs out within two weeks, granska says so, and *Make a copy* opens GitLab's page with all of it ticked already. Paste the new token with the gear above the list.

Change the token with the gear above the list. It is kept sealed on this computer.

# The issues and their board

Choose a project in the list, and then the board button at the top. The issues show as a list in the order of GitLab's
boards, or with *b* as a board of lanes. Enter or a click opens an issue in GitLab.

A board can be one of the project's boards in GitLab, with a lane for each of its labels, or a board by assignee or by
milestone. Drag a card to another lane to give it that label, person or milestone, to *Closed* to close it, or up and
down to change its place. That is done in GitLab, so everybody's boards, and GitLab's own, show the same. granska asks
GitLab again every half minute, for what others moved.

The + button adds a lane. A label's lane is added to the board in GitLab, for everybody, and the eye on a lane takes it
off again. The lanes of people and milestones are only on this computer. A board in GitLab can have lanes of people
or milestones only on GitLab's paid tiers, so granska makes those itself.
