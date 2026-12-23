import SwiftUI
import UIKit

// MARK: - Mode

enum TaskMode: String, Equatable, Sendable {
    case plan, edit

    var label: String {
        switch self {
        case .plan: return "Plan only (read-only)"
        case .edit: return "Can edit files"
        }
    }

    var capsule: String {
        switch self {
        case .plan: return "Plan"
        case .edit: return "Edit"
        }
    }
}

/// Remembers, per task id, which mode the task was started in. The server does
/// not report it, so unknown tasks stay unknown.
@MainActor
enum TaskModeLedger {
    private static let modesKey = "cully.taskModes"
    private static let orderKey = "cully.taskModes.order"
    private static let cap = 200

    static func record(taskID: String, mode: TaskMode) {
        guard !taskID.isEmpty else { return }
        let defaults = UserDefaults.standard
        var modes = defaults.dictionary(forKey: modesKey) as? [String: String] ?? [:]
        var order = defaults.stringArray(forKey: orderKey) ?? []
        order.removeAll { $0 == taskID }
        order.append(taskID)
        modes[taskID] = mode.rawValue
        while order.count > cap {
            let oldest = order.removeFirst()
            modes.removeValue(forKey: oldest)
        }
        // Drop any orphans so the dictionary can never outgrow the cap.
        if modes.count > cap {
            let keep = Set(order)
            modes = modes.filter { keep.contains($0.key) }
        }
        defaults.set(modes, forKey: modesKey)
        defaults.set(order, forKey: orderKey)
    }

    static func mode(for taskID: String) -> TaskMode? {
        let modes = UserDefaults.standard.dictionary(forKey: modesKey) as? [String: String]
        guard let raw = modes?[taskID] else { return nil }
        return TaskMode(rawValue: raw)
    }
}

// MARK: - Height measurement

private struct PlanNaturalHeightKey: PreferenceKey {
    static let defaultValue: CGFloat = 0
    static func reduce(value: inout CGFloat, nextValue: () -> CGFloat) {
        value = max(value, nextValue())
    }
}

// MARK: - Card

struct PlanCard: View {
    let plan: PlanSnapshot?
    let result: AssistantMessage?
    let mode: TaskMode?
    let phase: TaskPhase
    let machine: String?
    let isExpanded: Binding<Bool>?
    let onCarryOut: ((String) -> Void)?

    init(plan: PlanSnapshot?, result: AssistantMessage?, mode: TaskMode?, phase: TaskPhase,
         machine: String?, isExpanded: Binding<Bool>? = nil,
         onCarryOut: ((String) -> Void)? = nil) {
        self.plan = plan
        self.result = result
        self.mode = mode
        self.phase = phase
        self.machine = machine
        self.isExpanded = isExpanded
        self.onCarryOut = onCarryOut
    }

    @State private var localExpanded = false
    @State private var proseExpanded = false
    @State private var naturalHeight: CGFloat = 0
    @State private var copied = false
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @ScaledMetric(relativeTo: .body) private var lineHeight: CGFloat = 23
    @ScaledMetric(relativeTo: .subheadline) private var iconSize: CGFloat = 18

    var body: some View {
        Group {
            if let result {
                resultCard(result)
            } else if let plan {
                checklistCard(plan)
            }
        }
        .accessibilityElement(children: .contain)
    }

    private var expandedBinding: Binding<Bool> { isExpanded ?? $localExpanded }

    // MARK: Checklist (A)

