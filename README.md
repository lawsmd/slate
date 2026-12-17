# slate

Working name. A rich-text editing block that runs inside a terminal application.

## Goal

A rectangle in a terminal UI where Markdown renders live as it is typed, the way Obsidian's
live preview does: syntax hides, headings are larger, code blocks have a tinted background,
a language selector and line numbers. Inside the rectangle the content does not have to
look like a terminal. Outside it, the host application draws its usual cells.

## How it works

1. A headless Chromium browser (Edge, Chrome, Chromium or Brave, driven over the DevTools
   protocol) runs a web editor.
2. The host forwards the keystrokes and mouse clicks that fall in the rectangle to that page.
3. After each change, slate captures the page's frame, encodes it as Sixel and writes it
   into the rectangle.

## Platforms

slate is developed and tested on Windows 11 in Windows Terminal 1.22 or later, alone and
inside Herdr. It builds for macOS and Linux and has not been run there. `PORTING.md` says
what is ready for those systems and what is left.

- The browser is the one `SLATE_BROWSER` names (a path, or a command on `PATH`), or else
  an installed Edge, Chrome, Chromium or Brave of version 120 or later.
  `SLATE_BROWSER_ARGS` adds switches to its command line.
- The terminal has to show Sixel images. A block asks the terminal, or the multiplexer's
  pane, whether it does. Where the answer is no, the block shows a notice in place of the
  editor and takes no keys. `SLATE_FORCE=1` draws all the same.

## Uses

- Markdown and text files, edited in place with `slate FILE`: notes, an Obsidian vault.
- Comments written in a host application and sent to a ticketing platform. The first host
  is tui-q, sending Jira comments as Atlassian Document Format.
- Colours and font set to match the terminal theme.

## Document model

slate keeps one document model and exports from it: Markdown for notes, Atlassian Document
Format for Jira. A code block with a language maps to the `codeBlock` node.

## Shape

A separate project under its own version control. Host applications import it. tui-q uses
it through a generic hook and holds none of slate's code.

## First test

Headless Edge, one editable page, Sixel written to a fixed rectangle in Windows Terminal
1.22 or later. Measure the delay between a keystroke and the redrawn frame. If typing feels
slow, the design does not work as planned.

Run it in Windows Terminal:

```
go run ./cmd/slate-bench            # 200 synthetic keystrokes per capture mode, then a table
go run ./cmd/slate-bench -manual    # type by hand; ctrl+c quits
```

Result on the development machine (Edge 157, Windows Terminal 1.24, an 80 by 24 cell
block of 800 by 480 pixels), from key event to the terminal's reply to a cursor position
request sent after the image:

| Mode | Median | 95th percentile |
| --- | --- | --- |
| screenshot per key, whole block redrawn | 46 ms | 61 ms |
| screenshot per key, changed rows redrawn | 30 ms | 43 ms |
| screencast, whole block redrawn | 29 ms | 32 ms |
| screencast, changed rows redrawn | 13 ms | 18 ms |

slate uses the last mode. The reply shows the terminal has read the image. It does not
show that the image is on screen, so judge the feel with `-manual`.

## Command line

```
go install github.com/lawsmd/slate/cmd/slate@latest   # puts slate on the PATH, in Go's bin directory
go install ./cmd/slate           # the same, from a clone
slate file.md                    # edit a file; ctrl+s saves, ctrl+q quits
slate file.md --browser          # edit the file in a browser tab; slate saves it
slate path/to/vault              # open an Obsidian vault, starting with the note search
slate comment -o out.json        # write a comment; ctrl+s writes it as ADF
slate shot -o out.png file.md    # render to a PNG without a terminal
slate mail letter.eml            # show a mail message; r shows its pictures on the web
slate shot -o out.png letter.eml # render a mail message to a PNG
```

`slate FILE` opens a Markdown file (`.md`, `.markdown`) or a text file (`.txt`). A path
with no file behind it starts an empty document, and the first `ctrl+s` makes the file.
Any other extension is refused with a message.

