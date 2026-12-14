import AppKit
import CullyCore
import SwiftUI
import UserNotifications
import WebKit

let nativeBridgeJS = """
(function () {
  if (window.__cullyNative) return; window.__cullyNative = true;
  var perm = 'default';
  function post(m) { window.webkit.messageHandlers.cully.postMessage(m); }
  function N(title, opts) { opts = opts || {}; this.onclick = null; this.onclose = null; this.onerror = null; this.onshow = null;
    post({ type: 'notify', title: String(title), body: String(opts.body || ''), tag: String(opts.tag || ''), silent: !!opts.silent }); }
  N.prototype.close = function () {}; N.prototype.addEventListener = function () {}; N.prototype.removeEventListener = function () {};
  Object.defineProperty(N, 'permission', { get: function () { return perm; } });
  N.requestPermission = function (cb) { return new Promise(function (resolve) {
    window.__cullyPermResolve = function (p) { perm = p; if (cb) cb(p); resolve(p); }; post({ type: 'permission' }); }); };
  window.__cullySetPerm = function (p) { perm = p; };
  Object.defineProperty(window, 'Notification', { value: N, configurable: true, writable: true });
})();
"""

final class WebController: NSObject, ObservableObject, WKNavigationDelegate, WKUIDelegate, WKScriptMessageHandler, WKDownloadDelegate, UNUserNotificationCenterDelegate {
    let web: WKWebView
    var server: URL?
    @Published var message: String? = "Starting Cully…"   // nil = page shown
    @Published var canGoBack = false
    @Published var canGoForward = false
    @Published var route = "#/"
    private var observers: [NSKeyValueObservation] = []
    var onState: ((String?) -> Void)? { get { nil } set {} }

    override init() {
        let cfg = WKWebViewConfiguration()
        cfg.websiteDataStore = .default()
        cfg.mediaTypesRequiringUserActionForPlayback = []
        cfg.userContentController.addUserScript(WKUserScript(source: nativeBridgeJS, injectionTime: .atDocumentStart, forMainFrameOnly: false))
        web = WKWebView(frame: .zero, configuration: cfg)
        super.init()
        cfg.userContentController.add(self, name: "cully")
        if Bundle.main.bundleIdentifier != nil { UNUserNotificationCenter.current().delegate = self }
        web.navigationDelegate = self
        web.uiDelegate = self
        web.allowsBackForwardNavigationGestures = true
        web.setValue(false, forKey: "drawsBackground")
        observers = [
            web.observe(\.canGoBack, options: [.new]) { [weak self] w, _ in DispatchQueue.main.async { self?.canGoBack = w.canGoBack } },
            web.observe(\.canGoForward, options: [.new]) { [weak self] w, _ in DispatchQueue.main.async { self?.canGoForward = w.canGoForward } },
            web.observe(\.url, options: [.new]) { [weak self] w, _ in
                DispatchQueue.main.async { if let f = w.url?.fragment { self?.route = "#" + f } else if w.url != nil { self?.route = "#/" } }
            },
        ]
    }

    func start() {
        message = "Starting Cully…"
        DispatchQueue.global().async {
            do {
                let link = try Launcher.signInLink()
                DispatchQueue.main.async {
                    self.server = link
                    self.web.load(URLRequest(url: link))
                }
            } catch {
                DispatchQueue.main.async { self.message = error.localizedDescription }
            }
        }
    }

    // Keep the app on the Cully origin; everything else opens in the default browser.
    func webView(_ w: WKWebView, decidePolicyFor action: WKNavigationAction, decisionHandler: @escaping (WKNavigationActionPolicy) -> Void) {
        if action.shouldPerformDownload { decisionHandler(.download); return }
        guard let url = action.request.url, let server = server else { decisionHandler(.allow); return }
        if Launcher.isInternal(url, server: server) { decisionHandler(.allow); return }
        if let s = url.scheme?.lowercased(), ["http", "https", "mailto"].contains(s) { NSWorkspace.shared.open(url) }
        decisionHandler(.cancel)
    }

