import SwiftUI
import UIKit

// MARK: - Measurement plumbing

private struct NaturalHeightKey: PreferenceKey {
    static let defaultValue: CGFloat = 0
    static func reduce(value: inout CGFloat, nextValue: () -> CGFloat) {
        value = max(value, nextValue())
    }
}

/// Clamps content to a line budget. The natural height is measured by a hidden
/// copy; until the first measurement the clamp is applied and no button shows.
private struct CollapsibleContent<Content: View>: View {
    let lineLimit: Int
    let lineHeight: CGFloat
    let isExpanded: Binding<Bool>
    let hint: String
    let content: Content

    @State private var naturalHeight: CGFloat?
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    init(lineLimit: Int, lineHeight: CGFloat, isExpanded: Binding<Bool>, hint: String,
         @ViewBuilder content: () -> Content) {
        self.lineLimit = lineLimit
        self.lineHeight = lineHeight
        self.isExpanded = isExpanded
        self.hint = hint
        self.content = content()
    }

    private var limit: CGFloat { CGFloat(lineLimit) * lineHeight }
    private var isMeasured: Bool { naturalHeight != nil }
    private var isLong: Bool { (naturalHeight ?? 0) > limit + 1 }
    private var isClamped: Bool { !isMeasured || (isLong && !isExpanded.wrappedValue) }

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.xs) {
            content
                .frame(maxWidth: .infinity, alignment: .leading)
                .fixedSize(horizontal: false, vertical: true)
                .background(
                    GeometryReader { proxy in
                        Color.clear.preference(key: NaturalHeightKey.self, value: proxy.size.height)
                    }
                )
                .frame(height: isClamped ? limit : nil, alignment: .top)
                .clipped()
                .mask(fadeMask)
                .onPreferenceChange(NaturalHeightKey.self) { height in
                    if height > 0, naturalHeight != height { naturalHeight = height }
                }

            if isLong {
                Button {
                    toggle()
                } label: {
                    HStack(spacing: Theme.Space.xs) {
                        Text(isExpanded.wrappedValue ? "Show less" : "Show more")
                        Image(systemName: isExpanded.wrappedValue ? "chevron.up" : "chevron.down")
                            .imageScale(.small)
                            .accessibilityHidden(true)
                    }
                    .font(Theme.Typo.meta.weight(.semibold))
                    .foregroundStyle(Theme.accent)
                    .frame(minHeight: 44)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .frame(maxWidth: .infinity, alignment: .trailing)
                .accessibilityHidden(true)
            }
        }
        .modifier(ToggleAction(enabled: isLong, expanded: isExpanded.wrappedValue, toggle: toggle))
        .cullyAnimation(Motion.standard, value: isExpanded.wrappedValue)
    }

    private func toggle() {
        let next = !isExpanded.wrappedValue
        if let animation = Motion.resolved(Motion.standard, reduceMotion: reduceMotion) {
            withAnimation(animation) { isExpanded.wrappedValue = next }
        } else {
            isExpanded.wrappedValue = next
        }
    }

    @ViewBuilder private var fadeMask: some View {
        if isClamped && isLong {
            VStack(spacing: 0) {
                Rectangle().fill(Color.black)
                LinearGradient(colors: [.black, .clear], startPoint: .top, endPoint: .bottom)
                    .frame(height: lineHeight * 1.5)
            }
        } else {
            Rectangle().fill(Color.black)
        }
    }
}

private struct ToggleAction: ViewModifier {
    let enabled: Bool
    let expanded: Bool
    let toggle: () -> Void
    func body(content: Content) -> some View {
        if enabled {
            content.accessibilityAction(named: Text(expanded ? "Show less" : "Show more"), toggle)
        } else {
            content
        }
    }
}

@MainActor private func copyToPasteboard(_ text: String) {
    UIPasteboard.general.string = text
    Haptics.success()
}

/// Memoises paragraph counts so re-renders do not re-parse markdown.
private enum BlockCountCache {
    nonisolated(unsafe) private static let cache: NSCache<NSString, NSNumber> = {
        let c = NSCache<NSString, NSNumber>()
        c.countLimit = 512
        return c
    }()

    static func count(for text: String) -> Int {
        let key = text as NSString
        if let hit = cache.object(forKey: key) { return hit.intValue }
        let n = MarkdownParser.parse(text).count
        cache.setObject(NSNumber(value: n), forKey: key)
        return n
    }
}

// MARK: - ResponseCard

struct ResponseCard: View {
    let message: AssistantMessage
    let agent: String?
    let isStreaming: Bool
    private let externalExpanded: Binding<Bool>?

    @State private var localExpanded: Bool
    @ScaledMetric(relativeTo: .body) private var lineHeight: CGFloat = 22

    init(message: AssistantMessage, agent: String?, isStreaming: Bool = false,
         defaultExpanded: Bool = true, isExpanded: Binding<Bool>? = nil) {
        self.message = message
        self.agent = agent
        self.isStreaming = isStreaming
        self.externalExpanded = isExpanded
        self._localExpanded = State(initialValue: defaultExpanded)
    }

    private var expanded: Binding<Bool> { externalExpanded ?? $localExpanded }
    private var agentLabel: String { Theme.agentName(agent) ?? "Agent" }

