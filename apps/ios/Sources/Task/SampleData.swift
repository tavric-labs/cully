#if DEBUG
import SwiftUI

// MARK: - Scenarios

enum SampleScenario: String, CaseIterable, Sendable {
    case markdownReply, codeReply, longReply, failingTool, planResult
    case streaming, waitingApproval, manyTools, cutOffFence, empty
}

// MARK: - Fixtures

enum SampleData {
    private static func ago(_ seconds: TimeInterval) -> Date { Date().addingTimeInterval(-seconds) }

    static var tasks: [HostTask] {
        [
            HostTask(id: "t-working", title: "Refactor the sync module", state: "working",
                     last: "Reading Sources/Sync/Queue.swift", agent: "claude", host: "studio-mac",
                     updated: ago(20), approvals: 0),
            HostTask(id: "t-approval", title: "Migrate the database schema", state: "working",
                     last: "Wants to run a migration", agent: "codex", host: "build-vm",
                     updated: ago(95), approvals: 2),
            HostTask(id: "t-done", title: "Add retry to the upload client", state: "done",
                     last: "Added exponential backoff and two tests.", agent: "claude", host: "studio-mac",
                     updated: ago(3_600), approvals: nil),
            HostTask(id: "t-failed", title: "Fix flaky integration tests", state: "failed",
                     last: "Test run exited with status 1", agent: "cursor", host: "build-vm",
                     updated: ago(7_200), approvals: 0),
            HostTask(id: "t-stopped", title: "Draft release notes", state: "stopped",
                     last: nil, agent: "codex", host: "studio-mac",
                     updated: ago(86_400), approvals: nil),
            HostTask(id: "t-queued", title: "Audit unused dependencies", state: "queued",
                     last: nil, agent: nil, host: nil, updated: nil, approvals: nil),
        ]
    }

    static func task(_ scenario: SampleScenario) -> HostTask {
        switch scenario {
        case .markdownReply:
            return HostTask(id: "s-markdown", title: "Explain the sync design", state: "done",
                            last: "Explained the design.", agent: "claude", host: "studio-mac",
                            updated: ago(300), approvals: 0)
        case .codeReply:
            return HostTask(id: "s-code", title: "Write a retry helper", state: "done",
                            last: "Added the helper.", agent: "codex", host: "studio-mac",
                            updated: ago(600), approvals: 0)
        case .longReply:
            return HostTask(id: "s-long", title: "Review the architecture document", state: "done",
                            last: "Review complete.", agent: "claude", host: "build-vm",
                            updated: ago(1_200), approvals: nil)
        case .failingTool:
            return HostTask(id: "s-failing", title: "Run the test suite", state: "failed",
                            last: "Tests failed.", agent: "cursor", host: "build-vm",
                            updated: ago(180), approvals: 0)
        case .planResult:
            return HostTask(id: "s-plan", title: "Plan the cache rewrite", state: "done",
                            last: "Plan ready.", agent: "claude", host: "studio-mac",
                            updated: ago(900), approvals: 0)
        case .streaming:
            return HostTask(id: "s-streaming", title: "Summarise recent changes", state: "working",
                            last: "Writing the summary", agent: "claude", host: "studio-mac",
                            updated: ago(3), approvals: 0)
        case .waitingApproval:
            return HostTask(id: "s-approval", title: "Clean the build directory", state: "working",
                            last: "Wants to run a command", agent: "codex", host: "build-vm",
                            updated: ago(40), approvals: 2)
        case .manyTools:
            return HostTask(id: "s-many", title: "Survey the repository", state: "working",
                            last: "Reading files", agent: "claude", host: "studio-mac",
                            updated: ago(8), approvals: 0)
        case .cutOffFence:
            return HostTask(id: "s-cutoff", title: "Generate a long script", state: "done",
                            last: "Script generated.", agent: "codex", host: "studio-mac",
                            updated: ago(500), approvals: nil)
        case .empty:
            return HostTask(id: "s-empty", title: "Just started", state: "preparing",
                            last: nil, agent: "claude", host: "studio-mac",
                            updated: ago(2), approvals: nil)
        }
    }

    // MARK: Text samples

