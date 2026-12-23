import SwiftUI
import AuthenticationServices
import CryptoKit
import Security

/// Browser sign-in against the OAuth server that protects a webhook (mcp-auth in front of Keycloak).
/// The phone opens the login page in a system browser sheet, receives an authorization code, and
/// trades it for a short-lived access token plus a refresh token. Neither the password nor a
/// long-lived secret is ever stored; tokens live in the Keychain, only while the phone is unlocked.

struct OAuthSession: Codable {
    var clientID: String
    var tokenEndpoint: String
    var access: String
    var refresh: String?
    var expires: Date
    var resource: String
}

enum OAuthStore {
    static let service = "net.cully.mobile.oauth"
    private static func query(_ account: String) -> [String: Any] {
        [kSecClass as String: kSecClassGenericPassword, kSecAttrService as String: service, kSecAttrAccount as String: account]
    }
    static func read(_ account: String) -> Data? {
        var q = query(account)
        q[kSecReturnData as String] = true
        q[kSecMatchLimit as String] = kSecMatchLimitOne
        var out: CFTypeRef?
        return SecItemCopyMatching(q as CFDictionary, &out) == errSecSuccess ? out as? Data : nil
    }
    static func write(_ account: String, _ data: Data?) {
        SecItemDelete(query(account) as CFDictionary)
        guard let data else { return }
        var add = query(account)
        add[kSecValueData as String] = data
        add[kSecAttrAccessible as String] = kSecAttrAccessibleWhenUnlockedThisDeviceOnly
        SecItemAdd(add as CFDictionary, nil)
    }
    static func session(_ profile: String) -> OAuthSession? {
        guard let d = read("session." + profile) else { return nil }
        return try? JSONDecoder().decode(OAuthSession.self, from: d)
    }
    static func save(_ profile: String, _ s: OAuthSession?) { write("session." + profile, s.flatMap { try? JSONEncoder().encode($0) }) }
}

private extension Data {
    var base64URL: String { base64EncodedString().replacingOccurrences(of: "+", with: "-").replacingOccurrences(of: "/", with: "_").replacingOccurrences(of: "=", with: "") }
}

@MainActor private final class WebAuthRunner: NSObject, ASWebAuthenticationPresentationContextProviding {
    private var session: ASWebAuthenticationSession?

    func presentationAnchor(for session: ASWebAuthenticationSession) -> ASPresentationAnchor {
        UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.flatMap { $0.windows }.first { $0.isKeyWindow } ?? ASPresentationAnchor()
    }

    func run(_ url: URL, scheme: String) async throws -> URL {
        try await withCheckedThrowingContinuation { cont in
            let s = ASWebAuthenticationSession(url: url, callbackURLScheme: scheme) { callback, error in
                if let callback { cont.resume(returning: callback) }
                else { cont.resume(throwing: HostError.message(error?.localizedDescription ?? "Sign-in was cancelled.")) }
            }
            s.presentationContextProvider = self
            s.prefersEphemeralWebBrowserSession = false   // keep the identity provider's own browser session
            session = s
            if !s.start() { cont.resume(throwing: HostError.message("Could not open the sign-in page.")) }
        }
    }
}

enum CullyOAuth {
    static let scheme = "net.cully.mobile"
    static let redirect = "net.cully.mobile:/oauth"
    static let scope = "tools:read tools:write"

    private struct Endpoints { let issuer, authorize, token: String; let register: String?; let scopes: [String] }

    private static func json(_ url: URL, method: String = "GET", form: [String: String]? = nil, body: [String: Any]? = nil) async throws -> [String: Any] {
        var r = URLRequest(url: url, timeoutInterval: 20)
        r.httpMethod = method
        if let form {
            r.setValue("application/x-www-form-urlencoded", forHTTPHeaderField: "Content-Type")
            var c = URLComponents(); c.queryItems = form.map { URLQueryItem(name: $0.key, value: $0.value) }
            r.httpBody = c.percentEncodedQuery?.data(using: .utf8)
        } else if let body {
            r.setValue("application/json", forHTTPHeaderField: "Content-Type")
            r.httpBody = try JSONSerialization.data(withJSONObject: body)
        }
        let (data, resp) = try await URLSession.shared.data(for: r)
        let code = (resp as? HTTPURLResponse)?.statusCode ?? 0
        let obj = (try? JSONSerialization.jsonObject(with: data)) as? [String: Any] ?? [:]
        guard (200..<300).contains(code) else {
            throw HostError.message("Sign-in server answered \(code): \(obj["error_description"] as? String ?? obj["error"] as? String ?? "")")
        }
        return obj
    }

    /// The origin of the webhook is the resource the access token is bound to.
    static func resource(of webhook: String) throws -> URL {
        guard var c = URLComponents(string: webhook), c.host != nil, c.scheme == "https" || c.scheme == "http" else { throw HostError.message("The webhook URL is not valid.") }
        c.path = ""; c.query = nil
        guard let u = c.url else { throw HostError.message("The webhook URL is not valid.") }
        return u
    }

