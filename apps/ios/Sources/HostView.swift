import SwiftUI
import Security

/// Host URL and webhook secret live in this device's Keychain only.
private enum HostKeychain {
    static let service = "net.cully.mobile.host"
    static func read(_ account: String) -> String {
        let q: [String: Any] = [kSecClass as String: kSecClassGenericPassword, kSecAttrService as String: service,
                                kSecAttrAccount as String: account, kSecReturnData as String: true, kSecMatchLimit as String: kSecMatchLimitOne]
        var out: CFTypeRef?
        guard SecItemCopyMatching(q as CFDictionary, &out) == errSecSuccess, let d = out as? Data else { return "" }
        return String(data: d, encoding: .utf8) ?? ""
    }
    static func write(_ account: String, _ value: String) {
        let base: [String: Any] = [kSecClass as String: kSecClassGenericPassword, kSecAttrService as String: service, kSecAttrAccount as String: account]
        SecItemDelete(base as CFDictionary)
        guard !value.isEmpty else { return }
        var add = base
        add[kSecValueData as String] = Data(value.utf8)
        add[kSecAttrAccessible as String] = kSecAttrAccessibleWhenUnlockedThisDeviceOnly
        SecItemAdd(add as CFDictionary, nil)
    }
}

/// One machine running Cully: your laptop or a VM.
struct HostProfile: Codable, Identifiable, Hashable {
    var id = UUID().uuidString
    var name = ""
    var url = ""
    var secret = ""
    /// Log in with the Cully account in the browser instead of a secret. Optional so older saved entries still decode.
    var useSignIn: Bool? = nil
    var signInMode: Bool { useSignIn == true }
}

struct HostTask: Identifiable, Decodable, Hashable {
    let id: String
    let title: String
    let state: String
    let last: String?
    let agent: String?
    let host: String?
    let updated: Date?
    let approvals: Int?
    var running: Bool { state == "preparing" || state == "working" }
}

struct HostEvent: Identifiable, Decodable, Hashable {
    let seq: Int
    let kind: String
    let text: String?
    let tool: String?
    let failed: Bool?
    var id: Int { seq }
}

/// A tool call a task is waiting on. `hash` names exactly what was shown, and an allow must send it back.
struct HostPermission: Identifiable, Decodable, Hashable {
    let id: String
    let tool: String
    let summary: String?
    let input: String?
    let hash: String
    let risk: String?
    let riskWhy: String?
    let expires: Date?
}

struct HostDetail: Decodable {
    let task: HostTask
    let events: [HostEvent]
    var permissions: [HostPermission]? = nil
}

/// Talks to the Cully host's webhook. Every call carries the secret; nothing else is sent.
@MainActor final class HostStore: ObservableObject {
    @Published var profiles: [HostProfile]
    @Published var selectedID: String
    @Published var tasks: [HostTask] = []
    @Published var error = ""
    @Published var loading = false

    init() {
        var p = HostStore.loadProfiles()
        var sel = HostKeychain.read("selected")
        // A build can carry a default host URL (xcodebuild CULLY_DEFAULT_HOST_URL=...). It is selected
        // until you add its secret; the URL is not a secret, and no secret is ever built in.
        if let d = Bundle.main.object(forInfoDictionaryKey: "CullyDefaultHostURL") as? String, !d.isEmpty,
           !p.contains(where: { $0.url == d }) {
            let n = HostProfile(name: "Cully", url: d, secret: "", useSignIn: true)
            p.insert(n, at: 0)
            sel = n.id
        }
        profiles = p
        selectedID = sel
        refreshSignedIn()
    }

    private static func loadProfiles() -> [HostProfile] {
        if let d = HostKeychain.read("profiles").data(using: .utf8), let p = try? JSONDecoder().decode([HostProfile].self, from: d), !p.isEmpty { return p }
        // An earlier build kept a single host; carry it over.
        let url = HostKeychain.read("url"), secret = HostKeychain.read("secret")
        return url.isEmpty && secret.isEmpty ? [] : [HostProfile(name: "My Cully webhook", url: url, secret: secret)]
    }

    var current: HostProfile? { profiles.first { $0.id == selectedID } ?? profiles.first }
    var url: String { current?.url.trimmingCharacters(in: .whitespacesAndNewlines) ?? "" }
    var secret: String { current?.secret.trimmingCharacters(in: .whitespacesAndNewlines) ?? "" }
    @Published var signedIn = false
    var signInMode: Bool { current?.signInMode ?? false }
    var configured: Bool { !url.isEmpty && (signInMode || !secret.isEmpty) }
    var needsSignIn: Bool { configured && signInMode && !signedIn }

