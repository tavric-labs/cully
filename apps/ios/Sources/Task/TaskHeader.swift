import SwiftUI

// MARK: - TaskHeader (pinned single-line strip)

struct TaskHeader: View {
    let task: HostTask
    let phase: TaskPhase
    var isStale: Bool = false
    var lastUpdate: Date? = nil
    var showsTitle: Bool = false
    let onStop: () -> Void

    @Environment(\.dynamicTypeSize) private var typeSize

    init(task: HostTask, phase: TaskPhase, isStale: Bool = false, lastUpdate: Date? = nil,
         showsTitle: Bool = false, onStop: @escaping () -> Void) {
        self.task = task
        self.phase = phase
        self.isStale = isStale
        self.lastUpdate = lastUpdate
        self.showsTitle = showsTitle
        self.onStop = onStop
    }

    private var staleSince: Date? { isStale ? lastUpdate : nil }

    private var pill: some View {
        StatePill(phase: phase, approvals: task.approvals ?? 0, staleSince: staleSince)
    }

    var body: some View {
        Group {
            if typeSize.isAccessibilitySize {
                VStack(alignment: .leading, spacing: Theme.Space.s) {
                    if showsTitle {
                        Text(task.title)
                            .font(Theme.Typo.title)
                            .foregroundStyle(.primary)
                            .lineLimit(3)
                            .accessibilityAddTraits(.isHeader)
                    }
                    StatePill(phase: phase, approvals: task.approvals ?? 0, staleSince: staleSince)
                    if !isStale, task.updated != nil {
                        RelativeTimeText(task.updated)
                            .font(Theme.Typo.meta)
                            .foregroundStyle(.secondary)
                    }
                    if phase.isActive {
                        StopButton(onStop: onStop)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            } else {
                ViewThatFits(in: .horizontal) {
                    HStack(spacing: Theme.Space.s) {
                        pill
                        if !isStale, task.updated != nil {
                            RelativeTimeText(task.updated)
                                .font(Theme.Typo.meta)
                                .foregroundStyle(.secondary)
                                .lineLimit(1)
                        }
                        Spacer(minLength: Theme.Space.s)
                        if phase.isActive {
                            StopButton(onStop: onStop)
                        }
                    }
                    // Too narrow for the time as well: keep the pill and Stop on one row.
                    HStack(spacing: Theme.Space.s) {
                        pill
                        Spacer(minLength: Theme.Space.s)
                        if phase.isActive {
                            StopButton(onStop: onStop)
                        }
                    }
                    VStack(alignment: .leading, spacing: Theme.Space.xs) {
                        pill
                        if phase.isActive {
                            StopButton(onStop: onStop)
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
            }
        }
        .padding(.horizontal, Theme.Space.m)
        .padding(.vertical, Theme.Space.xs)
        .frame(maxWidth: Theme.Space.maxContentWidth)
        .frame(maxWidth: .infinity)
    }
}

private struct StopButton: View {
    let onStop: () -> Void
    @State private var confirming = false
    @ScaledMetric(relativeTo: .caption) private var glyph: CGFloat = 10

    var body: some View {
        Button {
            confirming = true
        } label: {
            HStack(spacing: Theme.Space.xs) {
                Image(systemName: "square.fill")
                    .font(.system(size: glyph))
                    .accessibilityHidden(true)
                Text("Stop")
                    .font(Theme.Typo.chip)
            }
            .foregroundStyle(Color.red)
            .padding(.horizontal, Theme.Space.m)
            .padding(.vertical, Theme.Space.xs + Theme.Space.xxs)
            .background(Capsule().fill(Theme.tint(.red)))
            .frame(minHeight: 44)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel("Stop task")
        .confirmationDialog("Stop this task?", isPresented: $confirming, titleVisibility: .visible) {
            Button("Stop task", role: .destructive) {
                Haptics.warning()
                onStop()
            }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text("The agent stops after its current step. You can send a follow-up later.")
        }
    }
}

// MARK: - StatePill

struct StatePill: View {
    let phase: TaskPhase
    var approvals: Int = 0
    var staleSince: Date? = nil

    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @ScaledMetric(relativeTo: .caption) private var dotSize: CGFloat = 8

    init(phase: TaskPhase, approvals: Int = 0, staleSince: Date? = nil) {
        self.phase = phase
        self.approvals = approvals
        self.staleSince = staleSince
    }

    private var isStale: Bool { staleSince != nil && phase.isActive }
    private var color: Color { Theme.color(for: phase) }

    var body: some View {
        content
            .id(phase)
            .transition(.opacity)
            .padding(.horizontal, Theme.Space.m - Theme.Space.xxs)
            .padding(.vertical, Theme.Space.xs + Theme.Space.xxs)
            .background(Capsule().fill(Theme.fill(for: phase)))
            .animation(Motion.resolved(Motion.snappy, reduceMotion: reduceMotion), value: phase)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(a11yLabel)
    }

    @ViewBuilder private var glyphView: some View {
        if phase == .working && !isStale {
            Circle()
                .fill(color)
                .frame(width: dotSize, height: dotSize)
                .cullyPulse(active: true)
        } else if phase == .working {
            Circle()
                .fill(color)
                .frame(width: dotSize, height: dotSize)
        } else {
            Image(systemName: phase.symbol)
                .font(Theme.Typo.chip)
                .foregroundStyle(color)
        }
    }

    private var content: some View {
        HStack(spacing: Theme.Space.xs + Theme.Space.xxs) {
            glyphView
                .accessibilityHidden(true)
            Text(phase.label)
                .font(Theme.Typo.chip)
                .foregroundStyle(.primary)
                .lineLimit(1)
            if isStale {
                Text("·")
                    .font(Theme.Typo.meta)
                    .foregroundStyle(.secondary)
                RelativeTimeText(staleSince, prefix: "last update ")
                    .font(Theme.Typo.meta)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
            }
            if phase == .needsApproval && approvals > 1 {
                Text("\(approvals)")
                    .font(Theme.Typo.micro.weight(.bold))
                    .foregroundStyle(.primary)
                    .padding(.horizontal, Theme.Space.xs + Theme.Space.xxs)
                    .padding(.vertical, Theme.Space.xxs)
                    .background(Capsule().fill(Theme.tint(color, opacity: 0.25)))
            }
        }
    }

    private var a11yLabel: String {
        var text = "Status: \(phase.label)"
        if phase == .needsApproval && approvals > 0 {
            text += ", \(approvals) pending"
        }
        if isStale, let since = staleSince {
            let formatter = RelativeDateTimeFormatter()
            formatter.unitsStyle = .full
            text += ", last updated \(formatter.localizedString(for: since, relativeTo: Date()))"
        }
        return text
    }
}

// MARK: - ApprovalBanner

struct ApprovalBanner: View {
    let machine: String?
    let count: Int
    let wantsToRun: String?

    @State private var expanded = false

    init(machine: String?, count: Int, wantsToRun: String?) {
        self.machine = machine
        self.count = count
        self.wantsToRun = wantsToRun
    }

    private var command: String? {
        let trimmed = (wantsToRun ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? nil : trimmed
    }

    private var isLong: Bool {
        guard let command else { return false }
        return command.count > 160 || command.split(separator: "\n", omittingEmptySubsequences: false).count > Theme.Limits.compact
    }

    var body: some View {
        HStack(alignment: .top, spacing: Theme.Space.m) {
            Image(systemName: "hand.raised.fill")
                .font(Theme.Typo.headline)
                .foregroundStyle(Color.orange)
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: Theme.Space.xs) {
                VStack(alignment: .leading, spacing: Theme.Space.xs) {
                    Text(CullyCopy.approvalTitle(count: max(count, 1), machine: machine))
                        .font(Theme.Typo.headline)
                        .foregroundStyle(.primary)
                        .fixedSize(horizontal: false, vertical: true)
                    Text(CullyCopy.approvalSubtitle)
                        .font(Theme.Typo.secondary)
                        .foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                    if let command {
                        Text("Wants to run: \(command)")
                            .font(Theme.Typo.codeSmall)
                            .foregroundStyle(.primary)
                            .lineLimit(expanded ? nil : Theme.Limits.compact)
                            .textSelection(.enabled)
                            .fixedSize(horizontal: false, vertical: true)
                            .padding(.top, Theme.Space.xxs)
                    }
                }
                .accessibilityElement(children: .combine)
                if command != nil {
                    VStack(alignment: .leading, spacing: Theme.Space.xs) {
                        if isLong {
                            Button {
                                withAnimation(Motion.standard) { expanded.toggle() }
                            } label: {
                                Text(expanded ? "Show less" : "Show more")
                                    .font(Theme.Typo.meta.weight(.semibold))
                                    .foregroundStyle(Color.orange)
                                    .frame(minHeight: 44, alignment: .leading)
                                    .contentShape(Rectangle())
                            }
                            .buttonStyle(.plain)
                            .accessibilityValue(expanded ? "expanded" : "collapsed")
                            .accessibilityHint("Shows the full command")
                        }
                    }
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(Theme.Space.m)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(
            RoundedRectangle(cornerRadius: Theme.Radius.card, style: .continuous)
                .fill(Theme.tint(.orange))
        )
        .fixedSize(horizontal: false, vertical: true)
        .accessibilityElement(children: .contain)
    }
}

// MARK: - TaskMetaRow

struct TaskMetaRow: View {
    let task: HostTask
    let mode: TaskMode?

    init(task: HostTask, mode: TaskMode?) {
        self.task = task
        self.mode = mode
    }

    private var machineChip: some View {
        Chip(Theme.machineName(task.host), systemImage: "desktopcomputer")
    }

    @ViewBuilder private var agentChip: some View {
        if let name = Theme.agentName(task.agent) {
            Chip(name, systemImage: Theme.agentSymbol(task.agent))
        }
    }

    @ViewBuilder private var modeChip: some View {
        if let mode {
            Chip(mode.capsule, systemImage: mode == .plan ? "doc.text.magnifyingglass" : "pencil")
        }
    }

    var body: some View {
        ViewThatFits(in: .horizontal) {
            HStack(spacing: Theme.Space.s) {
                machineChip
                agentChip
                modeChip
                Spacer(minLength: 0)
            }
            VStack(alignment: .leading, spacing: Theme.Space.xs) {
                HStack(spacing: Theme.Space.s) {
                    machineChip
                    agentChip
                }
                modeChip
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .accessibilityElement(children: .combine)
    }
}

// MARK: - Previews

#if DEBUG
private let previewTask = HostTask(id: "t1", title: "Refactor the sync worker", state: "working",
                                   last: nil, agent: "claude", host: "studio-mac",
                                   updated: Date().addingTimeInterval(-120), approvals: nil)

struct TaskHeaderStrip_Previews: PreviewProvider {
    static var previews: some View {
        VStack(spacing: Theme.Space.m) {
            TaskHeader(task: previewTask, phase: .working, onStop: {})
            TaskHeader(task: previewTask, phase: .working, isStale: true,
                       lastUpdate: Date().addingTimeInterval(-300), onStop: {})
            StatePill(phase: .needsApproval, approvals: 2)
            StatePill(phase: .done)
            StatePill(phase: .failed)
            ApprovalBanner(machine: "studio-mac", count: 2, wantsToRun: "rm -rf build && make all")
            TaskMetaRow(task: previewTask, mode: .plan)
        }
        .padding()
    }
}
#endif
