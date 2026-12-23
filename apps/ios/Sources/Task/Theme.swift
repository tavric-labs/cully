import SwiftUI
import UIKit

// MARK: - Theme tokens

enum Theme {
    enum Space {
        static let xxs: CGFloat = 2
        static let xs: CGFloat = 4
        static let s: CGFloat = 8
        static let m: CGFloat = 12
        static let l: CGFloat = 16
        static let xl: CGFloat = 24
        static let xxl: CGFloat = 32
        static let itemGap: CGFloat = 14
        static let tightGap: CGFloat = 6
        static let maxContentWidth: CGFloat = 720
    }

    enum Radius {
        static let small: CGFloat = 8
        static let card: CGFloat = 14
        static let bubble: CGFloat = 18
        static let sheet: CGFloat = 20
    }

    /// The only collapse thresholds (in lines) used anywhere in the task UI.
    enum Limits {
        static let prose = 12
        static let code = 10
        static let failedOutput = 4
        static let compact = 6
    }

    enum Typo {
        static var title: Font { .title3.weight(.semibold) }
        static var headline: Font { .headline }
        static var body: Font { .body }
        static var secondary: Font { .subheadline }
        static var meta: Font { .caption }
        static var micro: Font { .caption2 }
        static var chip: Font { .caption.weight(.semibold) }
        static var code: Font { .system(.footnote, design: .monospaced) }
        static var codeSmall: Font { .system(.caption, design: .monospaced) }
        static let bodyLineSpacing: CGFloat = 3
    }

    /// Single brand accent. Never signals state.
    static var accent: Color {
        Color(UIColor { traits in
            traits.userInterfaceStyle == .dark
                ? UIColor(red: 0.70, green: 0.58, blue: 1.0, alpha: 1)
                : UIColor(red: 0.45, green: 0.28, blue: 0.86, alpha: 1)
        })
    }

    enum Surface {
        static var canvas: Color { Color(.systemBackground) }
        static var card: Color { Color(.secondarySystemBackground) }
        static var inset: Color { Color(.tertiarySystemBackground) }
        static var hairline: Color { Color(.separator) }
        static var userBubble: Color { Theme.accent.opacity(0.14) }
        static var codeBackground: Color { inset }
    }

    static func color(for phase: TaskPhase) -> Color {
        switch phase {
        case .working: return .blue
        case .needsApproval: return .orange
        case .yourTurn: return .indigo
        case .done: return .green
        case .failed: return .red
        case .stopped, .other: return .gray
        }
    }

    static func tint(_ color: Color, opacity: Double = 0.14) -> Color {
        color.opacity(opacity)
    }

    static func fill(for phase: TaskPhase) -> Color {
        tint(color(for: phase), opacity: phase == .working ? 0.10 : 0.14)
    }

    static func agentName(_ raw: String?) -> String? {
        let trimmed = (raw ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return nil }
        switch trimmed.lowercased() {
        case "claude": return "Claude"
        case "codex": return "Codex"
        case "cursor": return "Cursor"
        default: return trimmed.prefix(1).uppercased() + trimmed.dropFirst()
        }
    }

    static func agentSymbol(_ raw: String?) -> String {
        switch (raw ?? "").lowercased() {
        case "claude": return "sparkle"
        case "codex": return "terminal"
        case "cursor": return "cursorarrow.rays"
        default: return "cpu"
        }
    }

    static func machineName(_ host: String?) -> String {
        let trimmed = (host ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? "your machine" : trimmed
    }
}

// MARK: - Task phase

enum TaskPhase: Hashable, Sendable {
    case working, needsApproval, yourTurn, done, failed, stopped, other(String)

    /// The only place task state strings are interpreted.
    init(task: HostTask) {
        if (task.approvals ?? 0) > 0 {
            self = .needsApproval
            return
        }
        switch task.state.lowercased() {
        // Cully reports "waiting" when the agent has finished its turn and waits for your next message;
        // a call waiting for a decision is counted in `approvals` instead.
        case "waiting": self = .yourTurn
        case "preparing", "working": self = .working
        case "done": self = .done
        case "failed": self = .failed
        case "stopped", "cancelled", "canceled", "interrupted": self = .stopped
        default: self = .other(task.state)
        }
    }

    var label: String {
        switch self {
        case .working: return "Working"
        case .needsApproval: return "Waiting for approval"
        case .yourTurn: return "Your turn"
        case .done: return "Done"
        case .failed: return "Failed"
        case .stopped: return "Stopped"
        case .other(let raw):
            let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
            return trimmed.isEmpty ? "Unknown" : trimmed.prefix(1).uppercased() + trimmed.dropFirst()
        }
    }

    var symbol: String {
        switch self {
        case .working: return "arrow.triangle.2.circlepath"
        case .needsApproval: return "hand.raised.fill"
        case .yourTurn: return "arrowshape.turn.up.left.fill"
        case .done: return "checkmark.circle.fill"
        case .failed: return "exclamationmark.triangle.fill"
        case .stopped: return "stop.circle.fill"
        case .other: return "circle.dashed"
        }
    }

    /// working || needsApproval. The only source for polling cadence, Stop visibility and taskRunning.
    var isActive: Bool {
        switch self {
        case .working, .needsApproval: return true
        default: return false
        }
    }

    var isFinished: Bool {
        switch self {
        case .done, .failed, .stopped: return true
        default: return false
        }
    }

