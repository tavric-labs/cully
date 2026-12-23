import Foundation

// Pure transcript logic: turns the webhook's flat event list into a conversation model.
// Foundation only, deterministic, never throws. Ids are derived from first seq so that
// appending events never changes the id of an existing item.

// MARK: - Tool families

enum ToolFamily: String, Equatable, Sendable {
    case read, edit, shell, search, web, agent, mcp, other

    static func classify(_ toolName: String) -> ToolFamily {
        let n = toolName.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if n.isEmpty { return .other }
        if n.hasPrefix("mcp") || n.contains("__") { return .mcp }
        switch n {
        case "read", "view", "cat", "ls", "glob": return .read
        case "edit", "write", "multiedit", "notebookedit", "apply_patch", "patch": return .edit
        case "bash", "shell", "exec", "run", "command": return .shell
        case "grep", "search", "find": return .search
        case "websearch", "webfetch", "fetch", "http": return .web
        case "task", "agent": return .agent
        default: return .other
        }
    }

    var symbol: String {
        switch self {
        case .read: return "doc.text"
        case .edit: return "pencil"
        case .shell: return "terminal"
        case .search: return "magnifyingglass"
        case .web: return "globe"
        case .agent: return "person.2"
        case .mcp: return "puzzlepiece.extension"
        case .other: return "wrench.and.screwdriver"
        }
    }

    var verbPast: String {
        switch self {
        case .read: return "Read"
        case .edit: return "Made"
        case .shell: return "Ran"
        case .search: return "Ran"
        case .web: return "Fetched"
        case .agent: return "Ran"
        case .mcp: return "Made"
        case .other: return "Ran"
        }
    }

    var noun: String {
        switch self {
        case .read: return "file"
        case .edit: return "edit"
        case .shell: return "command"
        case .search: return "search"
        case .web: return "page"
        case .agent: return "agent"
        case .mcp: return "tool call"
        case .other: return "step"
        }
    }

    fileprivate func counted(_ n: Int) -> String {
        if n == 1 { return "1 \(noun)" }
        let plural = noun.hasSuffix("ch") ? noun + "es" : noun + "s"
        return "\(n) \(plural)"
    }
}

// MARK: - Steps

enum StepStatus: Equatable, Sendable { case running, succeeded, failed, noOutput }

struct ToolStep: Identifiable, Equatable, Sendable {
    let seq: Int
    var name: String
    var summary: String
    var output: String?
    var outputSeq: Int?
    var status: StepStatus
    var family: ToolFamily
    var outputCutOff: Bool
    var id: Int { seq }
}

struct StepGroup: Identifiable, Equatable, Sendable {
    let firstSeq: Int
    var steps: [ToolStep]
    var isLive: Bool
    var lastSeq: Int
    var failedCount: Int
    var runningCount: Int
    var title: String
    var symbol: String
    /// Identity of the group across refreshes. Equals `firstSeq` unless inherited from an
    /// earlier transcript whose group overlapped this one (the 40-event window slid).
    fileprivate(set) var anchor: Int
    var id: Int { anchor }

    fileprivate init(firstSeq: Int, steps: [ToolStep]) {
        self.firstSeq = firstSeq
        self.anchor = firstSeq
        self.steps = steps
        self.isLive = false
        self.lastSeq = firstSeq
        self.failedCount = 0
        self.runningCount = 0
        self.title = ""
        self.symbol = ToolFamily.other.symbol
        refresh(live: false)
    }

    /// Recomputes every derived field from `steps`.
    fileprivate mutating func refresh(live: Bool) {
        isLive = live
        lastSeq = steps.reduce(firstSeq) { max($0, max($1.seq, $1.outputSeq ?? $1.seq)) }
        failedCount = steps.filter { $0.status == .failed }.count
        runningCount = steps.filter { $0.status == .running }.count
        let families = Set(steps.map { $0.family.rawValue })
        let uniform: ToolFamily? = families.count == 1 ? steps.first?.family : nil
        symbol = uniform?.symbol ?? "list.bullet"
        let n = steps.count
        if live {
            title = "Working · \(n) \(n == 1 ? "step" : "steps")"
        } else if n == 1, let s = steps.first, s.family == .shell || s.family == .other || s.family == .agent {
            title = "Ran \(s.name)"
        } else if let u = uniform {
            title = "\(u.verbPast) \(u.counted(n))"
        } else {
            title = "Ran \(n) \(n == 1 ? "step" : "steps")"
        }
    }
}

// MARK: - Messages and notices

