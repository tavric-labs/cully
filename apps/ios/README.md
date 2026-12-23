# Cully for iOS

A SwiftUI remote control for the machines where Cully runs, for iOS 16.4+. Add the webhook (its URL and secret: `cully ui webhook` on a machine, or `cully relay token app` on a relay). The app lists the host's tasks, opens one to read its events and reply, starts new tasks with the Claude, Codex or Cursor harness, and stops them. It makes no MCP connection, runs no local model and needs no Cully account. See [Manage Cully from your phone](../../docs/ui.md#manage-cully-from-your-phone-webhook) for the webhook it calls.

## Build

The project is generated from `project.yml`:

```sh
brew install xcodegen
xcodegen generate --spec apps/ios/project.yml
xcodebuild -project apps/ios/Cully.xcodeproj -scheme Cully -configuration Debug -destination 'generic/platform=iOS' CODE_SIGNING_ALLOWED=NO build
```

To install on an iPhone, sign in to Xcode with an Apple ID, then build with your team and a unique bundle ID from the command line, without changing the repository:

```sh
xcodebuild -project apps/ios/Cully.xcodeproj -scheme Cully -destination 'id=DEVICE_UDID' -allowProvisioningUpdates DEVELOPMENT_TEAM=YOUR_TEAM PRODUCT_BUNDLE_IDENTIFIER=com.example.cully build
```

Developer Mode and trusting the developer profile (Settings, General, VPN & Device Management) are required on the phone. No signing identity or team is stored in source.

## Behavior

- The app knows only a webhook URL and secret, either one machine's own webhook or a relay that machines subscribe to. It never chooses a machine: it sends a task to the webhook, and whichever subscribed machine the relay picks runs it. The list can show which machine ran each task.
- A webhook can be signed in to instead of using a secret: the app opens your identity provider in the system browser (OAuth with PKCE, registering itself dynamically), and keeps only a short-lived access token and a refresh token in the Keychain.
- Host URLs and secrets are stored in the device Keychain, usable only while the phone is unlocked and never synced.
- App Transport Security allows plain `http://` only for local-network addresses (`NSAllowsLocalNetworking`). Use `https://` for any other host.
- The webhook secret can start, read, reply to and stop tasks. It cannot approve a permission prompt; approve those on the host.
- A task runs the agent's CLI on the host, which must be installed and signed in there.
- Physical-iPhone interaction beyond installation has not been verified. The iOS Simulator is not needed, since no inference framework ships with the app.

## Task screen

The task detail screen lives in `Sources/Task/`:

- `TaskDetailScreen.swift`: the screen itself; scrolling, jump-to-latest and haptics.
- `TaskHeader.swift`: title, harness, machine and status.
- `TaskRow.swift`: a task's row in the list.
- `TaskEvents.swift`: groups raw host events into messages, tool runs and plans.
- `ResponseCard.swift`: an agent reply.
- `MarkdownParser.swift`, `MarkdownView.swift`: parse and render Markdown.
- `CodeBlockView.swift`: code blocks with copy.
- `ToolTimeline.swift`: the expandable list of tool calls.
- `PlanCard.swift`: plan checklist.
- `ComposerBar.swift`: reply field, send and stop.
- `StateViews.swift`: loading, empty and error states.
- `Theme.swift`, `Motion.swift`: colors, type and Reduce Motion-aware animation.
- `SampleData.swift`: preview fixtures.