A picture in the file's own folder or a folder under it, such as `![map](img/map.png)`,
shows in the text, scaled down to the pane when it is wider. slate reads PNG, JPEG, GIF,
WebP and BMP files. A file open in a browser tab shows no pictures.

The editor fills the pane above one status line, in the terminal's own colours. A `.txt`
file is shown as typed: nothing in it is read as Markdown. `f1` lists the keys. `ctrl+q`
with unsaved changes asks for a second `ctrl+q`.

The file's name, without its extension, is the title above the text, as in Obsidian. A
click on it, or arrow up from the first line, puts the cursor there. Enter, arrow down or
leaving the title renames the file in its directory and keeps its extension. Escape keeps
the old name. slate refuses a name another file has and a name a file cannot have, and
says why in the status line. The rename changes the one file: links to it in other notes
stay as they were, except in an Obsidian vault (see "Obsidian vaults").

A save writes the text as typed, with the line endings the file had and its byte-order
mark if it had one. slate refuses to open a file that is not UTF-8, because a save would
damage it.

To open files from a file manager, name `slate` as the opener for those extensions and
have the file manager wait for it. For Yazi, in `yazi.toml`:

```toml
[opener]
slate = [
  { run = 'slate %s1', block = true, desc = "slate" },
]

[open]
prepend_rules = [
  { url = "*.{md,markdown,txt}", use = [ "slate", "edit", "reveal" ] },
]
```

With `SLATE_KEYLOG` set to a file path, `slate` writes there each key press as the
terminal reported it.

`slate FILE --browser` opens the file in a browser tab. The flag goes before or after the
file. slate serves the editor's page from `127.0.0.1` at a port the system picks, opens
the address in the default browser, and shows the address in the pane, from where it can
be copied into any other browser. In the pane `o` opens the browser again and `q` quits.

The tab has the terminal's colours and font, read as the terminal's editor reads them,
and it follows a change of theme. slate writes the file one second after the last change,
when the tab closes, and when the pane's program quits. `ctrl+s` in the tab writes it at
once. The tab's title is the file's name, with a dot before it while a change waits to be
written. The title above the text renames the file, as in the terminal.

slate reads the file again when another program changes it. A tab with no change of its
own shows the new text. Otherwise slate leaves the file as it is and the tab asks which
text to keep. One tab has the document at a time: a second tab on the address takes it,
and the first says so. When slate stops, the tab says so and takes no more input.

The address holds a random token and lasts until slate quits. The server answers this
machine only and refuses a request another site's page made, and the page's content
security policy lets it reach no server but its own. The document is listed by `slate ls`
like any other, and `slate edit` writes in it while a tab has it open. A note in an
Obsidian vault opens alone in the browser, without the vault's tabs, link completion or
pictures. Where standard output is not a terminal, slate prints the address, opens no
browser, and serves until it is interrupted.

`slate mail FILE.eml` shows a mail message as its sender designed it: HTML with CSS,
tables and the pictures that came with it, or plain text. The arrow keys, PageUp,
PageDown, Home, End and Space scroll. The message's pictures on the web are left out
until `r` is pressed, or from the start with `-remote`. A click on a link shows its
address in the status line, and Enter then opens it. `ctrl+q` quits. The mail viewer is
a block for a mail program to embed: [EMBEDDING.md](EMBEDDING.md) describes it under
"Showing an email".

## Obsidian vaults

A vault is a folder that holds a `.obsidian` folder. `slate FILE` on a note anywhere in a
vault opens the vault's app in place of the single-file editor, and `slate FOLDER` on a
vault's folder opens the app with the note search. `SLATE_VAULT=0` turns this off, and a
note then opens alone.

The app shows a row of tabs above the editor. Each tab is one note, with its own undo
history, cursor and scroll position. The note is read with the `obsidian` target (see
"Targets").

