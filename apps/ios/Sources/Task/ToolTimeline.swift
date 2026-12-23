import SwiftUI

// MARK: - ToolTimeline

/// Renders one group of consecutive tool calls as a quiet, collapsible timeline.
struct ToolTimeline: View {
    let group: StepGroup
    let awaitingApproval: Bool
    private let externalExpanded: Binding<Bool>?

    @State private var localOverride: Bool?
    @State private var showAll = false
    @State private var openOutputs: Set<Int> = []

    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    @ScaledMetric(relativeTo: .caption) private var glyphSize: CGFloat = 16

    init(group: StepGroup, awaitingApproval: Bool = false, isExpanded: Binding<Bool>? = nil) {
        self.group = group
        self.awaitingApproval = awaitingApproval
        self.externalExpanded = isExpanded
    }

    private var isAX: Bool { dynamicTypeSize.isAccessibilitySize }
    private var waiting: Bool { group.isLive && awaitingApproval }

    private var defaultExpanded: Bool { group.isLive || group.failedCount > 0 }

    private var expanded: Bool {
        if let externalExpanded { return externalExpanded.wrappedValue }
        return localOverride ?? defaultExpanded
    }

    private var isCompactSingle: Bool {
        guard group.steps.count == 1, let step = group.steps.first else { return false }
        return !hasOutput(step)
    }

