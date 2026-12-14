# Porting slate to macOS and Linux

slate runs and is tested on Windows 11, in Windows Terminal, alone and inside Herdr. It
builds for macOS and Linux and has not run on either. This file is for whoever brings it
up on one of those systems: what is ready, what is left, and the file each piece goes in.

## State on each system

| | Windows | macOS | Linux |
| --- | --- | --- | --- |
| `go build ./...`, `go vet ./...` | passes | passes (cross-compiled) | passes (cross-compiled) |
| Tests | pass | not run | not run |
| Browser found | Edge, Chrome | list written, not checked | list written, not checked |
| Image on screen | Sixel in Windows Terminal | nothing checked | nothing checked |
| Inside Herdr | draws around Herdr | starts; shows what the pane passes | starts; shows what the pane passes |
| Terminal's colours and font | Windows Terminal | background and foreground only | background and foreground only |

## First run on a new machine

```
go vet ./...
SLATE_REQUIRE_BROWSER=1 go test ./...
go run ./cmd/slate shot -o out.png testdata/sample.md
go run ./cmd/slate-bench
go run ./cmd/slate testdata/sample.md
```

- `SLATE_REQUIRE_BROWSER=1` makes a browser that is not found fail the tests. Without it
  they skip, and a broken search looks like a pass.
- `slate shot` renders to a PNG with no terminal. It shows the fonts the page got.
- `slate-bench` prints whether the terminal reports Sixel and measures the delay from a
  key to the redrawn frame.
- `SLATE_KEYS=x SLATE_TRACE=trace.json slate note.md` types `x`, saves and quits. The
  trace holds the terminal's device attributes, the cell size, the number of draws, the
  image format and the notice, if the block showed one. Use a scratch file: the test
  saves it.

`.github/workflows/test.yml` runs the tests on Windows, Linux and macOS runners. The
Linux and macOS test steps report failures and do not fail the run. Set `ported: true`
for a system in that file when its tests pass.

## Seams

| Need | Where | State |
| --- | --- | --- |
| Find the browser | `candidates` and `commands` in `browser/find.go` | macOS and Linux lists unchecked |
| Start the browser | `startWithPipes`, `alive` in `browser/launch_other.go` | never run |
| Image format | `graphics.Format`; `slate.Options.Format`, `Editor.SetFormat`, `Editor.Clear` | Sixel only |
| Ask what the terminal shows | `asksImages`, `noImage`, `Model.attributes` in `bubble/bubble.go` | asks for Sixel |
| Multiplexer | `bubble.Host`, `bubble.Painter`, `bubble.Register` in `bubble/host.go`, `bubble/painter.go` | Herdr; tmux and Zellij draw in place |
| Terminal's colours and font | `bubble.Terminal`, `bubble.RegisterTerminal` in `bubble/terminal.go` | Windows Terminal |
| Write to the terminal behind Herdr | `startHelper`, `outerCell`, `dial` in `herdr/herdr_other.go` | returns `herdr.ErrUnsupported` |
| Pane in `slate ls` | `Host.Pane`, `link.SetPlace` | Herdr, tmux, Zellij |

## Browser

`browser.Find` takes `SLATE_BROWSER` first (a path, or a command on `PATH`), then the
install paths in `candidates`, then the names in `commands`. `browser/find_test.go` runs
all three systems' lists on any machine. When a machine's browser is not found, add its
path or name there and a case to the test.

`SLATE_BROWSER_ARGS` adds switches, separated by spaces. A container, or a Linux machine
that denies Chrome its sandbox, needs `--no-sandbox`.

`Launch` refuses a Chromium older than 120, the version `web/build.mjs` builds the page
for.

The debugging pipe on Unix is file descriptors 3 and 4 of the browser
(`browser/launch_other.go`). That code has never run.

## Keys

CodeMirror gives a browser on a Mac the Mac's keys: Cmd where other systems have Ctrl,
and Ctrl+A, Ctrl+B, Ctrl+E for cursor movement. A terminal has no Cmd key to send.
`web/src/platform.ts` sets `navigator.platform` to `"Win32"` before CodeMirror loads, and
`TestCtrlKeysOnAMac` (`key_test.go`) checks it with a browser told to report a Mac. A
real Mac may still differ: the test cannot show what macOS itself does with a Ctrl key
that the DevTools protocol sends.

The page that `slate FILE --browser` serves to a browser tab leaves the platform as it
is: its keys come from that browser, and a Mac there has Cmd.

The `alt+` keys (`alt+l`, `alt+enter`, `alt+1` to `alt+9`) reach slate on a Mac only when
the terminal sends Option as Meta. Terminal.app and iTerm2 have a setting for it, and
Ghostty has `macos-option-as-alt`.

Copy and cut use OSC 52 (`tea.SetClipboard` in `bubble/bubble.go`). Terminal.app ignores
it and iTerm2 has it off by default. slate has no `pbcopy`, `wl-copy` or `xclip` path.

## Kitty graphics

Ghostty and kitty show Kitty graphics and no Sixel. They need a second `graphics.Format`,
in `graphics/kitty.go`.

- A Kitty image lies over the cells until the program deletes it, and text written to a
  cell leaves it there. `InCells` returns false for such a format and `Clear` returns the
  delete sequence.
- `bubble.Model` does not call `Editor.Clear` yet. With Sixel the host's next frame
  writes text over the cells and the image goes. A format that is not in the cells needs
  the call wherever the block leaves its place: `Model.Close`, `Cover(true)`, `moved`,
  `SetRect` and `Show` in `bubble/bubble.go`, and `hide` and `Close` in
  `bubble/picture.go`.
