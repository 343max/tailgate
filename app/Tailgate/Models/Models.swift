import Foundation

// MARK: - Access

enum AccessMode: String, Codable, CaseIterable, Sendable, Identifiable {
    case me
    case users
    case everyone

    var id: String { rawValue }

    var title: String {
        switch self {
        case .me: "Only me"
        case .users: "Me and specific users"
        case .everyone: "Whole Tailnet"
        }
    }

    var shortTitle: String {
        switch self {
        case .me: "Only me"
        case .users: "Specific users"
        case .everyone: "Whole Tailnet"
        }
    }

    var detail: String {
        switch self {
        case .me:
            "Only the account that owns this tailnet (or the node's owner) may connect."
        case .users:
            "The owner plus the listed logins may connect. Logins are case-insensitive."
        case .everyone:
            "Anyone your tailnet ACL already admits may connect."
        }
    }
}

struct AccessPolicy: Codable, Sendable, Equatable, Hashable {
    var mode: AccessMode
    var users: [String]

    init(mode: AccessMode = .me, users: [String] = []) {
        self.mode = mode
        self.users = users
    }

    enum CodingKeys: String, CodingKey {
        case mode
        case users
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        mode = try c.decodeIfPresent(AccessMode.self, forKey: .mode) ?? .me
        users = try c.decodeIfPresent([String].self, forKey: .users) ?? []
    }

    func normalized() -> AccessPolicy {
        guard mode == .users else { return AccessPolicy(mode: mode) }
        var seen = Set<String>()
        let cleaned = users
            .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty }
            .filter { seen.insert($0.lowercased()).inserted }
        return AccessPolicy(mode: .users, users: cleaned)
    }

    var isValid: Bool {
        mode != .users || normalized().users.isEmpty == false
    }
}

// MARK: - Phase

enum Phase: String, Codable, CaseIterable, Sendable {
    case stopped
    case queued
    case starting
    case registering
    case certifying
    case running
    case stopping
    case error
    case unknown

    init(from decoder: Decoder) throws {
        let raw = try decoder.singleValueContainer().decode(String.self)
        self = Phase(rawValue: raw) ?? .unknown
    }

    var title: String {
        switch self {
        case .stopped: "Stopped"
        case .queued: "Queued"
        case .starting: "Starting"
        case .registering: "Registering"
        case .certifying: "Certifying"
        case .running: "Running"
        case .stopping: "Stopping"
        case .error: "Error"
        case .unknown: "Unknown"
        }
    }

    var isRunning: Bool { self == .running }

    var isBusy: Bool {
        switch self {
        case .queued, .starting, .registering, .certifying, .stopping: true
        default: false
        }
    }

    var isTerminal: Bool { self == .stopped || self == .error }
}

// MARK: - Host

struct Host: Codable, Sendable, Equatable, Identifiable {
    var name: String
    var upstream: String
    var access: AccessPolicy
    var httpRedirect: Bool
    var upstreamInsecure: Bool
    var desiredRunning: Bool
    var lastPhase: Phase?
    var lastError: String?
    var createdAt: Date?

    var id: String { name }

    enum CodingKeys: String, CodingKey {
        case name, upstream, access, httpRedirect, upstreamInsecure, desiredRunning,
             lastPhase, lastError, createdAt
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        upstream = try c.decodeIfPresent(String.self, forKey: .upstream) ?? ""
        access = try c.decodeIfPresent(AccessPolicy.self, forKey: .access) ?? AccessPolicy()
        httpRedirect = try c.decodeIfPresent(Bool.self, forKey: .httpRedirect) ?? true
        upstreamInsecure = try c.decodeIfPresent(Bool.self, forKey: .upstreamInsecure) ?? false
        desiredRunning = try c.decodeIfPresent(Bool.self, forKey: .desiredRunning) ?? false
        lastPhase = try c.decodeIfPresent(Phase.self, forKey: .lastPhase)
        lastError = try c.decodeIfPresent(String.self, forKey: .lastError)
        createdAt = Date.nonZero(try c.decodeIfPresent(Date.self, forKey: .createdAt))
    }
}

struct HostStatus: Codable, Sendable, Equatable {
    var name: String
    var phase: Phase
    var url: String?
    var domain: String?
    var ips: [String]?
    var access: AccessPolicy
    var desiredRunning: Bool
    var ephemeral: Bool?
    var error: String?
    var startedAt: Date?
    var certExpiry: Date?
    var certCached: Bool?

