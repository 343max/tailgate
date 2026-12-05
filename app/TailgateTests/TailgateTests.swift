import XCTest
@testable import Tailgate

final class AccessPolicyTests: XCTestCase {
    func testNormalizeUsersTrimsDeduplicatesCaseInsensitively() {
        let policy = AccessPolicy(
            mode: .users,
            users: [" Alice ", "bob", "ALICE", "", "  ", "Bob", "carol"]
        ).normalized()

        XCTAssertEqual(policy.mode, .users)
        XCTAssertEqual(policy.users, ["Alice", "bob", "carol"])
    }

    func testNormalizeClearsUsersForMeAndEveryone() {
        XCTAssertEqual(
            AccessPolicy(mode: .me, users: ["someone"]).normalized().users,
            []
        )
        XCTAssertEqual(
            AccessPolicy(mode: .everyone, users: ["someone"]).normalized().users,
            []
        )
    }

    func testIsValid() {
        XCTAssertTrue(AccessPolicy(mode: .me).normalized().isValid)
        XCTAssertTrue(AccessPolicy(mode: .everyone).normalized().isValid)
        XCTAssertTrue(AccessPolicy(mode: .users, users: ["a@example.com"]).normalized().isValid)
        XCTAssertFalse(AccessPolicy(mode: .users, users: []).normalized().isValid)
        XCTAssertFalse(AccessPolicy(mode: .users, users: [" ", ""]).normalized().isValid)
    }
}

@MainActor
final class HostNameTests: XCTestCase {
    func testValidNames() {
        XCTAssertTrue(AppModel.isValidName("a"))
        XCTAssertTrue(AppModel.isValidName("karaoke-app"))
        XCTAssertTrue(AppModel.isValidName("a-b-c"))
        XCTAssertTrue(AppModel.isValidName(String(repeating: "a", count: 40)))
    }

    func testInvalidNames() {
        XCTAssertFalse(AppModel.isValidName(""))
        XCTAssertFalse(AppModel.isValidName("Karaoke"))
        XCTAssertFalse(AppModel.isValidName("karaoke_app"))
        XCTAssertFalse(AppModel.isValidName("-karaoke"))
        XCTAssertFalse(AppModel.isValidName("karaoke-"))
        XCTAssertFalse(AppModel.isValidName("karaoke app"))
        XCTAssertFalse(AppModel.isValidName(String(repeating: "a", count: 41)))
    }
}

final class DateParsingTests: XCTestCase {
    func testGoZeroDateIsTreatedAsUnverified() throws {
        let json = """
        {
          "controlURL": "https://headscale.example.com",
          "provider": "headscale",
          "name": "343max",
          "magicDNSSuffix": "ts.example.com",
          "verifiedAt": "0001-01-01T00:00:00Z",
          "keyMasked": "hskey-...abcd"
        }
        """
        let profile = try TailgateJSON.decoder().decode(
            TailnetProfile.self,
            from: Data(json.utf8)
        )
        XCTAssertNil(profile.verifiedAt)
        XCTAssertFalse(profile.isVerified)
        XCTAssertEqual(profile.magicDNSSuffix, "ts.example.com")
    }

    func testGoZeroDatesOnHostStatusBecomeNil() throws {
        let json = """
        {
          "name": "karaoke-app",
          "phase": "running",
          "access": { "mode": "me" },
          "desiredRunning": true,
          "startedAt": "0001-01-01T00:00:00Z",
          "certExpiry": "0001-01-01T00:00:00Z"
        }
        """
        let status = try TailgateJSON.decoder().decode(
            HostStatus.self,
            from: Data(json.utf8)
        )
        XCTAssertNil(status.startedAt)
        XCTAssertNil(status.certExpiry)
        XCTAssertEqual(status.phase, .running)
    }

    func testRealDatesAndNanosecondFractionsParse() {
        let date = ISO8601Date.parse("2026-12-04T18:55:42.577077+01:00")
        XCTAssertNotNil(date)
        XCTAssertNotNil(Date.nonZero(date))

        let plain = ISO8601Date.parse("2026-12-04T18:55:42Z")
        XCTAssertNotNil(plain)
        XCTAssertTrue(plain?.isNonZero == true)

        XCTAssertNil(Date.nonZero(ISO8601Date.parse("0001-01-01T00:00:00Z")))
    }
}


final class QRCodeTests: XCTestCase {
    func testQRImageRendersToPNGForClipboard() throws {
        let image = try XCTUnwrap(
            QRCodeImage.image(for: "https://karaoke.ts.43v.de/")
        )
        let tiff = try XCTUnwrap(image.tiffRepresentation)
        let bitmap = try XCTUnwrap(NSBitmapImageRep(data: tiff))
        let png = try XCTUnwrap(bitmap.representation(using: .png, properties: [:]))
        XCTAssertFalse(png.isEmpty)
    }
}

final class CLIInstallCommandTests: XCTestCase {
    func testCommandLinksIntoCurrentDirectory() {
        XCTAssertEqual(
            CLIInstallCommand.make(helperPath: "/Applications/Tailgate.app/Contents/Helpers/tailgate"),
            "ln -s '/Applications/Tailgate.app/Contents/Helpers/tailgate' ."
        )
    }

    func testHelperPathInsideBundle() {
        XCTAssertEqual(
            CLIInstallCommand.helperPath(in: URL(fileURLWithPath: "/Users/max/Applications/Tailgate.app")),
            "/Users/max/Applications/Tailgate.app/Contents/Helpers/tailgate"
        )
    }

    func testShellQuotingHandlesSpacesAndSingleQuotes() {
        XCTAssertEqual(
            CLIInstallCommand.make(helperPath: "/Users/max/My Apps/Tailgate's.app/tailgate"),
            #"ln -s '/Users/max/My Apps/Tailgate'\''s.app/tailgate' ."#
        )
    }

    func testTranslocationDetection() {
        XCTAssertTrue(
            CLIInstallCommand.isTranslocated(
                bundlePath: "/private/var/folders/xy/AppTranslocation/ABC-123/d/Tailgate.app"
            )
        )
        XCTAssertFalse(CLIInstallCommand.isTranslocated(bundlePath: "/Applications/Tailgate.app"))
    }
}
