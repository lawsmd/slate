# Embedding slate in a Bubble Tea program

This is the guide for putting a slate editor inside another terminal application. It
assumes a Go program on Bubble Tea v2 (`charm.land/bubbletea/v2`). `examples/embed/main.go`
is a complete host in about 150 lines and follows this guide step by step.

## Division of work

slate gives the host a rectangle of cells and handles everything inside it: rendering,
the cursor, selection, typing, mouse clicks, copy and paste, undo, mention completion.

The host decides everything else:

- where the rectangle is and how big, and when that changes;
- which keys and mouse events the editor gets, and which the host keeps;
- any title, border, status line or help around the rectangle;
- when the text is read, saved as a draft, or sent, and in which format;
- whether other programs may read and edit the text through the link.

slate never saves or sends a document.

## Requirements

- Go, Bubble Tea v2, and `go get github.com/lawsmd/slate`. The editor page is embedded in
  the module. No Node.js is needed to use slate.
- A Chromium browser on the machine: Edge, Chrome, Chromium or Brave, version 120 or
  later. slate starts it headless. `SLATE_BROWSER` names one that slate does not find.
- A terminal that shows Sixel images: Windows Terminal 1.22 or later. Inside Herdr on
  Windows slate draws around Herdr, and `bubble.Open` sets that up.
- slate is tested on Windows. `PORTING.md` covers macOS and Linux.

## Opening a block

```go
slate.Warm()            // optional, at program start: starts the browser in the background
defer slate.Shutdown()  // with Warm: stops the browser at exit

block, err := bubble.Open(bubble.Config{
    Options: slate.Options{
        Target:   "jira",        // or "markdown", "obsidian", or "text"
        Markdown: draft,         // the initial text
        Mentions: searchUsers,   // optional: func(ctx, query) ([]slate.Mention, error)
    },
    Title: "comment on PROJ-123",                    // shown by `slate ls`
    Meta:  map[string]string{"ticket": "PROJ-123"},
})
defer block.Close()     // closes the editor too
ed := block.Editor()
```

`bubble.Open` detects Herdr, tmux and Zellij, and takes the terminal's colours and code
font. The block asks the terminal, or the multiplexer's pane, whether it shows Sixel.
Where it does not, the block shows a notice in its cells, takes no keys, and
`block.Notice()` returns the text; `SLATE_FORCE=1` draws all the same. A host needs
`slate.New`, `bubble.New` and `Through` only to do one of those differently. To draw in a multiplexer slate has no
painter for, write a `bubble.Painter` and add it with `bubble.Register` before the first
`Open`, or set `Config.Painter`. `README.md` shows how under "Other multiplexers".

The colours `Open` takes are the terminal's background, foreground and selection. In
Windows Terminal it also takes the scheme's blue for links and mentions, and the scheme's
colours for code syntax and callouts. A colour the host sets in `Options.Theme` wins over
the terminal's: set `Theme.Accent`, or a name such as `syn-keyword` in `Theme.Vars`, to
keep a fixed colour there.

`Options.Name` shows the document's name above the text as a title the user can edit. When
they do, `ed.Events()` delivers `slate.Named` with the new name, and the editor keeps
showing the old one until the host answers: rename what the name stands for, then call
`ed.SetName` with the new name, or with the old one to refuse. `cmd/slate/host.go` renames
a file this way. Leave `Name` empty for a block with no title, such as a comment box.

Without `Warm`, the first block takes about 0.8 s to open and later ones about 0.3 s.
With `Warm` at startup, a block opened a second later appears at once.

## Wiring the model

A block is not a `tea.Model`. The host calls four of its methods from its own model.

```go
func (m *model) Init() tea.Cmd { return m.block.Init() }

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
    switch msg := msg.(type) {
    case tea.WindowSizeMsg:
        // Place the block, and pass the message on: the block needs the window's size.
        return m, tea.Batch(m.block.SetRect(x, y, w, h), m.block.Update(msg))
    case tea.KeyPressMsg:
        if hostHandles(msg) {
            return m, nil
        }
    }
    return m, m.block.Update(msg) // everything the host does not consume
}
```

- `SetRect(x, y, w, h)` takes window cells counted from 0. Call it whenever the layout
  changes. It returns a command; return it from `Update`. The image follows 50 ms after
  the last call, so a block that moves with a scrolling host shows the host's blank cells
  until the scrolling stops.
- `View()` returns `h` rows of `w` spaces. Put them at the rectangle's place in the host's
  view. The host must not draw anything else in those cells: text written over a cell
  erases the image there.
- `Update(msg)` must receive every message the host does not consume. That includes
  messages the host does not know: the block's own messages arrive through the host's
  `Update`. A host that drops unknown messages shows a frozen or empty block. A block
  ignores the messages of another block, and of one that was closed.
- `Background()` returns the colour behind the text, once it is known. A host that draws
  the block's cells in it shows no other colour there before the image is written.
- The host's `tea.View` should set `MouseMode: tea.MouseModeCellMotion` for clicks and
  drags in the block, and `ReportFocus: true`.