    func refreshSignedIn() { signedIn = current.flatMap { OAuthStore.session($0.id) } != nil }

    func signIn() async {
        guard let p = current else { return }
        do {
            OAuthStore.save(p.id, try await CullyOAuth.signIn(webhook: p.url.trimmingCharacters(in: .whitespacesAndNewlines)))
            signedIn = true; error = ""
            await refresh()
        } catch { self.error = (error as? HostError)?.text ?? error.localizedDescription }
    }

    func signOut() { if let p = current { OAuthStore.save(p.id, nil) }; signedIn = false; tasks = [] }

    private func accessToken() async throws -> String {
        guard let p = current, var s = OAuthStore.session(p.id) else { signedIn = false; throw HostError.message("Sign in to continue.") }
        if s.expires.timeIntervalSinceNow < 60 {
            do { s = try await CullyOAuth.refresh(s); OAuthStore.save(p.id, s) }
            catch { OAuthStore.save(p.id, nil); signedIn = false; throw HostError.message("Your sign-in expired. Sign in again.") }
        }
        return s.access
    }

    func select(_ id: String) { selectedID = id; HostKeychain.write("selected", id); tasks = []; error = ""; refreshSignedIn() }

    func save() {
        if let d = try? JSONEncoder().encode(profiles) { HostKeychain.write("profiles", String(data: d, encoding: .utf8) ?? "") }
        if current == nil { selectedID = "" } else if !profiles.contains(where: { $0.id == selectedID }) { selectedID = current?.id ?? "" }
        HostKeychain.write("selected", selectedID)
    }

    private static let decoder: JSONDecoder = {
        let d = JSONDecoder()
        d.dateDecodingStrategy = .custom { dec in
            let s = try dec.singleValueContainer().decode(String.self)
            let f = ISO8601DateFormatter(); f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
            if let v = f.date(from: s) { return v }
            f.formatOptions = [.withInternetDateTime]
            if let v = f.date(from: s) { return v }
            throw DecodingError.dataCorruptedError(in: try dec.singleValueContainer(), debugDescription: "bad date")
        }
        return d
    }()

    private func request(_ path: String, method: String = "GET", body: [String: Any]? = nil) async throws -> URLRequest {
        guard configured else { throw HostError.message("Add the webhook URL and its secret in Webhook settings.") }
        guard var c = URLComponents(string: url), c.host != nil else { throw HostError.message("The host URL is not valid, e.g. https://webhook.example.com") }
        c.path = path
        guard let u = c.url else { throw HostError.message("The host URL is not valid.") }
        var r = URLRequest(url: u, timeoutInterval: 20)
        r.httpMethod = method
        r.setValue("Bearer " + (signInMode ? try await accessToken() : secret), forHTTPHeaderField: "Authorization")
        if let body { r.setValue("application/json", forHTTPHeaderField: "Content-Type"); r.httpBody = try JSONSerialization.data(withJSONObject: body) }
        return r
    }

    private func send(_ r: URLRequest) async throws -> Data {
        let data: Data, resp: URLResponse
        do { (data, resp) = try await URLSession.shared.data(for: r) }
        catch { throw HostError.message("Could not reach the webhook: \(error.localizedDescription)") }
        let code = (resp as? HTTPURLResponse)?.statusCode ?? 0
        guard (200..<300).contains(code) else {
            let msg = ((try? JSONSerialization.jsonObject(with: data)) as? [String: Any])?["error"] as? String ?? String(data: data, encoding: .utf8) ?? ""
            throw HostError.message(code == 401 ? (signInMode ? "Sign in again." : "The webhook rejected the secret.") : "Host answered \(code): \(msg)")
        }
        return data
    }

    func refresh() async {
        guard configured, !needsSignIn else { tasks = []; return }
        loading = true; defer { loading = false }
        do {
            tasks = try Self.decoder.decode([HostTask].self, from: try await send(try await request("/webhook/tasks")))
            error = ""
        } catch { self.error = (error as? HostError)?.text ?? error.localizedDescription }
    }

    func detail(_ id: String) async throws -> HostDetail {
        let data = try await send(try await request("/webhook/task/" + id))
        let task = try Self.decoder.decode(HostTask.self, from: data)
        struct E: Decodable { let events: [HostEvent]; let permissions: [HostPermission]? }
        let extra = try Self.decoder.decode(E.self, from: data)
        return HostDetail(task: task, events: extra.events, permissions: extra.permissions)
    }

