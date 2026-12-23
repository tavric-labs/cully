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

struct HostDetail: Decodable {
    let task: HostTask
    let events: [HostEvent]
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
        struct E: Decodable { let events: [HostEvent] }
        return HostDetail(task: task, events: try Self.decoder.decode(E.self, from: data).events)
    }

    func start(prompt: String, harness: String, edit: Bool) async throws -> String {
        var body: [String: Any] = ["prompt": prompt, "mode": edit ? "edit" : "plan"]
        if !harness.isEmpty { body["harness"] = harness }
        let data = try await send(try await request("/webhook/task", method: "POST", body: body))
        return ((try? JSONSerialization.jsonObject(with: data)) as? [String: Any])?["id"] as? String ?? ""
    }

    func reply(_ id: String, text: String) async throws { _ = try await send(try await request("/webhook/task/\(id)/message", method: "POST", body: ["text": text])) }
    func stop(_ id: String) async throws { _ = try await send(try await request("/webhook/task/\(id)/stop", method: "POST")) }
}

enum HostError: Error {
    case message(String)
    var text: String { if case .message(let m) = self { return m }; return "" }
}

private func stateColor(_ s: String) -> Color {
    switch s { case "working", "preparing": .orange; case "done": .green; case "failed": .red; case "waiting": .blue; default: .gray }
}

struct HostView: View {
    @StateObject private var store = HostStore()
    @State private var showNew = false
    @State private var showSettings = false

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
                    List {
                        if !store.error.isEmpty { Text(store.error).font(.footnote).foregroundStyle(.red) }
                        if store.tasks.isEmpty && store.error.isEmpty { Text(store.loading ? "Loading…" : "No tasks yet. Tap + to send one.").foregroundStyle(.secondary) }
                        ForEach(store.tasks) { t in
                            NavigationLink(value: t) { TaskRow(task: t) }
                        }
                    }.refreshable { await store.refresh() }
                }
            }
            .navigationTitle(store.current?.name.isEmpty == false ? store.current!.name : "Tasks")
            .navigationDestination(for: HostTask.self) { TaskDetailView(store: store, task: $0) }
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
    }
}

private struct TaskRow: View {
    let task: HostTask
    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack {
                Circle().fill(stateColor(task.state)).frame(width: 8, height: 8)
                Text(task.title).font(.headline).lineLimit(1)
                Spacer()
                Text(task.state).font(.caption).foregroundStyle(.secondary)
            }
            if let last = task.last, !last.isEmpty { Text(last).font(.footnote).foregroundStyle(.secondary).lineLimit(2) }
            HStack(spacing: 8) {
                if let h = task.host, !h.isEmpty { Label(h, systemImage: "desktopcomputer").font(.caption2).foregroundStyle(.secondary) }
                if let a = task.agent, !a.isEmpty { Text(a).font(.caption2).padding(.horizontal, 6).padding(.vertical, 2).background(.quaternary, in: Capsule()) }
                if let n = task.approvals, n > 0 { Label("\(n) waiting on your machine", systemImage: "hand.raised").font(.caption2).foregroundStyle(.orange) }
            }
        }.padding(.vertical, 2)
    }
}

private struct TaskDetailView: View {
    @ObservedObject var store: HostStore
    let task: HostTask
    @State private var detail: HostDetail?
    @State private var reply = ""
    @State private var note = ""
    @State private var sending = false

    private var current: HostTask { detail?.task ?? task }

