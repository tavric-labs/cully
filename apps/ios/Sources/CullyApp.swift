import SwiftUI

/// Cully mobile is a remote control: it lists, starts, answers and stops tasks on the machines
/// where Cully runs (a laptop or a VM) through each machine's webhook. It makes no MCP
/// connection and runs no local model.
@main struct CullyMobileApp: App {
    var body: some Scene {
        WindowGroup {
            root
        }
    }

    @ViewBuilder private var root: some View {
        #if DEBUG
        // Debug builds can open one fixture task screen: `-cullyScenario planResult` (see SampleScenario).
        if let name = UserDefaults.standard.string(forKey: "cullyScenario"), let scenario = SampleScenario(rawValue: name) {
            NavigationStack { TaskDetailScreen(task: SampleData.task(scenario), actions: SampleData.actions(scenario)) }
        } else {
            HostView()
        }
        #else
        HostView()
        #endif
    }
}