    func start(prompt: String, harness: String, edit: Bool) async throws -> String {
        var body: [String: Any] = ["prompt": prompt, "mode": edit ? "edit" : "plan"]
        if !harness.isEmpty { body["harness"] = harness }
        let data = try await send(try await request("/webhook/task", method: "POST", body: body))
        return ((try? JSONSerialization.jsonObject(with: data)) as? [String: Any])?["id"] as? String ?? ""
    }

    func reply(_ id: String, text: String) async throws { _ = try await send(try await request("/webhook/task/\(id)/message", method: "POST", body: ["text": text])) }
    /// The machines subscribed to the webhook, when it is a relay; a plain webhook has none to list.
    fileprivate func machines() async -> [HostMachine]? {
        guard let data = try? await send(try await request("/webhook/hosts")) else { return nil }
        return try? Self.decoder.decode([HostMachine].self, from: data)
    }

    /// Allows (once) or denies one waiting tool call. An allow names the hash of what was shown.
    func decide(_ id: String, permission: String, allow: Bool, hash: String) async throws {
        var body: [String: Any] = ["decision": allow ? "allow" : "deny"]
        if allow { body["hash"] = hash }
        _ = try await send(try await request("/webhook/task/\(id)/permission/\(permission)", method: "POST", body: body))
    }
    func stop(_ id: String) async throws { _ = try await send(try await request("/webhook/task/\(id)/stop", method: "POST")) }
}

enum HostError: Error {
    case message(String)
    var text: String { if case .message(let m) = self { return m }; return "" }
}

struct HostView: View {
    @StateObject private var store = HostStore()
    @State private var showNew = false
    @State private var showSettings = false
    @AppStorage("cully.hiddenTasks") private var hiddenRaw = ""
    @Environment(\.scenePhase) private var scenePhase

    private var hidden: Set<String> { Set(hiddenRaw.split(separator: ",").map(String.init)) }

    var body: some View {
        NavigationStack {
            Group {
                if store.needsSignIn {
                    VStack(spacing: 14) {
                        Image(systemName: "person.crop.circle.badge.checkmark").font(.largeTitle)
                        Text("Sign in to Cully").font(.headline)
                        Text("Log in with your Cully account in the browser. The app stores only a short-lived token, never your password.").font(.footnote).foregroundStyle(.secondary).multilineTextAlignment(.center)
                        if !store.error.isEmpty { Text(store.error).font(.footnote).foregroundStyle(.red).multilineTextAlignment(.center) }
                        Button("Sign in") { Task { await store.signIn() } }.buttonStyle(.borderedProminent)
                    }.padding(30)
                } else if !store.configured {
                    VStack(spacing: 14) {
                        Image(systemName: "network").font(.largeTitle)
                        Text("Connect to your Cully webhook").font(.headline)
                        Text("Enter your webhook URL and its secret. Cully on your machines picks up what you send.").font(.footnote).foregroundStyle(.secondary).multilineTextAlignment(.center)
                        Button("Add the webhook") { showSettings = true }.buttonStyle(.borderedProminent)
                    }.padding(30)
                } else {
                    taskList
                }
            }
            .navigationTitle(store.current?.name.isEmpty == false ? store.current!.name : "Tasks")
            .navigationDestination(for: HostTask.self) { t in
                TaskDetailScreen(task: t, mode: TaskModeLedger.mode(for: t.id), actions: .live(store: store, taskID: t.id))
            }
            .toolbar {
                ToolbarItem(placement: .topBarLeading) { Button { showSettings = true } label: { Image(systemName: "server.rack") }.accessibilityLabel("Webhook settings") }
                ToolbarItem(placement: .topBarTrailing) { Button { showNew = true } label: { Image(systemName: "plus") }.disabled(!store.configured).accessibilityLabel("New task") }
            }
            .task(id: store.configured) {
                while !Task.isCancelled {
                    await store.refresh()
                    try? await Task.sleep(nanoseconds: 5_000_000_000)
                }
            }
        }
        .sheet(isPresented: $showNew) { NewTaskView(store: store) }
        .sheet(isPresented: $showSettings) { HostSettingsView(store: store) }
        .onChange(of: scenePhase) { phase in
            if phase == .active, store.configured { Task { await store.refresh() } }
        }
    }