    func webView(_ w: WKWebView, didFinish n: WKNavigation!) { message = nil; syncNotificationPermission() }
    func webView(_ w: WKWebView, didFail n: WKNavigation!, withError e: Error) { fail(e) }
    func webView(_ w: WKWebView, didFailProvisionalNavigation n: WKNavigation!, withError e: Error) { fail(e) }
    func webViewWebContentProcessDidTerminate(_ w: WKWebView) { w.reload() }
    private func fail(_ e: Error) {
        if (e as NSError).code == NSURLErrorCancelled { return }
        message = ("The Cully server is not reachable (\(e.localizedDescription)).")
    }

    // A same-origin window.open (for example a report) opens in a Cully window that shares the sign-in; anything else goes to the browser.
    var popups: [NSWindow] = []
    func webView(_ w: WKWebView, createWebViewWith c: WKWebViewConfiguration, for a: WKNavigationAction, windowFeatures: WKWindowFeatures) -> WKWebView? {
        guard let url = a.request.url, let server = server, Launcher.isInternal(url, server: server) else {
            if let url = a.request.url { NSWorkspace.shared.open(url) }
            return nil
        }
        let pop = WKWebView(frame: .zero, configuration: c)
        pop.navigationDelegate = self
        pop.uiDelegate = self
        let win = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 980, height: 760), styleMask: [.titled, .closable, .miniaturizable, .resizable], backing: .buffered, defer: false)
        win.isReleasedWhenClosed = false
        win.contentView = pop
        win.title = "Cully"
        win.center()
        win.makeKeyAndOrderFront(nil)
        popups.append(win)
        return pop
    }
    func webViewDidClose(_ w: WKWebView) {
        if let win = w.window, popups.contains(win) { win.close(); popups.removeAll { $0 == win } }
    }

    // Responses the page cannot show (or marks as attachments) are saved to disk.
    func webView(_ w: WKWebView, decidePolicyFor r: WKNavigationResponse, decisionHandler: @escaping (WKNavigationResponsePolicy) -> Void) {
        let disposition = (r.response as? HTTPURLResponse)?.value(forHTTPHeaderField: "Content-Disposition")?.lowercased() ?? ""
        decisionHandler(!r.canShowMIMEType || disposition.hasPrefix("attachment") ? .download : .allow)
    }
    func webView(_ w: WKWebView, navigationAction a: WKNavigationAction, didBecome d: WKDownload) { d.delegate = self }
    func webView(_ w: WKWebView, navigationResponse r: WKNavigationResponse, didBecome d: WKDownload) { d.delegate = self }
    func download(_ d: WKDownload, decideDestinationUsing r: URLResponse, suggestedFilename: String, completionHandler: @escaping (URL?) -> Void) {
        DispatchQueue.main.async {
            let panel = NSSavePanel()
            panel.nameFieldStringValue = suggestedFilename
            panel.directoryURL = FileManager.default.urls(for: .downloadsDirectory, in: .userDomainMask).first
            completionHandler(panel.runModal() == .OK ? panel.url : nil)
        }
    }
    func download(_ d: WKDownload, didFailWithError e: Error, resumeData: Data?) {
        let a = NSAlert(); a.messageText = "The download failed"; a.informativeText = e.localizedDescription; a.runModal()
    }

    // Desktop notifications: WKWebView has no Notification API, so the page's calls are bridged to macOS.
    func userContentController(_ u: WKUserContentController, didReceive m: WKScriptMessage) {
        guard Bundle.main.bundleIdentifier != nil, let body = m.body as? [String: Any], let type = body["type"] as? String,
              let server = server, let origin = m.frameInfo.request.url, Launcher.isInternal(origin, server: server) else { return }
        let center = UNUserNotificationCenter.current()
        switch type {
        case "permission":
            center.requestAuthorization(options: [.alert, .sound]) { granted, _ in
                DispatchQueue.main.async { self.web.evaluateJavaScript("window.__cullyPermResolve && window.__cullyPermResolve('\(granted ? "granted" : "denied")')") }
            }
        case "notify":
            let c = UNMutableNotificationContent()
            c.title = String((body["title"] as? String ?? "Cully").prefix(200))
            c.body = String((body["body"] as? String ?? "").prefix(1000))
            if body["silent"] as? Bool != true { c.sound = .default }
            let id = (body["tag"] as? String).flatMap { $0.isEmpty ? nil : $0 } ?? UUID().uuidString
            center.add(UNNotificationRequest(identifier: id, content: c, trigger: nil))
        default: break
        }
    }
    func syncNotificationPermission() {
        guard Bundle.main.bundleIdentifier != nil else { return }
        UNUserNotificationCenter.current().getNotificationSettings { st in
            let p = st.authorizationStatus == .authorized ? "granted" : st.authorizationStatus == .denied ? "denied" : "default"
            DispatchQueue.main.async { self.web.evaluateJavaScript("window.__cullySetPerm && window.__cullySetPerm('\(p)')") }
        }
    }
    func userNotificationCenter(_ c: UNUserNotificationCenter, willPresent n: UNNotification, withCompletionHandler h: @escaping (UNNotificationPresentationOptions) -> Void) { h([.banner, .sound]) }
    func userNotificationCenter(_ c: UNUserNotificationCenter, didReceive r: UNNotificationResponse, withCompletionHandler h: @escaping () -> Void) {
        DispatchQueue.main.async { NSApp.activate(ignoringOtherApps: true); NSApp.windows.first?.makeKeyAndOrderFront(nil) }
        h()
    }

    // Native JavaScript dialogs.
    func webView(_ w: WKWebView, runJavaScriptAlertPanelWithMessage m: String, initiatedByFrame f: WKFrameInfo, completionHandler: @escaping () -> Void) {
        let a = NSAlert(); a.messageText = m; a.runModal(); completionHandler()
    }
    func webView(_ w: WKWebView, runJavaScriptConfirmPanelWithMessage m: String, initiatedByFrame f: WKFrameInfo, completionHandler: @escaping (Bool) -> Void) {
        let a = NSAlert(); a.messageText = m
        a.addButton(withTitle: "OK"); a.addButton(withTitle: "Cancel")
        completionHandler(a.runModal() == .alertFirstButtonReturn)
    }
    func webView(_ w: WKWebView, runJavaScriptTextInputPanelWithPrompt p: String, defaultText: String?, initiatedByFrame f: WKFrameInfo, completionHandler: @escaping (String?) -> Void) {
        let a = NSAlert(); a.messageText = p
        a.addButton(withTitle: "OK"); a.addButton(withTitle: "Cancel")
        let field = NSTextField(frame: NSRect(x: 0, y: 0, width: 260, height: 24)); field.stringValue = defaultText ?? ""
        a.accessoryView = field
        completionHandler(a.runModal() == .alertFirstButtonReturn ? field.stringValue : nil)
    }

    // Hold-to-talk uses the microphone; grant it only to the Cully origin (macOS still asks the user).
    @available(macOS 12.0, *)
    func webView(_ w: WKWebView, requestMediaCapturePermissionFor o: WKSecurityOrigin, initiatedByFrame f: WKFrameInfo, type: WKMediaCaptureType, decisionHandler: @escaping (WKPermissionDecision) -> Void) {
        let ok = server.map { $0.host == o.host && $0.port == o.port } ?? false
        decisionHandler(ok ? .grant : .deny)
    }

    // File choosers (adding a folder, attachments).
    func webView(_ w: WKWebView, runOpenPanelWith p: WKOpenPanelParameters, initiatedByFrame f: WKFrameInfo, completionHandler: @escaping ([URL]?) -> Void) {
        let panel = NSOpenPanel()
        panel.allowsMultipleSelection = p.allowsMultipleSelection
        panel.canChooseDirectories = p.allowsDirectories
        panel.begin { completionHandler($0 == .OK ? panel.urls : nil) }
    }
}

