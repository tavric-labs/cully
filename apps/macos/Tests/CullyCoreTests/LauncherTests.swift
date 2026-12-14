import XCTest
@testable import CullyCore

final class LauncherTests: XCTestCase {
    func testParseLinkTakesTheLastURLLine() {
        let out = "notice: started\nhttp://127.0.0.1:7777/?token=abc\n"
        XCTAssertEqual(Launcher.parseLink(out)?.absoluteString, "http://127.0.0.1:7777/?token=abc")
        XCTAssertNil(Launcher.parseLink("nothing here\n"))
    }

    func testInternalNavigationStaysOnServerOrigin() {
        let server = URL(string: "http://127.0.0.1:7777/?token=x")!
        XCTAssertTrue(Launcher.isInternal(URL(string: "http://127.0.0.1:7777/#/tasks")!, server: server))
        XCTAssertTrue(Launcher.isInternal(URL(string: "blob:http://127.0.0.1:7777/abc")!, server: server))
        XCTAssertFalse(Launcher.isInternal(URL(string: "http://127.0.0.1:8888/")!, server: server))
        XCTAssertFalse(Launcher.isInternal(URL(string: "https://github.com/x")!, server: server))
        XCTAssertFalse(Launcher.isInternal(URL(string: "mailto:a@b.c")!, server: server))
    }

    func testCandidatePathsPreferEnvThenBundle() {
        let p = Launcher.candidatePaths(env: ["CULLY_BIN": "/x/cully"], bundleResources: "/App/Resources", home: "/h")
        XCTAssertEqual(Array(p.prefix(2)), ["/x/cully", "/App/Resources/cully"])
        XCTAssertTrue(p.contains("/h/.local/bin/cully"))
    }
}

final class ConnectionTests: XCTestCase {
    func testFileModesPassTheFile() {
        var s = ConnectionSettings(); s.mode = .subscriptionFile; s.filePath = "/t/tokens.env"
        XCTAssertEqual(s.serverArguments(emptyTokenFile: "/x"), ["ui", "--addr", "127.0.0.1:0", "--mode", "subscription", "--token-file", "/t/tokens.env"])
        s.mode = .apiKeyFile
        XCTAssertTrue(s.serverArguments(emptyTokenFile: "/x").contains("api"))
    }

    func testSingleCredentialGoesInTheEnvironmentNotTheArguments() {
        var s = ConnectionSettings(); s.mode = .apiKey
        let env = s.environment(base: ["ANTHROPIC_API_KEY": "stray", "CLAUDE_CODE_OAUTH_TOKEN": "stray", "PATH": "/bin"], secret: " sk-1 \n")
        XCTAssertEqual(env["ANTHROPIC_API_KEY"], "sk-1")
        XCTAssertNil(env["CLAUDE_CODE_OAUTH_TOKEN"])
        XCTAssertEqual(env["PATH"], "/bin")
        XCTAssertFalse(s.serverArguments(emptyTokenFile: "/x").joined().contains("sk-1"))
        s.mode = .subscriptionToken
        XCTAssertEqual(s.environment(base: [:], secret: "tok")["CLAUDE_CODE_OAUTH_TOKEN"], "tok")
    }

    func testValidation() {
        var s = ConnectionSettings(); s.mode = .subscriptionFile; s.filePath = "/missing"
        XCTAssertNotNil(s.validate(secret: nil, fileExists: { _ in false }))
        XCTAssertNil(s.validate(secret: nil, fileExists: { _ in true }))
        s.mode = .apiKey
        XCTAssertNotNil(s.validate(secret: "  "))
        XCTAssertNil(s.validate(secret: "k"))
    }

    func testParseLinkReadsTheServerBanner() {
        XCTAssertEqual(Launcher.parseLink("Cully UI  http://127.0.0.1:5000/?token=ab\nfolders: none\n")?.port, 5000)
    }
}
