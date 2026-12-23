import SwiftUI

// MARK: - Actions

/// Everything the screen needs from the outside world. Always used on the main actor.
@MainActor
struct TaskDetailActions {
    var load: @MainActor () async throws -> HostDetail
    var reply: @MainActor (String) async throws -> Void
    var stop: @MainActor () async throws -> Void
    var decide: @MainActor (_ permission: String, _ allow: Bool, _ hash: String) async throws -> Void = { _, _, _ in }

    static func live(store: HostStore, taskID: String) -> TaskDetailActions {
        TaskDetailActions(
            load: { try await store.detail(taskID) },
            reply: { try await store.reply(taskID, text: $0) },
            stop: { try await store.stop(taskID) },
            decide: { try await store.decide(taskID, permission: $0, allow: $1, hash: $2) }
        )
    }
}

// MARK: - Scroll tracking

private let scrollSpaceName = "cully.scroll"
private let bottomID = "cully.bottom"

private struct SentinelMinYKey: PreferenceKey {
    static let defaultValue: CGFloat = .greatestFiniteMagnitude
    static func reduce(value: inout CGFloat, nextValue: () -> CGFloat) { value = nextValue() }
}

private struct ViewportHeightKey: PreferenceKey {
    static let defaultValue: CGFloat = 0
    static func reduce(value: inout CGFloat, nextValue: () -> CGFloat) { value = nextValue() }
}

private struct ComposerHeightKey: PreferenceKey {
    static let defaultValue: CGFloat = 0
    static func reduce(value: inout CGFloat, nextValue: () -> CGFloat) { value = nextValue() }
}

private struct PollKey: Hashable {
    let active: Bool
    let scene: Bool
}

// MARK: - Screen

struct TaskDetailScreen: View {
    let task: HostTask
    let mode: TaskMode?
    let actions: TaskDetailActions
    let pollInterval: TimeInterval

    init(task: HostTask, mode: TaskMode? = nil, actions: TaskDetailActions, pollInterval: TimeInterval = 3) {
        self.task = task
        self.mode = mode
        self.actions = actions
        self.pollInterval = pollInterval
    }

    @State private var lastEvents: [HostEvent] = []
    @State private var lastRunning = false
    @State private var loadedTask: HostTask?
    @State private var transcript = Transcript.empty
    @State private var prefill = DraftPrefill(id: 0, text: "")
    @State private var shareText = ""
    @State private var loadGeneration = 0
    @State private var stopping = false
    @State private var failureAnnounced = false
    @State private var sending = false
    @State private var failedPolls = 0
    @State private var lastLoadedAt: Date?
    @State private var actionError: String?
    @State private var permissions: [HostPermission] = []
    @State private var sentDecisions: [String: String] = [:]
    @State private var loadedOnce = false
    @State private var didInitialScroll = false
    @State private var expanded: [String: Bool] = [:]
    @State private var focusTrigger = 0
    @State private var atBottom = true
    @State private var hasNew = false
    @State private var lastPhase: TaskPhase?
    @State private var finishedBounce = 0
    @State private var viewportHeight: CGFloat = 0
    @State private var composerHeight: CGFloat = 0
    @State private var lastSeenSeq = 0
    @State private var lastFailureID: Int?