extension WebController {
    func go(_ route: String) {
        guard server != nil else { return }
        web.evaluateJavaScript("location.hash = \(jsString(route))")
    }
    func reloadOrRestart() { if server != nil, web.url != nil { web.reload() } else { start() } }
    func openInBrowser() { if let u = web.url ?? server { NSWorkspace.shared.open(u) } }
    private func jsString(_ s: String) -> String { "\"" + s.replacingOccurrences(of: "\\", with: "\\\\").replacingOccurrences(of: "\"", with: "\\\"") + "\"" }
}

struct Section_: Identifiable, Hashable { let id: String; let title: String; let icon: String }
let sections: [(String, [Section_])] = [
    ("Work", [
        .init(id: "#/", title: "Tasks", icon: "checklist"),
        .init(id: "#/new", title: "New task", icon: "plus.bubble"),
        .init(id: "#/sessions", title: "Sessions", icon: "clock.arrow.circlepath"),
        .init(id: "#/agents", title: "Agents", icon: "person.2"),
        .init(id: "#/team", title: "Team", icon: "person.3"),
    ]),
    ("Insight", [
        .init(id: "#/insights", title: "Insights", icon: "chart.bar.xaxis"),
        .init(id: "#/memory", title: "Memory", icon: "brain"),
        .init(id: "#/inbox", title: "Inbox", icon: "tray"),
        .init(id: "#/improve", title: "Improve Cully", icon: "sparkles"),
    ]),
    ("Configure", [
        .init(id: "#/harness", title: "Harness", icon: "slider.horizontal.3"),
        .init(id: "#/rules", title: "Rules", icon: "list.bullet.rectangle"),
        .init(id: "#/setup", title: "Setup", icon: "wrench.and.screwdriver"),
        .init(id: "#/preferences", title: "Preferences", icon: "gearshape"),
    ]),
]