## Keyboard focus

The editor types whatever keys the host passes to `Update`. To move the keyboard away
from the block, stop passing key presses and call `ed.Focus(false)`, which hides the
cursor. `ed.Focus(true)` shows it again.

The cursor blinks while the editor has focus: 600 ms shown, 600 ms hidden, and shown
again at each key press or click. `SteadyCursor` in `slate.Options`, which
`bubble.Config` embeds, turns the blink off.

The block uses these keys when it receives them: `ctrl+c` and `ctrl+x` (copy and cut to
the system clipboard), `ctrl+z` and `ctrl+y`, `ctrl+b`, `ctrl+i` and `ctrl+e` (bold,
italic, inline code), `alt+l` (choose a code block's language), `ctrl+a` (select a code
block's text, then everything), `shift+enter` (a new line inside a list item), `ctrl+backspace`, and
`tab` (indent). A host that uses one of them, such as `ctrl+c` to quit or `tab` to change
panel, must take it before the block does, as in the `switch` above.

Paste is the terminal's: `ctrl+v` makes the terminal send the clipboard as a
`tea.PasteMsg`, which the block inserts when the host passes it on.

## Popups over the block

When the host draws anything over the block's cells (a dialog, a menu, a help screen),
call `block.Cover(true)` and return its command. The block then stops drawing and takes
its image off the screen, so the host's text shows on blank cells. Call
`block.Cover(false)` when the popup closes; the block draws itself again.

## Reading the text, drafts and sending

```go
text, rev := ed.Text()              // the Markdown and its revision; does not wait
md, err := ed.Markdown(ctx)         // the Markdown, asked from the page
out, err := ed.Export(ctx, "jira")  // out.Body is ADF JSON, out.Mime "application/json"
ed.SetMarkdown(text)                // replace the document, for example with a draft
ed.Modified(); ed.MarkSaved()       // changed since the start or the last MarkSaved
```

Markdown is the editor's own format and loses nothing, so store drafts as Markdown and
convert to the destination's format only when sending.

`ed.Events()` is a channel. Read it in a command that the host starts again after each
event, as `examples/embed/main.go` does:

- `slate.Changed{Rev, Origin}` after every change. `Origin` is `"user"`, `"host"`, or the
  name another program gave through the link. This is the place to save a draft.
- `slate.Failed{Op, Err}` when a call that returns nothing could not be carried out.
- `slate.Restarted{}` when the browser stopped and slate opened the document again. The
  host has nothing to do; the text, cursor and place are restored.

## Editing an existing Jira comment

```go
block, _ := bubble.Open(bubble.Config{Options: slate.Options{Target: "jira"}})
left, err := block.Editor().Import(ctx, adfJSON) // the comment's body as Jira returned it
```

`Import` converts Atlassian Document Format to Markdown and loads it. `left` names what
the comment held that Markdown has no form for and the editor therefore does not show.
For Jira that is `"media"`: attached images and files. Sending the edited text back over
the original removes them, so warn the user when `left` is not empty.

Text colour and underline are dropped without a report. An emoji, a status lozenge, a
date and a smart link are kept as plain text or an ordinary link.

`ed.Unsupported(ctx)` lists what the current text holds that the target cannot carry
(for Jira: images, which are sent as links, and HTML, which is sent as text). The editor
underlines those stretches with a wavy line.

## Mentions

`Options.Mentions` is called with the text typed after `@`. Return the matching users as
`slate.Mention{ID, Name}`; for Jira, `ID` is the account ID. The editor stores a mention
as `[@Name](mention:accountId)` and the Jira export writes a `mention` node.

## Links

With `Options.Follow`, a click on a link and `alt+enter` with the cursor in one report
`slate.Followed` through `ed.Events()`, and the click leaves the cursor where it was. The
editor opens nothing itself. `Followed.Href` is the URL of a Markdown link, or for a wiki
link (`Wiki` set) the text before the divider, such as `Note#Heading`. `Embed` is set for
an embed or an image. The arrow keys still take the cursor into a link to edit it.

`ed.Reveal(ctx, anchor)` puts the cursor at a heading, or at the line that ends in
`^id` for the anchor `^id`, and scrolls it to the top of the block. It returns false when
the document has no such place.

The `obsidian` target has three more options for a host that knows where the notes are:

- `Options.Links` is called with the text typed after `[[`, and after `![[` with `embed`
  set. Return the choices as `slate.Link{Text, Name, Detail}`: `Name` and `Detail` show
  in the list, and `Text` is written between the brackets.
- `Options.Linked` is called with a link's target and says whether it names anything. A
  link to nothing is drawn dimmed. Call `ed.RefreshLinks()` when a file is made, renamed
  or deleted, and the editor asks again.
- `ed.Retarget(ctx, targets, origin)` rewrites the links whose target is a key of
  `targets` to its value, as one undo step, and returns how many it changed. A host
  calls it after it renames a note.

Package `obsidian` has what these need for a vault on disk: `Vault.Resolve`,
`Vault.Search`, `Vault.LinkTo` and `Vault.Rename`. `obsidian/tui/app.go` puts them
together.

## Pictures in a document

`Options.Assets` is called for each picture the document names: an embed such as
`![[map.png]]` in the `obsidian` target, and in any target an image with a relative path
such as `![map](map.png)`. It gets the name and the widest the editor can show the
picture, in pixels, and returns the picture's type and bytes. The editor keeps what it
is sent, so scale a large picture down to that width: `obsidian.Picture` does, and
`obsidian.Pictures` keeps what it made. With an error the embed stays a link. The editor
fetches no picture itself, and none from the web.

## The link

Every block is listed for other programs of the same user, so that a language model in
another pane can read the draft and propose text while the user watches:

```
slate ls
slate read -json ID
slate edit -new-file draft.md -if-rev 7 -by claude ID
slate edit -own -new-file draft2.md -if-rev 9 -by claude ID
```

An edit made this way shows in the editor at once, highlighted, and one undo removes it.
`-own` replaces what that writer last put in, with the user's changes inside it, and
`-if-rev` refuses the edit if the user has typed since the read. The README describes
both.
The link can read and replace text. It has no request that saves or sends.

`Config.Title` and `Config.Meta` are what `slate ls` shows, so give each block a title a
person or a model can pick it by. `Config.Private: true` keeps one block out of the link.
`SLATE_LINK=0` in the environment keeps all of them out.

## Several blocks

Each `bubble.Open` makes an independent editor, and all editors of a process share one
browser. Pass every unconsumed message to each block: a block acts on its own messages
only. One block on screen at a time is tested, including inside Herdr. Two blocks
visible at once inside Herdr are not tested: each would start its own helper process
writing to the same console. Close a block before opening the next, or keep one block
and give it several editors.

## One block, several editors

A host with tabs keeps one block and an editor for each tab:

```go
ed, err := block.NewEditor(slate.Options{Markdown: text, Target: "obsidian"})
cmd := block.Show(ed) // the block draws ed and sends it the keys from now on
```

`NewEditor` makes an editor with the block's size, cell size and colours. It takes about
0.3 s, so a host calls `block.EditorOptions(opts)` in `Update` and `slate.New` with the
result in a command. `Show` returns a command like the block's other calls. The editor
shown before keeps its text, cursor and undo history, and `Show` brings it back. Call
`Focus(false)` on an editor when it is hidden, which stops its cursor from blinking, and
close each editor from `NewEditor` yourself: `block.Close()` closes only the one `Open`
made. One painter, and inside Herdr one helper process, serves every editor.

## Still pictures

`bubble.OpenPicture` makes a block that shows an `image.Image`, drawn as the editor's
block is and with no browser behind it. It suits a host that shows the pictures of a
document beside the text it draws in cells.

```go
pic, err := bubble.OpenPicture(img, bubble.PictureConfig{Background: "#1e1e2e"})
w, h := pic.Fit(cols, rows)          // the cells it takes, scaled down to fit
cmd := pic.Show(whole, view)         // where it is, and where it may be drawn
```

- `Fit` never enlarges a picture. Its answer changes when the terminal reports the size
  of a cell, so ask again at each layout.
- `Show` takes the cells of the whole picture, which may reach outside the window, and
  the part of the window it may be drawn in. A host that scrolls gives the place the
  picture has scrolled to and the area of its scrolling column, and the block draws the
  rows in view.
- The host shows blank cells where the picture is, in a colour it uses nowhere else
  beside them. The cells a picture leaves then change, the host's renderer writes them
  again, and that clears the image from them.
- `Init`, `Update`, `Cover` and `Close` are wired as the editor block's are. A picture
  ignores another block's messages, so every block gets every unconsumed message.
- `Close` waits a moment inside Herdr while the image is removed. Close several pictures
  each in a goroutine of its own.
- Inside Herdr each picture starts a helper process of its own.

## Checklist

- `block.Init()` is returned from the host's `Init`.
- Every unconsumed message reaches `block.Update`, and its command is returned.
- `tea.WindowSizeMsg` reaches both `SetRect` and `block.Update`.
- Nothing but `block.View()` is drawn in the rectangle, except under `Cover(true)`.
- `block.Close()` runs before the program exits. Inside Herdr it removes the image.
- Host keys such as save and quit are taken before the block sees them.

## Troubleshooting

- The box holds a notice about Sixel: the terminal, or the multiplexer's pane, reported
  that it shows no Sixel images.
- The box is empty: the terminal shows no Sixel and did not say so, or the host draws
  over the cells, or messages do not reach `block.Update`.
- No browser is found: set `SLATE_BROWSER` to the path of a Chromium browser.
- A key does nothing: run `slate` with `SLATE_KEYLOG=keys.log` and read what the
  terminal reported for that key. Terminal settings can remap keys before slate sees them.
- Inside Herdr, set `SLATE_HERDR_LOG=herdr.log` to see where the image is drawn and when
  it is restored. `README.md` describes how the Herdr path works and its limits.
