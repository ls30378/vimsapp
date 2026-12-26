# Accessibility

We want vimsapp to work for as many people as possible. It has not been tested with assistive technology yet, so this page says what is known and what isn't.

## What helps

- Everything works from the keyboard. `?` shows the keys, and `:` lists all commands, which you can search by name or meaning.
- The text size and font are your terminal's.
- `:colo` changes the theme, and you can [make your own](README.md#themes) with the colours and contrast you need.
- `:set nonotify` turns off blinking, together with desktop notifications.

## Known limits

- vimsapp redraws a full screen of text, which screen readers often read badly. None has been tested.
- The contrast of the built-in themes has not been measured.
- Read and delivered messages both show `✓✓`; only the colour tells them apart.
- Blinking can't be turned off on its own.
- The keys can't be changed.

## Report a barrier

[Open an issue](https://github.com/ls30378/vimsapp/issues/new/choose) and say what you were trying to do, what got in the way, and which terminal and assistive technology you use. Leave out phone numbers, names and message text.