    enum CodingKeys: String, CodingKey {
        case name, phase, url, domain, ips, access, desiredRunning, ephemeral, error, startedAt, certExpiry, certCached
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        phase = try c.decodeIfPresent(Phase.self, forKey: .phase) ?? .unknown
        url = try c.decodeIfPresent(String.self, forKey: .url)
        domain = try c.decodeIfPresent(String.self, forKey: .domain)
        ips = try c.decodeIfPresent([String].self, forKey: .ips)
        access = try c.decodeIfPresent(AccessPolicy.self, forKey: .access) ?? AccessPolicy()
        desiredRunning = try c.decodeIfPresent(Bool.self, forKey: .desiredRunning) ?? false
        ephemeral = try c.decodeIfPresent(Bool.self, forKey: .ephemeral)
        error = try c.decodeIfPresent(String.self, forKey: .error)
        startedAt = Date.nonZero(try c.decodeIfPresent(Date.self, forKey: .startedAt))
        certExpiry = Date.nonZero(try c.decodeIfPresent(Date.self, forKey: .certExpiry))
        certCached = try c.decodeIfPresent(Bool.self, forKey: .certCached)
    }
}

struct HostView: Codable, Sendable, Equatable, Identifiable {
    var host: Host
    var status: HostStatus

    var id: String { host.name }
    var name: String { host.name }
    var phase: Phase { status.phase }
    var isRunning: Bool { status.phase == .running }
    var displayURL: String? {
        if let url = status.url, !url.isEmpty { return url }
        return host.upstream.isEmpty ? nil : nil
    }
}

struct Session: Codable, Sendable, Equatable, Identifiable {
    var id: String
    var name: String
    var upstream: String
    var status: HostStatus
    var createdAt: Date?

    enum CodingKeys: String, CodingKey {
        case id, name, upstream, status, createdAt
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decodeIfPresent(String.self, forKey: .id) ?? UUID().uuidString
        name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
        upstream = try c.decodeIfPresent(String.self, forKey: .upstream) ?? ""
        status = try c.decodeIfPresent(HostStatus.self, forKey: .status) ?? HostStatus.empty
        createdAt = Date.nonZero(try c.decodeIfPresent(Date.self, forKey: .createdAt))
    }
}

extension HostStatus {
    static let empty = HostStatus(
        name: "", phase: .unknown, url: nil, domain: nil, ips: nil,
        access: AccessPolicy(), desiredRunning: false, ephemeral: nil,
        error: nil, startedAt: nil, certExpiry: nil, certCached: nil
    )

    /// Memberwise initializer kept explicitly because the custom Decodable init
    /// suppresses the synthesized one.
    init(name: String, phase: Phase, url: String?, domain: String?, ips: [String]?,
         access: AccessPolicy, desiredRunning: Bool, ephemeral: Bool?, error: String?,
         startedAt: Date?, certExpiry: Date?, certCached: Bool?) {
        self.name = name
        self.phase = phase
        self.url = url
        self.domain = domain
        self.ips = ips
        self.access = access
        self.desiredRunning = desiredRunning
        self.ephemeral = ephemeral
        self.error = error
        self.startedAt = startedAt
        self.certExpiry = certExpiry
        self.certCached = certCached
    }
}

// MARK: - Tailnet

struct TailnetProfile: Codable, Sendable, Equatable {
    var controlURL: String
    var provider: String
    var name: String?
    var stableID: String?
    var magicDNSSuffix: String?
    var magicDNSEnabled: Bool?
    var userID: Int64?
    var userLogin: String?
    var userDisplayName: String?
    var userAvatarURL: String?
    var keyMasked: String?
    var verifiedAt: Date?
    var lastError: String?

    enum CodingKeys: String, CodingKey {
        case controlURL, provider, name, stableID, magicDNSSuffix, magicDNSEnabled,
             userID, userLogin, userDisplayName, userAvatarURL, keyMasked, verifiedAt, lastError
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        controlURL = try c.decodeIfPresent(String.self, forKey: .controlURL) ?? ""
        provider = try c.decodeIfPresent(String.self, forKey: .provider) ?? ""
        name = try c.decodeIfPresent(String.self, forKey: .name)
        stableID = try c.decodeIfPresent(String.self, forKey: .stableID)
        magicDNSSuffix = try c.decodeIfPresent(String.self, forKey: .magicDNSSuffix)
        magicDNSEnabled = try c.decodeIfPresent(Bool.self, forKey: .magicDNSEnabled)
        userID = try c.decodeIfPresent(Int64.self, forKey: .userID)
        userLogin = try c.decodeIfPresent(String.self, forKey: .userLogin)
        userDisplayName = try c.decodeIfPresent(String.self, forKey: .userDisplayName)
        userAvatarURL = try c.decodeIfPresent(String.self, forKey: .userAvatarURL)
        keyMasked = try c.decodeIfPresent(String.self, forKey: .keyMasked)
        verifiedAt = Date.nonZero(try c.decodeIfPresent(Date.self, forKey: .verifiedAt))
        lastError = try c.decodeIfPresent(String.self, forKey: .lastError)
    }