struct WebContainer: NSViewRepresentable {
    let web: WKWebView
    func makeNSView(context: Context) -> WKWebView { web }
    func updateNSView(_ v: WKWebView, context: Context) {}
}

struct RootView: View {
    @ObservedObject var c: WebController
    var body: some View {
        // The page is the whole window, so it looks and behaves exactly like the browser UI.
        ZStack {
            WebContainer(web: c.web).opacity(c.server == nil ? 0 : 1)
            if let m = c.message {
                VStack(spacing: 14) {
                    if m.hasPrefix("Starting") { ProgressView() } else { Image(systemName: "exclamationmark.triangle").font(.largeTitle).foregroundStyle(.secondary) }
                    Text(m).multilineTextAlignment(.center).frame(maxWidth: 420)
                    if !m.hasPrefix("Starting") { Button("Try again") { c.start() }.keyboardShortcut(.defaultAction) }
                }
                .padding(28)
                .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 14))
            }
        }
        .frame(minWidth: 1000, minHeight: 640)
        .onAppear { c.start() }
    }
}

@main
struct CullyApp: App {
    @StateObject private var c = WebController()
    var body: some Scene {
        WindowGroup("Cully") { RootView(c: c) }
            .defaultSize(width: 1360, height: 880)
            .commands {
                CommandGroup(replacing: .newItem) {
                    Button("New Task") { c.go("#/new") }.keyboardShortcut("n")
                }
                CommandGroup(after: .sidebar) {
                    Button("Reload") { c.reloadOrRestart() }.keyboardShortcut("r")
                    Button("Restart Connection") { c.start() }.keyboardShortcut("r", modifiers: [.command, .shift])
                    Divider()
                    Button("Actual Size") { c.web.pageZoom = 1 }.keyboardShortcut("0")
                    Button("Zoom In") { c.web.pageZoom = min(c.web.pageZoom + 0.1, 3) }.keyboardShortcut("+")
                    Button("Zoom Out") { c.web.pageZoom = max(c.web.pageZoom - 0.1, 0.5) }.keyboardShortcut("-")
                }
                CommandMenu("Go") {
                    Button("Back") { c.web.goBack() }.keyboardShortcut("[")
                    Button("Forward") { c.web.goForward() }.keyboardShortcut("]")
                    Divider()
                    ForEach(sections.flatMap { $0.1 }.prefix(9).enumerated().map { $0 }, id: \.element.id) { i, s in
                        Button(s.title) { c.go(s.id) }.keyboardShortcut(KeyEquivalent(Character(String(i + 1))))
                    }
                    Divider()
                    Button("Open in Browser") { c.openInBrowser() }.keyboardShortcut("o", modifiers: [.command, .shift])
                }
            }
    }
}