A click on a link, or `alt+enter` with the cursor in one, opens the note it names in a
tab, or shows the tab that already has it, and goes to the heading or block the link
names. slate finds the note as Obsidian does: by its name anywhere in the vault, or by
its path. A link to a note the vault lacks is drawn dimmed. Following it starts that note
where the vault's settings put new notes, and the first `ctrl+s` makes the file. A link
to a picture or another file opens it in the system's program for it. A web link opens in
the browser.

Typing `[[` lists the vault's notes, narrowed by what is typed after it, and `enter`
writes the shortest link to the chosen one. After `![[` the list holds pictures and other
files too.

An embedded picture such as `![[map.png]]` shows in the text, scaled to the pane, and
`![[map.png|300]]` shows it 300 pixels wide. slate reads PNG, JPEG, GIF, WebP and BMP
files. The embed's text shows again while the cursor is in it.

Renaming a note through its title also rewrites the links to it in the vault's other
notes when the vault's `alwaysUpdateLinks` setting is on ("Automatically update internal
links" in Obsidian). When it is off, the status line offers `alt+u` to do so. A note open
in a tab changes in its editor, where one undo takes the change back, and is saved again
if it had no unsaved changes. Every other note is rewritten on disk, with its line
endings kept. A note that changed on disk in the meantime is left alone and named in the
status line.

| Key | Action |
| --- | --- |
| `ctrl+s` | save the note |
| `ctrl+o` | open a note by name, or start one with a name no note has |
| `ctrl+f4` | close the tab; asks first when the note has unsaved changes |
| `ctrl+pgdn`, `ctrl+pgup` | next and previous tab |
| `alt+1` to `alt+9` | go to a tab by its place |
| `alt+enter` | follow the link the cursor is in |
| `ctrl+q` | quit; asks first when a note has unsaved changes |
| `f1` | list the keys |

With the mouse: a click on a tab shows it, a click on its `×` or a middle click closes it,
a drag moves it, and the wheel scrolls a row of tabs too wide for the pane. A note with
unsaved changes shows `●` in place of the `×`, and the mark under the mouse is drawn red.

`slate ls` lists every open tab, so `slate read` and `slate edit` work on any of them
from another program.

The app has no back and forward, does not reopen the tabs of the last session, and does
not reload a note that changed on disk while it was open. An embedded note
(`![[Note]]`) stays a link. Each open tab is a page in the headless browser and takes
about 40 MB of memory.

## Using slate from a host

A Bubble Tea v2 program embeds slate with one call, `bubble.Open`, and four methods of
the block it returns. [EMBEDDING.md](EMBEDDING.md) is the guide, and
`examples/embed/main.go` is a complete small host.

A host on another framework drives the editor directly:

```go
slate.Warm()                      // at startup: start the browser in the background
defer slate.Shutdown()

ed, err := slate.New(slate.Options{Markdown: text, Target: "jira", Mentions: searchUsers})
defer ed.Close()

ed.SetRect(col, row, cols, rows)  // terminal cells, counted from 1
ed.SetCellSize(w, h)              // pixels, from the terminal's reply to CSI 16 t
ed.Key(slate.Key{Name: "a"})      // also Mouse, Paste, Focus, SetTheme

<-ed.Updates()                    // the picture changed
os.Stdout.Write(ed.Draw())        // Sixel for the changed rows

md, _ := ed.Markdown(ctx)
out, _ := ed.Export(ctx, "")      // the document in its target's form
```

The host must leave the block's cells alone between draws: text written over a cell
erases the image there. After a popup over the block closes, or the screen is cleared,
call `ed.Invalidate()` and draw again. The `bubble` package does this bookkeeping.

### Calls and the browser

Every editor of a process is a page in one browser. The first `New` starts the browser
(about 0.8 s measured) unless `Warm` did so earlier; a second editor opens in about 0.3 s.
slate starts the browser with a proxy address that nothing listens on, and its pages
load nothing from the web. A picture reaches a page through the host: `Options.Assets`
for a document, and `Message.Part` and `ViewerOptions.Remote` for a mail message.