    static var markdownSample: String {
        """
        # Sync design

        The sync module has **three** parts and uses `Queue` for ordering. See the [guide](https://example.com/guide) for more.

        ## Steps

        1. Collect pending changes
        2. Sort them by `timestamp`
        3. Upload in batches

        - [x] Queue persisted to disk
        - [ ] Conflict resolution UI
        - Unicode works: caf\u{E9}, \u{1F680}, \u{65E5}\u{672C}\u{8A9E}

        > Ordering matters more than speed here.

        ```markdown
        # Not a heading
        - not a list item
        ```

        | Part | Owner | Status |
        | :--- | :---: | ---: |
        | Queue | sync | done |
        | Uploader | net | in progress |

        ---

        That is the whole picture.
        """
    }

    static var codeSample: String {
        """
        ```swift
        func retry<T>(times: Int, _ work: () async throws -> T) async throws -> T {
            var attempt = 0
            while true {
                do { return try await work() }
                catch where attempt < times {
                    attempt += 1
                    try await Task.sleep(nanoseconds: UInt64(attempt) * 200_000_000)
                }
            }
        }
        ```

        Call it like this:

        ```bash
        swift test --filter RetryTests
        ```
        """
    }

    static var longText: String {
        let paragraph = "The architecture separates transport from validation so every entry point shares the same rules. Each request is scoped to its owner before any data is read, and the storage layer never sees an unauthenticated call."
        return (1...9).map { "Section \($0). " + paragraph }.joined(separator: "\n\n")
    }

    private static var cutOffText: String {
        var s = "Here is the script:\n\n```bash\n"
        var i = 0
        while s.count < 1_999 {
            i += 1
            s += "echo \"processing item \(i)\" && sleep 1\n"
        }
        return String(s.prefix(1_999)) + "\u{2026}"
    }

    // MARK: Events

    private struct Builder {
        var list: [HostEvent] = []
        var next = 1
        mutating func add(_ kind: String, _ text: String? = nil, tool: String? = nil, failed: Bool? = nil) {
            list.append(HostEvent(seq: next, kind: kind, text: text, tool: tool, failed: failed))
            next += 1
        }
    }

    static func events(_ scenario: SampleScenario) -> [HostEvent] {
        var b = Builder()
        switch scenario {
        case .markdownReply:
            b.add("stage", "Starting")
            b.add("user", "Can you explain how the sync module works?")
            b.add("tool", "Sources/Sync/Queue.swift", tool: "Read")
            b.add("tool_result", "struct Queue { ... }", tool: "")
            b.add("text", markdownSample, tool: "")
            b.add("result", markdownSample, tool: "")
        case .codeReply:
            b.add("user", "Write a small async retry helper in Swift.")
            b.add("text", codeSample, tool: "")
            b.add("result", codeSample, tool: "")
        case .longReply:
            b.add("user", "Review the architecture document and summarise it in detail.")
            b.add("text", longText, tool: "")
        case .failingTool:
            b.add("tool_result", "partial output from an earlier step", tool: "")
            b.add("user", "Run the tests and fix whatever fails.")
            b.add("tool", "swift test", tool: "Bash")
            b.add("tool_result", """
                Building for debugging...
                error: no such module 'Networking'
                  --> Tests/UploadTests.swift:3:8
                   |
                 3 | import Networking
                   |        ^^^^^^^^^^
                error: fatalError
                Process exited with status 1
                """, tool: "", failed: true)
            b.add("error", "The Bash tool failed with exit status 1.", failed: true)
        case .planResult:
            b.add("user", "Plan a rewrite of the cache layer. Do not edit anything yet.")
            b.add("plan", "- [x] Read the current cache code\n- [~] Draft the new interface\n- [ ] List migration risks\n- [ ] Estimate the effort")
            b.add("plan", "- [x] Read the current cache code\n- [x] Draft the new interface\n- [~] List migration risks\n- [ ] Estimate the effort")
            b.add("plan", "- [x] Read the current cache code\n- [x] Draft the new interface\n- [x] List migration risks\n- [x] Estimate the effort")
            b.add("text", "## Proposed plan\n\n1. Introduce a `CacheStore` protocol.\n2. Move the in-memory cache behind it.\n3. Add a disk-backed store.\n\nThe main risk is stale reads during migration.", tool: "")
        case .streaming:
            b.add("user", "Summarise the recent changes in this repository.")
            b.add("tool", "git log --oneline -n 20", tool: "Bash")
            b.add("tool_result", "a1b2c3d Add retry\nd4e5f6a Fix queue ordering", tool: "")
            b.add("text", "Recent work focused on two areas. First, the upload client gained **retry with backoff**. Second, queue ordering was fixed so that", tool: "")
        case .waitingApproval:
            b.add("user", "Clean the build directory and rebuild.")
            b.add("text", "I will remove the stale build output first.", tool: "")
            b.add("tool", "rm -rf build/ && make all", tool: "Bash")
        case .manyTools:
            b.add("user", "Survey every module in the repository.")
            let files = ["Package.swift", "Sources/App.swift", "Sources/Sync/Queue.swift", "Sources/Sync/Upload.swift",
                         "Sources/Net/Client.swift", "Sources/Net/Retry.swift", "Tests/QueueTests.swift",
                         "Tests/UploadTests.swift", "README.md", "docs/design.md", "Sources/Util/Log.swift"]
            for f in files {
                b.add("tool", f, tool: "Read")
                b.add("tool_result", "contents of \(f)", tool: "")
            }
            b.add("tool", "Sources/Util/Format.swift", tool: "Read")
        case .cutOffFence:
            b.add("user", "Generate a long shell script.")
            b.add("text", cutOffText, tool: "")
        case .empty:
            break
        }
        return b.list
    }

