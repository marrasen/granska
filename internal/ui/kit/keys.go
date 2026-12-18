package kit

// Key is what some keys do. Everything that names a key to the user reads it here: the help window and the buttons' tips.
type Key struct{ Press, Does string }

// Tip is what a button that does the same says.
func (k Key) Tip() string { return k.Does + " (" + k.Press + ")" }

// The keys that buttons name too.
var (
	KeyHelp    = Key{"F1 or ?", "Help"}
	KeySync    = Key{"F5", "Ask GitLab again"}
	KeyBack    = Key{"Alt+Left", "Back to where you were"}
	KeyForward = Key{"Alt+Right", "Forward again"}
	KeyFile    = Key{"Ctrl+P", "Go to a file by its name"}
	KeyFind    = Key{"Ctrl+Shift+F", "Find in all files"}
	KeyProject = Key{"Alt+1", "The project's files"}
	KeyChanged = Key{"Alt+2", "The changed files"}
	KeyAbout   = Key{"Alt+5", "Description, commits and comments"}
	KeyChat    = Key{"Alt+6", "The conversation with Claude"}
	KeySides   = Key{"d", "Before and after side by side, or in one column"}
)

// Screen names a screen, for the help to begin with its keys.
type Screen string

// The screens.
const (
	Start  Screen = "start"
	List   Screen = "list"
	Review Screen = "review"
	Issues Screen = "issues"
)

// keys are all there are, by where they work.
var keys = []struct {
	where string
	on    Screen // or "" for every one
	keys  []Key
}{
	{"In the list of merge requests", List, []Key{
		{"Up or Down", "Go through the list"},
		{"Enter", "Open the merge request. A click does too"},
		{"/", "Filter, or paste a merge request's address"},
		KeySync,
	}},
	{"In the issues", Issues, []Key{
		{"Enter", "In the list, open the issue in GitLab. A click on a card does too"},
		{"/", "Filter the issues"},
		{"b", "The board, or the list"},
		{"Alt+Left", "Back to the merge requests"},
		KeySync,
	}},
	{"While reading a change", Review, []Key{
		{"n", "The next change"},
		{"Shift+N", "The change before"},
		{"v", "You have viewed this file: on to the next one"},
		{"j", "In the diff, the next file. In a file or a list, the next usage"},
		{"k", "The file or the usage before"},
		{"x", "Show the whole file in the diff"},
		{"o", "Open the file in a tab, or from there show the line in the diff"},
		{"h", "The commits that changed this file"},
		{"b", "In a file, who last changed each line, beside it. b again takes it away"},
		{"m", "In a Markdown file, show it as it reads, beside it"},
		KeySides,
		{"Ctrl+F", "Find in this file or diff"},
		{"y", "Copy a reference to the lines selected, for another chat"},
		{"c", "Comment in GitLab on the lines selected"},
		{"r", "Answer the thread at this line, or resolve it. A click on it does too"},
		{"a", "Ask Claude about the lines selected, or about the whole change"},
	}},
	{"On a name in the code", Review, []Key{
		{"Enter", "Go to where it is declared. Ctrl and a click does too"},
		{"p", "Show its declaration here, under the line. p again or Esc takes it away"},
		{"u", "List where it is used"},
		{"Shift+U", "List the functions that call it. In that list, those that call the one chosen"},
		{"Backspace", "In that list, go back to the calls before"},
		{"i", "List what fits this interface, or the interfaces that this type or method fits"},
	}},
	{"Getting about", Review, []Key{
		KeyBack,
		KeyForward,
		KeyFile,
		{"Ctrl+T", "Go to a function or a type by its name"},
		KeyFind,
		KeyProject,
		KeyChanged,
		{"Alt+3", "The usages"},
		{"Alt+4", "The search"},
		KeyAbout,
		KeyChat,
	}},
	{"Tabs", Review, []Key{
		{"s", "Put this tab beside the others, or back with them"},
		{"Ctrl+W", "Close the tab"},
		{"Ctrl+Page Up", "The tab to the left"},
		{"Ctrl+Page Down", "The tab to the right"},
		{"Ctrl+Tab", "The next pane"},
	}},
	{"Asking Claude", Review, []Key{
		{"Enter", "Send the question"},
		{"Shift+Enter", "Begin a new line"},
		{"Esc", "Ask about the whole change instead of the lines chosen"},
	}},
	{"Writing a comment", Review, []Key{
		{"Ctrl+Enter", "Send it"},
		{"Esc", "Not now. What you wrote is kept while the merge request is open"},
	}},
	{"Everywhere", "", []Key{
		KeyHelp,
		{"Ctrl++", "Larger"},
		{"Ctrl+-", "Smaller"},
		{"Ctrl+0", "The usual size"},
	}},
}
