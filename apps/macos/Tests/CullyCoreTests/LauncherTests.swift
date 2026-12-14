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
