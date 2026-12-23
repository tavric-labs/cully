import SwiftUI

// MARK: - Empty state

struct EmptyStateView: View {
    let systemImage: String
    let title: String
    let message: String
    let actionTitle: String?
    let action: (() -> Void)?

    @ScaledMetric(relativeTo: .title) private var circleSize: CGFloat = 64
    @ScaledMetric(relativeTo: .title) private var glyphSize: CGFloat = 28

    init(systemImage: String, title: String, message: String, actionTitle: String? = nil, action: (() -> Void)? = nil) {
        self.systemImage = systemImage
        self.title = title
        self.message = message
        self.actionTitle = actionTitle
        self.action = action
    }

    var body: some View {
        VStack(spacing: Theme.Space.m) {
            Image(systemName: systemImage)
                .font(.system(size: glyphSize, weight: .regular))
                .foregroundStyle(Theme.accent)
                .frame(width: circleSize, height: circleSize)
                .background(Circle().fill(Theme.tint(Theme.accent)))
                .accessibilityHidden(true)

            VStack(spacing: Theme.Space.xs) {
                Text(title)
                    .font(.headline)
                    .multilineTextAlignment(.center)
                    .accessibilityAddTraits(.isHeader)
                Text(message)
                    .font(Theme.Typo.secondary)
                    .foregroundStyle(.secondary)
                    .multilineTextAlignment(.center)
                    .fixedSize(horizontal: false, vertical: true)
            }

            if let actionTitle, let action {
                Button(action: action) {
                    Text(actionTitle)
                        .font(Theme.Typo.secondary.weight(.semibold))
                        .frame(minHeight: 44 - Theme.Space.l)
                        .padding(.horizontal, Theme.Space.s)
                }
                .buttonStyle(.borderedProminent)
                .tint(Theme.accent)
                .padding(.top, Theme.Space.xs)
            }
        }
        .frame(maxWidth: 420)
        .padding(.horizontal, Theme.Space.xl)
        .padding(.vertical, Theme.Space.xxl)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .accessibilityElement(children: .contain)
    }
}

// MARK: - Skeletons

private struct SkeletonBar: View {
    var height: CGFloat
    var widthFraction: CGFloat

    var body: some View {
        GeometryReader { proxy in
            RoundedRectangle(cornerRadius: 4, style: .continuous)
                .fill(Color.primary.opacity(0.08))
                .frame(width: proxy.size.width * widthFraction, height: height)
        }
        .frame(height: height)
    }
}

struct TaskListSkeleton: View {
    let rows: Int

    @ScaledMetric(relativeTo: .body) private var circleSize: CGFloat = 28

    init(rows: Int = 4) {
        self.rows = rows
    }

    var body: some View {
        VStack(spacing: 0) {
            ForEach(0..<max(rows, 1), id: \.self) { _ in
                HStack(alignment: .center, spacing: Theme.Space.m) {
                    Circle()
                        .fill(Color.primary.opacity(0.08))
                        .frame(width: circleSize, height: circleSize)
                    VStack(alignment: .leading, spacing: Theme.Space.s) {
                        SkeletonBar(height: 14, widthFraction: 0.55)
                        SkeletonBar(height: 10, widthFraction: 0.85)
                    }
                }
                .padding(.vertical, Theme.Space.m)
                .padding(.horizontal, Theme.Space.l)
                .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
        .frame(maxWidth: Theme.Space.maxContentWidth)
        .frame(maxWidth: .infinity)
        .cullyShimmer()
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Loading tasks")
    }
}

struct TranscriptSkeleton: View {
    init() {}

    private var placeholderFill: Color { Color.primary.opacity(0.08) }

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.itemGap) {
            // User bubble placeholder, right aligned.
            HStack(spacing: 0) {
                Spacer(minLength: 0)
                RoundedRectangle(cornerRadius: Theme.Radius.bubble, style: .continuous)
                    .fill(placeholderFill)
                    .frame(width: 220, height: 44)
                    .frame(maxWidth: .infinity, alignment: .trailing)
            }

            paragraph(fractions: [1.0, 0.92, 0.6])
                .padding(.top, Theme.Space.xs)
            paragraph(fractions: [0.96, 0.8])
        }
        .padding(.horizontal, Theme.Space.l)
        .padding(.vertical, Theme.Space.l)
        .frame(maxWidth: Theme.Space.maxContentWidth, alignment: .leading)
        .frame(maxWidth: .infinity, alignment: .top)
        .cullyShimmer()
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Loading task")
    }

    private func paragraph(fractions: [CGFloat]) -> some View {
        VStack(alignment: .leading, spacing: Theme.Space.s) {
            ForEach(Array(fractions.enumerated()), id: \.offset) { item in
                SkeletonBar(height: 12, widthFraction: item.element)
            }
        }
    }
}

// MARK: - Error banner

