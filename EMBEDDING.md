# Embedding slate in a Bubble Tea program

This is the guide for putting a slate editor inside another terminal application. It
assumes a Go program on Bubble Tea v2 (`charm.land/bubbletea/v2`). `examples/embed/main.go`
is a complete host in about 150 lines and follows this guide step by step.
"Showing an email" covers the block that shows a mail message.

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
`tea.PasteMsg`, which the block inserts when the host passes it on. A terminal pastes text
alone: for a clipboard that holds an image and no text, see "Pasted images" below.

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
(for Jira: images, which are sent as links unless the host keeps them, and HTML, which is
sent as text). The editor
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

## Pasted images

With `Options.StoreImage` set, the user can paste an image from the clipboard. A terminal
with nothing but an image to paste sends an empty `tea.PasteMsg` (Windows Terminal, GNOME
Terminal and Herdr do), and the block takes that, `ctrl+v` where the terminal passes it on,
and `alt+v` as the cue to read the system clipboard itself.

```go
StoreImage: func(ctx context.Context, mime string, data []byte) (string, error) {
    return drafts.Keep(mime, data) // the name of the file, such as "image-1.png"
},
Assets: func(ctx context.Context, name string, maxWidth int) (string, []byte, error) {
    return obsidian.Picture(drafts.Path(name), maxWidth)
},
```

The editor writes `![](image-1.png)` on a line of its own, or `![[image-1.png]]` in the
`obsidian` target, and draws the picture it gets from `Assets`. `slate.Failed` with the `Op`
`PasteImage` says that the clipboard holds no image (`clipboard.ErrNoImage`) or that
`StoreImage` returned an error. `ed.PasteImage()` does the same for a button of the host.

The editor checks no path: a program that edits the document through the link can name any
file in it, so `Assets` has to refuse a name outside the host's own folder.

In the `jira` export an image with a relative path is then a `media` node whose `id` is the
path. The host uploads the file to the issue and puts the ID of the file in Jira's media
store in the node before it sends the document. Jira shows media as a block, so an image in
a heading, a table or emphasis is still sent as a link.

Package `clipboard` reads the image: from Windows itself, with `wl-paste` or `xclip` on
Linux, and with `osascript` on macOS. The clipboard is the one of the machine the program
runs on. The Linux and macOS readers have not been tried on those systems.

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

## Showing an email

`bubble.OpenViewer` makes a block that shows one mail message at a time, read-only: HTML
with its CSS, tables and pictures, or plain text.

```go
fetcher := &mail.Fetcher{}
block, err := bubble.OpenViewer(bubble.ViewerConfig{
    ViewerOptions: slate.ViewerOptions{Remote: fetcher.Fetch}, // optional: pictures on the web
})
defer block.Close()        // closes the viewer too
v := block.Viewer()

msg, err := mail.Parse(r)  // a message as it arrived: headers and MIME parts
v.Show(msg.View())         // replaces the message shown
```

The block is wired as an editor's block is: `Init`, `Update`, `View`, `SetRect`, `Cover`
and `Close`, with every unconsumed message passed to `Update`. The checklist below holds
for it. `block.Editor()` returns nil while the block shows a viewer, and `slate ls` does
not list a viewer.

`cmd/slate/mail.go` is a complete host in about 300 lines. `slate mail FILE.eml` runs it,
and `slate shot -o out.png FILE.eml` renders a message to a PNG with no terminal. The
messages in `testdata/mail/` are fixtures for both. Gmail saves a real message as an
`.eml` file with "Download message".

### slate.Message

`Show` takes a `slate.Message`. `mail.Message.View()` makes one, and a host with its own
MIME parser fills one in itself:

| Field | Contents |
| --- | --- |
| `HTML` | the `text/html` body as the sender wrote it, in UTF-8. Empty shows `Text`. |
| `Text` | the `text/plain` body |
| `Flowed`, `DelSp` | the `format=flowed` and `delsp=yes` parameters of the plain body |
| `Part` | returns a picture that came with the message, by the Content-ID the HTML names in a `cid:` address |
| `Remote` | shows the message's pictures on the web from the start, for a sender the user trusts |

Plain text is drawn in the terminal's colours and font. Quoted lines are indented by
their depth with a rule at the left, addresses are links, and the signature after `-- `
is dimmed.

The viewer shows at most `slate.MaxMessage` bytes (8 MB) of a body and 400 pictures of
one message. `Loaded.Truncated` reports a body that was cut.

### Package mail

`mail.Parse` reads a message of up to 64 MB and 500 MIME parts. It decodes
quoted-printable and base64, converts each text part to UTF-8, and reads around what is
malformed. `mail.Message.Problems` lists what it read around. The fields a client shows
around the block:

- `Subject`, `From`, `To`, `Cc`, `Bcc`, `ReplyTo`, `Date`, `ID`, and `Header` for every
  other header field.
- `Parts`: the files and pictures of the message, each with `Name`, `Type`, `Data`,
  `Inline` and `Embedded`. A part with `Embedded` set is a picture the HTML shows. The
  others are the attachments to list.
- `HTML` and `Text`, for a search index or a quoted reply. `HTML` is as the sender wrote
  it: show it in a viewer and nowhere else.

Nothing in `slate` or `bubble` imports `mail`. A host that does not use it does not
link `enmime`.

### Events

`v.Events()` delivers these. Read it in a command, as `cmd/slate/mail.go` does in
`waitEvent`.