    private func checklistCard(_ plan: PlanSnapshot) -> some View {
        let total = plan.items.count
        let done = min(plan.doneCount, total)
        let collapsed = phase.isFinished && !expandedBinding.wrappedValue
        let current = plan.items.first { $0.state == .inProgress }
            ?? plan.items.first { $0.state == .pending }
            ?? plan.items.last
        let visible: [PlanItem] = collapsed ? (current.map { [$0] } ?? []) : plan.items
        let title = "Plan · \(done) of \(total) done"

        return VStack(alignment: .leading, spacing: Theme.Space.s) {
            HStack(spacing: Theme.Space.s) {
                Image(systemName: "checklist")
                    .font(Theme.Typo.secondary)
                    .foregroundStyle(.secondary)
                    .accessibilityHidden(true)
                Text(title)
                    .font(Theme.Typo.secondary.weight(.semibold))
                    .foregroundStyle(.primary)
                    .accessibilityAddTraits(.isHeader)
                Spacer(minLength: 0)
                if phase.isFinished && total > 1 {
                    Button {
                        withAnimation(Motion.resolved(Motion.standard, reduceMotion: reduceMotion)) {
                            expandedBinding.wrappedValue.toggle()
                        }
                    } label: {
                        Text(collapsed ? "Show all" : "Show less")
                            .font(Theme.Typo.meta.weight(.semibold))
                            .foregroundStyle(Theme.accent)
                            .frame(minHeight: 44)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityValue(collapsed ? "collapsed" : "expanded")
                    .accessibilityHint(collapsed ? "Shows every plan step" : "Shows only the current step")
                }
            }

            ProgressView(value: Double(done), total: Double(max(total, 1)))
                .progressViewStyle(.linear)
                .tint(Theme.color(for: phase == .failed ? .failed : (phase == .done ? .done : .working)))
                .animation(reduceMotion ? nil : Motion.standard, value: done)
                .accessibilityHidden(true)

            VStack(alignment: .leading, spacing: Theme.Space.s) {
                ForEach(Array(visible.enumerated()), id: \.offset) { _, item in
                    itemRow(item)
                }
            }
        }
        .cullyCard()
        .accessibilityLabel("Plan, \(done) of \(total) done")
    }

    private func itemRow(_ item: PlanItem) -> some View {
        let (symbol, color, word): (String, Color, String) = {
            switch item.state {
            case .done: return ("checkmark.circle.fill", .secondary, "done")
            case .inProgress: return ("arrow.right.circle.fill", .blue, "in progress")
            case .pending: return ("circle", .secondary, "pending")
            }
        }()
        return HStack(alignment: .firstTextBaseline, spacing: Theme.Space.s) {
            Image(systemName: symbol)
                .font(.system(size: iconSize))
                .foregroundStyle(color)
                .frame(width: iconSize + 2)
                .accessibilityHidden(true)
            Text(MarkdownInline.attributed(item.text))
                .font(Theme.Typo.secondary)
                .foregroundStyle(item.state == .done ? .secondary : .primary)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("\(MarkdownParser.stripInline(item.text)), \(word)")
    }

    // MARK: Plan result (B)

    private func resultCard(_ result: AssistantMessage) -> some View {
        let limit = CGFloat(Theme.Limits.prose) * lineHeight
        let needsClamp = naturalHeight > limit + 1
        let clamped = needsClamp && !proseExpanded

        return VStack(alignment: .leading, spacing: Theme.Space.m) {
            HStack(spacing: Theme.Space.s) {
                Chip("Plan", systemImage: "doc.text.magnifyingglass", tint: Theme.accent)
                Spacer(minLength: 0)
                copyButton(result.text)
                ShareLink(item: result.text) {
                    Image(systemName: "square.and.arrow.up")
                        .font(Theme.Typo.secondary)
                        .frame(minWidth: 44, minHeight: 44)
                        .contentShape(Rectangle())
                }
                .accessibilityLabel("Share plan")
            }
            .accessibilityAddTraits(.isHeader)

            content(result.text, limit: limit, clamped: clamped)

            if needsClamp {
                Button {
                    withAnimation(Motion.resolved(Motion.standard, reduceMotion: reduceMotion)) {
                        proseExpanded.toggle()
                    }
                } label: {
                    Text(proseExpanded ? "Show less" : "Show full plan")
                        .font(Theme.Typo.secondary.weight(.semibold))
                        .foregroundStyle(Theme.accent)
                        .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityValue(proseExpanded ? "expanded" : "collapsed")
                .accessibilityHint(proseExpanded ? "Collapses the plan" : "Shows the whole plan")
            }

            if result.isCutOff {
                Label("The plan was cut off.", systemImage: "scissors")
                    .font(Theme.Typo.meta)
                    .foregroundStyle(.secondary)
            }

            if onCarryOut != nil && phase == .done && mode == .plan {
                carryOutSection
            }
        }
        .cullyCard()
    }

    @ViewBuilder
    private func content(_ text: String, limit: CGFloat, clamped: Bool) -> some View {
        MarkdownView(text, style: .compact)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(
                MarkdownView(text, style: .compact)
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .hidden()
                    .background(
                        GeometryReader { proxy in
                            Color.clear.preference(key: PlanNaturalHeightKey.self,
                                                   value: proxy.size.height)
                        }
                    )
                    .accessibilityHidden(true)
                    .allowsHitTesting(false)
            )
            .onPreferenceChange(PlanNaturalHeightKey.self) { height in
                if abs(height - naturalHeight) > 0.5 { naturalHeight = height }
            }
            .frame(maxHeight: clamped ? limit : nil, alignment: .top)
            .clipped()
    }

    private func copyButton(_ text: String) -> some View {
        Button {
            UIPasteboard.general.string = text
            Haptics.success()
            copied = true
            Task { @MainActor in
                try? await Task.sleep(nanoseconds: 1_500_000_000)
                copied = false
            }
        } label: {
            HStack(spacing: Theme.Space.xs) {
                Image(systemName: copied ? "checkmark" : "doc.on.doc")
                if copied { Text("Copied").font(Theme.Typo.meta) }
            }
            .font(Theme.Typo.secondary)
            .frame(minWidth: 44, minHeight: 44)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .foregroundStyle(copied ? Color.secondary : Color.primary)
        .accessibilityLabel(copied ? "Copied" : "Copy plan")
    }

    private var carryOutSection: some View {
        VStack(alignment: .leading, spacing: Theme.Space.xs) {
            Button {
                onCarryOut?("Carry out the plan.")
            } label: {
                Label("Ask to carry out the plan", systemImage: "play.circle")
                    .font(Theme.Typo.secondary.weight(.semibold))
                    .frame(maxWidth: .infinity, minHeight: 44)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.bordered)
            .tint(Theme.accent)
            .accessibilityHint("Puts a follow-up in the message field")

            Text("This will need approval on \(Theme.machineName(machine)).")
                .font(Theme.Typo.meta)
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
        }
    }
}