`Key`, `Mouse`, `Paste`, `PasteImage`, `Focus`, `SetRect`, `SetCellSize`, `SetTheme`, `SetRender`,
`SetTarget` and `SetMarkdown` return at once. slate sends them to the page in the order
they were called. `Markdown`, `Export`, `Edit`, `Snapshot`, `Tree`, `Copy`, `Cut` and
`Screenshot` wait for the page, after every call made before them, and take a context.

`ed.Events()` delivers `slate.Changed{Rev, Origin}` for each change of the document,
`slate.Failed{Op, Err}` when one of the calls that return nothing could not be carried
out, and `slate.Restarted` when the browser or the page stopped and slate opened a new
page with the same document, cursor, theme and place. `ed.Text()` returns the document and
its revision as the page last reported them, without asking the page.

`ed.Edit(ctx, slate.Edit{Old, New}, "name")` replaces one exact piece of text for a writer
other than the user. The change is one undo step, the user's cursor keeps its place, and
the new text is highlighted for four seconds.

## Herdr

Herdr shows an image that a pane writes as Kitty graphics, and passes no Sixel to the
outer terminal. Windows Terminal shows Sixel and no Kitty graphics. A slate block in a
Herdr pane on Windows Terminal is therefore drawn around Herdr. slate follows the latest
Herdr and was last tested on Herdr 0.9.5. After updating Herdr, run `go test ./herdr` in a
Herdr pane: it fails when Herdr no longer has a call, an event or a field slate uses.

1. A helper process attaches to the console of Herdr's client (`AttachConsole`), which is
   the Windows Terminal tab itself, and writes the Sixel there.
2. Herdr's socket API (`session.snapshot` and `events.subscribe` on the named pipe at
   `HERDR_SOCKET_PATH`) gives the pane's cells in Herdr's pane area and says whether the
   pane's tab is showing. Herdr counts those cells from the top left of the pane area,
   which leaves out the sidebar and the tab bar, and reports nowhere where the area
   starts. The helper reads the console's size and reports it to the host. slate takes the
   pane area to fill the bottom right of the terminal, with the sidebar to its left and the
   tab bar above, and adds the difference in size to the pane's cells.
3. Herdr rewrites only cells whose text changes, so pieces of the image stay in cells that
   are blank before and after a tab switch, a split or the editor's exit. slate reads the
   console's cells and writes a space over each blank one in the old rectangle.
4. With its default settings Herdr repaints every cell 50 to 60 ms after its window gets
   the keyboard focus back, and that removes the image. Before a whole image, slate writes
   a space with a blue foreground to each cell of the block. The image hides those cells,
   and the console keeps their colour until Herdr writes over them. The helper reads the
   cells every 4 ms, and every millisecond for 150 ms after the terminal's window comes to
   the front. When some have lost the colour and all of those are blank, the helper writes
   the last whole image again and slate follows with the current one. While any cell holds
   text, a popup covers the block, and slate waits for it to go. Before the host moves or
   covers the block, slate tells the helper to stop watching and to forget the image: the
   host's next frame blanks the cells the block leaves, and the helper would write the
   image there again. The watch starts again with the whole image at the new place.
5. slate sends the helper the whole image 250 ms after the last changed rows, so the image
   the helper writes after a wipe is the current one.
6. When the pane reports that it has the keyboard focus again, slate also writes the
   whole image 200 ms and one second later, for a loss the helper cannot see.

`bubble.Open` does this for a host. By hand it is:

```go
if herdr.Inside() {
    pane, err := herdr.Open()
    defer pane.Close()
    block.Through(bubble.Herdr(pane)) // block is a *bubble.Model
}
```

`bubble.Model` writes the image through a `bubble.Painter`. The default painter writes
through Bubble Tea, and `bubble.Herdr` is the painter for a Herdr pane.

### Other multiplexers