    private var summaryLabel: String {
        let count = BlockCountCache.count(for: message.text)
        let paragraphs = count == 1 ? "1 paragraph" : "\(count) paragraphs"
        return "Reply from \(agentLabel), \(paragraphs)"
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.s) {
            Chip(agentLabel, systemImage: Theme.agentSymbol(agent))
                .accessibilityLabel(summaryLabel)

            CollapsibleContent(
                lineLimit: Theme.Limits.prose,
                lineHeight: lineHeight,
                isExpanded: expanded,
                hint: "Shows the full reply"
            ) {
                MarkdownView(message.text)
                    .textSelection(.enabled)
            }

            if isStreaming {
                StreamingCaret()
            }

            if message.isCutOff && !isStreaming {
                Text("Reply cut off at 2,000 characters")
                    .font(Theme.Typo.meta)
                    .foregroundStyle(.secondary)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .accessibilityElement(children: .contain)
        .modifier(StreamingTraits(isStreaming: isStreaming))
        .contextMenu {
            Button {
                copyToPasteboard(message.text)
            } label: {
                Label("Copy", systemImage: "doc.on.doc")
            }
            ShareLink(item: message.text) {
                Label("Share", systemImage: "square.and.arrow.up")
            }
        }
    }
}

private struct StreamingTraits: ViewModifier {
    let isStreaming: Bool
    func body(content: Content) -> some View {
        if isStreaming {
            content.accessibilityAddTraits(.updatesFrequently)
        } else {
            content
        }
    }
}

// MARK: - UserBubble

struct UserBubble: View {
    let message: UserMessage

    @State private var expanded = false
    @ScaledMetric(relativeTo: .body) private var lineHeight: CGFloat = 22

    init(message: UserMessage) {
        self.message = message
    }

    var body: some View {
        HStack(spacing: 0) {
            Spacer(minLength: 48)
            CollapsibleContent(
                lineLimit: Theme.Limits.compact,
                lineHeight: lineHeight,
                isExpanded: $expanded,
                hint: "Shows your full message"
            ) {
                Text(message.text)
                    .accessibilityLabel("You, \(message.text)")
                    .font(Theme.Typo.body)
                    .lineSpacing(Theme.Typo.bodyLineSpacing)
                    .foregroundStyle(.primary)
                    .textSelection(.enabled)
            }
            .padding(.horizontal, Theme.Space.m)
            .padding(.vertical, Theme.Space.s)
            .background(Theme.Surface.userBubble,
                        in: RoundedRectangle(cornerRadius: Theme.Radius.bubble, style: .continuous))
            .containerRelativeFrame85()
        }
        .frame(maxWidth: .infinity, alignment: .trailing)
        .accessibilityElement(children: .combine)
        .contextMenu {
            Button {
                copyToPasteboard(message.text)
            } label: {
                Label("Copy", systemImage: "doc.on.doc")
            }
        }
    }
}

private extension View {
    /// Caps the bubble at 85% of the available width, trailing aligned.
    func containerRelativeFrame85() -> some View {
        FractionWidthLayout(fraction: 0.85) { self }
    }
}

private struct FractionWidthLayout: Layout {
    let fraction: CGFloat

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        guard let sub = subviews.first else { return .zero }
        let width = proposal.width.map { $0 * fraction }
        return sub.sizeThatFits(ProposedViewSize(width: width, height: proposal.height))
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        guard let sub = subviews.first else { return }
        // `bounds` is already the size sizeThatFits returned (the fraction is applied there once); applying it
        // again here wrapped the text narrower than the row was measured for, so the next row overlapped it.
        let size = sub.sizeThatFits(ProposedViewSize(width: bounds.width, height: nil))
        sub.place(at: CGPoint(x: bounds.maxX - size.width, y: bounds.minY), anchor: .topLeading,
                  proposal: ProposedViewSize(width: size.width, height: size.height))
    }
}

// MARK: - FailureCard

struct FailureCard: View {
    let failure: TranscriptFailure

    @State private var expanded = false
    @Environment(\.dynamicTypeSize) private var typeSize
    @ScaledMetric(relativeTo: .subheadline) private var lineHeight: CGFloat = 20
    @ScaledMetric(relativeTo: .body) private var iconSize: CGFloat = 20

    init(failure: TranscriptFailure) {
        self.failure = failure
    }

    private var icon: some View {
        Image(systemName: "exclamationmark.triangle.fill")
            .font(.system(size: iconSize))
            .foregroundStyle(Color.red)
            .accessibilityHidden(true)
    }

    private var details: some View {
        VStack(alignment: .leading, spacing: Theme.Space.xs) {
            Text("Something went wrong")
                .font(Theme.Typo.headline)
                .foregroundStyle(.primary)
                .accessibilityAddTraits(.isHeader)
            CollapsibleContent(
                lineLimit: Theme.Limits.compact,
                lineHeight: lineHeight,
                isExpanded: $expanded,
                hint: "Shows the full error"
            ) {
                Text(failure.message)
                    .font(Theme.Typo.secondary)
                    .foregroundStyle(.secondary)
                    .textSelection(.enabled)
            }
        }
    }

    var body: some View {
        Group {
            if typeSize.isAccessibilitySize {
                VStack(alignment: .leading, spacing: Theme.Space.s) {
                    icon
                    details
                }
            } else {
                HStack(alignment: .top, spacing: Theme.Space.m) {
                    icon
                    details
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .cullyCard(tint: .red)
        .accessibilityElement(children: .combine)
        .contextMenu {
            Button {
                copyToPasteboard(failure.message)
            } label: {
                Label("Copy", systemImage: "doc.on.doc")
            }
        }
    }
}