    var sortRank: Int {
        switch self {
        case .needsApproval: return 0
        case .yourTurn: return 1
        case .working: return 2
        case .failed: return 3
        case .done: return 4
        case .stopped: return 5
        case .other: return 6
        }
    }
}

// MARK: - Copy

enum CullyCopy {
    static func approvalTitle(count: Int, machine: String?) -> String {
        let name = Theme.machineName(machine)
        if count > 1 { return "\(count) approvals waiting on \(name)" }
        return "Waiting for approval on \(name)"
    }

    static let approvalSubtitle = "Open Cully on that machine to approve or deny. This app can't approve."

    static func cantReach(machine: String?) -> String {
        "Can't reach \(Theme.machineName(machine))."
    }
}

// MARK: - Chip

struct Chip: View {
    private let text: String
    private let systemImage: String?
    private let tint: Color
    private let prominent: Bool

    init(_ text: String, systemImage: String? = nil, tint: Color = .secondary, prominent: Bool = false) {
        self.text = text
        self.systemImage = systemImage
        self.tint = tint
        self.prominent = prominent
    }

    var body: some View {
        HStack(spacing: Theme.Space.xs) {
            if let systemImage {
                Image(systemName: systemImage)
                    .foregroundStyle(tint)
                    .accessibilityHidden(true)
            }
            Text(text)
                .foregroundStyle(prominent ? Color.primary : Color.secondary)
                .lineLimit(1)
        }
        .font(Theme.Typo.chip)
        .padding(.horizontal, Theme.Space.s)
        .padding(.vertical, Theme.Space.xs)
        .background(
            Capsule().fill(prominent ? Theme.tint(tint) : Theme.Surface.inset)
        )
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(text)
    }
}

// MARK: - Relative time

struct RelativeTimeText: View {
    private let date: Date?
    private let prefix: String
    private let period: TimeInterval

    init(_ date: Date?, prefix: String = "", period: TimeInterval = 60) {
        self.date = date
        self.prefix = prefix
        self.period = period
    }

    var body: some View {
        TimelineView(.periodic(from: .now, by: period)) { context in
            let value = Self.string(date: date, prefix: prefix, now: context.date)
            Text(value)
                .accessibilityLabel(value)
        }
    }

    private static func string(date: Date?, prefix: String, now: Date) -> String {
        guard let date else { return "" }
        let formatter = RelativeDateTimeFormatter()
        formatter.unitsStyle = .abbreviated
        let relative = abs(date.timeIntervalSince(now)) < 5
            ? "just now"
            : formatter.localizedString(for: date, relativeTo: now)
        return prefix + relative
    }
}

// MARK: - Surfaces

private struct CardModifier: ViewModifier {
    let tint: Color?
    let padding: CGFloat

    func body(content: Content) -> some View {
        let shape = RoundedRectangle(cornerRadius: Theme.Radius.card, style: .continuous)
        content
            .padding(padding)
            .background(
                ZStack {
                    shape.fill(Theme.Surface.card)
                    if let tint { shape.fill(Theme.tint(tint)) }
                }
            )
            .overlay(shape.strokeBorder(Theme.Surface.hairline, lineWidth: 0.5))
            .clipShape(shape)
    }
}

private struct FloatingSurfaceModifier<S: Shape>: ViewModifier {
    let shape: S
    @Environment(\.accessibilityReduceTransparency) private var reduceTransparency

    @ViewBuilder
    func body(content: Content) -> some View {
        if reduceTransparency {
            content
                .background(Theme.Surface.card, in: shape)
                .overlay(shape.stroke(Color.primary.opacity(0.08), lineWidth: 0.5))
        } else {
            #if compiler(>=6.2)
            if #available(iOS 26, *) {
                content.glassEffect(.regular, in: shape)
            } else {
                content
                    .background(.ultraThinMaterial, in: shape)
                    .overlay(shape.stroke(Color.primary.opacity(0.08), lineWidth: 0.5))
            }
            #else
            content
                .background(.ultraThinMaterial, in: shape)
                .overlay(shape.stroke(Color.primary.opacity(0.08), lineWidth: 0.5))
            #endif
        }
    }
}

extension View {
    func cullyCard(tint: Color? = nil, padding: CGFloat = Theme.Space.m) -> some View {
        modifier(CardModifier(tint: tint, padding: padding))
    }

    /// Floating chrome only (header strip, composer, jump pill). Never nest glass in glass.
    func cullyFloatingSurface() -> some View {
        modifier(FloatingSurfaceModifier(shape: Capsule()))
    }

    func cullyFloatingSurface<S: Shape>(in shape: S) -> some View {
        modifier(FloatingSurfaceModifier(shape: shape))
    }
}

#if DEBUG
struct Theme_Previews: PreviewProvider {
    static var previews: some View {
        VStack(spacing: 12) {
            HStack {
                Chip("Claude", systemImage: Theme.agentSymbol("claude"))
                Chip("Working", systemImage: TaskPhase.working.symbol, tint: .blue, prominent: true)
                Chip("Waiting", systemImage: TaskPhase.needsApproval.symbol, tint: .orange, prominent: true)
            }
            Text(CullyCopy.approvalSubtitle).font(Theme.Typo.secondary).cullyCard(tint: .orange)
            RelativeTimeText(Date().addingTimeInterval(-300), prefix: "Updated ")
                .font(Theme.Typo.meta)
            Text("Jump to latest").padding().cullyFloatingSurface()
        }
        .padding()
        .previewDisplayName("Theme")
    }
}
#endif
