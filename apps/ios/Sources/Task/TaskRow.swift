import SwiftUI

/// Sorting for the task list: active work first, then newest, then title.
enum TaskOrdering {
    static func sorted(_ tasks: [HostTask]) -> [HostTask] {
        let indexed = Array(tasks.enumerated())
        let result = indexed.sorted { lhs, rhs in
            let a = lhs.element
            let b = rhs.element
            let ra = TaskPhase(task: a).sortRank
            let rb = TaskPhase(task: b).sortRank
            if ra != rb { return ra < rb }
            switch (a.updated, b.updated) {
            case let (x?, y?):
                if x != y { return x > y }
            case (nil, _?):
                return false
            case (_?, nil):
                return true
            case (nil, nil):
                break
            }
            let cmp = a.title.localizedCaseInsensitiveCompare(b.title)
            if cmp != .orderedSame { return cmp == .orderedAscending }
            return lhs.offset < rhs.offset
        }
        return result.map { $0.element }
    }
}

/// Circular state glyph: tinted fill with the phase symbol.
struct StateGlyph: View {
    let phase: TaskPhase
    let size: CGFloat

    @ScaledMetric(relativeTo: .headline) private var scale: CGFloat = 1

    init(phase: TaskPhase, size: CGFloat = 28) {
        self.phase = phase
        self.size = size
    }

    var body: some View {
        let diameter = size * scale
        ZStack {
            Circle().fill(Theme.fill(for: phase))
            Image(systemName: phase.symbol)
                .font(.system(size: diameter * 0.46, weight: .semibold))
                .foregroundStyle(Theme.color(for: phase))
        }
        .frame(width: diameter, height: diameter)
        .accessibilityHidden(true)
    }
}

struct TaskRow: View {
    let task: HostTask
    let mode: TaskMode?

    @Environment(\.dynamicTypeSize) private var dynamicTypeSize

    init(task: HostTask, mode: TaskMode? = nil) {
        self.task = task
        self.mode = mode
    }

    private var phase: TaskPhase { TaskPhase(task: task) }
    private var approvals: Int { task.approvals ?? 0 }
    private var preview: String { MarkdownParser.plainPreview(task.last ?? "") }
    private var machine: String { task.host ?? "" }
    private var agent: String? { Theme.agentName(task.agent) }

    var body: some View {
        HStack(alignment: .top, spacing: 0) {
            if phase == .needsApproval {
                Capsule()
                    .fill(Color.orange)
                    .frame(width: 2)
                    .padding(.trailing, Theme.Space.s)
                    .accessibilityHidden(true)
            }
            content
            Spacer(minLength: 0)
        }
        .padding(.vertical, Theme.Space.s)
        .frame(minHeight: 44)
        .contentShape(Rectangle())
        .accessibilityElement(children: .combine)
        .accessibilityLabel(accessibilityText)
        .accessibilityHint("Opens the task")
    }

    @ViewBuilder
    private var content: some View {
        if dynamicTypeSize.isAccessibilitySize {
            VStack(alignment: .leading, spacing: Theme.Space.s) {
                StateGlyph(phase: phase)
                details
            }
        } else {
            HStack(alignment: .top, spacing: Theme.Space.m) {
                StateGlyph(phase: phase)
                details
            }
        }
    }

    private var details: some View {
        VStack(alignment: .leading, spacing: Theme.Space.xs) {
            titleLine
            if !preview.isEmpty {
                Text(preview)
                    .font(Theme.Typo.secondary)
                    .foregroundStyle(.secondary)
                    .lineLimit(2)
                    .multilineTextAlignment(.leading)
            }
            chips
        }
    }

    @ViewBuilder
    private var titleLine: some View {
        if dynamicTypeSize.isAccessibilitySize {
            VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                titleText
                RelativeTimeText(task.updated)
                    .font(Theme.Typo.meta)
                    .foregroundStyle(.secondary)
            }
        } else {
            HStack(alignment: .firstTextBaseline, spacing: Theme.Space.s) {
                titleText
                Spacer(minLength: Theme.Space.xs)
                RelativeTimeText(task.updated)
                    .font(Theme.Typo.meta)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
                    .fixedSize()
            }
        }
    }

    private var titleText: some View {
        Text(task.title)
            .font(Theme.Typo.headline)
            .foregroundStyle(.primary)
            .lineLimit(2)
            .multilineTextAlignment(.leading)
    }

    @ViewBuilder
    private var chipItems: some View {
        if !machine.isEmpty {
            Chip(machine, systemImage: "desktopcomputer")
        }
        if let agent {
            Chip(agent, systemImage: Theme.agentSymbol(task.agent))
        }
        if let mode {
            Chip(mode.capsule)
        }
        if approvals > 0 {
            Chip("\(approvals) waiting", systemImage: "hand.raised.fill", tint: .orange, prominent: true)
        }
    }

    private var hasChips: Bool {
        !machine.isEmpty || agent != nil || mode != nil || approvals > 0
    }

    @ViewBuilder
    private var chips: some View {
        if hasChips {
            ViewThatFits(in: .horizontal) {
                HStack(spacing: Theme.Space.xs) { chipItems }
                wrappedChips
            }
        }
    }

    /// Fallback for narrow widths: two rows (identity chips, then status chips).
    private var wrappedChips: some View {
        VStack(alignment: .leading, spacing: Theme.Space.xs) {
            HStack(spacing: Theme.Space.xs) {
                if !machine.isEmpty { Chip(machine, systemImage: "desktopcomputer") }
                if let agent { Chip(agent, systemImage: Theme.agentSymbol(task.agent)) }
            }
            HStack(spacing: Theme.Space.xs) {
                if let mode { Chip(mode.capsule) }
                if approvals > 0 {
                    Chip("\(approvals) waiting", systemImage: "hand.raised.fill", tint: .orange, prominent: true)
                }
            }
        }
    }

    private var accessibilityText: String {
        var parts: [String] = [task.title, phase.label]
        if !machine.isEmpty { parts.append(machine) }
        if approvals > 0 {
            parts.append(approvals == 1 ? "1 approval waiting" : "\(approvals) approvals waiting")
        }
        if let updated = task.updated {
            let formatter = RelativeDateTimeFormatter()
            formatter.unitsStyle = .full
            parts.append("updated \(formatter.localizedString(for: updated, relativeTo: Date()))")
        }
        if !preview.isEmpty { parts.append(preview) }
        return parts.joined(separator: ". ")
    }
}

