# Mobile SSH manual acceptance checklist

Use an iPhone with Safari (also test the installed PWA if that is how WakeHub is used).

## Keyboard-open layout

1. Open a connected SSH session and tap the terminal to show the iOS keyboard.
2. Confirm the bottom WakeHub navigation and expanded shortcut panel disappear.
3. Confirm the terminal keeps a useful visible area and the current prompt/cursor remains visible.
4. Type a command, press Return, and confirm output is visible without manually scrolling the page.
5. Tap Tab, Ctrl+C, Esc, paste, and arrow shortcuts; confirm the keyboard stays open.
6. Dismiss the keyboard and confirm the normal shortcut layout returns.

## Fullscreen and viewport changes

1. Enter fullscreen while connected; confirm the terminal is above app navigation and the exit control remains reachable.
2. Show and dismiss the keyboard in fullscreen; confirm terminal dimensions follow the visible area.
3. Rotate portrait to landscape and back; confirm no clipped controls or horizontal page scrolling.
4. Test long output, long-press text selection, copy, and paste.

## Release boundary

Automated source tests do not emulate the iOS software keyboard. Final acceptance requires physical-device testing across Safari/PWA and the user's preferred keyboard/IME.
