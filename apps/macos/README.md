# Cully for Mac

A native macOS window around the Cully browser UI. It is the same page as `http://127.0.0.1:7777/`, served by your own `cully`, so every feature of the website is available and nothing is reimplemented.

- Starts or reuses the local UI with `cully ui url` and signs in with the private link. It looks for `cully` in `CULLY_BIN`, the app bundle, `~/.local/bin`, `~/go/bin`, Homebrew, then your login shell's `PATH`.
- Native menus and shortcuts: New Task (⌘N), Reload (⌘R), Restart Connection (⇧⌘R), zoom, Back/Forward (⌘[ / ⌘]), jump to a page (⌘1–⌘9), Open in Browser.
- Things a bare web view cannot do are bridged to macOS: desktop notifications (the page's `Notification` calls become macOS notifications), file downloads with a Save panel (exports, reports, transcripts), file and folder pickers, JavaScript dialogs, microphone for hold-to-talk (only for the Cully origin), and report windows opened by the page. Links to other sites open in your browser.
- Desktop layout only; the window has a 1000x640 minimum.

## Build

```sh
cd apps/macos
CULLY_BIN_SRC=$(command -v cully) scripts/build-app.sh   # writes build/Cully.app; omit CULLY_BIN_SRC to use the cully on this Mac
open build/Cully.app
swift test   # needs full Xcode (XCTest)
```

The app is ad-hoc signed. Notarization and a Developer ID signature are not done.
