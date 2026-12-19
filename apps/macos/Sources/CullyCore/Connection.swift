import Foundation

/// How the app reaches Cully and how Claude agents sign in. Mirrors `cully ui --mode` plus single-credential options.
public enum AuthMode: String, Codable, CaseIterable, Identifiable {
    case automatic          // use the running Cully UI, or start one with its defaults
    case existing           // attach to a UI you started yourself, at an address
    case login              // each tool's own installed login (Claude Code, Codex, Cursor)
    case subscriptionFile   // many Claude subscription tokens from an env file
    case apiKeyFile         // an API key (or several) from an env file
    case subscriptionToken  // one subscription token, no file
    case apiKey             // one API key, no file

    public var id: String { rawValue }

    public var title: String {
        switch self {
        case .automatic: return "Automatic"
        case .existing: return "Connect to a running Cully"
        case .login: return "Installed tools' own login"
        case .subscriptionFile: return "Subscription tokens from a file"
        case .apiKeyFile: return "API key from a file"
        case .subscriptionToken: return "Single subscription token"
        case .apiKey: return "Single API key"
        }
    }

    public var detail: String {
        switch self {
        case .automatic: return "Use the Cully UI already running on this Mac, or start one with its defaults."
        case .existing: return "Open a UI you started yourself, such as `cully ui --mode subscription`."
        case .login: return "Claude Code, Codex and Cursor use the accounts you are already signed in to. No token or key is passed."
        case .subscriptionFile: return "An env file with CLAUDE_CODE_OAUTH_TOKEN_1, _2 … lines. Cully rotates accounts and skips exhausted ones."
        case .apiKeyFile: return "An env file with ANTHROPIC_API_KEY. Billed per token."
        case .subscriptionToken: return "One token from `claude setup-token`, kept in your Keychain and passed only to the Cully the app starts."
        case .apiKey: return "One Anthropic API key, kept in your Keychain and passed only to the Cully the app starts. Billed per token."
        }
    }

    public var needsFile: Bool { self == .subscriptionFile || self == .apiKeyFile }
    public var needsSecret: Bool { self == .subscriptionToken || self == .apiKey }
    /// The app starts (and stops) its own server for these modes.
    public var ownsServer: Bool { self != .automatic && self != .existing }
}

public struct ConnectionSettings: Codable, Equatable {
    public var mode: AuthMode = .automatic
    public var filePath: String = ConnectionSettings.defaultTokenFile
    public var address: String = "127.0.0.1:7777"

    public init() {}

    public static var defaultTokenFile: String { NSHomeDirectory() + "/.cully/tokens.env" }

    /// Credential variables the app's own server must not inherit from a stray shell environment.
    public static let credentialVariables = ["ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN"]

    /// Returns a message when the settings cannot start a server, otherwise nil.
    public func validate(secret: String?, fileExists: (String) -> Bool = { FileManager.default.fileExists(atPath: $0) }) -> String? {
        if mode.needsFile {
            let p = filePath.trimmingCharacters(in: .whitespaces)
            if p.isEmpty { return "Choose the file that holds your credentials." }
            if !fileExists((p as NSString).expandingTildeInPath) { return "There is no file at \(p)." }
        }
        if mode.needsSecret, (secret ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            return mode == .apiKey ? "Enter your API key." : "Enter your subscription token."
        }
        if mode == .existing, address.trimmingCharacters(in: .whitespaces).isEmpty { return "Enter the address, for example 127.0.0.1:7777." }
        return nil
    }

    /// Arguments for `cully ui` when the app owns the server. `emptyTokenFile` names a file that does not exist,
    /// so a single credential is never mixed with the default pool in ~/.cully/tokens.env.
    public func serverArguments(emptyTokenFile: String) -> [String] {
        var a = ["ui", "--addr", "127.0.0.1:0"]
        switch mode {
        case .login: a += ["--mode", "login"]
        case .subscriptionFile: a += ["--mode", "subscription", "--token-file", (filePath as NSString).expandingTildeInPath]
        case .apiKeyFile: a += ["--mode", "api", "--token-file", (filePath as NSString).expandingTildeInPath]
        case .subscriptionToken: a += ["--mode", "auto", "--token-file", emptyTokenFile]
        case .apiKey: a += ["--mode", "api", "--token-file", emptyTokenFile]
        case .automatic, .existing: break
        }
        return a
    }

    /// The child's environment: the parent's without stray credentials, plus the single credential when one is chosen.
    public func environment(base: [String: String], secret: String?) -> [String: String] {
        var env = base
        if mode.ownsServer { for k in Self.credentialVariables { env.removeValue(forKey: k) } }
        let s = (secret ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if mode == .subscriptionToken { env["CLAUDE_CODE_OAUTH_TOKEN"] = s }
        if mode == .apiKey { env["ANTHROPIC_API_KEY"] = s }
        return env
    }
}

/// Persists settings as JSON in UserDefaults. Secrets never go here.
public enum SettingsStore {
    static let key = "cully.connection"
    public static func load(_ d: UserDefaults = .standard) -> ConnectionSettings {
        guard let data = d.data(forKey: key), let s = try? JSONDecoder().decode(ConnectionSettings.self, from: data) else { return ConnectionSettings() }
        return s
    }
    public static func save(_ s: ConnectionSettings, _ d: UserDefaults = .standard) {
        if let data = try? JSONEncoder().encode(s) { d.set(data, forKey: key) }
    }
}