struct ErrorBanner: View {
    let message: String
    let retryTitle: String
    let onRetry: (() -> Void)?
    let onDismiss: (() -> Void)?
    let compact: Bool

    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @ScaledMetric(relativeTo: .body) private var iconSize: CGFloat = 16

    init(message: String, retryTitle: String = "Retry", onRetry: (() -> Void)? = nil, onDismiss: (() -> Void)? = nil, compact: Bool = false) {
        self.message = message
        self.retryTitle = retryTitle
        self.onRetry = onRetry
        self.onDismiss = onDismiss
        self.compact = compact
    }

    var body: some View {
        let layout = dynamicTypeSize.isAccessibilitySize
            ? AnyLayout(VStackLayout(alignment: .leading, spacing: Theme.Space.s))
            : AnyLayout(HStackLayout(alignment: .center, spacing: Theme.Space.s))

        layout {
            HStack(alignment: .firstTextBaseline, spacing: Theme.Space.s) {
                Image(systemName: "exclamationmark.triangle.fill")
                    .font(.system(size: iconSize, weight: .semibold))
                    .foregroundStyle(Color.red)
                    .accessibilityHidden(true)
                Text(message)
                    .font(Theme.Typo.secondary)
                    .foregroundStyle(.primary)
                    .lineLimit(compact ? 2 : 4)
                    .multilineTextAlignment(.leading)
                    .textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }

            if onRetry != nil || onDismiss != nil {
                HStack(spacing: Theme.Space.xs) {
                    if let onRetry {
                        Button(action: onRetry) {
                            Text(retryTitle)
                                .font(Theme.Typo.chip)
                                .padding(.horizontal, Theme.Space.xs)
                                .frame(minHeight: 28)
                        }
                        .buttonStyle(.borderedProminent)
                        .controlSize(.small)
                        .tint(Color.red)
                        .frame(minHeight: 44)
                        .contentShape(Rectangle())
                    }
                    if let onDismiss {
                        Button(action: onDismiss) {
                            Image(systemName: "xmark")
                                .font(Theme.Typo.meta.weight(.semibold))
                                .foregroundStyle(.secondary)
                                .frame(minWidth: 44, minHeight: 44)
                                .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel("Dismiss error")
                    }
                }
            }
        }
        .cullyCard(tint: .red)
        .transition(reduceMotion ? .identity : .opacity)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Error. \(message)")
    }
}

// MARK: - Connection banner

private struct LastSeenText: View {
    let base: String
    let since: Date?

    var body: some View {
        if let since {
            TimelineView(.periodic(from: .now, by: 60)) { context in
                Text(compose(since: since, now: context.date))
            }
        } else {
            Text(base)
        }
    }

    private func compose(since: Date, now: Date) -> String {
        let formatter = RelativeDateTimeFormatter()
        formatter.unitsStyle = .full
        let relative = formatter.localizedString(for: min(since, now), relativeTo: now)
        return "\(base) as of \(relative)"
    }
}

struct ConnectionBanner: View {
    let machine: String?
    let lastKnown: TaskPhase?
    let since: Date?
    let onRetry: (() -> Void)?

    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @ScaledMetric(relativeTo: .body) private var iconSize: CGFloat = 16

    init(machine: String?, lastKnown: TaskPhase?, since: Date?, onRetry: (() -> Void)? = nil) {
        self.machine = machine
        self.lastKnown = lastKnown
        self.since = since
        self.onRetry = onRetry
    }

    private var baseText: String {
        var text = CullyCopy.cantReach(machine: machine)
        if let lastKnown {
            text += " Last known: \(lastKnown.label.lowercased())"
        }
        return text
    }

    var body: some View {
        let layout = dynamicTypeSize.isAccessibilitySize
            ? AnyLayout(VStackLayout(alignment: .leading, spacing: Theme.Space.s))
            : AnyLayout(HStackLayout(alignment: .center, spacing: Theme.Space.s))

        layout {
            HStack(alignment: .firstTextBaseline, spacing: Theme.Space.s) {
                Image(systemName: "wifi.exclamationmark")
                    .font(.system(size: iconSize, weight: .semibold))
                    .foregroundStyle(Color.orange)
                    .accessibilityHidden(true)
                LastSeenText(base: baseText, since: since)
                    .font(Theme.Typo.secondary)
                    .foregroundStyle(.primary)
                    .lineLimit(dynamicTypeSize.isAccessibilitySize ? 4 : 2)
                    .multilineTextAlignment(.leading)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }

            if let onRetry {
                Button(action: onRetry) {
                    Text("Retry")
                        .font(Theme.Typo.chip)
                        .padding(.horizontal, Theme.Space.xs)
                        .frame(minHeight: 28)
                }
                .buttonStyle(.bordered)
                .controlSize(.small)
                .tint(Color.orange)
                .frame(minHeight: 44)
                .contentShape(Rectangle())
            }
        }
        .cullyCard(tint: .orange)
        .transition(reduceMotion ? .identity : .opacity)
        .accessibilityElement(children: .contain)
    }
}

// MARK: - Previews