    /// A busy window that exercises merging, de-duplication, and degradation.
    static var noisyEvents: [HostEvent] {
        var b = Builder()
        b.add("tool_result", "orphan output from before the window", tool: "")
        b.add("stage", "Preparing")
        b.add("stage", "Preparing")
        b.add("system", "Session started")
        b.add("system", "Session started")
        b.add("note", "Using the default model")
        b.add("goal", "Make the uploader reliable")
        b.add("agent_says", "I will start by reading the client.")
        b.add("queue_update", "{\"queued\":1,\"items\":[{\"id\":\"q1\"}]}")
        b.add("user", "Please make the uploader retry on failure.")
        b.add("plan", "- [~] Read the client\n- [ ] Add retry")
        b.add("plan", "- [~] Read the client\n- [ ] Add retry")
        b.add("tool", "Sources/Net/Client.swift", tool: "Read")
        b.add("tool", "retry", tool: "Grep")
        b.add("tool_result", "contents of Client.swift", tool: "")
        b.add("tool_result", "Client.swift:42: // TODO retry", tool: "")
        b.add("tool", "", tool: "")
        b.add("tool_result", "", tool: "")
        b.add("future_kind", "Something a newer server sends")
        b.add("text", "Right-to-left sample: \u{645}\u{631}\u{62D}\u{628}\u{627} \u{628}\u{627}\u{644}\u{639}\u{627}\u{644}\u{645} \u{1F30D} and emoji \u{1F9D1}\u{200D}\u{1F4BB}.", tool: "")
        b.add("result", "Right-to-left sample: \u{645}\u{631}\u{62D}\u{628}\u{627} \u{628}\u{627}\u{644}\u{639}\u{627}\u{644}\u{645} \u{1F30D} and emoji \u{1F9D1}\u{200D}\u{1F4BB}.", tool: "")
        return b.list
    }

    static func transcript(_ scenario: SampleScenario) -> Transcript {
        Transcript(events: events(scenario), taskRunning: TaskPhase(task: task(scenario)).isActive)
    }

    static let permissions: [HostPermission] = [
        HostPermission(id: "p1", tool: "Bash", summary: "rm -rf build/ && make all", input: "{\"command\":\"rm -rf build/ && make all\",\"description\":\"Clean and rebuild\"}",
                       hash: "h1", risk: "high", riskWhy: "Deletes files recursively.", expires: nil),
        HostPermission(id: "p2", tool: "Edit", summary: "Sources/Sync/Queue.swift", input: nil, hash: "h2", risk: "low", riskWhy: nil, expires: nil),
    ]

    // MARK: Fake actions

    @MainActor private final class Counter { var calls = 0 }