struct UserMessage: Identifiable, Equatable, Sendable {
    let seq: Int
    var text: String
    var id: Int { seq }
}

struct AssistantMessage: Identifiable, Equatable, Sendable {
    let seq: Int
    var text: String
    var isLast: Bool
    var isCutOff: Bool
    var id: Int { seq }
}

enum NoticeKind: Equatable, Sendable {
    case note, system, stage, goal, agentSays(String), other(String)
}

struct Notice: Identifiable, Equatable, Sendable {
    let seq: Int
    var lastSeq: Int
    var kind: NoticeKind
    var text: String
    var failed: Bool
    var count: Int
    var id: Int { seq }
}

struct TranscriptFailure: Identifiable, Equatable, Sendable {
    let seq: Int
    var message: String
    var tool: String?
    var id: Int { seq }
}

struct PlanItem: Equatable, Sendable {
    enum State: Equatable, Sendable { case pending, inProgress, done }
    var text: String
    var state: State
}

struct PlanSnapshot: Identifiable, Equatable, Sendable {
    let firstSeq: Int
    var lastSeq: Int
    var items: [PlanItem]
    var raw: String
    var id: Int { firstSeq }
    var doneCount: Int { items.filter { $0.state == .done }.count }
}

// MARK: - Items

enum TranscriptItem: Identifiable, Equatable, Sendable {
    case user(UserMessage)
    case assistant(AssistantMessage)
    case steps(StepGroup)
    case notice(Notice)
    case failure(TranscriptFailure)
    case plan(PlanSnapshot)

    var id: String {
        switch self {
        case .user(let m): return "u\(m.seq)"
        case .assistant(let m): return "a\(m.seq)"
        case .steps(let g): return "g\(g.anchor)"
        case .notice(let n): return "n\(n.seq)"
        case .failure(let f): return "f\(f.seq)"
        case .plan(let p): return "p\(p.firstSeq)"
        }
    }

    var lastSeq: Int {
        switch self {
        case .user(let m): return m.seq
        case .assistant(let m): return m.seq
        case .steps(let g): return g.lastSeq
        case .notice(let n): return n.lastSeq
        case .failure(let f): return f.seq
        case .plan(let p): return p.lastSeq
        }
    }

    var copyText: String {
        switch self {
        case .user(let m): return m.text
        case .assistant(let m): return m.text
        case .steps(let g):
            return g.steps.map { $0.summary.isEmpty ? $0.name : "\($0.name): \($0.summary)" }
                .joined(separator: "\n")
        case .notice(let n): return n.text
        case .failure(let f): return f.message
        case .plan(let p): return p.raw
        }
    }
}

enum TaskOutcome: Equatable, Sendable {
    case finished
    case failed(String)
}

// MARK: - Transcript

struct Transcript: Equatable, Sendable {
    var items: [TranscriptItem]
    var outcome: TaskOutcome?
    var lastSeq: Int
    var windowMayBeTruncated: Bool
    var awaitingStep: ToolStep?

    static let empty = Transcript(items: [], outcome: nil, lastSeq: 0, windowMayBeTruncated: false, awaitingStep: nil)

    private init(items: [TranscriptItem], outcome: TaskOutcome?, lastSeq: Int, windowMayBeTruncated: Bool, awaitingStep: ToolStep?) {
        self.items = items
        self.outcome = outcome
        self.lastSeq = lastSeq
        self.windowMayBeTruncated = windowMayBeTruncated
        self.awaitingStep = awaitingStep
    }

    /// Pass `previous` (the transcript built from the prior refresh) so step groups that
    /// straddle the sliding window edge keep their id, expanded state and no re-insert animation.
    init(events rawEvents: [HostEvent], taskRunning: Bool, previous: Transcript? = nil) {
        let events = rawEvents.sorted { $0.seq < $1.seq }
        var b = TranscriptBuilder()
        for e in events { b.consume(e) }
        let result = b.finish(taskRunning: taskRunning)
        self.items = Transcript.inheritingIDs(result.items, from: previous?.items ?? [])
        self.outcome = result.outcome
        self.awaitingStep = result.awaiting
        self.lastSeq = events.reduce(0) { max($0, $1.seq) }
        let firstKind = events.first.map { TranscriptBuilder.normalizedKind($0.kind) }
        self.windowMayBeTruncated = events.count >= 40 && firstKind != "user"
    }

