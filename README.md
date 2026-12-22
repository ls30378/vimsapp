# vimsapp

A terminal WhatsApp client with vim keys. It signs in as a **linked device** (like WhatsApp Web), so your phone stays the main device.

Built on [whatsmeow](https://github.com/tulir/whatsmeow), an unofficial library for WhatsApp's multi-device protocol, and [Bubble Tea](https://github.com/charmbracelet/bubbletea). Unofficial clients can get an account flagged; try it with a number you can afford to lose.

## Run

```sh
make run          # build bin/vimsapp and start it
```

`make help` lists the other targets: `offline` (browse the cache without connecting), `debug`, `test`, `race`, `check` (format, vet and race tests, before a commit), `hooks`, `install`, `clean`.

`make hooks` installs the git hooks, which need [lefthook](https://lefthook.dev). They format and vet staged Go code, run `make check` before a push, and require commit messages like `feat(ui): add a scrollbar`: type, scope, at most 72 characters.

On first start it shows a QR code: on your phone open **Settings → Linked devices → Link a device** and scan it. If the QR won't scan in your terminal, use a pairing code instead:

```sh
make run ARGS="-pair-phone 38344123456"   # your number, country code, digits only
```

After linking, the phone sends recent history; chats fill in as it arrives.

Files: session, message cache and log in `~/.local/share/vimsapp/`; settings in `~/.config/vimsapp/config.json`. To unlink, remove the device on the phone and delete `session.db`.

vimsapp used to be called wa-tui. On first start it moves `~/.local/share/wa-tui` and `~/.config/wa-tui` to the new names, so the linked session, chats and settings carry over.

## Keys

| Key | Action |
|---|---|
| `j` / `k` | move in chat list, scroll in a chat |
| `gg` / `G` | top / bottom |
| `l` / `Enter` | open chat |
| `h` | back to chat list |
| `J` / `K` | next / previous chat |
| `i` | write a message, `Enter` sends, `Esc` back to NORMAL, `Ctrl-w` / `Ctrl-u` delete word / everything |
| `Alt-Enter` or `Ctrl-j` (INSERT) | new line; the input grows to 4 lines, then scrolls |
| `:` + 2 letters (INSERT) | emoji suggestions, like WhatsApp: `Tab`/`→`/`Ctrl-n` next, `Shift-Tab`/`←`/`Ctrl-p` previous, `Enter` insert, `Esc` close. A full code like `:thumbsup:` is replaced as you type the closing `:`. While the row is open, Enter picks an emoji; to send a message ending in a word like `:ok`, press Esc first |
| `/` | search chats |
| `Space e` | show / hide chat list |
| `Space i` | show / hide info panel |
| `Space t` | theme picker (live preview, `Enter` keep, `Esc` cancel) |
| `T` | next theme |
| `Ctrl-d` / `Ctrl-u` | scroll half a page |
| `?` | help |
| `:` | list of all commands: type to search it by name or meaning, `Tab`/`↓` and `Shift-Tab`/`↑` choose, `Enter` runs |
| `:3`, `:b ana` | open chat by number / name |
| `:read` | clear unread counts |
| `:history`, or `k` past the oldest message | ask your phone for 50 older messages in this chat (the phone must be online) |
| `:colo nord`, `:colo` | set theme / list themes |
| `:set list`, `:set nolist`, `:set info`, `:set noinfo` | panels |
| `:set bubbles`, `:set nobubbles` | messages as chat bubbles, yours on the right, instead of the compact log (off by default) |
| `:set preview`, `:set nopreview` | the last message and its time under each chat (off by default) |
| `:set notify`, `:set nonotify` | desktop notifications on / off |
| `:q`, `Ctrl-c` | quit |

## Ticks

Your messages show `✓` once sent, `✓✓` when delivered and a coloured `✓✓` when read. In groups they stay at `✓`. Read ticks need read receipts turned on, as on the phone.

## Sending files

Drop a file on the terminal, or paste its full path: it shows above the message, and nothing is sent until you press `Enter`. What you type goes along as the caption of the first file. `Backspace` in an empty message removes the last file. JPEG and PNG go as photos, MP4 as video, MP3, M4A and Opus as audio, anything else as a document, up to 100 MB each. Photos and videos are sent without their hidden details, such as the position and the time they were taken (a GPS track recorded inside a video, as action cameras do, stays); documents go exactly as they are. If sending fails, the files that didn't go come back to the input. While files are going out, `:q` waits; `:q!` quits anyway.

## Notifications

New messages show a desktop notification with the sender and text, through `notify-send`. This needs a notification service: most desktops have one; on a plain window manager such as i3, install one (`sudo apt install dunst`). Without it vimsapp rings the terminal bell instead.

There is no notification for the chat you are looking at, for chats muted or archived on the phone, or for messages that arrive more than 2 minutes late (after being offline). vimsapp must be running. In tmux, `set -g focus-events on` lets it know when you look away. Turn notifications off with `:set nonotify`, saved as `"notify": false` in the config file.

## Themes

Built in: `whatsapp`, `tokyonight`, `gruvbox`, `nord`, `rosepine`, `catppuccin`, `latte`. The theme and panel state are saved to the config file when you change them.

Add your own under `themes`. A theme starts as a copy of its `base` (default `whatsapp`), so list only the colours you change:

```json
{
  "theme": "mine",
  "show_list": true,
  "show_info": true,
  "themes": {
    "mine": { "base": "gruvbox", "label": "My gruvbox", "active": "#d65d0e", "me": "#98971a" }
  }
}
```

Keys: `bg panel bar fg dim faint border active sel_bg open_bg me unread warn search mode_fg`, `modes` (`NORMAL INSERT COMMAND SEARCH THEME`) and `nicks` (list of colours for names in groups).

## Not yet

Media download/preview, replies/quotes, reactions, edits/deletes.

## Layout

```
cmd/vimsapp/          main: flags, wiring, start-up
internal/whatsapp/   whatsmeow client: events, history, sending, read receipts, logging
internal/store/      SQLite cache of messages and chats
internal/ui/         Bubble Tea model, keys, view, emoji picker, debug log
internal/notify/     desktop notifications
internal/attach/     recognises dropped files and how to send them
internal/theme/      themes and the config file
internal/text/       Clean: makes message text safe and predictable to draw
```