    var isVerified: Bool {
        verifiedAt != nil && !(magicDNSSuffix ?? "").isEmpty
    }

    var providerTitle: String {
        switch provider {
        case "tailscale": "Tailscale"
        case "headscale": "headscale"
        default: provider.isEmpty ? "Unknown" : provider
        }
    }

    var displayName: String {
        if let n = userDisplayName, !n.isEmpty { return n }
        if let l = userLogin, !l.isEmpty { return l }
        return name ?? "Tailnet"
    }
}

// MARK: - API responses

struct Health: Codable, Sendable {
    var version: String
    var protocolVersion: Int
    var pid: Int
    var owner: String
    var startedAt: Date?

    enum CodingKeys: String, CodingKey {
        case version
        case protocolVersion = "protocol"
        case pid, owner, startedAt
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        version = try c.decodeIfPresent(String.self, forKey: .version) ?? "unknown"
        protocolVersion = try c.decodeIfPresent(Int.self, forKey: .protocolVersion) ?? 0
        pid = try c.decodeIfPresent(Int.self, forKey: .pid) ?? 0
        owner = try c.decodeIfPresent(String.self, forKey: .owner) ?? ""
        startedAt = Date.nonZero(try c.decodeIfPresent(Date.self, forKey: .startedAt))
    }
}

struct StatusResponse: Codable, Sendable {
    var version: String
    var protocolVersion: Int
    var pid: Int
    var owner: String
    var startedAt: Date?
    var tailnet: TailnetProfile
    var keyPresent: Bool
    var keyMasked: String?
    var keyError: String?
    var hosts: [HostView]
    var sessions: [Session]
    var warnings: [String]?

    enum CodingKeys: String, CodingKey {
        case version
        case protocolVersion = "protocol"
        case pid, owner, startedAt, tailnet, keyPresent, keyMasked, keyError, hosts, sessions, warnings
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        version = try c.decodeIfPresent(String.self, forKey: .version) ?? "unknown"
        protocolVersion = try c.decodeIfPresent(Int.self, forKey: .protocolVersion) ?? 0
        pid = try c.decodeIfPresent(Int.self, forKey: .pid) ?? 0
        owner = try c.decodeIfPresent(String.self, forKey: .owner) ?? ""
        startedAt = Date.nonZero(try c.decodeIfPresent(Date.self, forKey: .startedAt))
        tailnet = try c.decodeIfPresent(TailnetProfile.self, forKey: .tailnet) ?? TailnetProfile.empty
        keyPresent = try c.decodeIfPresent(Bool.self, forKey: .keyPresent) ?? false
        keyMasked = try c.decodeIfPresent(String.self, forKey: .keyMasked)
        keyError = try c.decodeIfPresent(String.self, forKey: .keyError)
        hosts = try c.decodeIfPresent([HostView].self, forKey: .hosts) ?? []
        sessions = try c.decodeIfPresent([Session].self, forKey: .sessions) ?? []
        warnings = try c.decodeIfPresent([String].self, forKey: .warnings)
    }
}

extension TailnetProfile {
    static let empty = TailnetProfile(
        controlURL: "", provider: "", name: nil, stableID: nil, magicDNSSuffix: nil,
        magicDNSEnabled: nil, userID: nil, userLogin: nil, userDisplayName: nil,
        userAvatarURL: nil, keyMasked: nil, verifiedAt: nil, lastError: nil
    )

    init(controlURL: String, provider: String, name: String?, stableID: String?,
         magicDNSSuffix: String?, magicDNSEnabled: Bool?, userID: Int64?,
         userLogin: String?, userDisplayName: String?, userAvatarURL: String?,
         keyMasked: String?, verifiedAt: Date?, lastError: String?) {
        self.controlURL = controlURL
        self.provider = provider
        self.name = name
        self.stableID = stableID
        self.magicDNSSuffix = magicDNSSuffix
        self.magicDNSEnabled = magicDNSEnabled
        self.userID = userID
        self.userLogin = userLogin
        self.userDisplayName = userDisplayName
        self.userAvatarURL = userAvatarURL
        self.keyMasked = keyMasked
        self.verifiedAt = verifiedAt
        self.lastError = lastError
    }
}