- `Editor.Draw` (`draw.go`) writes each run of changed cell rows as one image at the
  cursor. In Kitty graphics those images pile up unless each replaces the one before.
  `Draw` passes the cells an image covers so that the format can give images IDs by row
  and replace or delete the ones a new image covers.
- To ask a terminal whether it shows Kitty graphics, send
  `ESC _ G i=31,s=1,v=1,a=q,t=d,f=24;AAAA ESC \` and then the device attributes request.
  A terminal that knows the protocol answers the first before the second. Bubble Tea
  delivers the answer as `uv.KittyGraphicsEvent`. The request goes beside
  `requestAttributes` in `Model.Init`, and the answer is handled beside
  `uv.PrimaryDeviceAttributesEvent` in `Model.Update`.
- When the answer comes, set `Model.format`, call `SetFormat` on the editor shown, and
  give the format to editors shown later (`Model.dress`). `noImage` then has to pass a
  terminal that shows Kitty graphics and no Sixel.
- `graphics.Format` has one implementation. Change the interface where Kitty graphics
  needs something else.

## Herdr

Herdr answers no colour query and passes no Sixel. On Windows a helper process attaches
to the console of Herdr's client and writes the image there (`herdr/herdr_windows.go`,
and the README's "Herdr" section).

On macOS and Linux `herdr.Open` returns `herdr.ErrUnsupported`. The Herdr host in
`bubble/host.go` then gives the default painter, the model asks the pane what it shows,
and the block shows a notice if the pane reports no Sixel.

In Ghostty or kitty the short route is Kitty graphics through Herdr itself. On Windows
with Herdr 0.8.2, `pane.graphics.*` in Herdr's API needed `experimental.kitty_graphics`
in Herdr's config, and Herdr wrote Kitty graphics only. If Herdr shows what a pane
writes as Kitty graphics, the default painter with the Kitty format needs no helper.
This is untested.

In a Sixel terminal (WezTerm, iTerm2, foot) the route is a Unix helper behind
`startHelper`:

- It writes to the TTY of Herdr's client where the Windows helper writes to `CONOUT$`.
- `outerCell` returns the pixel size of that terminal's cells. `TIOCGWINSZ` on the TTY
  gives it on most terminals.
- The Windows helper reads the console's cells back to see that Herdr wiped the image
  (`wiped` in `herdr/herdr_windows.go`). A TTY cannot be read back. `Pane.Wiped` then
  has no source, and the model's redraws after `tea.FocusMsg` are what is left. Herdr's
  `redraw_on_focus_gained = false` removes the wipe on focus.
- `place` in `herdr/herdr.go` takes the pane area to fill the bottom right of the
  terminal. Check that against Herdr's layout on the system.

`go test ./herdr` inside a Herdr pane checks the calls and fields of Herdr's API that
slate uses.

## tmux and Zellij

Both are in `hosts` (`bubble/host.go`) as `inPlace` entries: slate starts, writes the
image to the pane, and asks the pane for its device attributes. tmux passes Sixel only
when it was built with Sixel support and the terminal behind it shows Sixel. Neither has
been run with slate.

If writing to the pane is not enough, write a `bubble.Painter` for the multiplexer and
put it in its `hosts` entry. Kitty graphics under tmux need tmux's passthrough
(`allow-passthrough`), which is a painter's job.

## Terminal settings

No escape sequence reports a terminal's font or its colour scheme. `bubble.Open` reads
them from the terminal's settings through a `bubble.Terminal` entry. `wt.go` is the one
reader there is, for Windows Terminal. A reader for Ghostty, kitty, WezTerm, iTerm2 or
foot is a `Terminal` with:

- `Detect`: an environment variable the terminal sets in its shells;
- `Theme`: the scheme's colours, and the font as `"FACE", ` followed by `slate.MonoFonts`.

Without an entry the block still takes the background and foreground the terminal
reports, and uses slate's default colours and code fonts for the rest. In a `Mute` host
such as Herdr nothing is reported, so there the entry is the only source.

## System checks

macOS:

- `samePath` in `obsidian/tui/app.go` compares paths without case, which is right for
  the default file system and wrong for a case-sensitive volume.

Linux:

- Arch packages: `chromium`, a fixed-width font such as `ttf-dejavu`, `noto-fonts-emoji`
  for emoji, `xdg-utils` for opening links from the vault app.
- A Unix socket's path is limited to 108 bytes (104 on macOS). `link` puts its sockets
  in `slate/run` under the user's cache directory. `SLATE_LINK_DIR` names another place.

Both:

- A cell is 10 by 20 pixels until the terminal answers `CSI 16 t`. `SLATE_CELL=WxH` sets
  the size for a terminal that does not answer.
- slate handles no signal itself. When the terminal closes, the browser exits because
  its pipe closes, and the next start removes the profile directory (`sweepProfiles` in
  `browser/browser.go`).
- `cmd/slate-probe` builds on Windows only.

## Environment variables

| Variable | Effect |
| --- | --- |
| `SLATE_BROWSER` | the browser to start: a path, or a command on `PATH` |
| `SLATE_BROWSER_ARGS` | further switches for the browser, separated by spaces |
| `SLATE_REQUIRE_BROWSER` | set to `1`, a missing browser fails the tests |
| `SLATE_FORCE` | set to `1`, draw where the terminal reports no image support |
| `SLATE_CELL` | the pixel size of a cell, as `WxH` |
| `SLATE_KEYS`, `SLATE_TRACE` | the self-test of `slate FILE` and its trace file |