    var body: some View {
        Group {
            if isCompactSingle, let step = group.steps.first {
                stepRow(step)
            } else {
                VStack(alignment: .leading, spacing: 0) {
                    header
                    if expanded {
                        expandedSteps
                            .transition(Motion.rowTransition(reduceMotion: reduceMotion))
                    }
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    // MARK: Header

    private var headerTitle: String {
        waiting ? "Waiting for approval" : group.title
    }

    private var headerSymbol: String {
        waiting ? "hand.raised.fill" : group.symbol
    }

    private var headerLabel: String {
        let n = group.steps.count
        var parts = ["\(n) tool \(n == 1 ? "step" : "steps")"]
        if group.failedCount > 0 { parts.append("\(group.failedCount) failed") }
        if waiting {
            parts.append("waiting for approval")
        } else if group.isLive || group.runningCount > 0 {
            parts.append("running")
        }
        parts.append(expanded ? "expanded" : "collapsed")
        return parts.joined(separator: ", ")
    }

    private var header: some View {
        Button {
            toggleGroup()
        } label: {
            HStack(spacing: Theme.Space.s) {
                Image(systemName: headerSymbol)
                    .font(.caption)
                    .foregroundStyle(waiting ? Color.orange : Color.secondary)
                    .frame(width: glyphSize, height: glyphSize)
                    .accessibilityHidden(true)
                Text(headerTitle)
                    .font(Theme.Typo.chip)
                    .foregroundStyle(waiting ? Color.primary : Color.secondary)
                    .multilineTextAlignment(.leading)
                    .lineLimit(isAX ? 3 : 1)
                Spacer(minLength: Theme.Space.s)
                Image(systemName: "chevron.right")
                    .font(Theme.Typo.micro.weight(.semibold))
                    .foregroundStyle(.secondary)
                    .rotationEffect(.degrees(expanded ? 90 : 0))
                    .animation(Motion.resolved(Motion.snappy, reduceMotion: reduceMotion), value: expanded)
                    .accessibilityHidden(true)
            }
            .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .ignore)
        .accessibilityAddTraits(.isButton)
        .accessibilityLabel(headerLabel.replacingOccurrences(of: ", expanded", with: "").replacingOccurrences(of: ", collapsed", with: ""))
        .accessibilityValue(expanded ? "expanded" : "collapsed")
        .accessibilityHint(expanded ? "Double tap to collapse" : "Double tap to expand")
    }

    private func toggleGroup() {
        let next = !expanded
        withAnimation(Motion.resolved(Motion.snappy, reduceMotion: reduceMotion)) {
            if let externalExpanded {
                externalExpanded.wrappedValue = next
            } else {
                localOverride = next
            }
        }
    }

    // MARK: Expanded body

    private var visibleSteps: [ToolStep] {
        if group.isLive, !showAll, group.steps.count > 3 {
            return Array(group.steps.suffix(3))
        }
        return group.steps
    }

    private var hiddenCount: Int {
        group.isLive && !showAll ? max(0, group.steps.count - 3) : 0
    }

    @ViewBuilder
    private var expandedSteps: some View {
        let content = VStack(alignment: .leading, spacing: 0) {
            if hiddenCount > 0 {
                Button {
                    withAnimation(Motion.resolved(Motion.snappy, reduceMotion: reduceMotion)) {
                        showAll = true
                    }
                } label: {
                    Text("+\(hiddenCount) earlier steps")
                        .font(Theme.Typo.meta)
                        .foregroundStyle(.secondary)
                        .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityHint("Double tap to show all steps")
            }
            ForEach(visibleSteps) { step in
                stepRow(step)
            }
        }
        if isAX {
            content
        } else {
            HStack(alignment: .top, spacing: Theme.Space.s) {
                Rectangle()
                    .fill(Color(.separator))
                    .frame(width: 1)
                    .accessibilityHidden(true)
                content
            }
            .padding(.leading, Theme.Space.m)
        }
    }

    // MARK: Step row

    private func hasOutput(_ step: ToolStep) -> Bool {
        guard let output = step.output else { return false }
        return !output.isEmpty
    }

    private func isOpen(_ step: ToolStep) -> Bool {
        openOutputs.contains(step.seq)
    }

    private func stepStatusWord(_ step: ToolStep) -> String {
        switch step.status {
        case .failed: return "failed"
        case .running: return (group.isLive && awaitingApproval) ? "waiting for approval" : "running"
        case .succeeded: return "succeeded"
        case .noOutput: return "no output"
        }
    }

    private func stepLabel(_ step: ToolStep) -> String {
        var parts = [step.name]
        if !step.summary.isEmpty { parts.append(step.summary) }
        parts.append(stepStatusWord(step))
        let text = parts.joined(separator: ", ")
        return step.status == .failed ? "Failed \(text)" : text
    }

    @ViewBuilder
    private func stepGlyph(_ step: ToolStep) -> some View {
        switch step.status {
        case .failed:
            Image(systemName: "xmark.octagon.fill")
                .font(.caption)
                .foregroundStyle(Color.red)
        case .running:
            if group.isLive && awaitingApproval {
                Image(systemName: "hand.raised.fill")
                    .font(.caption)
                    .foregroundStyle(Color.orange)
            } else if reduceMotion {
                Image(systemName: "circle.dotted")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            } else {
                ProgressView()
                    .controlSize(.mini)
            }
        case .succeeded, .noOutput:
            Image(systemName: step.family.symbol)
                .font(.caption)
                .foregroundStyle(.secondary)
        }
    }

    @ViewBuilder
    private func stepHeaderContent(_ step: ToolStep, expandable: Bool) -> some View {
        let glyph = stepGlyph(step)
            .frame(width: glyphSize, height: glyphSize)
            .accessibilityHidden(true)
        let name = Text(step.name)
            .font(Theme.Typo.chip)
            .foregroundStyle(step.status == .failed ? Color.red : Color.secondary)
        let summary = Text(step.summary)
            .font(Theme.Typo.meta)
            .foregroundStyle(.secondary)
        let chevron = Image(systemName: "chevron.right")
            .font(Theme.Typo.micro.weight(.semibold))
            .foregroundStyle(.secondary)
            .rotationEffect(.degrees(isOpen(step) ? 90 : 0))
            .animation(Motion.resolved(Motion.snappy, reduceMotion: reduceMotion), value: isOpen(step))
            .accessibilityHidden(true)

        if isAX {
            VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                HStack(spacing: Theme.Space.s) {
                    glyph
                    name.lineLimit(2)
                    Spacer(minLength: Theme.Space.s)
                    if expandable { chevron }
                }
                if !step.summary.isEmpty {
                    summary
                        .lineLimit(3)
                        .truncationMode(.middle)
                        .multilineTextAlignment(.leading)
                }
            }
            .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
        } else {
            HStack(spacing: Theme.Space.s) {
                glyph
                name.lineLimit(1)
                summary
                    .lineLimit(1)
                    .truncationMode(.middle)
                Spacer(minLength: Theme.Space.xs)
                if expandable { chevron }
            }
            .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
        }
    }

    @ViewBuilder
    private func stepRow(_ step: ToolStep) -> some View {
        let failed = step.status == .failed
        let output = step.output ?? ""
        let hasOut = !output.isEmpty
        let expandable = hasOut && !failed
        let open = isOpen(step)

        VStack(alignment: .leading, spacing: Theme.Space.xs) {
            if expandable {
                Button {
                    withAnimation(Motion.resolved(Motion.snappy, reduceMotion: reduceMotion)) {
                        if open {
                            openOutputs.remove(step.seq)
                        } else {
                            openOutputs.insert(step.seq)
                        }
                    }
                } label: {
                    stepHeaderContent(step, expandable: true)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityElement(children: .ignore)
                .accessibilityAddTraits(.isButton)
                .accessibilityLabel(stepLabel(step))
                .accessibilityValue(open ? "expanded" : "collapsed")
                .accessibilityHint("Double tap to show output")
            } else {
                stepHeaderContent(step, expandable: false)
                    .accessibilityElement(children: .ignore)
                    .accessibilityLabel(stepLabel(step))
            }

            if failed && hasOut {
                outputBlock(step, output: output, style: .failedOutput, limit: Theme.Limits.failedOutput)
                    .padding(.bottom, Theme.Space.xs)
            } else if expandable && open {
                outputBlock(step, output: output, style: .output, limit: Theme.Limits.code)
                    .padding(.bottom, Theme.Space.xs)
                    .transition(Motion.rowTransition(reduceMotion: reduceMotion))
            }
        }
        .padding(.leading, failed ? Theme.Space.s : 0)
        .overlay(alignment: .leading) {
            if failed {
                Rectangle()
                    .fill(Color.red)
                    .frame(width: 2)
                    .accessibilityHidden(true)
            }
        }
    }

    @ViewBuilder
    private func outputBlock(_ step: ToolStep, output: String, style: CodeBlockStyle, limit: Int) -> some View {
        VStack(alignment: .leading, spacing: Theme.Space.xs) {
            CodeBlockView(output, style: style, collapsedLineLimit: limit)
            if step.outputCutOff {
                Text("Output cut off at 2,000 characters")
                    .font(Theme.Typo.micro)
                    .foregroundStyle(.secondary)
            }
        }
    }
}

// MARK: - NoticeRow

/// Low-weight, card-less row for notes, stages, goals and agent remarks.
struct NoticeRow: View {
    let notice: Notice

    @State private var showMore = false
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize

    init(notice: Notice) {
        self.notice = notice
    }

    private var displayText: String {
        notice.count > 1 ? "\(notice.text) \u{00D7}\(notice.count)" : notice.text
    }

    var body: some View {
        if notice.failed {
            failedRow
        } else {
            switch notice.kind {
            case .goal:
                goalRow
            case .agentSays(let agent):
                agentSaysRow(agent)
            case .note, .system, .stage, .other:
                quietRow
            }
        }
    }

    private var quietRow: some View {
        Text(displayText)
            .font(Theme.Typo.micro)
            .foregroundStyle(.secondary)
            .lineLimit(dynamicTypeSize.isAccessibilitySize ? 3 : 1)
            .truncationMode(.middle)
            .multilineTextAlignment(.center)
            .frame(maxWidth: .infinity, alignment: .center)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(displayText)
    }

    private var failedRow: some View {
        HStack(alignment: .firstTextBaseline, spacing: Theme.Space.s) {
            Image(systemName: "exclamationmark.triangle.fill")
                .font(Theme.Typo.meta)
                .foregroundStyle(Color.red)
                .accessibilityHidden(true)
            Text(displayText)
                .font(Theme.Typo.meta)
                .foregroundStyle(.primary)
                .lineLimit(3)
                .multilineTextAlignment(.leading)
            Spacer(minLength: 0)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Failed, \(displayText)")
    }

    private var goalRow: some View {
        HStack(alignment: .firstTextBaseline, spacing: Theme.Space.s) {
            Image(systemName: "target")
                .font(Theme.Typo.meta)
                .foregroundStyle(.secondary)
                .accessibilityHidden(true)
            Text(displayText)
                .font(Theme.Typo.meta)
                .foregroundStyle(.secondary)
                .lineLimit(showMore ? nil : Theme.Limits.compact)
                .multilineTextAlignment(.leading)
            Spacer(minLength: 0)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Goal, \(displayText)")
    }

    private func isLong(_ text: String) -> Bool {
        text.count > 240 || text.split(separator: "\n", omittingEmptySubsequences: false).count > Theme.Limits.compact
    }

    private func agentSaysRow(_ agent: String) -> some View {
        let name = Theme.agentName(agent) ?? (agent.isEmpty ? "Agent" : agent)
        let long = isLong(notice.text)
        return VStack(alignment: .leading, spacing: Theme.Space.xs) {
            HStack(spacing: Theme.Space.s) {
                Image(systemName: Theme.agentSymbol(agent))
                    .font(Theme.Typo.meta)
                    .foregroundStyle(.secondary)
                    .accessibilityHidden(true)
                Text("\(name) replied:")
                    .font(Theme.Typo.meta.weight(.semibold))
                    .foregroundStyle(.secondary)
            }
            HStack(alignment: .top, spacing: Theme.Space.s) {
                Rectangle()
                    .fill(Color(.separator))
                    .frame(width: 2)
                    .accessibilityHidden(true)
                MarkdownView(notice.text, style: .compact)
                    .lineLimit(showMore ? nil : Theme.Limits.compact)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
            if long {
                Button {
                    withAnimation(Motion.resolved(Motion.snappy, reduceMotion: reduceMotion)) {
                        showMore.toggle()
                    }
                } label: {
                    Text(showMore ? "Show less" : "Show more")
                        .font(Theme.Typo.meta.weight(.semibold))
                        .foregroundStyle(Theme.accent)
                        .frame(minHeight: 44, alignment: .leading)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityValue(showMore ? "expanded" : "collapsed")
                .accessibilityHint(showMore ? "Double tap to show less" : "Double tap to show the full reply")
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}