    private static func inheritingIDs(_ new: [TranscriptItem], from old: [TranscriptItem]) -> [TranscriptItem] {
        var seqToAnchor: [Int: Int] = [:]
        for case .steps(let g) in old {
            for s in g.steps {
                seqToAnchor[s.seq] = g.anchor
                if let o = s.outputSeq { seqToAnchor[o] = g.anchor }
            }
        }
        if seqToAnchor.isEmpty { return new }
        return new.map { item in
            guard case .steps(var g) = item else { return item }
            for s in g.steps {
                if let a = seqToAnchor[s.seq] ?? s.outputSeq.flatMap({ seqToAnchor[$0] }) {
                    g.anchor = a
                    break
                }
            }
            return .steps(g)
        }
    }

    var lastAssistant: AssistantMessage? {
        for item in items.reversed() {
            if case .assistant(let m) = item { return m }
        }
        return nil
    }

    var hasFailureItem: Bool {
        items.contains { if case .failure = $0 { return true } else { return false } }
    }

    func plainText(title: String, machine: String?) -> String {
        var lines: [String] = []
        let t = title.trimmingCharacters(in: .whitespacesAndNewlines)
        lines.append(t.isEmpty ? "Cully task" : t)
        if let m = machine?.trimmingCharacters(in: .whitespacesAndNewlines), !m.isEmpty {
            lines.append("Machine: \(m)")
        }
        for item in items {
            lines.append("")
            switch item {
            case .user(let m): lines.append("You: \(m.text)")
            case .assistant(let m): lines.append("Assistant: \(m.text)")
            case .steps(let g):
                lines.append(g.title)
                for s in g.steps {
                    let head = s.summary.isEmpty ? s.name : "\(s.name): \(s.summary)"
                    lines.append("- \(head)\(s.status == .failed ? " (failed)" : "")")
                }
            case .notice(let n): lines.append(n.text)
            case .failure(let f): lines.append("Failed: \(f.message)")
            case .plan(let p): lines.append("Plan:\n\(p.raw)")
            }
        }
        return lines.joined(separator: "\n")
    }
}

// MARK: - Builder

private struct TranscriptBuilder {
    private static let cutLimit = 2000
    private static let summaryLimit = 240

    var items: [TranscriptItem] = []
    var outcome: TaskOutcome?

    /// The step group still accepting tool events (it is logically the last item).
    private var current: StepGroup?
    /// Indices into `current.steps` for tool calls that have not seen a result (FIFO).
    private var pending: [Int] = []
    private var planIndex: Int?
    /// (index of the closed steps item, its unanswered step indices) when only assistant text followed it.
    private var reopenable: (Int, [Int])?
    private var stageIndex: [String: Int] = [:]

    static func normalizedKind(_ kind: String) -> String {
        kind.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    }

    private static func isCutOff(_ s: String) -> Bool {
        s.count >= cutLimit && s.hasSuffix("…")
    }

    private mutating func flush() {
        if let g = current { items.append(.steps(g)) }
        current = nil
        pending = []
    }

    private mutating func append(_ item: TranscriptItem) {
        var keep: (Int, [Int])?
        if case .assistant = item, current != nil, !pending.isEmpty { keep = (items.count, pending) }
        flush()
        reopenable = keep
        items.append(item)
    }

