import SwiftUI

/// Bottom reply bar: [growing field][send]. Stop lives in TaskHeader.
/// Use with `.safeAreaInset(edge: .bottom)`; the screen clears text and fires haptics.
struct ComposerBar: View {
    @Binding var text: String
    let phase: TaskPhase
    let isSending: Bool
    let disabledReason: String?
    let focusTrigger: Int
    let onSend: () -> Void

    @FocusState private var isFocused: Bool
    @ScaledMetric(relativeTo: .title2) private var sendSize: CGFloat = 32
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.accessibilityReduceTransparency) private var reduceTransparency

    init(
        text: Binding<String>,
        phase: TaskPhase,
        isSending: Bool,
        disabledReason: String? = nil,
        focusTrigger: Int = 0,
        onSend: @escaping () -> Void
    ) {
        self._text = text
        self.phase = phase
        self.isSending = isSending
        self.disabledReason = disabledReason
        self.focusTrigger = focusTrigger
        self.onSend = onSend
    }

    private var isDisabled: Bool { disabledReason != nil }

    private var canSend: Bool {
        !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && !isSending && !isDisabled
    }

    private var placeholder: String {
        switch phase {
        case .working, .needsApproval: return "Queue a follow-up…"
        case .yourTurn: return "Reply to continue…"
        case .done: return "Ask a follow-up…"
        case .failed: return "Tell the agent how to proceed…"
        case .stopped: return "Continue this task…"
        case .other: return "Reply to this task…"
        }
    }

    private var sendLabel: String { phase.isActive ? "Queue follow-up" : "Send reply" }

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.xs) {
            if let reason = disabledReason {
                HStack(alignment: .firstTextBaseline, spacing: Theme.Space.xs) {
                    Image(systemName: "info.circle")
                        .accessibilityHidden(true)
                    Text(reason)
                        .fixedSize(horizontal: false, vertical: true)
                }
                .font(Theme.Typo.meta)
                .foregroundStyle(.secondary)
                .padding(.horizontal, Theme.Space.s)
                .accessibilityElement(children: .combine)
            }

            HStack(alignment: .bottom, spacing: Theme.Space.s) {
                field
                sendButton
            }
        }
        .padding(Theme.Space.s)
        .modifier(ComposerSurface(reduceTransparency: reduceTransparency))
        .frame(maxWidth: Theme.Space.maxContentWidth)
        .frame(maxWidth: .infinity)
        .padding(.horizontal, Theme.Space.s)
        .onChange(of: isFocused) { focused in
            if focused { Haptics.prepare() }
        }
        .onChange(of: focusTrigger) { _ in
            if !isDisabled { isFocused = true }
        }
    }

    private var fieldShape: RoundedRectangle {
        RoundedRectangle(cornerRadius: Theme.Radius.sheet, style: .continuous)
    }

    private var field: some View {
        TextField(placeholder, text: $text, axis: .vertical)
            .lineLimit(1...5)
            .font(Theme.Typo.body)
            .focused($isFocused)
            .disabled(isDisabled)
            .padding(.horizontal, Theme.Space.m)
            .padding(.vertical, Theme.Space.s + Theme.Space.xxs)
            .frame(minHeight: 44)
            .background(Theme.Surface.card, in: fieldShape)
            .overlay(fieldShape.strokeBorder(Theme.Surface.hairline, lineWidth: 0.5))
            .contentShape(fieldShape)
            .onTapGesture { if !isDisabled { isFocused = true } }
            .opacity(isDisabled ? 0.5 : 1)
            .accessibilityLabel("Reply")
    }

    private var sendButton: some View {
        Button {
            onSend()
        } label: {
            ZStack {
                if isSending {
                    if reduceMotion {
                        Text("…")
                            .font(Theme.Typo.headline)
                            .foregroundStyle(.secondary)
                    } else {
                        ProgressView()
                    }
                } else {
                    Image(systemName: "arrow.up.circle.fill")
                        .resizable()
                        .scaledToFit()
                        .frame(width: sendSize, height: sendSize)
                        .foregroundStyle(canSend ? Theme.accent : Color.secondary.opacity(0.5))
                }
            }
            .frame(minWidth: 44, minHeight: 44)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(!canSend)
        .accessibilityLabel(isSending ? "Sending" : sendLabel)
            }
}

private struct ComposerSurface: ViewModifier {
    let reduceTransparency: Bool

    @ViewBuilder
    func body(content: Content) -> some View {
        let shape = RoundedRectangle(cornerRadius: Theme.Radius.sheet + Theme.Space.xs, style: .continuous)
        if reduceTransparency {
            content
                .background(Theme.Surface.card, in: shape)
                .overlay(shape.strokeBorder(Theme.Surface.hairline, lineWidth: 0.5))
        } else {
            content.cullyFloatingSurface(in: shape)
        }
    }
}
