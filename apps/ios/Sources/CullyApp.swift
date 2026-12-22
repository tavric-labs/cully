import SwiftUI

/// Cully mobile is a remote control: it lists, starts, answers and stops tasks on the machines
/// where Cully runs (a laptop or a VM) through each machine's webhook. It makes no MCP
/// connection and runs no local model.
@main struct CullyMobileApp: App {
    var body: some Scene {
        WindowGroup {
            HostView().preferredColorScheme(.dark)
        }
    }
}