`bubble.Open` looks through a list of hosts (`bubble.Host`) for the one the program runs
in. slate's list holds Herdr, tmux and Zellij. In tmux and Zellij the image is written to
the pane like any other output, and the block asks the pane whether it shows Sixel: tmux
does when it was built with Sixel support and the terminal behind it shows Sixel. A
program that runs in another multiplexer writes a painter for it and adds a host before
the first `Open`:

```go
bubble.Register(bubble.Host{
    Name:   "mymux",
    Detect: func() bool { return os.Getenv("MYMUX") != "" },
    Open:   func() (bubble.Painter, error) { return newMymuxPainter() },
    Pane:   func() string { return os.Getenv("MYMUX_PANE") }, // shown by `slate ls`
    Mute:   true, // the pane answers no colour query
})
```

A host whose `Open` returns an error that wraps `bubble.ErrNoImage` is refused, unless
`SLATE_FORCE=1` is set. A painter that knows the image format of the screen it writes to
says so with a method `Format() func() graphics.Format`, and the block then asks the
terminal nothing.

A registered host is tried before slate's own. `bubble.Config.Painter` skips the search and
uses the painter it names. The model calls the painter's `Leave` before the host moves or
covers the block. A painter that writes the image again by itself after a wipe stops then,
until the next draw of kind `Placed`.

### Focus blink

Herdr's repaint on focus shows the block empty for one screen refresh on some returns to
the window: Herdr ends its frame, the terminal may paint, and the image follows about 6 ms
later. Herdr has a setting that turns the repaint off. In Herdr's `config.toml`:

```toml
[ui]
redraw_on_focus_gained = false
```

Apply it with `herdr server reload-config`. With the setting off, the image stays in
place when the window returns to the front and the block does not blink (measured: four
returns to the front, no wipe). Herdr uses the repaint to clear display
corruption left while the window was in the background, so with the setting off such
corruption stays until Herdr's next full redraw.

The helper is the host's own executable, started again with `SLATE_HERDR_HELPER` set. The
`herdr` package's `init` handles that, so the host needs no code for it.

A Herdr pane answers no colour query, so `bubble.Open` reads the colour scheme and font
from the settings of the terminal behind it, and reads them again every two seconds to
follow a change of scheme. The terminals slate can read are `bubble.Terminal` entries,
and a program adds one with `bubble.RegisterTerminal`. The one entry so far is Windows
Terminal, read from its `settings.json` with `slate.WindowsTerminalTheme()`. The scheme's blue, green, red and
the rest colour links, code syntax and callouts. Only schemes defined in `settings.json`
can be read: with one of Windows Terminal's built-in schemes slate keeps its defaults.

Limits found so far:

- Herdr has no call that reports the pixel size of a cell. slate uses 10 by 20 pixels,
  the cell Windows Terminal draws Sixel on at every font size, and does not ask the pane
  with `CSI 16 t`, whose answer is for the pane and not for the terminal behind Herdr.
  `SLATE_CELL=WxH` sets another size.
- With `redraw_on_focus_gained` on, the block is empty for about 6 ms after Herdr
  repaints on focus: 1 to 2 ms until the helper has seen the same cells twice, and about
  5 ms to write the image. Acting on the first look could put a write inside Herdr's
  output. Herdr wraps each frame in a synchronized update (`CSI ?2026`), which it ends
  itself, so slate cannot hold the terminal's painting across the gap.
- A Herdr layout with the sidebar on the right, or a bar below the pane area, would put
  the image in the wrong place.
- If Herdr repaints while a popup covers part of the block, the rest of the block stays
  empty until the popup closes.
- slate and Herdr write to the same console without coordination. A write from slate that
  falls inside one of Herdr's escape sequences would garble it. None was seen in testing.
- With two clients attached to one Herdr session, slate draws in the first it finds.

Set `SLATE_HERDR_LOG` to a file path and the helper writes there what it finds in the
marked cells: `marked`, `wiped`, or `covered` with the cell that holds text. It also
writes `draw` with the place of each whole image, `unwatch` when the host moves or covers
the block, and `erase`.