    var body: some View {
        VStack(spacing: 0) {
            ScrollViewReader { proxy in
                List {
                    if !note.isEmpty { Text(note).font(.footnote).foregroundStyle(.red) }
                    if current.approvals ?? 0 > 0 { Label("The agent is waiting for approval. Approve it on the machine that runs the task.", systemImage: "hand.raised").font(.footnote).foregroundStyle(.orange) }
                    ForEach(detail?.events ?? []) { e in EventRow(event: e).id(e.seq) }
                }.listStyle(.plain)
                .onChange(of: detail?.events.last?.seq) { last in if let last { proxy.scrollTo(last, anchor: .bottom) } }
            }
            HStack(spacing: 10) {
                TextField("Reply to this task…", text: $reply, axis: .vertical).lineLimit(1...4).textFieldStyle(.roundedBorder)
                Button { Task { await send() } } label: { Image(systemName: "arrow.up.circle.fill").font(.title2) }
                    .disabled(sending || reply.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty).accessibilityLabel("Send reply")
            }.padding(10)
        }
        .navigationTitle(current.title).navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                if current.running { Button("Stop", role: .destructive) { Task { do { try await store.stop(task.id); await load() } catch { note = (error as? HostError)?.text ?? error.localizedDescription } } } }
                else { Text(current.state).font(.caption).foregroundStyle(stateColor(current.state)) }
            }
        }
        .task {
            while !Task.isCancelled {
                await load()
                try? await Task.sleep(nanoseconds: 3_000_000_000)
            }
        }
    }

    private func load() async {
        do { detail = try await store.detail(task.id); note = "" }
        catch { note = (error as? HostError)?.text ?? error.localizedDescription }
    }

    private func send() async {
        let text = reply.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty else { return }
        sending = true; defer { sending = false }
        do { try await store.reply(task.id, text: text); reply = ""; await load() }
        catch { note = (error as? HostError)?.text ?? error.localizedDescription }
    }
}

private struct EventRow: View {
    let event: HostEvent
    var body: some View {
        VStack(alignment: .leading, spacing: 3) {
            Text(label).font(.caption2.weight(.semibold)).foregroundStyle(event.failed == true ? .red : .secondary)
            if let t = event.text, !t.isEmpty { Text(t).font(.footnote).textSelection(.enabled) }
        }.padding(.vertical, 2)
    }
    private var label: String {
        switch event.kind {
        case "user": "You"
        case "assistant", "text": "Agent"
        case "tool_use", "tool": "Tool" + ((event.tool ?? "").isEmpty ? "" : ": \(event.tool!)")
        default: event.kind
        }
    }
}

private struct NewTaskView: View {
    @ObservedObject var store: HostStore
    @Environment(\.dismiss) private var dismiss
    @State private var prompt = ""
    @State private var harness = ""
    @State private var edit = false
    @State private var busy = false
    @State private var error = ""

    var body: some View {
        NavigationStack {
            Form {
                Section("What should Cully do?") { TextField("Describe the task", text: $prompt, axis: .vertical).lineLimit(3...8) }
                Section("Run with") {
                    Picker("Agent", selection: $harness) {
                        Text("Default agent").tag(""); Text("Claude").tag("claude"); Text("Codex").tag("codex"); Text("Cursor").tag("cursor")
                    }
                    Toggle("Allow edits (default is read-only plan)", isOn: $edit)
                }
                if !error.isEmpty { Section { Text(error).font(.footnote).foregroundStyle(.red) } }
            }
            .navigationTitle("New task").navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button(busy ? "Sending…" : "Send") { Task { await go() } }.disabled(busy || prompt.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
            }
        }
    }

    private func go() async {
        busy = true; defer { busy = false }
        do { _ = try await store.start(prompt: prompt.trimmingCharacters(in: .whitespacesAndNewlines), harness: harness, edit: edit); await store.refresh(); dismiss() }
        catch { self.error = (error as? HostError)?.text ?? error.localizedDescription }
    }
}

private struct HostSettingsView: View {
    @ObservedObject var store: HostStore
    @Environment(\.dismiss) private var dismiss
    @State private var editing: HostProfile?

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
                        .swipeActions { Button("Edit") { editing = p }.tint(.blue); Button("Delete", role: .destructive) { store.profiles.removeAll { $0.id == p.id }; store.save() } }
                    }
                }
                if store.signedIn { Section { Button("Sign out", role: .destructive) { store.signOut() } } }
                Section { Text("The app only knows the webhook: it sends tasks there and reads their state back. Whichever of your machines is subscribed to it runs them. The secret stays in this device's Keychain and lets this app start, read, reply to and stop tasks. Swipe an entry to edit or delete it.").font(.footnote).foregroundStyle(.secondary) }
            }
            .navigationTitle("Webhook").navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Close") { dismiss() } }
                ToolbarItem(placement: .primaryAction) { Button { editing = HostProfile() } label: { Image(systemName: "plus") }.accessibilityLabel("Add webhook") }
            }
            .sheet(item: $editing) { p in HostEditView(store: store, profile: p) }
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
