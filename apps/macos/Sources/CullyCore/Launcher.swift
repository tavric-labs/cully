import Foundation

/// Finds the `cully` binary and asks it for the private sign-in link of the browser UI.
public enum Launcher {
    public enum Failure: Error, LocalizedError, Equatable {
        case notFound
        case failed(String)
        case noLink

        public var errorDescription: String? {
            switch self {
            case .notFound:
                return "The cully command was not found. Install it (see the Cully docs) or set CULLY_BIN, then try again."
            case .failed(let detail):
                return "Cully could not start its UI: \(detail)"
            case .noLink:
                return "Cully started but did not print a UI link."
            }
        }
    }

    /// Picks the first line that is an http(s) URL. Output from `cully ui url` may carry notices before the link.
    public static func parseLink(_ output: String) -> URL? {
        for line in output.split(whereSeparator: \.isNewline).reversed() {
            guard let last = line.split(whereSeparator: { $0 == " " || $0 == "\t" }).last else { continue }
            let s = String(last)
            if s.hasPrefix("http://") || s.hasPrefix("https://"), let u = URL(string: s), u.host != nil { return u }
        }
        return nil
    }

    /// Whether a navigation target stays inside the app: the server's own origin, or non-network schemes.
    public static func isInternal(_ url: URL, server: URL) -> Bool {
        guard let scheme = url.scheme?.lowercased() else { return true }
        if scheme == "about" || scheme == "blob" || scheme == "data" { return true }
        guard scheme == "http" || scheme == "https" else { return false }
        return url.host == server.host && url.port == server.port && scheme == server.scheme?.lowercased()
    }

    public static func candidatePaths(env: [String: String], bundleResources: String?, home: String) -> [String] {
        var paths: [String] = []
        if let p = env["CULLY_BIN"], !p.isEmpty { paths.append(p) }
        if let r = bundleResources { paths.append(r + "/cully") }
        paths += ["\(home)/.local/bin/cully", "\(home)/go/bin/cully", "/opt/homebrew/bin/cully", "/usr/local/bin/cully"]
        return paths
    }

    public static func findBinary() -> String? {
        let fm = FileManager.default
        let home = NSHomeDirectory()
        for p in candidatePaths(env: ProcessInfo.processInfo.environment, bundleResources: Bundle.main.resourcePath, home: home)
        where fm.isExecutableFile(atPath: p) { return p }
        // A Finder-launched app has a minimal PATH; ask the login shell, which has the user's.
        if let out = try? run("/bin/zsh", ["-lc", "command -v cully"], timeout: 10), let line = out.split(whereSeparator: \.isNewline).last {
            let p = String(line)
            if fm.isExecutableFile(atPath: p) { return p }
        }
        return nil
    }

    /// Runs a command and returns stdout; throws `Failure.failed` on a non-zero exit or timeout.
    static func run(_ exe: String, _ args: [String], timeout: TimeInterval) throws -> String {
        let p = Process()
        p.executableURL = URL(fileURLWithPath: exe)
        p.arguments = args
        p.currentDirectoryURL = URL(fileURLWithPath: NSHomeDirectory())
        let out = Pipe(), err = Pipe()
        p.standardOutput = out
        p.standardError = err
        p.standardInput = FileHandle.nullDevice
        let done = DispatchSemaphore(value: 0)
        p.terminationHandler = { _ in done.signal() }
        try p.run()
        var outData = Data(), errData = Data()
        let g = DispatchGroup()
        g.enter(); DispatchQueue.global().async { outData = out.fileHandleForReading.readDataToEndOfFile(); g.leave() }
        g.enter(); DispatchQueue.global().async { errData = err.fileHandleForReading.readDataToEndOfFile(); g.leave() }
        if done.wait(timeout: .now() + timeout) == .timedOut {
            p.terminate()
            throw Failure.failed("timed out after \(Int(timeout)) seconds")
        }
        g.wait()
        let text = String(decoding: outData, as: UTF8.self)
        if p.terminationStatus != 0 {
            let msg = String(decoding: errData, as: UTF8.self).trimmingCharacters(in: .whitespacesAndNewlines)
            throw Failure.failed(msg.isEmpty ? "exit status \(p.terminationStatus)" : msg)
        }
        return text
    }