`cmd/slate-probe` holds the experiments behind this: `-pid` writes a test image to another
process's console, `-queries` lists what the current terminal answers, `-api` sends one
request to Herdr's socket, `-focus` tells Herdr its window lost the focus and got it back,
and `-cells` prints the characters and attributes the console holds.

## Targets

A target is where the document goes when it is written: a Jira comment, a Markdown file,
a text file. `Options.Target` names it. The target sets the Markdown extensions
the editor parses with, the defaults of the live view, and the export. The editor and the
export parse with the same extensions.

| Target | Export |
| --- | --- |
| `markdown` (default) | the Markdown text, `text/markdown` |
| `jira` | Atlassian Document Format, `application/json` |
| `text` | the text, `text/plain` |
| `obsidian` | the Markdown text, `text/markdown` |

`markdown` is GitHub-flavoured Markdown with front matter: a YAML block between `---`
lines at the very start of the document is one `Frontmatter` node, shown as typed in the
code font.

In every Markdown target a line of dashes is a rule, also straight under a line of text,
where CommonMark would make that text a heading. The `markdown` and `obsidian` exports
put an empty line above such a rule, so other readers draw a rule too. A line of `=`
under text is still a heading.

`obsidian` is `markdown` with Obsidian's additions. A wiki link (`[[Note]]`,
`[[Note|alias]]`, `[[Note#Heading]]`, `[[Note#^block]]`, `[[#Heading]]`) is drawn as a
link that shows its alias, or the note and the place in it as `Note > Heading`. An embed
(`![[file]]`) is drawn the same way, a `#tag` as a tag, and a block name (`^id` at the end
of a line) dimmed. The brackets show while the cursor is in the link. The text is saved
as typed, apart from the empty line above a rule. `Render.WikiLink: "raw"` turns the drawing off. What a link opens is the
host's business: see "Links" in `EMBEDDING.md`.

`text` is plain text. The editor reads none of it as Markdown, the Markdown keys do
nothing, and `ed.Tree` returns an empty tree.

`ed.Export(ctx, "")` returns the document in the editor's target's form, and
`ed.Export(ctx, "jira")` in a named one's. `ed.Import(ctx, body)` loads a document from
the target's form, such as a Jira comment fetched for editing, and returns the names of
what it had to leave out. For `jira` that is `media`, the attached images and files, which
Markdown has no form for. `ed.ADF(ctx)` is `Export` for `jira`.

A target also lists what it cannot carry as written. The editor underlines each such
stretch with a wavy line, and `ed.Unsupported(ctx)` returns them with what the export
makes of each. For `jira` these are images (sent as links, unless the host keeps them: see "Pasted images" in `EMBEDDING.md`) and HTML (sent as text).

### Adding a target

Write one file in `web/src/targets/` that exports a `Target` (see `index.ts` for the
interface and `markdown.ts` for the smallest one), add it to `targets` in `index.ts`, run
`npm run build` in `web/`, and rebuild the Go program. `export` receives the text and its
Lezer syntax tree.

A host can also write an export in Go. `ed.Tree(ctx)` returns the syntax tree as JSON with
byte offsets into the Markdown:

```json
{"markdown": "Hi *you*", "root": {"type": "Document", "from": 0, "to": 8, "children": [...]}}
```

## Link

Package `link` lets another program of the same user read and edit the documents open in
slate editors, so that a person and a language model can write one together. A `bubble`
host registers its editor when it starts. `SLATE_LINK=0` in the host's environment turns
that off for every editor of the host, and `bubble.Config.Private` for one.

```
slate ls                                   # the editors open on this machine
slate read [ID]                            # an editor's Markdown; -json adds revision, selection
                                           # and the text each writer last put in
slate edit -old TEXT -new TEXT [-by NAME] [-if-rev N] [ID]
slate edit -own -new-file draft.md -by NAME [-if-rev N] [ID]
slate watch [ID]                           # one line per change
```

