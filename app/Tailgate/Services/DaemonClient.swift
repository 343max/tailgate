import Foundation

enum DaemonPaths {
    static let bundleIdentifier = "de.343max.tailgate"

    static var baseDirectory: URL {
        FileManager.default.homeDirectoryForCurrentUser
            .appendingPathComponent("Library/Application Support", isDirectory: true)
            .appendingPathComponent(bundleIdentifier, isDirectory: true)
    }

    static var socketURL: URL {
        baseDirectory.appendingPathComponent("daemon.sock")
    }

    static var socketPath: String {
        socketURL.path
    }

    static var logURL: URL {
        baseDirectory.appendingPathComponent("daemon.log")
    }

    static var stateURL: URL {
        baseDirectory.appendingPathComponent("state.json")
    }
}

enum DaemonAPIError: LocalizedError, Sendable, Equatable {
    case http(status: Int, message: String)
    case daemonNotRunning

    var errorDescription: String? {
        switch self {
        case .http(_, let message):
            message.isEmpty ? "The daemon rejected the request." : message
        case .daemonNotRunning:
            "The Tailgate daemon is not running."
        }
    }
}

struct DaemonClient: Sendable {
    let http: UnixHTTPClient

    init(socketPath: String = DaemonPaths.socketPath) {
        http = UnixHTTPClient(socketPath: socketPath)
    }

    // MARK: Health & status

    func health() async throws -> Health {
        try await get("/v1/health")
    }

    func status() async throws -> StatusResponse {
        try await get("/v1/status")
    }

    func tailnet() async throws -> TailnetResponse {
        try await get("/v1/tailnet")
    }

    func putTailnet(authKey: String, controlURL: String) async throws -> TailnetResponse {
        let body = SetTailnetRequest(authKey: authKey, controlURL: controlURL)
        return try await send("PUT", "/v1/tailnet", body: body)
    }

    func deleteTailnetKey() async throws -> TailnetResponse {
        try await request("DELETE", "/v1/tailnet/key")
    }

    // MARK: Hosts

    func addHost(_ request: AddHostRequest) async throws -> StatusResponse {
        try await send("POST", "/v1/hosts", body: request)
    }

    func removeHost(name: String, forget: Bool) async throws -> StatusResponse {
        try await request("DELETE", "/v1/hosts/\(escaped(name))?forget=\(forget ? "true" : "false")")
    }

    func forgetIdentity(name: String) async throws -> StatusResponse {
        try await request("POST", "/v1/hosts/\(escaped(name))/forget-identity")
    }

    func startHost(name: String, wait: Bool = false) async throws -> StatusResponse {
        try await request("POST", "/v1/hosts/\(escaped(name))/start?wait=\(wait ? "true" : "false")", timeout: wait ? 45 : 10)
    }

    func stopHost(name: String) async throws -> StatusResponse {
        try await request("POST", "/v1/hosts/\(escaped(name))/stop")
    }

    func restartHost(name: String) async throws -> StatusResponse {
        try await request("POST", "/v1/hosts/\(escaped(name))/restart", timeout: 30)
    }

    func setAccess(name: String, policy: AccessPolicy) async throws -> StatusResponse {
        try await send("POST", "/v1/hosts/\(escaped(name))/access", body: policy)
    }

    func startAll() async throws -> ActionResponse {
        try await request("POST", "/v1/hosts/start-all", timeout: 60)
    }

    func stopAll() async throws -> ActionResponse {
        try await request("POST", "/v1/hosts/stop-all", timeout: 30)
    }

    func logs(name: String, tail: Int = 200) async throws -> [String] {
        let response: LogsResponse = try await request(
            "GET",
            "/v1/hosts/\(escaped(name))/logs?tail=\(max(0, tail))"
        )
        return response.lines
    }

    func deleteSession(id: String) async throws {
        let response = try await perform("DELETE", "/v1/sessions/\(escaped(id))", body: nil, timeout: 10)
        guard (200..<300).contains(response.status) else {
            let message = (try? TailgateJSON.decoder().decode(APIErrorBody.self, from: response.data))?.error
                ?? response.bodyString
            throw DaemonAPIError.http(status: response.status, message: message)
        }
    }

    func shutdown() async throws {
        _ = try await perform("POST", "/v1/shutdown", body: nil, timeout: 4)
    }

    // MARK: Transport

    private func escaped(_ name: String) -> String {
        name.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? name
    }

    private func get<T: Decodable>(_ path: String) async throws -> T {
        try await request("GET", path)
    }

    private func request<T: Decodable>(
        _ method: String,
        _ path: String,
        timeout: TimeInterval = 8
    ) async throws -> T {
        let response = try await perform(method, path, body: nil, timeout: timeout)
        return try decode(response)
    }

    private func send<Body: Encodable, T: Decodable>(
        _ method: String,
        _ path: String,
        body: Body
    ) async throws -> T {
        let data = try TailgateJSON.encoder().encode(body)
        let response = try await perform(method, path, body: data, timeout: 10)
        return try decode(response)
    }

    private func perform(
        _ method: String,
        _ path: String,
        body: Data?,
        timeout: TimeInterval
    ) async throws -> HTTPResponse {
        do {
            return try await http.request(method: method, path: path, body: body, timeout: timeout)
        } catch let error as UnixHTTPError {
            if error == .daemonNotRunning { throw DaemonAPIError.daemonNotRunning }
            throw error
        }
    }

    private func decode<T: Decodable>(_ response: HTTPResponse) throws -> T {
        guard (200..<300).contains(response.status) else {
            let message = (try? TailgateJSON.decoder().decode(APIErrorBody.self, from: response.data))?.error
                ?? response.bodyString
            throw DaemonAPIError.http(status: response.status, message: message)
        }
        do {
            return try TailgateJSON.decoder().decode(T.self, from: response.data)
        } catch {
            throw UnixHTTPError.invalidResponse(
                "could not decode \(T.self): \(error.localizedDescription)\n\(response.bodyString)"
            )
        }
    }
}