struct TailnetResponse: Codable, Sendable {
    var tailnet: TailnetProfile
    var keyPresent: Bool
    var keyMasked: String?
    var keyError: String?

    enum CodingKeys: String, CodingKey {
        case tailnet, keyPresent, keyMasked, keyError
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        tailnet = try c.decodeIfPresent(TailnetProfile.self, forKey: .tailnet) ?? .empty
        keyPresent = try c.decodeIfPresent(Bool.self, forKey: .keyPresent) ?? false
        keyMasked = try c.decodeIfPresent(String.self, forKey: .keyMasked)
        keyError = try c.decodeIfPresent(String.self, forKey: .keyError)
    }
}

struct LogsResponse: Codable, Sendable {
    var lines: [String]

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        lines = try c.decodeIfPresent([String].self, forKey: .lines) ?? []
    }

    enum CodingKeys: String, CodingKey { case lines }
}

struct ActionResponse: Codable, Sendable {
    var status: StatusResponse?
    var errors: [String]?

    enum CodingKeys: String, CodingKey { case status, errors }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        status = try c.decodeIfPresent(StatusResponse.self, forKey: .status)
        errors = try c.decodeIfPresent([String].self, forKey: .errors)
    }
}

struct APIErrorBody: Codable, Sendable {
    var error: String
}

// MARK: - Requests

struct AddHostRequest: Codable, Sendable {
    var name: String
    var upstream: String
    var access: AccessPolicy
    var httpRedirect: Bool
    var upstreamInsecure: Bool
    var start: Bool
}

struct SetTailnetRequest: Codable, Sendable {
    var authKey: String
    var controlURL: String
}

struct StartHostOptions: Codable, Sendable {
    var wait: Bool
}

// MARK: - JSON

enum TailgateJSON {
    static func decoder() -> JSONDecoder {
        let d = JSONDecoder()
        d.dateDecodingStrategy = .custom { decoder in
            let container = try decoder.singleValueContainer()
            let string = try container.decode(String.self)
            if let date = ISO8601Date.parse(string) { return date }
            throw DecodingError.dataCorruptedError(
                in: container,
                debugDescription: "Invalid ISO-8601 date: \(string)"
            )
        }
        return d
    }

    static func encoder() -> JSONEncoder {
        let e = JSONEncoder()
        e.dateEncodingStrategy = .iso8601
        return e
    }
}

extension Date {
    /// Go marshals a zero `time.Time` as year 1. Any date before 2000 is not a
    /// real value in Tailgate's data model; treat it as unset.
    static func nonZero(_ date: Date?) -> Date? {
        guard let date else { return nil }
        return date.timeIntervalSince1970 >= 946_684_800 ? date : nil
    }

    var isNonZero: Bool {
        timeIntervalSince1970 >= 946_684_800
    }
}

enum ISO8601Date {
    nonisolated(unsafe) private static let withFractional: ISO8601DateFormatter = {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return f
    }()

    nonisolated(unsafe) private static let withoutFractional: ISO8601DateFormatter = {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime]
        return f
    }()

    static func parse(_ string: String) -> Date? {
        let trimmed = string.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return nil }
        if let d = withFractional.date(from: trimmed) { return d }
        if let d = withoutFractional.date(from: trimmed) { return d }
        // Go emits RFC3339Nano, which may carry more than three fractional
        // digits; ISO8601DateFormatter only accepts three. Truncate and retry.
        if let dot = trimmed.firstIndex(of: "."),
           let tz = trimmed[dot...].firstIndex(where: { $0 == "+" || $0 == "-" || $0 == "Z" }) {
            let prefix = trimmed[..<dot]
            let fraction = trimmed[trimmed.index(after: dot)..<tz]
            let suffix = trimmed[tz...]
            let millis = String(fraction.prefix(3)).padding(toLength: 3, withPad: "0", startingAt: 0)
            let normalized = "\(prefix).\(millis)\(suffix)"
            return withFractional.date(from: normalized)
        }
        return nil
    }

    static func display(_ date: Date) -> String {
        date.formatted(date: .abbreviated, time: .shortened)
    }
}
