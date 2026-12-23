import SwiftUI

/// One tool call a task is waiting on, with Approve and Deny. An allow covers this single call only and
/// carries the hash of exactly what is shown here; "allow for the rest of the task" stays on the machine.
struct ApprovalCard: View {
    let permission: HostPermission
    let machine: String?
    /// Set once the answer has been sent: "allow" or "deny". The card then waits for the machine.
    let sent: String?
    let onDecide: (_ allow: Bool) -> Void

    @State private var expanded = false
    @State private var confirmHighRisk = false

    private var isPlan: Bool { permission.tool == "ExitPlanMode" }
    private var risk: String { (permission.risk ?? "").lowercased() }
    private var isHigh: Bool { risk == "high" }
    private var tint: Color { isHigh ? .red : (risk == "medium" ? .orange : .green) }
    private var riskLabel: String {
        switch risk {
        case "high": return "High risk"
        case "medium": return "Medium risk"
        case "low": return "Low risk"
        default: return "Needs approval"
        }
    }
    private var shownText: String {
        let summary = (permission.summary ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !summary.isEmpty { return summary }
        return (permission.input ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    }
    private var fullInput: String { (permission.input ?? "").trimmingCharacters(in: .whitespacesAndNewlines) }
    private var canExpand: Bool { !fullInput.isEmpty && fullInput != shownText }

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.m) {
            header
            if !shownText.isEmpty { command }
            if let why = permission.riskWhy, !why.isEmpty {
                Text(why)
                    .font(Theme.Typo.meta)
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if let sent { waiting(sent) } else { buttons }
        }
        .padding(Theme.Space.m)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(
            RoundedRectangle(cornerRadius: Theme.Radius.card, style: .continuous)
                .fill(Theme.tint(tint, opacity: 0.10))
        )
        .overlay(
            RoundedRectangle(cornerRadius: Theme.Radius.card, style: .continuous)
                .strokeBorder(tint.opacity(0.35), lineWidth: 1)
        )
        .accessibilityElement(children: .contain)
        .confirmationDialog("Allow this high-risk call?", isPresented: $confirmHighRisk, titleVisibility: .visible) {
            Button("Allow once", role: .destructive) { onDecide(true) }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text(permission.riskWhy ?? "Check the command above. This allows only this call.")
        }
    }

    private var header: some View {
        HStack(alignment: .firstTextBaseline, spacing: Theme.Space.s) {
            Image(systemName: isHigh ? "exclamationmark.triangle.fill" : "hand.raised.fill")
                .foregroundStyle(tint)
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                Text(isPlan ? "Plan ready for approval" : "\(permission.tool) wants to run")
                    .font(Theme.Typo.headline)
                    .fixedSize(horizontal: false, vertical: true)
                Text(isPlan ? "Approve to let the agent start" : riskLabel)
                    .font(Theme.Typo.chip)
                    .foregroundStyle(tint)
            }
            Spacer(minLength: 0)
        }
        .accessibilityElement(children: .combine)
    }

    private var command: some View {
        VStack(alignment: .leading, spacing: Theme.Space.xs) {
            Text(expanded ? fullInput : shownText)
                .font(isPlan ? Theme.Typo.secondary : Theme.Typo.codeSmall)
                .foregroundStyle(.primary)
                .lineLimit(expanded ? nil : Theme.Limits.compact)
                .textSelection(.enabled)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(Theme.Space.s)
                .background(Theme.Surface.inset, in: RoundedRectangle(cornerRadius: Theme.Radius.small, style: .continuous))
            if canExpand {
                Button(expanded ? "Show less" : "Show full input") {
                    withAnimation(Motion.standard) { expanded.toggle() }
                }
                .font(Theme.Typo.meta.weight(.semibold))
                .foregroundStyle(tint)
                .buttonStyle(.plain)
                .frame(minHeight: 44, alignment: .leading)
            }
        }
    }

    private var buttons: some View {
        HStack(spacing: Theme.Space.s) {
            Button {
                Haptics.warning()
                onDecide(false)
            } label: {
                Label(isPlan ? "Keep planning" : "Deny", systemImage: isPlan ? "pencil" : "xmark")
                    .font(Theme.Typo.secondary.weight(.semibold))
                    .frame(maxWidth: .infinity, minHeight: 44)
            }
            .buttonStyle(.bordered)
            .tint(.red)
            .accessibilityHint(isPlan ? "Sends the agent back to planning" : "Refuses this call")

            Button {
                if isHigh { confirmHighRisk = true } else { Haptics.success(); onDecide(true) }
            } label: {
                Label(isPlan ? "Approve plan" : "Allow once", systemImage: "checkmark")
                    .font(Theme.Typo.secondary.weight(.semibold))
                    .frame(maxWidth: .infinity, minHeight: 44)
            }
            .buttonStyle(.borderedProminent)
            .tint(isHigh ? .red : .green)
            .accessibilityHint(isPlan ? "Lets the agent carry out the plan" : "Allows this single call only")
        }
    }

    private func waiting(_ decision: String) -> some View {
        HStack(spacing: Theme.Space.s) {
            ProgressView()
            Text("\(decision == "allow" ? "Approval" : "Answer") sent. Waiting for \(Theme.machineLabel(machine))…")
                .font(Theme.Typo.secondary)
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
        }
        .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
        .accessibilityElement(children: .combine)
    }
}

private extension Theme {
    static func machineLabel(_ host: String?) -> String {
        let name = (host ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return name.isEmpty ? "the machine" : name
    }
}