| Event | Meaning |
| --- | --- |
| `slate.Loaded` | The message is on screen with every picture it may show. `Blocked` counts the pictures on the web that were left out, `Failed` the pictures that could not be read, and `Background` is the colour behind the message. Reported again after `LoadRemote`. |
| `slate.Followed` | The user clicked a link. `Href` is its address and `Text` its text. The viewer opens nothing. |
| `slate.Hovered` | The mouse is over a link to `Href`, or has left it when `Href` is empty. |
| `slate.Scrolled` | The view is `View` pixels of a message `Height` tall, from `Top` down. |
| `slate.Blocked` | The browser tried to load `URL` and was stopped. A host can ignore it. |
| `slate.Restarted` | The browser stopped and was started again. A message that was on screen is shown again. |
| `slate.Failed` | With `Op` `"show"`, the message brought its page down or was not drawn within 20 seconds, and the block is empty. With `Op` `"restart"`, the viewer is of no further use. |

A link's text can misstate its address. Show `Hovered.Href` in a status line, and ask
before opening `Followed.Href`: `cmd/slate/mail.go` opens `http`, `https` and `mailto`
addresses after a second key press and refuses every other scheme.

### Keys and the mouse

The viewer scrolls on the arrow keys, PageUp, PageDown, Home, End, Space and
Shift+Space. Ctrl+A selects the whole message, and the block copies the selection to the
clipboard on Ctrl+C. The viewer ignores every other key and every paste. A host takes
its own keys (reply, archive, next message) in its `Update` and passes on the rest.

The wheel scrolls, a drag selects text, and a click on a link reports `Followed`. For
`Hovered`, the host's `tea.View` needs `MouseMode: tea.MouseModeAllMotion`. With
`tea.MouseModeCellMotion` a terminal reports the mouse only while a button is held.

A terminal reports the mouse by the cell, and the viewer places it at the middle of that
cell. A link in the small type of a footer is lower than a cell, and the middle of its
cell is often between two lines. When the middle is on no link, the viewer takes the
link nearest to it inside the same cell, for `Hovered` and for a click alike. Where two
such links share a cell, `Hovered.Href` says which one a click would follow. The viewer
learns the size of a cell from `ViewerOptions` and from `SetCellSize`, which `bubble`
calls.

`v.Text(ctx)` returns the message's text as shown, and `v.Copy(ctx)` the selected text.
`v.Links(ctx)` returns the links of the message in its order, each an `Anchor` with the
address and the text the link shows. A host uses it to find a link without a click, such
as the one that leaves a mailing list. The sender wrote both fields: show the address,
and treat the text as a claim about it.

### Pictures on the web

A picture on the web tells its server that the message was opened, when, and from which
address. The viewer leaves such pictures out until the host allows them for the message
shown:

- `Loaded.Blocked` is the number left out. A dashed outline marks the place of each
  `img` among them.
- `v.LoadRemote()` shows them for the message on screen. The next `Show` starts with
  them left out again.
- `Message.Remote` shows them from the start.
- `ViewerOptions.Remote` does the fetching. With nil the viewer shows no picture from
  the web. `mail.Fetcher` sends no cookie and no `Referer`, limits the time and size of
  a fetch, and refuses an address of this machine or of a private network.

A picture one pixel large is removed and never fetched.

### Untrusted content

The viewer treats a message as untrusted:

- It removes scripts, frames, forms, event handlers and media before the message is
  shown, and shows the message in a frame that runs no script.
- The browser loads nothing for a message. The page's content policy allows only
  pictures the page already holds, and slate fails every request the browser still
  makes. slate also starts the browser with a proxy address that nothing listens on,
  which holds for the editors of the same process too. An editor loads nothing from the
  web either.
- Go decodes each picture, scales it to the block's width and sends the page one still
  frame. An animated GIF shows its first frame.
- CSS animations, transitions and `position: fixed` are taken out. A message that moved
  would make the block draw without end.

### Colours and size

An HTML message is shown in its own colours, on white unless it sets a background.
`block.Background()` returns the colour behind the message once `Loaded` has arrived.
Read it then and paint the cells around the block to match.

A message's sizes follow the terminal's text size. `ViewerOptions.Zoom` and `v.SetZoom`
scale it further. A message wider than the block is shrunk to fit, to 60% at most, and
past that the block shows its left part.

### A message and a reply in one block

One block can hold the message and the editor for the reply:

```go
ed, err := block.NewEditor(slate.Options{Target: "markdown", Markdown: quoted})
cmd := block.Show(ed)        // the block draws the editor
cmd = block.ShowViewer(v)    // and the message again
```

`block.NewViewer(opts)` makes a second viewer with the block's size and colours, and
`block.ViewerOptions(opts)` fills in those fields for a `slate.NewViewer` called in a
command. The host closes what it made with `NewEditor` and `NewViewer`. `block.Close()`
closes the viewer that `OpenViewer` made. One viewer is enough for a client that shows
one message at a time: call `Show` for each message the user selects.

### Not built yet

- A dark mode for HTML mail. A message with a white background stays white in a dark
  terminal.
- Photographs show bands of colour: the Sixel encoder picks 256 colours for each region
  it draws and does not dither.
- Collapsing quoted replies, searching in a message, moving between links with the
  keyboard, and scrolling sideways.
- Calendar invitations, S/MIME and PGP, and `winmail.dat`. `mail.Parse` lists these as
  parts and reads nothing in them.
- An entry for an open message in `slate ls` and `slate read`.
- Converting a reply written in the editor to HTML for sending.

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