    @ViewBuilder private var taskList: some View {
        if store.loading && store.tasks.isEmpty && store.error.isEmpty {
            TaskListSkeleton()
        } else if store.tasks.isEmpty && store.error.isEmpty {
            EmptyStateView(systemImage: "tray", title: "No tasks yet", message: "Tap + to send one to your machines.")
        } else {
            TaskListView(
                tasks: store.tasks, error: store.error, hidden: hidden,
                onRefresh: { await store.refresh() },
                onStop: { t in try? await store.stop(t.id); await store.refresh() },
                onHide: { ids in hiddenRaw = Array(hidden.union(ids)).sorted().joined(separator: ",") },
                onShowHidden: { hiddenRaw = "" }
            )
        }
    }
}

private struct HostMachine: Decodable, Identifiable { let name: String; let online: Bool; var id: String { name } }

private struct NewTaskView: View {
    @ObservedObject var store: HostStore
    @Environment(\.dismiss) private var dismiss
    @FocusState private var focused: Bool
    @State private var prompt = ""
    @State private var harness = ""
    @State private var edit = false
    @State private var busy = false
    @State private var error = ""
    @State private var machines: [HostMachine]? = nil

    private static let quickStarts: [(String, String)] = [
        ("Explain this repo", "Explain how this repository is organised and where to start reading."),
        ("Find bugs", "Review the recent changes for bugs and risky code. List what you find, most serious first."),
        ("Run the tests", "Run the test suite and summarise any failures with their likely cause."),
        ("Plan a change", "Plan the change below. Do not edit anything yet:\n"),
    ]

    private var trimmed: String { prompt.trimmingCharacters(in: .whitespacesAndNewlines) }

    private var machineLine: (text: String, symbol: String, tint: Color)? {
        guard let machines else { return nil }
        let online = machines.filter(\.online).map(\.name)
        if machines.isEmpty { return nil }
        if online.isEmpty { return ("No machine is online. Your task waits until one reconnects.", "moon.zzz.fill", .orange) }
        return ("Runs on \(online.count == 1 ? online[0] : "one of \(online.joined(separator: ", "))")", "desktopcomputer", .green)
    }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    TextField("What should Cully do?", text: $prompt, axis: .vertical).lineLimit(4...10).focused($focused)
                    ScrollView(.horizontal, showsIndicators: false) {
                        HStack(spacing: 8) {
                            ForEach(Self.quickStarts, id: \.0) { item in
                                Button(item.0) { prompt = item.1; focused = true }
                                    .font(.footnote.weight(.medium))
                                    .padding(.horizontal, 10).padding(.vertical, 6)
                                    .background(Capsule().fill(Color.accentColor.opacity(0.12)))
                                    .buttonStyle(.plain)
                            }
                        }
                    }
                } header: { Text("Task") } footer: {
                    if let line = machineLine {
                        Label(line.text, systemImage: line.symbol).font(.footnote).foregroundStyle(line.tint)
                    }
                }
                Section {
                    Picker("Mode", selection: $edit) {
                        Text("Plan only").tag(false)
                        Text("Can edit files").tag(true)
                    }.pickerStyle(.segmented)
                    Picker("Agent", selection: $harness) {
                        Text("Default agent").tag(""); Text("Claude").tag("claude"); Text("Codex").tag("codex"); Text("Cursor").tag("cursor")
                    }
                } header: { Text("Run with") } footer: {
                    Text(edit ? "It may change files on the machine. Risky steps ask you here first, and you can allow or deny each one."
                              : "It reads and plans without changing anything. You approve the plan here before it starts.")
                }
                if !error.isEmpty { Section { Text(error).font(.footnote).foregroundStyle(.red) } }
            }
            .navigationTitle("New task").navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button(busy ? "Sending…" : "Send") { Task { await go() } }.fontWeight(.semibold).disabled(busy || trimmed.isEmpty)
                }
            }
            .task { focused = true; machines = await store.machines() }
        }
    }

    private func go() async {
        busy = true; defer { busy = false }
        error = ""
        do {
            let id = try await store.start(prompt: trimmed, harness: harness, edit: edit)
            if !id.isEmpty { TaskModeLedger.record(taskID: id, mode: edit ? .edit : .plan) }
            Haptics.success()
            await store.refresh(); dismiss()
        }
        catch { self.error = (error as? HostError)?.text ?? error.localizedDescription; Haptics.error() }
    }
}

private struct HostSettingsView: View {
    @ObservedObject var store: HostStore
    @Environment(\.dismiss) private var dismiss
    @State private var editing: HostProfile?
    @State private var removing: HostProfile?

    private func remove(_ p: HostProfile) {
        // Signing out first clears the saved tokens when this is the webhook you are signed in to.
        if p.id == store.current?.id && store.signedIn { store.signOut() }
        store.profiles.removeAll { $0.id == p.id }
        store.save()
        if store.current == nil { store.tasks = [] }
    }

