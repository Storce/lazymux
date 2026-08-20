# lazymux

A small terminal UI for managing tmux sessions: a navigable tree of sessions and
their windows on the left, a live preview of whatever is selected on the right.

```
 lazymux  3 sessions                                        attached: work
╭────────────────────────────╮╭──────────────────────────────────────────────╮
│❯▾ *work            ● 3w    ││work                     3 windows · up 2h14m │
│   ├ 1 zsh          ● 1p    ││──────────────────────────────────────────────│
│   ├ 2 editor         2p    ││$ go test ./...                               │
│   └ 3 logs           1p    ││ok                                     0.033s │
│ ▸ notes              1w    ││                                              │
│ ▸ build              2w    ││                                              │
╰────────────────────────────╯╰──────────────────────────────────────────────╯
 ↑/↓ move  ·  →/← open/close  ·  a attach  ·  n session  ·  w window  ·  …
```

Sessions open like directories. `→` unfolds one into its windows; selecting a
window previews *that* window's active pane, and attaching to it makes it the
session's current window on the way in. The session lazymux itself runs in is
open when it starts.

`n`, `w`, `R` and `d` open a dialog in the middle of the screen:

```
              ╭─ confirm ──────────────────────────────────────╮
              │                                                │
              │  kill beta?                                    │
              │  1 window will be terminated                   │
              │                                                │
              │   y  kill      n / esc  cancel                 │
              ╰────────────────────────────────────────────────╯
```

## Install

Needs Go 1.24+ (older toolchains auto-download it) and tmux on `PATH`.

```sh
go build -o bin/lazymux .   # build into the repo
go install .                # or drop `lazymux` into $GOBIN / ~/go/bin
```

Then run `lazymux`, from inside or outside tmux.

## Keys

| Key | Action |
| --- | --- |
| `↑` / `↓` (or `k` / `j`, `ctrl+p` / `ctrl+n`) | move through the tree; wraps at both ends |
| `→` / `l` / `tab` | unfold a session; on an open session or a window, step down |
| `←` / `h` / `shift+tab` | fold a session; on a window, fold the session it belongs to |
| `space` | unfold, or fold an already-open session |
| `g` / `home`, `G` / `end` | jump to first / last row |
| `n` | new session dialog — type a name, `enter` to create, `esc` to cancel |
| `w` | new window in the selected session (or in the selected window's session) |
| `a` or `enter` | attach to the selected session, or to a specific window |
| `R` | rename the selected session or window |
| `d` / `x` / `delete` | kill dialog for the selected session or window |
| `r` | refresh now |
| `q` / `ctrl+c` | quit |

In the three text dialogs (`n`, `w`, `R`), `enter` confirms, `esc` or `ctrl+c`
cancels, `backspace` deletes a character and `ctrl+u` clears the field. `R`
starts with the current name already filled in, and does nothing if you leave it
unchanged. A blank name in either create dialog lets tmux pick one — the next
free number for a session, its default name for a window. Session names may not
contain `.` or `:`, which lazymux rejects before tmux sees them; window names
have no such limit, because windows are addressed by index.

In the kill dialog `y` or `enter` confirms and any other key cancels. `d` asks
for confirmation because a kill throws away whatever was running, and the dialog
says so when the target is the session you are sitting in, or the last window of
a session — tmux ends a session along with its last window.

## Behaviour notes

- The tree and the preview refresh every 2 seconds, and immediately after any
  action. Only unfolded sessions have their windows listed, so a wall of folded
  sessions costs one `list-sessions` call. A periodic refresh re-captures the
  preview only if the selection has moved off what is on screen.
- The preview is `tmux capture-pane` of the active pane — of the session's
  current window on a session row, of that window on a window row — with colours
  preserved. If the pane is taller than the panel, the most recent lines are
  shown.
- Attaching from outside tmux hands the terminal to `tmux attach-session`; when
  you detach you land back in lazymux.
- Attaching from *inside* tmux uses `switch-client` instead of nesting sessions,
  and lazymux exits so the pane returns to your shell.
- New windows are created detached, so `w` does not pull the session you are
  attached to onto the new window. lazymux moves its own selection there.
- `●` marks an attached session and a session's current window; `*` marks the
  session lazymux itself is running in. On a window row, `Z` means zoomed and
  `!` means the bell rang.
- Sessions are listed oldest first, in tmux's own order. When the tree is longer
  than the panel, the bottom line becomes an `↑ n  ↓ n` count of what is
  scrolled off.
- Below 40x10 the UI refuses to draw and says so instead.

## Layout

| Path | What |
| --- | --- |
| `main.go` | entry point, checks tmux is on `PATH` |
| `internal/tmux/tmux.go` | tmux CLI wrapper — list, capture, new, kill, attach, switch |
| `internal/tmux/tmux_test.go` | parser and target-building tests (`go test ./...`) |
| `internal/ui/ui.go` | model, tree, keybindings, refresh loop |
| `internal/ui/view.go` | layout, panels, modal dialogs |

The tree is flattened into a single list of rows — a session, then the windows
of that session if it is unfolded — so the cursor, scrolling and preview all
work off one index. Rows are identified by a key (`s:name`, `w:name:index`)
rather than by position, so a refresh landing mid-navigation cannot move the
selection out from under you. A row that disappears hands the cursor to its
session rather than to whatever slid into its place.

Three tmux quirks the wrapper works around, worth knowing before editing it:

- tmux escapes control bytes in `-F` output (a literal `0x1f` comes back as the
  four characters `\037`), so `list-sessions` uses a printable `|` separator
  with the free-form session name last.
- For the same reason windows are listed per session rather than with
  `list-windows -a`: with `-a` both the session name and the window name are
  free-form, and only one of them can be last on the line.
- Pane targets need a trailing colon: `-t '=name'` fails for `capture-pane`
  while `-t '=name:'` works. Session targets (`kill-session`, `attach-session`)
  take `=name`, and window targets take `=name:index`. The `=` prefix stops tmux
  resolving `foo` to `foobar`. Windows are always addressed by index, never by
  name, so window names are free to contain anything.