    @Environment(\.dynamicTypeSize) private var typeSize
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.scenePhase) private var scenePhase

    private var current: HostTask { loadedTask ?? task }
    private var phase: TaskPhase { TaskPhase(task: current) }
    private var approvals: Int { current.approvals ?? 0 }
    private var machine: String { Theme.machineName(current.host) }

    // MARK: Body

    var body: some View {
        ScrollViewReader { proxy in
            scroll()
                .background(Theme.Surface.canvas)
                .refreshable { await load() }
                .scrollDismissesKeyboard(.interactively)
                .safeAreaInset(edge: .top, spacing: 0) { topChrome }
                .safeAreaInset(edge: .bottom, spacing: 0) {
                    composer
                        .background(
                            GeometryReader { geo in
                                Color.clear.preference(key: ComposerHeightKey.self, value: geo.size.height)
                            }
                        )
                }
                .onPreferenceChange(ComposerHeightKey.self) { composerHeight = $0 }
                .overlay(alignment: .bottomTrailing) { jumpPill(proxy: proxy) }
                .onChange(of: loadedOnce) { isLoaded in
                    guard isLoaded else { return }
                    Task { @MainActor in
                        await Task.yield()
                        proxy.scrollTo(bottomID, anchor: .bottom)
                        didInitialScroll = true
                        atBottom = true
                        // Row heights are estimated by the lazy stack; settle and scroll once more.
                        try? await Task.sleep(nanoseconds: 120_000_000)
                        proxy.scrollTo(bottomID, anchor: .bottom)
                        atBottom = true
                    }
                }
                .onChange(of: transcript) { newValue in
                    followTranscript(newValue, proxy: proxy)
                }
                .onChange(of: atBottom) { isBottom in
                    if isBottom { hasNew = false }
                }
                .onChange(of: phase) { newPhase in
                    handlePhaseChange(newPhase)
                }
        }
        .navigationTitle(current.title)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .navigationBarTrailing) {
                ShareLink(item: shareText) {
                    Label("Share transcript", systemImage: "square.and.arrow.up")
                }
            }
        }
        .task(id: PollKey(active: phase.isActive, scene: scenePhase == .active)) {
            await pollLoop()
        }
    }

    // MARK: Scroll view

    private func scroll() -> some View {
        ScrollView {
            VStack(spacing: 0) {
                LazyVStack(alignment: .leading, spacing: 0) {
                    rows()
                }
                .animation(
                    didInitialScroll ? Motion.resolved(Motion.insert, reduceMotion: reduceMotion) : nil,
                    value: transcript.items.map(\.id)
                )
                .accessibilityElement(children: .contain)

                Color.clear
                    .frame(height: 1)
                    .id(bottomID)
                    .accessibilityHidden(true)
                    .background(
                        GeometryReader { geo in
                            Color.clear.preference(
                                key: SentinelMinYKey.self,
                                value: geo.frame(in: .named(scrollSpaceName)).minY
                            )
                        }
                    )
            }
            .padding(.horizontal, Theme.Space.l)
            .frame(maxWidth: Theme.Space.maxContentWidth)
            .frame(maxWidth: .infinity)
        }
        .coordinateSpace(name: scrollSpaceName)
        .background(
            GeometryReader { geo in
                Color.clear.preference(key: ViewportHeightKey.self, value: geo.size.height)
            }
        )
        .onPreferenceChange(ViewportHeightKey.self) { viewportHeight = $0 }
        .onPreferenceChange(SentinelMinYKey.self) { minY in
            updateAtBottom(sentinelMinY: minY)
        }
    }

    private func updateAtBottom(sentinelMinY: CGFloat) {
        guard didInitialScroll, viewportHeight > 0, sentinelMinY < .greatestFiniteMagnitude else { return }
        let distance = sentinelMinY - viewportHeight
        if distance <= 80 {
            if !atBottom { atBottom = true }
        } else if distance > 160 {
            if atBottom { atBottom = false }
        }
    }

    // MARK: Rows

    @ViewBuilder
    private func rows() -> some View {
        if typeSize.isAccessibilitySize {
            banners
                .padding(.top, Theme.Space.s)
        }

        TaskMetaRow(task: current, mode: mode)
            .padding(.top, Theme.Space.s)

        if transcript.windowMayBeTruncated {
            Text("Earlier activity isn't shown. This view keeps the latest 40 events.")
                .font(Theme.Typo.meta)
                .foregroundStyle(.secondary)
                .frame(maxWidth: .infinity, alignment: .center)
                .multilineTextAlignment(.center)
                .padding(.top, Theme.Space.tightGap)
        }

        if lastEvents.isEmpty && !loadedOnce && failedPolls == 0 {
            TranscriptSkeleton()
                .padding(.top, Theme.Space.itemGap)
        } else if lastEvents.isEmpty && !loadedOnce {
            // The first load failed: stop the shimmer; the banner above carries the error and Retry.
            EmptyStateView(
                systemImage: "wifi.exclamationmark",
                title: "Can't load this task",
                message: "Check your connection, then retry."
            )
            .padding(.top, Theme.Space.xl)
        } else if transcript.items.isEmpty {
            EmptyStateView(
                systemImage: "text.bubble",
                title: "No activity yet",
                message: "Replies and steps will appear here."
            )
            .padding(.top, Theme.Space.xl)
        } else {
            let items = transcript.items
            let lastIndex = items.count - 1
            ForEach(Array(items.enumerated()), id: \.element.id) { index, item in
                row(item: item, isLast: index == lastIndex)
                    .padding(.top, topPadding(index: index, items: items))
                    .transition(Motion.rowTransition(reduceMotion: reduceMotion))
            }
            tail(items: items)
        }
    }

    private func isTight(_ item: TranscriptItem) -> Bool {
        switch item {
        case .steps, .notice: return true
        default: return false
        }
    }

    private func topPadding(index: Int, items: [TranscriptItem]) -> CGFloat {
        if isTight(items[index]) { return Theme.Space.tightGap }
        if index > 0, isTight(items[index - 1]) { return Theme.Space.tightGap }
        return Theme.Space.itemGap
    }

    private func expansion(_ id: String, default value: Bool) -> Binding<Bool> {
        Binding(
            get: { expanded[id] ?? value },
            set: { expanded[id] = $0 }
        )
    }

    private var latestPlan: PlanSnapshot? {
        for item in transcript.items.reversed() {
            if case .plan(let snapshot) = item { return snapshot }
        }
        return nil
    }

    @ViewBuilder
    private func row(item: TranscriptItem, isLast: Bool) -> some View {
        switch item {
        case .user(let message):
            UserBubble(message: message)

        case .assistant(let message):
            if mode == .plan && phase == .done && message.isLast {
                PlanCard(
                    plan: latestPlan,
                    result: message,
                    mode: mode,
                    phase: phase,
                    machine: current.host,
                    isExpanded: expansion(item.id, default: true),
                    onCarryOut: approvals == 0 ? { text in
                        prefill = DraftPrefill(id: prefill.id + 1, text: text)
                        focusTrigger += 1
                    } : nil
                )
            } else {
                ResponseCard(
                    message: message,
                    agent: current.agent,
                    isStreaming: phase == .working && message.isLast && isLast,
                    defaultExpanded: message.isLast,
                    isExpanded: expansion(item.id, default: message.isLast)
                )
            }

        case .steps(let group):
            ToolTimeline(
                group: group,
                awaitingApproval: phase == .needsApproval,
                isExpanded: expansion(item.id, default: group.isLive || group.failedCount > 0)
            )

        case .notice(let notice):
            NoticeRow(notice: notice)

        case .failure(let failure):
            FailureCard(failure: failure)

        case .plan(let snapshot):
            PlanCard(
                plan: snapshot,
                result: nil,
                mode: mode,
                phase: phase,
                machine: current.host,
                isExpanded: expansion(item.id, default: true),
                onCarryOut: nil
            )
        }
    }

    // MARK: Tail

    private var showsBanner: Bool { failedPolls >= 2 || actionError != nil }

    private func lastIsStreamingAssistant(_ items: [TranscriptItem]) -> Bool {
        if case .assistant(let message)? = items.last { return message.isLast && phase == .working }
        return false
    }

    @ViewBuilder
    private func tail(items: [TranscriptItem]) -> some View {
        switch phase {
        case .working:
            if !lastIsStreamingAssistant(items) {
                WorkingTail()
                    .padding(.top, Theme.Space.itemGap)
            }
        case .needsApproval:
            if !permissions.isEmpty {
                VStack(spacing: Theme.Space.s) {
                    ForEach(permissions) { permission in
                        ApprovalCard(permission: permission, machine: machine, sent: sentDecisions[permission.id]) { allow in
                            Task { await decide(permission, allow: allow) }
                        }
                        .transition(.opacity.combined(with: .move(edge: .bottom)))
                    }
                }
                .padding(.top, Theme.Space.itemGap)
            } else if !showsBanner {
                ApprovalBanner(machine: machine, count: approvals, wantsToRun: wantsToRun)
                    .padding(.top, Theme.Space.itemGap)
            }
        case .yourTurn:
            StatusFooter(symbol: "arrowshape.turn.up.left.fill", text: "Your turn. Reply below to continue.", tint: .indigo,
                         accessibility: "Waiting for your reply", bounce: 0)
                .padding(.top, Theme.Space.itemGap)
        case .done:
            StatusFooter(symbol: "checkmark.circle.fill", text: "Finished", tint: .green,
                         accessibility: "Task finished", bounce: finishedBounce)
                .padding(.top, Theme.Space.itemGap)
        case .stopped:
            StatusFooter(symbol: "stop.circle.fill", text: "Stopped. Reply below to resume it where it left off.", tint: .gray,
                         accessibility: "Task stopped. Reply to resume it", bounce: 0)
                .padding(.top, Theme.Space.itemGap)
        case .failed:
            if !transcript.hasFailureItem {
                Text("Failed")
                    .font(Theme.Typo.secondary.weight(.semibold))
                    .foregroundStyle(.red)
                    .frame(maxWidth: .infinity, alignment: .center)
                    .padding(.top, Theme.Space.itemGap)
                    .accessibilityLabel("Task failed")
            }
        case .other:
            EmptyView()
        }
    }

    private var wantsToRun: String? {
        guard let step = transcript.awaitingStep else { return nil }
        return step.name + (step.summary.isEmpty ? "" : ": " + step.summary)
    }

    // MARK: Chrome

    @ViewBuilder
    private var banners: some View {
        if failedPolls >= 2 {
            ConnectionBanner(
                machine: current.host,
                lastKnown: phase,
                since: lastLoadedAt,
                onRetry: { Task { @MainActor in await load() } }
            )
            .lineLimit(typeSize.isAccessibilitySize ? 2 : nil)
        } else if let message = actionError {
            ErrorBanner(message: message, onDismiss: { actionError = nil }, compact: true)
                .lineLimit(typeSize.isAccessibilitySize ? 2 : nil)
        }
    }

    private var topChrome: some View {
        VStack(spacing: Theme.Space.xs) {
            TaskHeader(
                task: headerTask,
                phase: phase,
                isStale: failedPolls >= 1,
                lastUpdate: lastLoadedAt,
                onStop: { Task { @MainActor in await stopTask() } }
            )
            // At accessibility sizes the banners scroll with the transcript instead of
            // growing the pinned strip.
            if !typeSize.isAccessibilitySize {
                banners
            }
        }
        .frame(maxWidth: Theme.Space.maxContentWidth)
        .frame(maxWidth: .infinity)
        .padding(.horizontal, Theme.Space.l)
        .padding(.bottom, Theme.Space.xs)
        // Opaque, so transcript text scrolling under the strip never shows through the pills.
        .background(Theme.Surface.canvas)
        .overlay(alignment: .bottom) { Theme.Surface.hairline.frame(height: 1.0 / 3.0) }
    }

    /// At accessibility sizes the pinned strip drops the relative time to stay short.
    private var headerTask: HostTask {
        guard typeSize.isAccessibilitySize else { return current }
        let t = current
        return HostTask(id: t.id, title: t.title, state: t.state, last: t.last, agent: t.agent,
                        host: t.host, updated: nil, approvals: t.approvals)
    }

    private var composer: some View {
        DraftComposer(
            prefill: prefill,
            phase: phase,
            isSending: sending,
            disabledReason: failedPolls >= 2 ? "Sending is paused until the connection returns." : nil,
            focusTrigger: focusTrigger,
            onSend: { text in await send(text) }
        )
        .frame(maxWidth: Theme.Space.maxContentWidth)
        .frame(maxWidth: .infinity)
    }

    @ViewBuilder
    private func jumpPill(proxy: ScrollViewProxy) -> some View {
        if !atBottom && didInitialScroll {
            Button {
                hasNew = false
                scrollToBottom(proxy: proxy, animated: true)
            } label: {
                HStack(spacing: Theme.Space.xs) {
                    Image(systemName: "arrow.down")
                        .font(Theme.Typo.chip)
                        .accessibilityHidden(true)
                    Text("Latest")
                        .font(Theme.Typo.chip)
                    if hasNew {
                        Circle()
                            .fill(.primary)
                            .frame(width: Theme.Space.s, height: Theme.Space.s)
                            .accessibilityHidden(true)
                    }
                }
                .foregroundStyle(.primary)
                .padding(.horizontal, Theme.Space.m)
                .frame(minHeight: 44)
                .contentShape(Capsule())
                .cullyFloatingSurface()
            }
            .buttonStyle(.plain)
            .accessibilityLabel(hasNew ? "Jump to latest, new activity" : "Jump to latest")
            .padding(.trailing, Theme.Space.l)
            .padding(.bottom, composerHeight + Theme.Space.m)
            .transition(Motion.pillTransition(reduceMotion: reduceMotion))
        }
    }

    // MARK: Scrolling

    private func scrollToBottom(proxy: ScrollViewProxy, animated: Bool) {
        if animated, let animation = Motion.resolved(Motion.standard, reduceMotion: reduceMotion) {
            withAnimation(animation) { proxy.scrollTo(bottomID, anchor: .bottom) }
        } else {
            proxy.scrollTo(bottomID, anchor: .bottom)
        }
    }

    private func followTranscript(_ newValue: Transcript, proxy: ScrollViewProxy) {
        guard didInitialScroll else { return }
        if newValue.lastSeq != lastSeenSeq {
            lastSeenSeq = newValue.lastSeq
            if atBottom {
                scrollToBottom(proxy: proxy, animated: true)
            } else {
                hasNew = true
            }
        } else if atBottom {
            // Streaming tail growth under the same seq: follow without animation.
            scrollToBottom(proxy: proxy, animated: false)
        }
    }

    // MARK: Phase side effects

    private func handlePhaseChange(_ newPhase: TaskPhase) {
        let old = lastPhase
        lastPhase = newPhase
        guard let old, old != newPhase else { return }
        switch newPhase {
        case .needsApproval:
            Haptics.warning()
            A11y.announce("Waiting for approval on \(machine)")
        case .done:
            if old == .working || old == .needsApproval { finishedBounce += 1 }
            A11y.announce("Task finished")
        case .failed:
            if !failureAnnounced {
                failureAnnounced = true
                Haptics.error()
                A11y.announce("Task failed")
            }
        default:
            break
        }
        if newPhase != .failed { failureAnnounced = false }
    }

    // MARK: Loading

    private func pollLoop() async {
        while !Task.isCancelled {
            if scenePhase == .active {
                await load()
            }
            let seconds = phase.isActive ? pollInterval : max(pollInterval, 8)
            do {
                try await Task.sleep(nanoseconds: UInt64(max(seconds, 0.5) * 1_000_000_000))
            } catch {
                return
            }
        }
    }

    private func load() async {
        loadGeneration += 1
        let generation = loadGeneration
        do {
            let detail = try await actions.load()
            // A newer load started after this one; its result wins.
            guard generation == loadGeneration else { return }
            apply(detail)
        } catch {
            guard generation == loadGeneration else { return }
            if Task.isCancelled || error is CancellationError { return }
            if let urlError = error as? URLError, urlError.code == .cancelled { return }
            failedPolls += 1
        }
    }

    private func apply(_ detail: HostDetail) {
        failedPolls = 0
        lastLoadedAt = Date()
        let waiting = detail.permissions ?? []
        if waiting != permissions { permissions = waiting }
        let live = Set(waiting.map(\.id))
        if sentDecisions.contains(where: { !live.contains($0.key) }) { sentDecisions = sentDecisions.filter { live.contains($0.key) } }

        let newTask = detail.task
        let newPhase = TaskPhase(task: newTask)
        let wasLoaded = loadedOnce
        if !wasLoaded { lastPhase = newPhase }
        let taskChanged = loadedTask != newTask
        if taskChanged { loadedTask = newTask }

        let running = newPhase.isActive
        if wasLoaded && detail.events == lastEvents && running == lastRunning {
            if taskChanged { shareText = transcript.plainText(title: newTask.title, machine: newTask.host) }
            return
        }

        lastEvents = detail.events
        lastRunning = running
        let built = Transcript(events: detail.events, taskRunning: running)
        if built != transcript { transcript = built }
        shareText = built.plainText(title: newTask.title, machine: newTask.host)

        let keys = Set(built.items.map(\.id))
        let pruned = expanded.filter { keys.contains($0.key) }
        if pruned.count != expanded.count { expanded = pruned }

        var newestFailure: Int?
        for item in built.items {
            if case .failure(let failure) = item { newestFailure = failure.id }
        }
        if wasLoaded, let newestFailure, newestFailure != lastFailureID {
            failureAnnounced = true
            Haptics.error()
            A11y.announce("Task failed")
        }
        lastFailureID = newestFailure

        if !wasLoaded {
            lastSeenSeq = built.lastSeq
            loadedOnce = true
        }
    }

    // MARK: Send / stop

    /// Returns true when the reply was accepted so the composer can clear its draft.
    private func send(_ raw: String) async -> Bool {
        let text = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty, !sending else { return false }
        sending = true
        actionError = nil
        defer { sending = false }
        do {
            try await actions.reply(text)
            Haptics.success()
        } catch {
            actionError = Self.sanitised(error)
            return false
        }
        await load()
        return true
    }

    /// Sends one allow or deny. The card shows "sent" until the machine has answered and the call leaves the list.
    private func decide(_ permission: HostPermission, allow: Bool) async {
        guard sentDecisions[permission.id] == nil else { return }
        sentDecisions[permission.id] = allow ? "allow" : "deny"
        actionError = nil
        do {
            try await actions.decide(permission.id, allow, permission.hash)
        } catch {
            sentDecisions[permission.id] = nil
            actionError = Self.sanitised(error)
            return
        }
        await load()
    }

    private func stopTask() async {
        guard !stopping else { return }
        stopping = true
        actionError = nil
        defer { stopping = false }
        do {
            try await actions.stop()
            Haptics.success()
            await load()
        } catch {
            actionError = Self.sanitised(error)
        }
    }

    private static func sanitised(_ error: Error) -> String {
        let raw = error.localizedDescription
            .replacingOccurrences(of: "\n", with: " ")
            .trimmingCharacters(in: .whitespacesAndNewlines)
        if raw.isEmpty { return "Something went wrong. Try again." }
        return raw.count > 160 ? String(raw.prefix(160)) + "…" : raw
    }
}