    @MainActor static func actions(_ scenario: SampleScenario) -> TaskDetailActions {
        let counter = Counter()
        let base = events(scenario)
        let sample = task(scenario)
        return TaskDetailActions(
            load: {
                counter.calls += 1
                var all = base
                let seq = (all.last?.seq ?? 0) + 1
                all.append(HostEvent(seq: seq, kind: "text",
                                     text: "Streaming update number \(counter.calls) arrives while you watch.",
                                     tool: "", failed: nil))
                return HostDetail(task: sample, events: all, permissions: scenario == .waitingApproval ? permissions : nil)
            },
            reply: { _ in try await Task.sleep(nanoseconds: 300_000_000) },
            stop: { try await Task.sleep(nanoseconds: 300_000_000) }
        )
    }
}

// MARK: - Preview helpers

private struct SampleVariants<Content: View>: View {
    let content: Content
    init(@ViewBuilder _ content: () -> Content) { self.content = content() }

    var body: some View {
        Group {
            content.preferredColorScheme(.light)
                .previewDisplayName("Light")
            content.preferredColorScheme(.dark)
                .previewDisplayName("Dark")
            content.dynamicTypeSize(.accessibility3)
                .previewDisplayName("Accessibility 3")
        }
    }
}

private struct SamplePad<Content: View>: View {
    let content: Content
    init(@ViewBuilder _ content: () -> Content) { self.content = content() }
    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: Theme.Space.m) { content }
                .padding(Theme.Space.l)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
        .background(Theme.Surface.canvas)
    }
}

private func sampleAssistant(_ scenario: SampleScenario) -> AssistantMessage {
    SampleData.transcript(scenario).lastAssistant
        ?? AssistantMessage(seq: 1, text: "Hello.", isLast: true, isCutOff: false)
}

private func sampleGroup(_ scenario: SampleScenario) -> StepGroup? {
    for item in SampleData.transcript(scenario).items {
        if case .steps(let g) = item { return g }
    }
    return nil
}

// MARK: - Previews

struct ResponseCard_Previews: PreviewProvider {
    static var previews: some View {
        SampleVariants {
            SamplePad {
                ResponseCard(message: sampleAssistant(.markdownReply), agent: "claude")
                ResponseCard(message: sampleAssistant(.longReply), agent: "codex", defaultExpanded: false)
                ResponseCard(message: sampleAssistant(.streaming), agent: "claude", isStreaming: true)
                ResponseCard(message: sampleAssistant(.cutOffFence), agent: "cursor")
                UserBubble(message: UserMessage(seq: 1, text: "Can you explain how the sync module works?"))
                FailureCard(failure: TranscriptFailure(seq: 2, message: "The Bash tool failed with exit status 1.", tool: "Bash"))
            }
        }
    }
}

struct MarkdownView_Previews: PreviewProvider {
    static var previews: some View {
        SampleVariants {
            SamplePad {
                MarkdownView(SampleData.markdownSample)
                MarkdownView("Compact **style** with `code`.", style: .compact)
            }
        }
    }
}

struct CodeBlockView_Previews: PreviewProvider {
    static var previews: some View {
        SampleVariants {
            SamplePad {
                CodeBlockView("let answer = 42\nprint(answer)", language: "swift")
                CodeBlockView((1...14).map { "line \($0)" }.joined(separator: "\n"), style: .output)
                CodeBlockView("error: no such module\nProcess exited with status 1", style: .failedOutput)
                CodeBlockView("echo \"cut off", language: "bash", isComplete: false)
            }
        }
    }
}

struct ToolTimeline_Previews: PreviewProvider {
    static var previews: some View {
        SampleVariants {
            SamplePad {
                if let g = sampleGroup(.manyTools) { ToolTimeline(group: g) }
                if let g = sampleGroup(.failingTool) { ToolTimeline(group: g) }
                if let g = sampleGroup(.waitingApproval) { ToolTimeline(group: g, awaitingApproval: true) }
                NoticeRow(notice: Notice(seq: 1, lastSeq: 1, kind: .note, text: "Using the default model", failed: false, count: 1))
                NoticeRow(notice: Notice(seq: 2, lastSeq: 3, kind: .stage, text: "Preparing", failed: false, count: 2))
            }
        }
    }
}

