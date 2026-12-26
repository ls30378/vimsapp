# Contributing to vimsapp

Thank you for helping. Bug reports, ideas and pull requests are all welcome. Everyone taking part follows the [code of conduct](CODE_OF_CONDUCT.md).

## Report a problem

[Open an issue](https://github.com/ls30378/vimsapp/issues/new/choose). If it is a security problem, [report it privately](SECURITY.md) instead.

When you report a problem, leave out phone numbers, names and message text. `VIMSAPP_DEBUG=~/.local/share/vimsapp/debug.log vimsapp` starts vimsapp with a debug log in the data folder; from the source, `make debug` does the same. The log leaves out what is typed and received, but lists the unusual characters seen on screen, such as emoji and Chinese or Japanese text. Read any log, and look for phone numbers, before you attach it.

## Change the code

You need [Go](https://go.dev/dl/) 1.26 or newer, `git` and `make`. For anything bigger than a small fix, open an issue first, so we can agree on it before you spend time on it.

1. Fork the repository and make a branch.
2. Make the change, with tests for what it does. `make run` builds and starts vimsapp; `make offline` starts it without connecting to WhatsApp.
3. Run `make check`.
4. Open a pull request against `main`. Small ones, about one thing, are the easiest to review.

`make check` runs what GitHub runs: formatting, `go vet` and the tests with the race detector, which needs a C compiler. `make hooks` installs git hooks that do the same before a push (they need [lefthook](https://lefthook.dev)) and check commit messages, which look like `feat(ui): add a scrollbar`: type, scope, at most 72 characters.

Never put real chats, names or phone numbers in tests, screenshots or commits.

To write a plugin instead, see [Writing plugins](docs/plugins.md).

## Where things are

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

## Release

For maintainers. Merge the pull request that [release-please](https://github.com/googleapis/release-please) keeps open. It has the next version and the list of changes, from the commit messages since the last release: a `feat` or a breaking change raises the middle number, a `fix` or `perf` the last one, and other types release nothing. GitHub may ask you to approve its check first. After the merge, GitHub tags the version, runs the check again and publishes the downloads. For a release candidate, push a tag such as `v1.0.0-rc.1` yourself. `make snapshot` tries the build here, without publishing; it needs [goreleaser](https://goreleaser.com).

## Licence

vimsapp is under the [GNU GPL](LICENSE), version 3 or later, and so is what you contribute.
