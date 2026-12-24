# vimsapp

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/logo-dark.svg">
  <img src="docs/logo-light.svg" alt="vimsapp logo: a chat bubble with a prompt and a cursor in it" width="434">
</picture>

A WhatsApp client for the terminal, with vim keys. It signs in as a **linked device**, like WhatsApp Web, so your phone stays the main device.

- Read and write in your chats and groups without leaving the keyboard.
- **Send photos, videos, audio and documents**: drop a file on the terminal, press `Enter`. [More](#sending-photos-videos-and-files)
- See ticks, desktop notifications and emoji suggestions.
- Keep getting notifications after you quit, if you want. [More](#running-in-the-background)
- Pick a theme or make your own, and add [plugins](#plugins).

![vimsapp with a group chat open, messages shown as bubbles](docs/screenshot.png)

*With `:set bubbles` and `:set preview`; both are off at first. The chats are made up.*

![The same group chat without bubbles, as a compact log with the time and name before each message](docs/screenshot-log.png)

*The same chat without them: the compact log you start with.*

> [!WARNING]
> **vimsapp is unofficial.** It is not made, approved or supported by WhatsApp or Meta. WhatsApp says that using unofficial apps breaks its terms of service, and that it [can restrict or ban accounts](https://faq.whatsapp.com/1217634902127718) for it, temporarily or permanently. Use it at your own risk, ideally with a number you can afford to lose.

## Install

You need a terminal with true colour. vimsapp is developed and used on Linux; the macOS builds are untested.

Download the file for your system from the [releases](https://github.com/ls30378/vimsapp/releases), unpack it and put `vimsapp` in a folder that is in your `PATH`. On Linux, with the version you downloaded in the first line:

<!-- x-release-please-start-version -->
```sh
tar xzf vimsapp_0.4.0_linux_amd64.tar.gz vimsapp
mkdir -p ~/.local/bin && mv vimsapp ~/.local/bin/
~/.local/bin/vimsapp -version
```
<!-- x-release-please-end -->

`checksums.txt` beside it has the SHA-256 of each file. macOS blocks downloaded programs that aren't signed: `xattr -d com.apple.quarantine vimsapp` allows this one.

### From source

This needs [Go](https://go.dev/dl/) 1.26 or newer, `git` and `make`:

```sh
git clone https://github.com/ls30378/vimsapp
cd vimsapp
make run          # build bin/vimsapp and start it
```

`make install` puts `vimsapp` in Go's `bin` folder, so you can start it from anywhere if that folder is in your `PATH`.

`make help` lists the other targets: `offline` (browse the cache without connecting), `debug`, `test`, `check`, `install`, `snapshot`, `clean`.

## Link your account

On first start it shows a QR code: on your phone open **Settings → Linked devices → Link a device** and scan it. If the QR won't scan in your terminal, use a pairing code instead:

```sh
make run ARGS="-pair-phone 12025550123"   # your number, country code, digits only
```

After linking, the phone sends recent history; chats fill in as it arrives.

## Your data

vimsapp stores your data only on your computer, and connects only to WhatsApp. The session, message cache and log are in `~/.local/share/vimsapp/`, the settings in `~/.config/vimsapp/config.json`. **The session file gives access to your account, and the cache holds your messages unencrypted**, so don't share that folder. Only your user can open it. Only one vimsapp can use it at a time: a second one says so and ends, unless the first [runs in the background](#running-in-the-background) and can make way. To unlink, remove the device on the phone and delete the folder.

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
| drop files, or paste their full paths | attach them to the message, `Enter` sends |
| `Ctrl-v` | attach the picture you copied, or the files copied in a file manager (Linux) |
| `/` | search chats |
| `Space e` | show / hide chat list |
| `Space i` | show / hide info panel |
| `Space p` | keys that plugins have added |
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
| `:set notify`, `:set nonotify` | desktop notifications and blinking on / off |
| `:plugin` | list plugins; `:plugin add user/repo` installs one from GitHub after showing what it may do; `:plugin update`, `remove`, `enable`, `disable` or `log` and a name |
| `:set background`, `:set nobackground` | go on [in the background](#running-in-the-background) after quitting (off by default) |
| `:q`, `Ctrl-c` | quit |
| `:quit all`, `:qa` | quit, and don't go on in the background; `:qa!` does so even while something is being sent |

## Ticks

Your messages show `✓` once sent, `✓✓` when delivered and a coloured `✓✓` when read. In groups they stay at `✓`. Read ticks need read receipts turned on, as on the phone.

## Sending photos, videos and files

Open a chat and drop one or more files on the terminal, or paste their full paths. They show above the message, and nothing is sent until you press `Enter`. You can add more files the same way; `Backspace` in an empty message removes the last one.

`Ctrl-v` attaches the picture in the clipboard, such as a screenshot or an image copied in a browser, or the files you copied in a file manager. This works on Linux and needs `xclip`, or `wl-clipboard` under Wayland (`sudo apt install xclip`). The picture is kept in the data folder until it is sent. To paste text, use your terminal's own paste key, often `Ctrl-Shift-v`. If your terminal pastes text on `Ctrl-v` too, vimsapp never sees the key.

| File | Sent as |
|---|---|
| JPEG, PNG | photo |
| MP4 | video |
| MP3, M4A, Opus | audio |
| anything else | document |

- Each file can be up to 100 MB.
- What you type goes along as the caption of the first file. Audio has no caption: if the first file is audio, the text is sent as a message of its own.
- Photos and videos are sent without their hidden details, such as the position and the time they were taken. A GPS track recorded inside a video, as action cameras do, stays. Documents go exactly as they are.
- If sending fails, the files that didn't go come back to the input.
- While a message or file is going out, `:q` doesn't quit; `:q!` quits anyway.

If the connection is lost before WhatsApp answers, or no answer comes in time, a message or file may have arrived all the same. It comes back to the input too, marked "May have arrived": check on your phone before you send it again.

vimsapp can't show or download the photos and files you receive yet.

## Notifications

New messages show a desktop notification with the sender and text, through `notify-send`. This needs a notification service: most desktops have one; on a plain window manager such as i3, install one (`sudo apt install dunst`). Without it vimsapp rings the terminal bell instead, or shows nothing if it runs in the background.

On the screen, the top bar and the chat's row in the list blink for a few seconds, then stay lit until you press a key or open the chat.

There is no notification or blinking for the chat you are looking at, for chats muted or archived on the phone, or for messages that arrive more than 2 minutes late (after being offline). vimsapp must be running, on the screen or [in the background](#running-in-the-background). In tmux, `set -g focus-events on` lets it know when you look away. Turn notifications off with `:set nonotify`, saved as `"notify": false` in the config file.

## Running in the background

With `:set background`, vimsapp goes on without a screen after `:q`, `Ctrl-c` or closing the terminal window. It stays connected, saves new messages, counts them as unread and shows notifications by the same rules as above. It never marks a message as read. The setting is saved, and off until you turn it on.

Start `vimsapp` as usual to get the screen back: the one in the background makes way for it. Messages that arrive during the switch come in right after it.

If you close the window while a message or file is being sent, vimsapp finishes that first, for up to 15 minutes. If it doesn't work out, a notification names the chat, unless you turned notifications off. A new vimsapp can't start until then.

To stop vimsapp completely, use `:quit all` (or `:qa`) instead of `:q`. From the shell:

| Command | What it does |
|---|---|
| `vimsapp -status` | says whether vimsapp is open, in the background or not running |
| `vimsapp -stop` | stops the one in the background, never one with a screen |
| `vimsapp -background` | runs without a screen, once your account is linked; the terminal stays busy until you stop it |
| `vimsapp -unread` | prints the number of chats with unread messages |

[Plugins](#plugins) don't run in the background. They start again with the screen.

### Start at login

On Linux with systemd, once your account is linked:

```sh
vimsapp -autostart on    # start in the background at every login, and now if it isn't open
vimsapp -autostart off   # stop that
```

`on` writes a service for your user, prints where, and turns on `:set background`. The service starts the program from where it is now, so run `on` again if you move it. After `off`, `:q` still goes on in the background until you type `:set nobackground`.

Without systemd, have your desktop run `vimsapp -background` at login.

### Unread count in a status bar

`vimsapp -unread` prints only a number, whether or not vimsapp is running. It counts the chats with unread messages, as the bottom of vimsapp's screen does, including muted and archived ones. The number changes only while vimsapp runs. Reading a chat in vimsapp or on the phone lowers it, and `:read` sets it to 0.

For i3 with i3status, set `output_format = "none"` in the `general` part of `~/.config/i3status/config`; if you don't have that file, copy `/etc/i3status.conf` there first. Then save this, with the path to your vimsapp, as `~/.config/i3/status.sh`:

```sh
#!/bin/sh
i3status | while read -r line; do
    echo "WhatsApp: $("$HOME/.local/bin/vimsapp" -unread) | $line" || exit 1
done
```

Make it executable with `chmod +x ~/.config/i3/status.sh`, and use it in the `bar` part of the i3 config:

```
status_command ~/.config/i3/status.sh
```

This shows the bar without i3status's colours.

To make a bar blink when a message comes: each time vimsapp notifies you about one, it writes the time, in seconds since 1970, to the file `alert` in its data folder. A script that the bar runs every second can blink while that time is a few seconds old:

```sh
at=$(cat "$HOME/.local/share/vimsapp/alert" 2>/dev/null)
age=$(($(date +%s) - ${at:-0}))
[ "$age" -lt 8 ] && [ $((age % 2)) = 0 ] && echo "new message"
```

`:set nonotify` turns this off as well.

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

## Plugins

Plugins are small Lua programs. Each one runs apart from vimsapp, is off until you turn it on, and first shows what it wants to be allowed to do. Two come with the source, as examples to start your own from:

- [`theme-example`](plugins/theme-example/init.lua) adds a theme.
- [`quick-replies`](plugins/quick-replies/init.lua) turns `;name` in a message into a text you saved.

To use one, copy it to vimsapp's plugin folder and turn it on:

```sh
mkdir -p ~/.config/vimsapp/plugins
cp -r plugins/quick-replies ~/.config/vimsapp/plugins/
```

Then run `:plugin enable quick-replies` in vimsapp. Your texts go in `~/.config/vimsapp/plugin-settings/quick-replies.json`; the top of the plugin's `init.lua` shows how to write them.

[Writing plugins](docs/plugins.md) explains how to make and share your own.

## Not yet

Downloading or previewing media, replies/quotes, reactions, edits/deletes.

## Contributing

`make check` runs what GitHub runs: formatting, `go vet` and the tests with the race detector, which needs a C compiler. `make hooks` installs git hooks that do the same before a push (they need [lefthook](https://lefthook.dev)) and check commit messages, which look like `feat(ui): add a scrollbar`: type, scope, at most 72 characters.

To release, merge the pull request that [release-please](https://github.com/googleapis/release-please) keeps open. It has the next version and the list of changes, from the commit messages since the last release: a `feat` or a breaking change raises the middle number, a `fix` or `perf` the last one, and other types release nothing. GitHub may ask you to approve its check first. After the merge, GitHub tags the version, runs the check again and publishes the downloads. For a release candidate, push a tag such as `v1.0.0-rc.1` yourself. `make snapshot` tries the build here, without publishing; it needs [goreleaser](https://goreleaser.com).

When you report a problem, leave out phone numbers, names and message text. `make debug` writes `debug.log` to the data folder. It leaves out what is typed and received, but lists the unusual characters seen on screen, such as emoji and Chinese or Japanese text. Read any log, and look for phone numbers, before you attach it.

The code:

```
cmd/vimsapp/          main: flags, wiring, start-up
internal/whatsapp/   whatsmeow client: events, history, sending, read receipts, logging
internal/store/      SQLite cache of messages and chats
internal/ui/         Bubble Tea model, keys, view, emoji picker, debug log
internal/notify/     desktop notifications
internal/background/ notifies about new messages when there is no screen
internal/attach/     recognises dropped files and how to send them
internal/clipboard/  reads a copied picture or copied files from the desktop
internal/plugin/     plugins: their processes, permissions, storage and installing
internal/theme/      themes and the config file
internal/text/       Clean: makes message text safe and predictable to draw
plugins/             example plugins
```

## Licence

Copyright (C) 2026 ls30378. Licensed under the [GNU GPL](LICENSE), version 3 or later. vimsapp is built on [whatsmeow](https://github.com/tulir/whatsmeow) (MPL-2.0), its [libsignal](https://github.com/tulir/libsignal-protocol-go) library (GPL-3.0) and [Bubble Tea](https://github.com/charmbracelet/bubbletea) (MIT). WhatsApp is a trademark of its owner; this project is not affiliated with it.