    /// Starts (or reuses) the local UI server and returns its sign-in link. Blocking; call off the main thread.
    public static func signInLink(settings: ConnectionSettings = ConnectionSettings(), secret: String? = nil) throws -> URL {
        guard let bin = findBinary() else { throw Failure.notFound }
        if let problem = settings.validate(secret: secret) { throw Failure.failed(problem) }
        switch settings.mode {
        case .automatic:
            let out = try run(bin, ["ui", "url"], timeout: 60)
            guard let url = parseLink(out) else { throw Failure.noLink }
            return url
        case .existing:
            let addr = settings.address.trimmingCharacters(in: .whitespaces)
            let code = try run(bin, ["ui", "code"], timeout: 15).trimmingCharacters(in: .whitespacesAndNewlines)
            guard let url = URL(string: "http://\(addr)/?token=\(code)"), url.host != nil else { throw Failure.noLink }
            return url
        default:
            return try server.start(binary: bin, settings: settings, secret: secret)
        }
    }

    /// The server this app started for the current connection, if any.
    public static let server = ServerHost()

    /// Which of the supported coding tools are installed, by asking the login shell (a Finder-launched app has a minimal PATH).
    public static func detectTools() -> [(name: String, path: String?)] {
        let tools = [("Claude Code", "claude"), ("Codex", "codex"), ("Cursor", "cursor-agent")]
        return tools.map { name, bin in
            let out = try? run("/bin/zsh", ["-lc", "command -v \(bin)"], timeout: 10)
            let p = out?.split(whereSeparator: \.isNewline).last.map(String.init)
            return (name, (p.map { FileManager.default.isExecutableFile(atPath: $0) } ?? false) ? p : nil)
        }
    }
}

/// Owns a `cully ui` child process for the modes that choose credentials.
public final class ServerHost {
    private var process: Process?
    private let lock = NSLock()

    public func start(binary: String, settings: ConnectionSettings, secret: String?) throws -> URL {
        stop()
        let dir = NSHomeDirectory() + "/Library/Application Support/Cully"
        try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        let p = Process()
        p.executableURL = URL(fileURLWithPath: binary)
        p.arguments = settings.serverArguments(emptyTokenFile: dir + "/no-token-file.env")
        p.environment = settings.environment(base: ProcessInfo.processInfo.environment, secret: secret)
        p.currentDirectoryURL = URL(fileURLWithPath: NSHomeDirectory())
        let out = Pipe(), err = Pipe()
        p.standardOutput = out; p.standardError = err; p.standardInput = FileHandle.nullDevice
        let found = DispatchSemaphore(value: 0)
        var buffer = "", errText = "", link: URL?
        let q = DispatchQueue(label: "cully.server.output")
        out.fileHandleForReading.readabilityHandler = { h in
            let d = h.availableData
            if d.isEmpty { h.readabilityHandler = nil; return }
            q.async {
                buffer += String(decoding: d, as: UTF8.self)
                if link == nil, buffer.contains("Cully UI"), let u = Launcher.parseLink(buffer) { link = u; found.signal() }
            }
        }
        err.fileHandleForReading.readabilityHandler = { h in
            let d = h.availableData
            if d.isEmpty { h.readabilityHandler = nil; return }
            q.async { errText += String(decoding: d, as: UTF8.self) }
        }
        p.terminationHandler = { _ in found.signal() }
        try p.run()
        lock.lock(); process = p; lock.unlock()
        if found.wait(timeout: .now() + 60) == .timedOut { stop(); throw Launcher.Failure.failed("the server did not report a link within 60 seconds") }
        if let u = q.sync(execute: { link }) { return u }
        let detail = q.sync { (errText.isEmpty ? buffer : errText).trimmingCharacters(in: .whitespacesAndNewlines) }
        throw Launcher.Failure.failed(detail.isEmpty ? "the server exited" : String(detail.suffix(600)))
    }

    public func stop() {
        lock.lock(); let p = process; process = nil; lock.unlock()
        if let p = p, p.isRunning { p.terminate() }
    }
}