    private static func discover(_ resource: URL) async throws -> Endpoints {
        let meta = try await json(resource.appendingPathComponent(".well-known/oauth-protected-resource"))
        guard let issuer = (meta["authorization_servers"] as? [String])?.first, let issuerURL = URL(string: issuer) else {
            throw HostError.message("This webhook does not use sign-in. Turn off “Sign in” for it and enter its secret.")
        }
        // RFC 8414 puts the issuer's path after the well-known segment; some servers keep it before.
        var candidates: [URL] = []
        if var c = URLComponents(url: issuerURL, resolvingAgainstBaseURL: false) {
            let path = c.path; c.path = "/.well-known/oauth-authorization-server" + path
            if let u = c.url { candidates.append(u) }
        }
        candidates.append(issuerURL.appendingPathComponent(".well-known/oauth-authorization-server"))
        candidates.append(issuerURL.appendingPathComponent(".well-known/openid-configuration"))   // plain OIDC, e.g. Keycloak
        for u in candidates {
            if let m = try? await json(u), let a = m["authorization_endpoint"] as? String, let t = m["token_endpoint"] as? String {
                return Endpoints(issuer: issuer, authorize: a, token: t, register: m["registration_endpoint"] as? String, scopes: m["scopes_supported"] as? [String] ?? [])
            }
        }
        throw HostError.message("Could not read the sign-in server's settings.")
    }

    /// The scopes to ask for: the tools scopes where the server offers them (mcp-auth), otherwise plain
    /// "openid", because a provider such as Keycloak refuses a scope it does not know.
    private static func scopeFor(_ e: Endpoints) -> String {
        let want = scope.split(separator: " ").map(String.init).filter { e.scopes.contains($0) }
        return want.isEmpty ? "openid" : want.joined(separator: " ")
    }

    private static func clientID(_ e: Endpoints) async throws -> String {
        // A build can name a client registered in the identity provider ahead of time (CULLY_OAUTH_CLIENT_ID).
        if let fixed = Bundle.main.object(forInfoDictionaryKey: "CullyOAuthClientID") as? String, !fixed.isEmpty { return fixed }
        guard let register = e.register, let registerURL = URL(string: register) else {
            throw HostError.message("The sign-in server does not allow apps to register, and this build has no client id (CULLY_OAUTH_CLIENT_ID).")
        }
        let key = "client." + e.issuer
        if let d = OAuthStore.read(key), let id = String(data: d, encoding: .utf8), !id.isEmpty { return id }
        let reg = try await json(registerURL, method: "POST", body: [
            "client_name": "Cully", "redirect_uris": [redirect], "grant_types": ["authorization_code", "refresh_token"],
            "response_types": ["code"], "token_endpoint_auth_method": "none", "scope": scopeFor(e)])
        guard let id = reg["client_id"] as? String else { throw HostError.message("The sign-in server did not register this app.") }
        OAuthStore.write(key, Data(id.utf8))
        return id
    }

    @MainActor static func signIn(webhook: String) async throws -> OAuthSession {
        let res = try resource(of: webhook)
        let e = try await discover(res)
        let client = try await clientID(e)
        var raw = [UInt8](repeating: 0, count: 32)
        guard SecRandomCopyBytes(kSecRandomDefault, raw.count, &raw) == errSecSuccess else { throw HostError.message("No secure random source.") }
        let verifier = Data(raw).base64URL
        let challenge = Data(SHA256.hash(data: Data(verifier.utf8))).base64URL
        var sraw = [UInt8](repeating: 0, count: 16); _ = SecRandomCopyBytes(kSecRandomDefault, sraw.count, &sraw)
        let state = Data(sraw).base64URL
        var c = URLComponents(string: e.authorize)!
        c.queryItems = [.init(name: "response_type", value: "code"), .init(name: "client_id", value: client), .init(name: "redirect_uri", value: redirect),
                        .init(name: "scope", value: scopeFor(e)), .init(name: "resource", value: res.absoluteString), .init(name: "state", value: state),
                        .init(name: "code_challenge", value: challenge), .init(name: "code_challenge_method", value: "S256")]
        let callback = try await WebAuthRunner().run(c.url!, scheme: scheme)
        let items = URLComponents(url: callback, resolvingAgainstBaseURL: false)?.queryItems ?? []
        if let err = items.first(where: { $0.name == "error" })?.value { throw HostError.message("Sign-in failed: \(err)") }
        guard items.first(where: { $0.name == "state" })?.value == state, let code = items.first(where: { $0.name == "code" })?.value else {
            throw HostError.message("Sign-in returned an unexpected answer.")
        }
        let tok = try await json(URL(string: e.token)!, method: "POST", form: ["grant_type": "authorization_code", "code": code, "redirect_uri": redirect,
                                                                               "client_id": client, "code_verifier": verifier, "resource": res.absoluteString])
        return try session(tok, client: client, token: e.token, resource: res.absoluteString, keepRefresh: nil)
    }

    static func refresh(_ s: OAuthSession) async throws -> OAuthSession {
        guard let r = s.refresh else { throw HostError.message("Your sign-in expired. Sign in again.") }
        let tok = try await json(URL(string: s.tokenEndpoint)!, method: "POST", form: ["grant_type": "refresh_token", "refresh_token": r, "client_id": s.clientID, "resource": s.resource])
        return try session(tok, client: s.clientID, token: s.tokenEndpoint, resource: s.resource, keepRefresh: r)
    }

    private static func session(_ tok: [String: Any], client: String, token: String, resource: String, keepRefresh: String?) throws -> OAuthSession {
        guard let access = tok["access_token"] as? String else { throw HostError.message("The sign-in server sent no access token.") }
        let life = (tok["expires_in"] as? Double) ?? 300
        return OAuthSession(clientID: client, tokenEndpoint: token, access: access, refresh: tok["refresh_token"] as? String ?? keepRefresh,
                            expires: Date().addingTimeInterval(life), resource: resource)
    }
}
