import SwiftUI

/// The task list, grouped by what needs you: tasks waiting on a decision or a reply first, then running
/// ones, then everything finished. Finished tasks can be hidden (kept only on this device) so a long
/// history does not bury what is live.
struct TaskListView: View {
    let tasks: [HostTask]
    let error: String
    let hidden: Set<String>
    let onRefresh: () async -> Void
    let onStop: (HostTask) async -> Void
    let onHide: ([String]) -> Void
    let onShowHidden: () -> Void

    private var visible: [HostTask] { TaskOrdering.sorted(tasks.filter { !hidden.contains($0.id) }) }
    private var needsYou: [HostTask] { visible.filter { [.needsApproval, .yourTurn].contains(TaskPhase(task: $0)) } }
    private var running: [HostTask] { visible.filter { TaskPhase(task: $0) == .working } }
    private var earlier: [HostTask] {
        visible.filter { ![.needsApproval, .yourTurn, .working].contains(TaskPhase(task: $0)) }
    }
    private var hiddenCount: Int { tasks.filter { hidden.contains($0.id) }.count }

    var body: some View {
        List {
            if !error.isEmpty {
                Section {
                    ErrorBanner(message: error, onRetry: { Task { await onRefresh() } })
                        .listRowInsets(EdgeInsets())
                        .listRowBackground(Color.clear)
                }
            }
            group("Needs you", needsYou, tint: .orange)
            group("Running", running, tint: .blue)
            group("Earlier", earlier, tint: .secondary, canClear: true)
            if visible.isEmpty && hiddenCount > 0 {
                Section {
                    EmptyStateView(systemImage: "eye.slash", title: "All tasks are hidden",
                                   message: "Your finished tasks are hidden on this device.")
                        .listRowInsets(EdgeInsets())
                        .listRowBackground(Color.clear)
                }
            }
            if hiddenCount > 0 {
                Section {
                    Button {
                        onShowHidden()
                    } label: {
                        Label("\(hiddenCount) hidden · Show again", systemImage: "eye")
                            .font(Theme.Typo.secondary)
                    }
                }
            }
        }
        .listStyle(.plain)
        .refreshable { await onRefresh() }
    }

    @ViewBuilder
    private func group(_ title: String, _ items: [HostTask], tint: Color, canClear: Bool = false) -> some View {
        if !items.isEmpty {
            Section {
                ForEach(items) { task in
                    NavigationLink(value: task) { TaskRow(task: task, mode: TaskModeLedger.mode(for: task.id)) }
                        .swipeActions(edge: .trailing, allowsFullSwipe: false) {
                            if TaskPhase(task: task).isActive {
                                Button("Stop", role: .destructive) { Task { await onStop(task) } }
                            }
                            if TaskPhase(task: task) != .working && TaskPhase(task: task) != .needsApproval {
                                Button("Hide") { onHide([task.id]) }.tint(.gray)
                            }
                        }
                }
            } header: {
                HStack(spacing: Theme.Space.s) {
                    Text(title).font(Theme.Typo.chip).foregroundStyle(tint)
                    Text("\(items.count)")
                        .font(Theme.Typo.micro.weight(.semibold))
                        .foregroundStyle(.secondary)
                        .padding(.horizontal, 6).padding(.vertical, 1)
                        .background(Capsule().fill(Color.secondary.opacity(0.15)))
                    Spacer()
                    if canClear {
                        Button("Hide all") { onHide(items.map(\.id)) }
                            .font(Theme.Typo.meta.weight(.semibold))
                            .textCase(nil)
                    }
                }
                .accessibilityElement(children: .combine)
            }
        }
    }
}

#if DEBUG
#Preview("Grouped list") {
    NavigationStack {
        TaskListView(tasks: SampleData.tasks, error: "", hidden: [], onRefresh: {}, onStop: { _ in }, onHide: { _ in }, onShowHidden: {})
            .navigationTitle("Tasks")
    }
}
#endif
