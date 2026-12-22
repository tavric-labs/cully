import SwiftUI
import Security

/// Stores the host URL and webhook secret in this device's Keychain only.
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

@MainActor final class HostModel: ObservableObject {
    @Published var url = HostKeychain.read("url")
    @Published var secret = HostKeychain.read("secret")
    @Published var prompt = ""
    @Published var edit = false
    @Published var busy = false
    @Published var result = ""

    func save() { HostKeychain.write("url", url.trimmingCharacters(in: .whitespaces)); HostKeychain.write("secret", secret.trimmingCharacters(in: .whitespaces)) }

    /// Sends one task to the Cully host's webhook. Plan mode (read-only) unless the switch is on.
    func send() async {
        let text = prompt.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty else { return }
        guard var comps = URLComponents(string: url.trimmingCharacters(in: .whitespaces)), comps.host != nil else { result = "Enter the host URL, e.g. https://my-host.tailnet.ts.net"; return }
        comps.path = "/webhook/task"
        guard let endpoint = comps.url else { result = "Invalid host URL"; return }
        save()
        busy = true; defer { busy = false }
        var req = URLRequest(url: endpoint, timeoutInterval: 20)
        req.httpMethod = "POST"
        req.setValue("Bearer " + secret.trimmingCharacters(in: .whitespaces), forHTTPHeaderField: "Authorization")
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try? JSONSerialization.data(withJSONObject: ["prompt": text, "mode": edit ? "edit" : "plan"])
        do {
            let (data, resp) = try await URLSession.shared.data(for: req)
            let code = (resp as? HTTPURLResponse)?.statusCode ?? 0
            let body = String(data: data, encoding: .utf8) ?? ""
            guard code == 201 else { result = "Host answered \(code): \(body)"; return }
            prompt = ""
            guard let id = (try? JSONSerialization.jsonObject(with: data) as? [String: Any])?["id"] as? String else { result = "Started on the host: \(body)"; return }
            await follow(id, endpoint)
        } catch { result = "Could not reach the host: \(error.localizedDescription)" }
    }

    /// Polls the task's state every 3 seconds, up to about 10 minutes, until it leaves the running states.
    private func follow(_ id: String, _ endpoint: URL) async {
        let statusURL = endpoint.appendingPathComponent(id)
        for _ in 0..<200 {
            var req = URLRequest(url: statusURL, timeoutInterval: 15)
            req.setValue("Bearer " + secret.trimmingCharacters(in: .whitespaces), forHTTPHeaderField: "Authorization")
            if let (data, _) = try? await URLSession.shared.data(for: req),
               let j = try? JSONSerialization.jsonObject(with: data) as? [String: Any] {
                let state = j["state"] as? String ?? "?"
                result = "\(j["title"] as? String ?? id): \(state)\n\(j["last"] as? String ?? "")"
                if !["preparing", "working"].contains(state) { return }
            }
            try? await Task.sleep(nanoseconds: 3_000_000_000)
        }
        result += "\n(Stopped following; the task may still be running on the host.)"
    }
}

struct HostView: View {
    @StateObject private var host = HostModel()

    var body: some View {
        Form {
            Section("Host") {
                TextField("https://host.example.ts.net", text: $host.url).textInputAutocapitalization(.never).autocorrectionDisabled().keyboardType(.URL)
                SecureField("Webhook secret (cully ui webhook)", text: $host.secret).textInputAutocapitalization(.never).autocorrectionDisabled()
            }
            Section("Run on host") {
                TextField("What should Cully do?", text: $host.prompt, axis: .vertical).lineLimit(2...6)
                Toggle("Allow edits (default is read-only plan)", isOn: $host.edit)
                Button { Task { await host.send() } } label: { Text(host.busy ? "Sending…" : "Send to host") }
                    .disabled(host.busy || host.prompt.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
            }
            if !host.result.isEmpty { Section("Result") { Text(host.result).font(.footnote).textSelection(.enabled) } }
        }.scrollContentBackground(.hidden)
    }
}