`ID` may be left out while one editor is open. `edit` replaces text that occurs exactly
once, and without `-old` adds the new text at the end. The edit shows in the editor at
once, highlighted, and one undo removes it.

`slate guide` prints the steps a language model follows to write in an open document:
how to pick the editor, where to put the text, and what to do when an edit is refused. A
machine's instructions for its models need only say that slate exists and name that
command.

- `-new-file` and `-old-file` read the text from a file, or from standard input when
  given `-`. Use them for Markdown with quotes or backticks, and for text longer than a
  command line allows.
- `-own` replaces the text the writer named by `-by` last put in, as it stands now. Text
  the person typed inside that text goes with it; text typed before or after it stays.
  `slate read -json` lists each writer's text under `written`, so the writer can see what
  the person changed before it replaces it.
- `-if-rev N` refuses the edit unless the document is still at revision `N`, as
  `read -json` reported it. A writer that reads, then edits with the revision it read,
  cannot overwrite a change the person made in between.

The link can read and replace text and nothing else. It has no request that saves, sends
or submits a document, so a comment reaches Jira only when the person presses the host's
own key for that.

A host tells clients what a document is with `block.Describe("comment on PROJ-123",
map[string]string{"ticket": "PROJ-123"})`. `slate ls` shows the title, the fields, the
target, the host program, and the multiplexer and pane it runs in.

Each host listens on a Unix socket in `%LOCALAPPDATA%\slate\run` (the user's cache
directory on other systems) and writes a JSON file beside it that lists its editors. Each
request is one line of JSON on a new connection: `list`, `read`, `edit` or `watch`. Go
programs use `link.List`, `link.Read`, `link.Edit` and `link.Watch`. There is no MCP
server yet; an agent with a shell uses the commands above.

## Rendering styles

`Options.Render` sets a style per construct: `slate.Live` (syntax hides until the cursor
reaches it, as in Obsidian), `slate.Block` (a box or widget, as in Jira) or `slate.Raw`.
Code blocks and tables default to `Block`, everything else to `Live`.

In `Block` style a code block behaves as in Jira. Its fences never show and the cursor
cannot reach them: Down on the last line and Up on the first leave the block, adding an
empty line when the block ends or starts the document. Backspace in an empty block deletes
it. `ctrl+a` inside a block selects its text, and a second `ctrl+a` selects the whole
document. The language is chosen with `alt+l` or a click on the language label; text
pasted into a block with no language is named by `flourite` when it can tell.

In a list, Enter on an empty item ends the list on that line, and `shift+enter` adds a
line inside the item, so `shift+enter` then Enter starts the next item one blank line
down.

## Markdown and ADF

