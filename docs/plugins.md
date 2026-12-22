# Writing plugins

A plugin is a folder with two files: `plugin.json`, which says what it is, and `init.lua`, which is its program. Plugins are written in [Lua](https://www.lua.org/manual/5.1/), version 5.1.

Each plugin runs in a process of its own. If it fails, hangs or uses too much memory, vimsapp stops it and says so, and everything else goes on.

- [Your first plugin](#your-first-plugin)
- [A theme](#a-theme)
- [plugin.json](#pluginjson)
- [Permissions](#permissions)
- [Functions](#functions)
- [What Lua can do here](#what-lua-can-do-here)
- [Limits](#limits)
- [When something goes wrong](#when-something-goes-wrong)
- [Sharing a plugin](#sharing-a-plugin)

## Your first plugin

Make the folder `~/.config/vimsapp/plugins/hello/`. This is the place on Linux; `:plugin` shows the folder on your computer. Put these two files in it.

`plugin.json`:

```json
{
  "name": "hello",
  "version": "1.0.0",
  "description": "Says hello.",
  "permissions": []
}
```

`init.lua`:

```lua
local count = 0

vimsapp.command("hello", "say hello", function(name)
  count = count + 1
  if name == "" then
    name = "you"
  end
  vimsapp.say("hello " .. name .. ", number " .. count)
end)
```

In vimsapp, run `:plugin enable hello` and press `y`. Then run `:hello` or `:hello Ana`. The command is also in the list that `:` opens.

After you change a file, run `:plugin enable hello` again. It starts the plugin with its files as they are now.

If a command seems to do nothing, look at `:plugin log hello`. Errors are written there and not shown on the screen.

You can also keep the folder somewhere else and link to it: `ln -s ~/code/hello ~/.config/vimsapp/plugins/hello`. The folder or link has to have the plugin's name.

## A theme

A theme is a plugin that calls one function. Make a folder with a `plugin.json` as above, for example with the name `my-themes` and no permissions, and this `init.lua`:

```lua
vimsapp.theme("mint", {
  base = "nord",
  bg = "#1b2420",
  active = "#7fc8a0",
  me = "#a8d18d",
})
```

Run `:plugin enable my-themes`, and choose the theme with `:colo my-themes/mint` or in the theme picker (`Space t`).

List only the colours you want to change. The others come from the theme named in `base`: `whatsapp`, `tokyonight`, `gruvbox`, `nord`, `rosepine`, `catppuccin` or `latte`. Without a `base`, or with one that doesn't exist, they come from `whatsapp`. A colour whose name is misspelt is ignored.

The name of a theme has 1 to 40 of `a-z`, `0-9` and `-`, but can't be `vimsapp` or `whatsapp`. A plugin can add 20 themes.

[`theme-example`](../plugins/theme-example/init.lua) has all the colours, with what they are for. To start from it, copy its folder under a new name and change `name` in its `plugin.json` to the same.

## plugin.json

| Field | |
|---|---|
| `name` | 1 to 40 of `a-z`, `0-9` and `-`, the same as the folder. Not `vimsapp` or `whatsapp` |
| `version` | any text of up to 40 bytes, shown when the plugin is installed or updated |
| `description` | one line of up to 200 bytes |
| `permissions` | a list of what the plugin needs, see below. At most 20 |

A plugin can have more Lua files. `require("lib.util")` runs `lib/util.lua` in the plugin's folder and returns what that returns. All files together can have 1 MB, in at most 100 Lua files. Folders that start with a dot are skipped.

## Permissions

The user sees the permissions before the plugin runs for the first time, and again when an update wants more. Ask only for what you need. Without a permission, the functions that need it raise an error, and the log says which one is missing.

| Permission | Lets the plugin |
|---|---|
| `messages.read` | read the open chat and new messages, see what the user writes, and suggest changes to it |
| `messages.send` | send a message in the open chat, when the user presses a key or runs a command |
| `media.read` | see what music or video is playing |
| `notify` | show desktop notifications |
| `run:PROGRAM` | run one program, such as `run:git`. The user is warned that this can give the plugin all their rights |
| `net:HOST` | send data to and get data from one host, such as `net:api.example.com`, written in lower case |
| `profile.about` | read and change the user's About text. No function uses it yet |

Everything else needs no permission: commands, keys, themes, showing text, timers, settings and storage.

## Functions

A function that fails raises a Lua error. To go on after one, use `pcall`:

```lua
vimsapp.command("greeting", "show my greeting", function()
  local ok, settings = pcall(vimsapp.settings)
  if not ok then
    vimsapp.say("my settings can't be read: " .. settings)
    return
  end
  vimsapp.say(settings.greeting or "hello")
end)
```

### Commands and keys

#### `vimsapp.command(name, description, fn)`

Adds the command `:name`. `fn` gets what the user typed after the name, or `""`.

The name has 2 to 30 of `a-z`, `0-9` and `-`, and starts with a letter. It can't be a command of vimsapp, the start of one (`:not` would hide `:notify`), a word that finds only one of them in the command list, or a command of another plugin. The error says which.

#### `vimsapp.key(key, description, fn)`

Runs `fn` when the user presses `Space p` and then `key`, which is one letter, digit or sign from a US keyboard. A key that another plugin uses is an error.

A plugin can add 50 commands and 50 keys. An error in one of these calls stops the plugin while it loads, so use `pcall` for a key that may be taken.

### Showing something

#### `vimsapp.say(text)`

Shows a text in the status line, after the plugin's name, cut at 200 columns. Outside a command or key it works once a second; what comes sooner is dropped.

#### `vimsapp.status(text)`

Keeps a short text, up to 40 columns, in the status bar. `""` removes it.

#### `vimsapp.notify(title, text)`

Shows a desktop notification. Needs `notify`. It does nothing if the user turned notifications off, or within 2 seconds of the last one.

#### `vimsapp.theme(name, colours)`

Adds a theme, see [above](#a-theme). Its full name is `PLUGIN/NAME`. Colours are written as `#rrggbb`.

### Events and timers

#### `vimsapp.on(event, fn)`

Runs `fn` when something happens.

| Event | When | `fn` gets |
|---|---|---|
| `started` | the plugin has loaded | nothing |
| `chat_opened` | a chat was opened | the chat, if the plugin has `messages.read`, or else nothing |
| `message` | a new message came. Not for messages sent from vimsapp. Needs `messages.read` | the message |
| `draft` | the user pressed Enter on a text. Needs `messages.read` | the text and the chat |
| `quitting` | vimsapp quits, or the plugin is turned off. There are 2 seconds for all plugins together | nothing |

A chat is a table with `id`, `name` and `group` (true or false). A message has `chat`, `id`, `sender`, `from_me`, `text` and `time` (seconds, as from `os.time()`). `sender` is a name to show and not an ID: in groups only the first word, and `you` for the user's own messages. For a photo, a file and the like, `text` says what it is, such as `[image]` and the caption, or `[voice message]`.

In `quitting`, the store, settings, `run` and `fetch` work. When vimsapp itself quits, functions that show something do nothing, and `messages` returns nothing.

A `draft` function can return another text. vimsapp then shows that text, and the user presses Enter again to send it. Return nothing to leave the text as it is. It has to be quick: if it fails, or all plugins together take longer than 3 seconds, vimsapp doesn't send the text until the user presses Enter again.

```lua
vimsapp.on("draft", function(text)
  return (text:gsub("%(shrug%)", "¯\\_(ツ)_/¯"))
end)
```

This one needs `"permissions": ["messages.read"]`. [`quick-replies`](../plugins/quick-replies/init.lua) is a longer example.

#### `vimsapp.every(seconds, fn)`

Runs `fn` again and again, every 1 to 86400 seconds. Returns a number for `cancel`. A plugin can have 50 events and timers.

#### `vimsapp.cancel(number)`

Ends a timer.

### Messages

#### `vimsapp.messages()`

Returns the messages of the open chat that are loaded, oldest first: the newest 1000, or fewer if they have more than about 1 MB of text. Without an open chat the list is empty. Needs `messages.read`.

#### `vimsapp.highlight(message, colour)`

Colours a message in the open chat until another chat is opened. `colour` is one of `active`, `me`, `unread`, `warn`, `search` and `dim`, from the user's theme. Leave it out to remove the colour. Needs `messages.read`.

```lua
vimsapp.command("shout", "mark messages in capitals", function()
  for _, m in ipairs(vimsapp.messages()) do
    if m.text:upper() == m.text and m.text:lower() ~= m.text then
      vimsapp.highlight(m, "warn")
    end
  end
end)
```

#### `vimsapp.send(text)`

Sends a text to the chat that was open when the user pressed the plugin's key or ran its command. It works once for each, within 10 seconds, and never from an event or a timer. Needs `messages.send`.

### Settings and storage

#### `vimsapp.settings()`

Returns what the user wrote in `~/.config/vimsapp/plugin-settings/NAME.json`, or an empty table if there is no such file. It is read each time. The file has to hold a JSON object, `{ … }`, of up to 64 KB. Plugins can't write it. Tell your users what to put in it.

#### `vimsapp.store.get(key)`

Returns what the plugin stored under a name, or nothing.

#### `vimsapp.store.set(key, value)`

Stores a text, number, boolean or table, also for after a restart. `nil` removes it. A key has up to 200 bytes, and a plugin can store 1 MB, counted as JSON. Removing the plugin with `:plugin remove` deletes it all.

Tables are kept as JSON, which has only lists and tables with texts as keys. A table with the keys 1, 2, 3 and so on, without gaps, stays a list. In any other table, number keys become texts: after storing `{[12345] = true}` you get `t["12345"]`. Tables can be nested 16 deep. The same goes for `vimsapp.json`.

```lua
vimsapp.key("c", "count", function()
  local n = (vimsapp.store.get("count") or 0) + 1
  vimsapp.store.set("count", n)
  vimsapp.say(n)
end)
```

### Outside vimsapp

#### `vimsapp.run(program, ...)`

Runs a program with these arguments, which have to be texts (`tostring(10)`), and waits for it. Needs `run:PROGRAM`. Returns a table with `code` (0 if all went well), `out` and `err`. There is no shell, so `*`, `|` and `$HOME` mean nothing special. The program is named without a path and starts in `/`. It has 8 seconds and may write 512 KB.

#### `vimsapp.fetch(url, options)`

Gets something from the internet. Needs `net:HOST` for the host in the address. Returns a table with `status`, such as 200 or 404, and `body`. `options` can have `method` (`GET`, `HEAD`, `POST`, `PUT`, `PATCH` or `DELETE`), `headers` (a table of texts) and `body`. The headers of the answer aren't returned.

The address starts with `https://` and has no port. It can't lead to this computer or the local network, or on to another host. Proxies aren't used. It has 8 seconds, and an answer can have 1 MB.

```lua
vimsapp.command("zen", "a wise word from GitHub", function()
  local answer = vimsapp.fetch("https://api.github.com/zen")
  if answer.status == 200 then
    vimsapp.say(answer.body)
  else
    vimsapp.say("GitHub answered " .. answer.status)
  end
end)
```

This one needs `"permissions": ["net:api.github.com"]`.

`run` and `fetch` are for text. Bytes that aren't text are changed on the way, and a lot of them can fail with "too much data in one message".

#### `vimsapp.media()`

Returns a list of the media players that are running, each with `player` (such as `spotify`), `state` (`playing`, `paused` or `stopped`), `title` and `artist`. Needs `media.read`. It works on Linux with systemd.

#### `vimsapp.json.decode(text)`

Turns JSON into a Lua value.

#### `vimsapp.json.encode(value)`

Turns a Lua value into JSON. An empty table becomes `{}`.

## What Lua can do here

These parts of Lua are there: `assert`, `error`, `getmetatable`, `ipairs`, `next`, `pairs`, `pcall`, `rawequal`, `rawget`, `rawset`, `select`, `setmetatable`, `tonumber`, `tostring`, `type`, `unpack`, `xpcall` and `require` for the plugin's own files; `string`, `table`, `math`, and `os.time`, `os.date`, `os.clock` and `os.difftime`. `print` writes to the plugin's log.

There is no `io`, `load`, `loadstring`, `dofile`, `debug`, `coroutine` or `os.execute`. To reach files, programs or the network, a plugin asks vimsapp, with a permission.

## Limits

- **Time:** a function can compute for 1 second. Waiting for `run` or `fetch` doesn't count, but everything together has to end within 30 seconds.
- **Memory:** 128 MB, and 16 MB for one text made by `string.rep` or `table.concat`.
- **One at a time:** while one function of the plugin runs, the others wait. If too many are waiting, events are missed.
- **Errors:** an error in `init.lua` stops the plugin, and so do 5 failed functions in a row.

## When something goes wrong

`:plugin log NAME` shows what the plugin printed, the errors in its functions, and why it stopped. `:plugin` lists all plugins and says what is wrong with a folder that can't be used.

## Sharing a plugin

1. Put `plugin.json` and `init.lua` at the top of a public repository on GitHub, not in a folder inside it.
2. Write a README: what the plugin does, why it needs its permissions, and what can go in its settings.
3. Others install it with `:plugin add USER/REPO`. The name of the repository can differ from the plugin's.

vimsapp takes the newest commit of the default branch, and only `plugin.json` and the `.lua` files. Their paths can have letters `a-z` and `A-Z`, digits, `.`, `_`, `-` and `/`, up to 100 characters. A repository with submodules, or with links in place of these files, is refused.

Your users get a new version when they run `:plugin update NAME`. They see which files change and which permissions are new before anything is replaced.