// MARK: - Small helpers

private struct WorkingTail: View {
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        HStack(spacing: Theme.Space.s) {
            if !reduceMotion {
                TypingDots()
                    .accessibilityHidden(true)
            }
            Text("Working…")
                .font(Theme.Typo.secondary)
                .foregroundStyle(.secondary)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .accessibilityElement(children: .combine)
        .accessibilityLabel("Working")
    }
}

private struct StatusFooter: View {
    let symbol: String
    let text: String
    let tint: Color
    let accessibility: String
    let bounce: Int
    @ScaledMetric(relativeTo: .subheadline) private var iconSize: CGFloat = 16

    var body: some View {
        HStack(spacing: Theme.Space.xs) {
            Image(systemName: symbol)
                .font(.system(size: iconSize))
                .foregroundStyle(tint)
                .cullyBounce(value: bounce)
                .accessibilityHidden(true)
            Text(text)
                .font(Theme.Typo.secondary)
                .foregroundStyle(.secondary)
        }
        .frame(maxWidth: .infinity, alignment: .center)
        .accessibilityElement(children: .combine)
        .accessibilityLabel(accessibility)
    }
}

// MARK: - Draft composer

struct DraftPrefill: Equatable {
    let id: Int
    let text: String
}

/// Owns the draft so typing does not re-evaluate the whole transcript screen.
private struct DraftComposer: View {
    let prefill: DraftPrefill
    let phase: TaskPhase
    let isSending: Bool
    let disabledReason: String?
    let focusTrigger: Int
    let onSend: @MainActor (String) async -> Bool

    @State private var draft = ""

    var body: some View {
        ComposerBar(
            text: $draft,
            phase: phase,
            isSending: isSending,
            disabledReason: disabledReason,
            focusTrigger: focusTrigger,
            onSend: {
                let text = draft
                Task { @MainActor in
                    if await onSend(text), draft == text { draft = "" }
                }
            }
        )
        .onChange(of: prefill) { newValue in
            draft = newValue.text
        }
    }
}