    mutating func consume(_ e: HostEvent) {
        let kind = Self.normalizedKind(e.kind)
        let raw = e.text ?? ""
        let text = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        let tool = (e.tool ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let failed = e.failed == true

        switch kind {
        case "queue_update":
            return
        case "user":
            guard !text.isEmpty else { return }
            append(.user(UserMessage(seq: e.seq, text: text)))
            outcome = nil
            planIndex = nil
            stageIndex = [:]
        case "text", "assistant":
            guard !text.isEmpty else { return }
            append(.assistant(AssistantMessage(seq: e.seq, text: text, isLast: false, isCutOff: Self.isCutOff(raw))))
        case "tool", "tool_use":
            addTool(e, name: tool, text: text)
        case "tool_result":
            addResult(e, text: text, failed: failed, rawText: raw)
        case "result":
            if failed {
                let msg = text.isEmpty ? "The task failed." : text
                addFailure(seq: e.seq, message: msg, tool: tool)
                outcome = .failed(msg)
            } else {
                outcome = .finished
                if !text.isEmpty, text != lastAssistantTextInTurn() {
                    append(.assistant(AssistantMessage(seq: e.seq, text: text, isLast: false, isCutOff: Self.isCutOff(raw))))
                }
            }
        case "error":
            addFailure(seq: e.seq, message: text.isEmpty ? "Something went wrong." : text, tool: tool)
        case "plan":
            addPlan(e, text: text)
        case "stage":
            addStage(e, text: text, failed: failed)
        case "note":
            addNotice(e, kind: .note, text: text, failed: failed)
        case "system":
            var t = text
            if t.hasPrefix("Cully:") { t = String(t.dropFirst("Cully:".count)).trimmingCharacters(in: .whitespacesAndNewlines) }
            addNotice(e, kind: .system, text: t, failed: failed)
        case "goal":
            addNotice(e, kind: .goal, text: text, failed: failed)
        case "agent_says":
            addNotice(e, kind: .agentSays(tool), text: text, failed: failed)
        default:
            addNotice(e, kind: .other(kind.isEmpty ? "event" : kind), text: text, failed: failed)
        }
    }

    // MARK: Tools

    private mutating func addTool(_ e: HostEvent, name: String, text: String) {
        let step = ToolStep(
            seq: e.seq,
            name: name.isEmpty ? "Tool" : name,
            summary: Self.summarize(text),
            output: nil,
            outputSeq: nil,
            status: .noOutput,
            family: ToolFamily.classify(name),
            outputCutOff: false
        )
        if current == nil {
            flush()
            current = StepGroup(firstSeq: e.seq, steps: [step])
            pending = [0]
        } else {
            current?.steps.append(step)
            pending.append((current?.steps.count ?? 1) - 1)
        }
    }

    private mutating func addResult(_ e: HostEvent, text: String, failed: Bool, rawText: String) {
        let status: StepStatus = failed ? .failed : .succeeded
        let output: String? = text.isEmpty ? nil : text
        let cut = Self.isCutOff(rawText)
        if current != nil, !pending.isEmpty {
            let idx = pending.removeFirst()
            if var g = current, g.steps.indices.contains(idx) {
                g.steps[idx].status = status
                g.steps[idx].output = output
                g.steps[idx].outputSeq = e.seq
                g.steps[idx].outputCutOff = cut
                current = g
            }
            return
        }
        if current == nil, let (gi, pend) = reopenable, gi == items.count - 2,
           items.indices.contains(gi), case .steps(let g) = items[gi], !pend.isEmpty {
            var g2 = g
            var rest = pend
            let idx = rest.removeFirst()
            if g2.steps.indices.contains(idx) {
                g2.steps[idx].status = status
                g2.steps[idx].output = output
                g2.steps[idx].outputSeq = e.seq
                g2.steps[idx].outputCutOff = cut
                g2.refresh(live: false)
                items[gi] = .steps(g2)
                reopenable = rest.isEmpty ? nil : (gi, rest)
                return
            }
        }
        // Orphan result (its call fell out of the window, or was already closed).
        if output == nil && !failed { return }
        let step = ToolStep(seq: e.seq, name: "Output", summary: "", output: output, outputSeq: e.seq,
                            status: status, family: .other, outputCutOff: cut)
        if current == nil {
            flush()
            current = StepGroup(firstSeq: e.seq, steps: [step])
            pending = []
        } else {
            current?.steps.append(step)
        }
    }

    private static func summarize(_ text: String) -> String {
        let firstLine = text.split(whereSeparator: { $0.isNewline }).first.map(String.init) ?? ""
        let t = firstLine.trimmingCharacters(in: .whitespaces)
        if t.count > summaryLimit { return String(t.prefix(summaryLimit)) + "…" }
        return t
    }

    // MARK: Failure

    private mutating func addFailure(seq: Int, message: String, tool: String) {
        flush()
        if let last = items.last, case .failure(var f) = last {
            let existing = f.message.split(separator: "\n", omittingEmptySubsequences: true).map(String.init)
            for line in message.split(separator: "\n", omittingEmptySubsequences: true).map(String.init)
            where !existing.contains(line) && !f.message.contains(line) {
                f.message += "\n" + line
            }
            if f.tool == nil, !tool.isEmpty { f.tool = tool }
            items[items.count - 1] = .failure(f)
            return
        }
        items.append(.failure(TranscriptFailure(seq: seq, message: message, tool: tool.isEmpty ? nil : tool)))
    }

    // MARK: Plan

    private mutating func addPlan(_ e: HostEvent, text: String) {
        guard !text.isEmpty else { return }
        let parsed = Self.parsePlan(text)
        if let i = planIndex, items.indices.contains(i), case .plan(var p) = items[i] {
            p.items = parsed
            p.raw = text
            p.lastSeq = e.seq
            items[i] = .plan(p)
            return
        }
        append(.plan(PlanSnapshot(firstSeq: e.seq, lastSeq: e.seq, items: parsed, raw: text)))
        planIndex = items.count - 1
    }

    static func parsePlan(_ text: String) -> [PlanItem] {
        var out: [PlanItem] = []
        for rawLine in text.split(whereSeparator: { $0.isNewline }) {
            var s = rawLine.trimmingCharacters(in: .whitespaces)
            if s.isEmpty || s.hasPrefix("```") { continue }
            for marker in ["- ", "* ", "• "] where s.hasPrefix(marker) {
                s = String(s.dropFirst(marker.count)).trimmingCharacters(in: .whitespaces)
                break
            }
            var state: PlanItem.State = .pending
            let boxes: [(String, PlanItem.State)] = [
                ("[x]", .done), ("[X]", .done), ("[ ]", .pending), ("[~]", .inProgress),
                ("✓", .done), ("✔", .done), ("☐", .pending),
            ]
            for (prefix, st) in boxes where s.hasPrefix(prefix) {
                state = st
                s = String(s.dropFirst(prefix.count)).trimmingCharacters(in: .whitespaces)
                break
            }
            s = stripNumbering(s)
            if s.isEmpty { continue }
            out.append(PlanItem(text: s, state: state))
        }
        return out
    }

    private static func stripNumbering(_ s: String) -> String {
        let digits = s.prefix { $0.isASCII && $0.isNumber }
        guard !digits.isEmpty, digits.count <= 3 else { return s }
        let rest = s.dropFirst(digits.count)
        guard let sep = rest.first, sep == "." || sep == ")" else { return s }
        let after = rest.dropFirst()
        guard after.first == " " else { return s }
        return after.trimmingCharacters(in: .whitespaces)
    }

    // MARK: Notices

    private static func mergeable(_ kind: NoticeKind) -> Bool {
        switch kind {
        case .note, .system, .stage, .other: return true
        case .goal, .agentSays: return false
        }
    }

    private mutating func addStage(_ e: HostEvent, text: String, failed: Bool) {
        guard !text.isEmpty else { return }
        let name = text.split(separator: ":", maxSplits: 1, omittingEmptySubsequences: false)
            .first.map { $0.trimmingCharacters(in: .whitespaces) } ?? text
        if let i = stageIndex[name], items.indices.contains(i), case .notice(var n) = items[i] {
            n.text = text
            n.lastSeq = e.seq
            n.failed = failed
            items[i] = .notice(n)
            return
        }
        addNotice(e, kind: .stage, text: text, failed: failed)
        if let i = lastNoticeIndex() { stageIndex[name] = i }
    }

    private func lastNoticeIndex() -> Int? {
        guard let last = items.last, case .notice = last else { return nil }
        return items.count - 1
    }

    private mutating func addNotice(_ e: HostEvent, kind: NoticeKind, text: String, failed: Bool) {
        guard !text.isEmpty else { return }
        flush()
        if !failed, Self.mergeable(kind), let last = items.last, case .notice(var n) = last,
           n.kind == kind, !n.failed {
            n.text = text
            n.lastSeq = e.seq
            n.count += 1
            items[items.count - 1] = .notice(n)
            return
        }
        items.append(.notice(Notice(seq: e.seq, lastSeq: e.seq, kind: kind, text: text, failed: failed, count: 1)))
    }

    // MARK: Helpers

    private func lastAssistantTextInTurn() -> String? {
        for item in items.reversed() {
            switch item {
            case .assistant(let m): return m.text
            case .user: return nil
            default: continue
            }
        }
        return nil
    }

    // MARK: Finish

    mutating func finish(taskRunning: Bool) -> (items: [TranscriptItem], outcome: TaskOutcome?, awaiting: ToolStep?) {
        var awaiting: ToolStep?
        let hasCurrent = current != nil
        if var g = current {
            var live = false
            if taskRunning, let lastPending = pending.last, g.steps.indices.contains(lastPending) {
                g.steps[lastPending].status = .running
                awaiting = g.steps[lastPending]
                live = true
            }
            g.refresh(live: live)
            items.append(.steps(g))
            current = nil
            pending = []
        }
        // Refresh derived fields of earlier groups (never live) and mark the final assistant message.
        for i in items.indices {
            if case .steps(var g) = items[i], !(hasCurrent && i == items.count - 1) {
                g.refresh(live: false)
                items[i] = .steps(g)
            }
        }
        if let idx = items.lastIndex(where: { if case .assistant = $0 { return true } else { return false } }),
           case .assistant(var m) = items[idx] {
            m.isLast = true
            items[idx] = .assistant(m)
        }
        return (items, outcome, awaiting)
    }
}
