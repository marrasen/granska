package kit

// Key is what some keys do. Everything that names a key to the user reads it here: the help window and the buttons' tips.
type Key struct{ Press, Does string }

// Tip is what a button that does the same says.
func (k Key) Tip() string { return k.Does + " (" + k.Press + ")" }

// The keys that buttons name too.
var (
	KeyHelp    = Key{"F1 or ?", "Help"}
	KeySync    = Key{"F5", "Refresh"}
	KeyBack    = Key{"Alt+Left", "Go back"}
	KeyForward = Key{"Alt+Right", "Go forward"}
	KeyFile    = Key{"Ctrl+P", "Go to file"}
	KeyFind    = Key{"Ctrl+Shift+F", "Find in all files"}
	KeyProject = Key{"Alt+1", "Show project files"}
	KeyChanged = Key{"Alt+2", "Show changed files"}
	KeyAbout   = Key{"Alt+5", "Show overview (description, commits and comments)"}
	KeyChat    = Key{"Alt+6", "Show Claude chat"}
	KeySides   = Key{"d", "Switch between side-by-side and inline diff"}
)

// Screen names a screen, for the help to begin with its keys.
type Screen string

// The screens.
const (
	Start  Screen = "start"
	List   Screen = "list"
	Review Screen = "review"
)

// keys are all there are, by where they work.
var keys = []struct {
	where string
	on    Screen // or "" for every one
	keys  []Key
}{
	{"Projects", List, []Key{
		{"Double-click", "Open the project's merge requests, recent activity and issues in tabs"},
		{"Right-click", "Open one of them, or stop following the project"},
	}},
	{"Merge requests and recent activity", List, []Key{
		{"Up or Down", "Move through the table"},
		{"Enter", "Open the merge request in a window of its own (or double-click it)"},
		{"Right-click", "Open in GitLab, copy the link or branch name, or hide merged ones"},
		{"Ctrl+C", "Copy the link of the selected rows"},
		{"/", "Filter, or paste a merge request URL"},
		KeySync,
	}},
	{"Recent activity in a calendar", List, []Key{
		{"v", "Switch between list, day, week and month"},
		{"Page Up", "Earlier: the previous day, week or month"},
		{"Page Down", "Later"},
		{"Home", "Today"},
		{"Arrows", "Move between the blocks, once one is selected"},
		{"Enter", "List what the selected block holds (or click it)"},
	}},
	{"Issues", List, []Key{
		{"Enter", "Open the selected issue in a tab (or double-click it)"},
		{"Double-click a card", "Open the issue beside the board"},
		{"n", "Create an issue"},
		{"e", "Edit the selected issue in its tab (or right-click it or its card)"},
		{"Ctrl+Enter", "Save the issue you are editing"},
		{"/", "Filter issues"},
		{"b", "Switch between board and list"},
	}},
	{"Tabs", List, []Key{
		{"Ctrl+W", "Close tab"},
		{"Ctrl+Page Up", "Previous tab"},
		{"Ctrl+Page Down", "Next tab"},
		{"Drag a tab", "Move it beside another, or out of the window to open it in a new window"},
	}},
	{"Reviewing", Review, []Key{
		{"n", "Next change"},
		{"Shift+N", "Previous change"},
		{"v", "Mark the file as viewed and go to the next one"},
		{"j", "Next file in the diff, or next usage in a file or list"},
		{"k", "Previous file or usage"},
		{"x", "Show the whole file in the diff"},
		{"o", "Open the file in a tab, or from a tab, show the line in the diff"},
		{"h", "Show the commits that changed this file"},
		{"b", "In a file, show who last changed each line. Press b again to hide it"},
		{"m", "In a Markdown file, show a preview beside it"},
		KeySides,
		{"Ctrl+F", "Find in this file or diff"},
		{"y", "Copy a reference to the selected lines, to paste in another chat"},
		{"c", "Comment on the selected lines in GitLab"},
		{"r", "Reply to or resolve the thread at this line (or click it)"},
		{"a", "Ask Claude about the selected lines, or about the whole change"},
	}},
	{"On a name in the code", Review, []Key{
		{"Enter", "Go to the declaration (or Ctrl+click)"},
		{"p", "Peek the declaration below the line. Press p again or Esc to close it"},
		{"u", "Find usages"},
		{"Shift+U", "Find callers. In that list, find the callers of the selected one"},
		{"Backspace", "In that list, go back to the previous callers"},
		{"i", "Find implementations of this interface, or the interfaces this type or method implements"},
	}},
	{"Navigation", Review, []Key{
		KeyBack,
		KeyForward,
		KeyFile,
		{"Ctrl+T", "Go to symbol"},
		KeyFind,
		KeyProject,
		KeyChanged,
		{"Alt+3", "Show usages"},
		{"Alt+4", "Show search"},
		KeyAbout,
		KeyChat,
	}},
	{"Tabs", Review, []Key{
		{"s", "Move this tab to the side, or back with the others"},
		{"Ctrl+W", "Close tab"},
		{"Ctrl+Page Up", "Previous tab"},
		{"Ctrl+Page Down", "Next tab"},
		{"Ctrl+Tab", "Next pane"},
	}},
	{"Asking Claude", Review, []Key{
		{"Enter", "Send question"},
		{"Shift+Enter", "New line"},
		{"Esc", "Ask about the whole change instead of the selected lines"},
	}},
	{"Writing a comment", Review, []Key{
		{"Ctrl+Enter", "Send"},
		{"Esc", "Close. Your text is kept while the merge request is open"},
	}},
	{"Everywhere", "", []Key{
		KeyHelp,
		{"Ctrl++", "Zoom in"},
		{"Ctrl+-", "Zoom out"},
		{"Ctrl+0", "Reset zoom"},
	}},
}