struct PlanCard_Previews: PreviewProvider {
    private static var plan: PlanSnapshot? {
        for item in SampleData.transcript(.planResult).items {
            if case .plan(let p) = item { return p }
        }
        return nil
    }
    static var previews: some View {
        SampleVariants {
            SamplePad {
                PlanCard(plan: plan, result: sampleAssistant(.planResult), mode: .plan,
                         phase: .done, machine: "studio-mac", onCarryOut: { _ in })
                PlanCard(plan: PlanSnapshot(firstSeq: 1, lastSeq: 1,
                                            items: [PlanItem(text: "Read the code", state: .done),
                                                    PlanItem(text: "Write the change", state: .inProgress),
                                                    PlanItem(text: "Run the tests", state: .pending)],
                                            raw: ""),
                         result: nil, mode: .edit, phase: .working, machine: nil)
            }
        }
    }
}

struct TaskHeader_Previews: PreviewProvider {
    static var previews: some View {
        SampleVariants {
            SamplePad {
                TaskHeader(task: SampleData.task(.streaming), phase: .working, onStop: {})
                TaskHeader(task: SampleData.task(.streaming), phase: .working, isStale: true,
                           lastUpdate: Date().addingTimeInterval(-300), onStop: {})
                TaskHeader(task: SampleData.task(.planResult), phase: .done, showsTitle: true, onStop: {})
                ApprovalBanner(machine: "build-vm", count: 2, wantsToRun: "rm -rf build/ && make all")
                TaskMetaRow(task: SampleData.task(.markdownReply), mode: .plan)
                TaskMetaRow(task: SampleData.task(.waitingApproval), mode: nil)
            }
        }
    }
}

struct ComposerBar_Previews: PreviewProvider {
    private struct Host: View {
        @State var text: String
        let phase: TaskPhase
        var sending = false
        var reason: String? = nil
        var body: some View {
            ComposerBar(text: $text, phase: phase, isSending: sending, disabledReason: reason, onSend: {})
        }
    }
    static var previews: some View {
        SampleVariants {
            VStack(spacing: Theme.Space.m) {
                Host(text: "", phase: .done)
                Host(text: "", phase: .working)
                Host(text: "Also add a unit test for the retry.", phase: .working)
                Host(text: "Sending", phase: .done, sending: true)
                Host(text: "", phase: .stopped, reason: "Can't reach studio-mac.")
            }
            .padding(Theme.Space.l)
            .background(Theme.Surface.canvas)
        }
    }
}

struct StateViews_Previews: PreviewProvider {
    static var previews: some View {
        SampleVariants {
            SamplePad {
                EmptyStateView(systemImage: "tray", title: "No tasks yet",
                               message: "Tasks started on your machines appear here.",
                               actionTitle: "Refresh", action: {})
                TaskListSkeleton(rows: 3)
                TranscriptSkeleton()
                ErrorBanner(message: "Couldn't load this task.", onRetry: {}, onDismiss: {})
                ErrorBanner(message: "Couldn't load this task.", onRetry: {}, compact: true)
                ConnectionBanner(machine: "build-vm", lastKnown: .working,
                                 since: Date().addingTimeInterval(-120), onRetry: {})
                StatePill(phase: .working)
                StatePill(phase: .needsApproval, approvals: 2)
                StatePill(phase: .working, staleSince: Date().addingTimeInterval(-300))
                StatePill(phase: .failed)
            }
        }
    }
}

struct TaskRow_Previews: PreviewProvider {
    static var previews: some View {
        SampleVariants {
            List {
                ForEach(TaskOrdering.sorted(SampleData.tasks)) { t in
                    TaskRow(task: t, mode: t.id == "t-working" ? .edit : nil)
                }
            }
            .listStyle(.plain)
        }
    }
}

struct TaskDetailScreen_Previews: PreviewProvider {
    static var previews: some View {
        SampleVariants {
            NavigationStack {
                TaskDetailScreen(task: SampleData.task(.manyTools), mode: .edit,
                                 actions: SampleData.actions(.manyTools))
            }
        }
        NavigationStack {
            TaskDetailScreen(task: SampleData.task(.waitingApproval),
                             actions: SampleData.actions(.waitingApproval))
        }
        .previewDisplayName("Waiting approval")
        NavigationStack {
            TaskDetailScreen(task: SampleData.task(.failingTool),
                             actions: SampleData.actions(.failingTool))
        }
        .previewDisplayName("Failed")
    }
}
#endif