    var body: some View {
        NavigationStack {
            List {
                Section("Webhooks") {
                    if store.profiles.isEmpty { Text("Add your webhook URL and secret.").foregroundStyle(.secondary) }
                    ForEach(store.profiles) { p in
                        Button {
                            if p.secret.isEmpty && !p.signInMode { editing = p; return }
                            store.select(p.id); dismiss(); Task { await store.refresh() }
                        } label: {
                            HStack {
                                VStack(alignment: .leading) { Text(p.name.isEmpty ? p.url : p.name).foregroundStyle(.primary); Text(p.secret.isEmpty && !p.signInMode ? "\(p.url) · tap to add the secret" : p.url).font(.caption).foregroundStyle(.secondary) }
                                Spacer()
                                if p.id == store.current?.id { Image(systemName: "checkmark") }
                            }
                        }
                        .swipeActions { Button("Edit") { editing = p }.tint(.blue); Button("Remove", role: .destructive) { removing = p } }
                        .contextMenu {
                            Button { editing = p } label: { Label("Edit", systemImage: "pencil") }
                            Button(role: .destructive) { removing = p } label: { Label("Remove", systemImage: "trash") }
                        }
                    }
                    .onDelete { offsets in if let i = offsets.first, store.profiles.indices.contains(i) { removing = store.profiles[i] } }
                }
                if store.signedIn { Section { Button("Sign out", role: .destructive) { store.signOut() } } }
                Section { Text("The app only knows the webhook: it sends tasks there and reads their state back. Whichever of your machines is subscribed to it runs them. The secret stays in this device's Keychain and lets this app start, read, reply to and stop tasks. Tap Edit, swipe an entry or press and hold it to edit or remove a webhook you no longer use.").font(.footnote).foregroundStyle(.secondary) }
            }
            .navigationTitle("Webhook").navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Close") { dismiss() } }
                ToolbarItem(placement: .navigationBarLeading) { if !store.profiles.isEmpty { EditButton() } }
                ToolbarItem(placement: .primaryAction) { Button { editing = HostProfile() } label: { Image(systemName: "plus") }.accessibilityLabel("Add webhook") }
            }
            .sheet(item: $editing) { p in HostEditView(store: store, profile: p) }
            .confirmationDialog(removing.map { "Remove \($0.name.isEmpty ? $0.url : $0.name)?" } ?? "", isPresented: Binding(get: { removing != nil }, set: { if !$0 { removing = nil } }), titleVisibility: .visible) {
                Button("Remove webhook", role: .destructive) { if let p = removing { remove(p) }; removing = nil }
                Button("Cancel", role: .cancel) { removing = nil }
            } message: { Text("Its saved secret or sign-in is deleted from this device. The webhook itself is not touched.") }
        }
    }
}

private struct HostEditView: View {
    @ObservedObject var store: HostStore
    @State var profile: HostProfile
    @Environment(\.dismiss) private var dismiss

    private var valid: Bool { !profile.url.trimmingCharacters(in: .whitespaces).isEmpty && (profile.signInMode || !profile.secret.trimmingCharacters(in: .whitespaces).isEmpty) }

    var body: some View {
        NavigationStack {
            Form {
                TextField("Name", text: $profile.name)
                TextField("https://webhook.example.com", text: $profile.url).textInputAutocapitalization(.never).autocorrectionDisabled().keyboardType(.URL)
                Toggle("Sign in with my Cully account", isOn: Binding(get: { profile.signInMode }, set: { profile.useSignIn = $0 }))
                if !profile.signInMode {
                    SecureField("Webhook secret", text: $profile.secret).textInputAutocapitalization(.never).autocorrectionDisabled()
                }
                if !valid { Text(profile.signInMode ? "The URL is required." : "Both the URL and the secret are required.").font(.footnote).foregroundStyle(.secondary) }
            }
            .navigationTitle(profile.name.isEmpty ? "New webhook" : profile.name).navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Save") {
                        if let i = store.profiles.firstIndex(where: { $0.id == profile.id }) { store.profiles[i] = profile } else { store.profiles.append(profile) }
                        if store.current == nil || store.selectedID.isEmpty { store.selectedID = profile.id }
                        store.save(); store.refreshSignedIn(); dismiss(); Task { await store.refresh() }
                    }.disabled(!valid)
                }
            }
        }
    }
}

#if DEBUG
/// Lets a debug build open the New task screen directly (`-cullyScenario new`).
struct DebugNewTaskScreen: View {
    @StateObject private var store = HostStore()
    var body: some View { NewTaskView(store: store) }
}
#endif