| Markdown | ADF |
| --- | --- |
| paragraphs, `#` headings, `>` quotes, `---` | `paragraph`, `heading`, `blockquote`, `rule` |
| `**`, `*`, `~~`, `` ` ``, `[text](url)` | `strong`, `em`, `strike`, `code`, `link` marks |
| `-` and `1.` lists | `bulletList`, `orderedList` |
| `- [ ]` and `- [x]` | `taskList`, `taskItem` |
| fenced code with a language | `codeBlock` with `language` |
| pipe tables | `table` |
| Obsidian callouts, `> [!info]` | `panel` |
| `[@Name](mention:accountId)` | `mention` |

A line break inside a paragraph exports as a `hardBreak`, because the editor shows it as
a new line.

The import reads the same table from right to left. It also keeps the text of an emoji,
a status, a date and a smart link, drops text colour and underline, and leaves out
attachments (`web/src/targets/jira-import.ts`).

## Layout

| Path | Contents |
| --- | --- |
| `slate.go`, `theme.go` | the `Editor` |
| `viewer.go` | the `Viewer`, which shows a mail message |
| `block.go`, `draw.go`, `input.go` | what an `Editor` and a `Viewer` share: the page, its frames, drawing, keys and the mouse |
| `mail/` | reads a mail message with its MIME parts for a `Viewer`, and fetches its pictures from the web |
| `pool.go` | the browser that a process's editors share |
| `wt.go` | colours and font from Windows Terminal's settings |
| `browser/` | finds and starts a Chromium browser, DevTools protocol over a pipe |
| `browser/browsertest/` | the check that tests which start a browser share |
| `graphics/` | the image formats a block can draw in; Sixel is the one there is |
| `sixel/` | colour quantiser and Sixel encoder |
| `bubble/` | Bubble Tea v2 adapter: `Open`, the block, its painters, the hosts and terminals it knows, `Show` for several editors in one block, `OpenViewer` for a mail message, and `OpenPicture` for a still picture |
| `clipboard/` | reads an image from the system clipboard, for `Editor.PasteImage` |
| `examples/embed/` | a small host with a comment box in a panel |
| `EMBEDDING.md` | how to put a block in another program |
| `link/` | reading and editing open editors from another program |
| `obsidian/` | an Obsidian vault on disk: finding it, resolving a link, searching notes, scaling a picture, rewriting links after a rename |
| `obsidian/tui/` | the vault's app: notes in tabs, started by `slate FILE` for a note in a vault |
| `internal/textfile/` | reading, saving and renaming a text file with its line endings kept |
| `internal/picture/` | decodes a picture and scales it to the width a page shows it at |
| `internal/launch/` | opens a file or an address in the system's program for it |
| `internal/serve/` | serves the editor's page to a browser tab on this machine and holds the tab's document, for `slate FILE --browser` |
| `testdata/mail/` | mail messages for the tests and for `slate mail` |
| `herdr/` | draws from inside a Herdr pane; the helper that writes around Herdr is for Windows |
| `PORTING.md` | what is ready for macOS and Linux, and what is left |
| `LICENSE` | the MIT licence slate is under |
| `THIRD-PARTY-NOTICES.md` | the licences of the packages built into the pages; `web/notices.mjs` writes it |
| `.github/workflows/test.yml` | the tests on Windows, Linux and macOS runners |
| `term/` | raw terminal access, used by the bench |
| `web/` | the editor page: CodeMirror 6, live preview |
| `web/src/targets/` | one file per downstream format |
| `web/src/mail/` | the mail viewer's page: the sanitiser, the CSS rewriter and plain-text layout |
| `web/dist/index.html`, `web/dist/mail.html` | the built pages, embedded in the Go package |
| `cmd/slate/` | the `slate` command: the file editor, the same file in a browser tab, the start of the vault's app, a demo comment box, the mail reader, and the `ls`, `read`, `edit` and `watch` commands |
| `cmd/slate-bench/` | latency test |
| `cmd/slate-probe/` | experiments for drawing under a multiplexer |

After changing anything under `web/src`, run `npm run build` in `web/` (or `go generate`)
and rebuild. Tests: `go test ./...` and `npm test` in `web/`.

## Known costs

- Every layer between the application and the screen must pass Sixel through. Windows
  Terminal panes do. tmux does only when built with Sixel support. A block asks its pane
  and shows a notice where the answer is no. Herdr does not pass Sixel, and on Windows
  slate writes around it (see "Herdr").
- Sixel is the one image format. Ghostty and kitty show Kitty graphics and no Sixel, and
  need a second `graphics.Format` (see `PORTING.md`).
- Text in the block is an image. Terminal selection, copy and search do not see it, so
  slate needs its own copy and paste.
- The browser cannot read the terminal's font or colours. They are configured or queried.
- Mouse clicks arrive per cell.
- A host that draws in cells (Bubble Tea) writes the image after each frame and needs
  special handling for anything drawn over the block.

## Licence

slate is under the MIT licence: see `LICENSE`. The built pages hold the code of other
packages, CodeMirror and DOMPurify among them. `THIRD-PARTY-NOTICES.md` lists them with
their licences.
