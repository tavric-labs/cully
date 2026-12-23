import SwiftUI
import UIKit

// MARK: - Motion

/// Single source of animation constants. Springs only.
enum Motion {
    static var standard: Animation { .spring(response: 0.38, dampingFraction: 0.82) }
    static var snappy: Animation { .spring(response: 0.28, dampingFraction: 0.78) }
    static var insert: Animation { .spring(response: 0.45, dampingFraction: 0.86) }

    /// nil means "do not animate" (Reduce Motion).
    static func resolved(_ a: Animation, reduceMotion: Bool) -> Animation? {
        reduceMotion ? nil : a
    }

    static func rowTransition(reduceMotion: Bool) -> AnyTransition {
        if reduceMotion { return .opacity }
        return .opacity.combined(with: .offset(y: 8))
    }

    static func pillTransition(reduceMotion: Bool) -> AnyTransition {
        if reduceMotion { return .opacity }
        return .opacity.combined(with: .scale(scale: 0.9))
    }
}

// MARK: - Haptics

@MainActor
enum Haptics {
    private static let notifier = UINotificationFeedbackGenerator()
    private static var lastFired = Date.distantPast
    private static let minInterval: TimeInterval = 0.4

    static func prepare() { notifier.prepare() }

    static func success() { fire(.success) }
    static func warning() { fire(.warning) }
    static func error() { fire(.error) }

    private static func fire(_ type: UINotificationFeedbackGenerator.FeedbackType) {
        let now = Date()
        guard now.timeIntervalSince(lastFired) >= minInterval else { return }
        lastFired = now
        notifier.notificationOccurred(type)
        notifier.prepare()
    }
}

// MARK: - Accessibility announcements

@MainActor
enum A11y {
    static func announce(_ text: String) {
        guard !text.isEmpty else { return }
        if #available(iOS 17, *) {
            AccessibilityNotification.Announcement(text).post()
        } else {
            UIAccessibility.post(notification: .announcement, argument: text)
        }
    }
}

// MARK: - Streaming caret

struct StreamingCaret: View {
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    init() {}

    var body: some View {
        Group {
            if reduceMotion {
                caret(opacity: 0.7)
            } else {
                TimelineView(.animation(minimumInterval: 1.0 / 20.0)) { context in
                    let t = context.date.timeIntervalSinceReferenceDate
                    let on = t.truncatingRemainder(dividingBy: 1.0) < 0.55
                    caret(opacity: on ? 1 : 0.25)
                }
            }
        }
        .accessibilityHidden(true)
    }

    private func caret(opacity: Double) -> some View {
        RoundedRectangle(cornerRadius: 1, style: .continuous)
            .fill(Color.secondary)
            .frame(width: 2, height: 16)
            .opacity(opacity)
    }
}

// MARK: - Typing dots

struct TypingDots: View {
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @ScaledMetric(relativeTo: .caption) private var dot: CGFloat = 6

    init() {}

    var body: some View {
        Group {
            if reduceMotion {
                dots(phase: nil)
            } else {
                TimelineView(.animation(minimumInterval: 1.0 / 20.0)) { context in
                    dots(phase: context.date.timeIntervalSinceReferenceDate)
                }
            }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Working")
    }

    private func dots(phase: TimeInterval?) -> some View {
        HStack(spacing: dot * 0.7) {
            ForEach(0..<3, id: \.self) { i in
                Circle()
                    .fill(Color.secondary)
                    .frame(width: dot, height: dot)
                    .opacity(opacity(index: i, phase: phase))
            }
        }
        .padding(.vertical, Theme.Space.xs)
    }

    private func opacity(index: Int, phase: TimeInterval?) -> Double {
        guard let phase else { return 0.6 }
        let period = 1.2
        let x = (phase / period) - Double(index) * 0.18
        let f = x - x.rounded(.down)
        // smooth bump over the first half of the cycle
        let bump = f < 0.5 ? sin(f / 0.5 * .pi) : 0
        return 0.3 + 0.7 * bump
    }
}

// MARK: - Modifiers

private struct PulseModifier: ViewModifier {
    let active: Bool
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    func body(content: Content) -> some View {
        if active && !reduceMotion {
            TimelineView(.animation(minimumInterval: 1.0 / 30.0)) { context in
                let t = context.date.timeIntervalSinceReferenceDate
                let wave = (sin(t * 2 * .pi / 1.6) + 1) / 2
                content
                    .opacity(0.6 + 0.4 * wave)
                    .scaleEffect(1 + 0.05 * wave)
            }
        } else {
            content
        }
    }
}

private struct ShimmerModifier: ViewModifier {
    let active: Bool
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    private static let period: TimeInterval = 1.3

    func body(content: Content) -> some View {
        if !active {
            content
        } else if reduceMotion {
            content.opacity(0.6)
        } else {
            TimelineView(.animation(minimumInterval: 1.0 / 30.0)) { context in
                let t = context.date.timeIntervalSinceReferenceDate
                let p = (t / Self.period).truncatingRemainder(dividingBy: 1.0)
                content.mask(
                    LinearGradient(
                        stops: [
                            .init(color: .black.opacity(0.45), location: 0),
                            .init(color: .black, location: 0.5),
                            .init(color: .black.opacity(0.45), location: 1)
                        ],
                        startPoint: UnitPoint(x: -1 + 2 * p, y: 0.5),
                        endPoint: UnitPoint(x: 2 * p, y: 0.5)
                    )
                )
            }
        }
    }
}

private struct ReducedAnimationModifier<V: Equatable>: ViewModifier {
    let animation: Animation
    let value: V
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    func body(content: Content) -> some View {
        content.animation(Motion.resolved(animation, reduceMotion: reduceMotion), value: value)
    }
}

private struct BounceModifier<V: Equatable>: ViewModifier {
    let value: V
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    @ViewBuilder
    func body(content: Content) -> some View {
        if #available(iOS 17, *), !reduceMotion {
            content.symbolEffect(.bounce, value: value)
        } else {
            content
        }
    }
}

private struct SymbolPulseModifier: ViewModifier {
    let active: Bool
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    @ViewBuilder
    func body(content: Content) -> some View {
        if #available(iOS 17, *), !reduceMotion {
            content.symbolEffect(.pulse, isActive: active)
        } else {
            content
        }
    }
}

extension View {
    /// Opacity/scale pulse; static under Reduce Motion or when inactive.
    func cullyPulse(active: Bool) -> some View { modifier(PulseModifier(active: active)) }

    /// Apply once to a skeleton container, never per row.
    func cullyShimmer(active: Bool = true) -> some View { modifier(ShimmerModifier(active: active)) }

    /// `.animation(_:value:)` that is disabled under Reduce Motion.
    func cullyAnimation<V: Equatable>(_ animation: Animation, value: V) -> some View {
        modifier(ReducedAnimationModifier(animation: animation, value: value))
    }

    /// One-shot symbol bounce (iOS 17+); no-op on iOS 16 or Reduce Motion.
    func cullyBounce<V: Equatable>(value: V) -> some View { modifier(BounceModifier(value: value)) }

    /// Symbol pulse while `active` (iOS 17+); no-op otherwise.
    func cullySymbolEffect(pulseWhen active: Bool) -> some View { modifier(SymbolPulseModifier(active: active)) }
}
