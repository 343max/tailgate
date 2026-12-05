import Darwin
import Foundation

struct HTTPResponse: Sendable {
    let status: Int
    let data: Data

    var bodyString: String {
        String(data: data, encoding: .utf8) ?? ""
    }
}

enum UnixHTTPError: LocalizedError, Sendable, Equatable {
    case daemonNotRunning
    case connectionFailed(String)
    case timedOut
    case invalidResponse(String)

    var errorDescription: String? {
        switch self {
        case .daemonNotRunning:
            "The Tailgate daemon is not running."
        case .connectionFailed(let detail):
            "Could not reach the Tailgate daemon: \(detail)"
        case .timedOut:
            "The Tailgate daemon did not respond in time."
        case .invalidResponse(let detail):
            "The Tailgate daemon sent an invalid response: \(detail)"
        }
    }
}

/// A deliberately small HTTP/1.1 client for the daemon's Unix domain socket.
///
/// The daemon lives on a local socket, so this uses `AF_UNIX` directly instead
/// of `Network.framework`. That keeps daemon health independent of Wi-Fi,
/// Ethernet, sleep/wake and Network.framework path state. Every request asks
/// the server to close the connection, which gives a simple end-of-response
/// signal.
final class UnixHTTPClient: @unchecked Sendable {
    let socketPath: String
    private let queue = DispatchQueue(label: "de.343max.tailgate.unix-http", qos: .utility)

    init(socketPath: String) {
        self.socketPath = socketPath
    }

    func request(
        method: String,
        path: String,
        body: Data? = nil,
        timeout: TimeInterval = 8
    ) async throws -> HTTPResponse {
        let socketPath = socketPath
        return try await withCheckedThrowingContinuation { continuation in
            queue.async {
                do {
                    continuation.resume(
                        returning: try Self.perform(
                            socketPath: socketPath,
                            method: method,
                            path: path,
                            body: body,
                            timeout: timeout
                        )
                    )
                } catch {
                    continuation.resume(throwing: error)
                }
            }
        }
    }

    private static func perform(
        socketPath: String,
        method: String,
        path: String,
        body: Data?,
        timeout: TimeInterval
    ) throws -> HTTPResponse {
        guard FileManager.default.fileExists(atPath: socketPath) else {
            throw UnixHTTPError.daemonNotRunning
        }

        var address = sockaddr_un()
        address.sun_family = sa_family_t(AF_UNIX)
        let maxPathLength = MemoryLayout.size(ofValue: address.sun_path)
        guard socketPath.utf8.count < maxPathLength else {
            throw UnixHTTPError.connectionFailed("socket path is too long")
        }
        withUnsafeMutableBytes(of: &address.sun_path) { raw in
            raw.initializeMemory(as: UInt8.self, repeating: 0)
            raw.copyBytes(from: socketPath.utf8)
        }

        let fd = socket(AF_UNIX, SOCK_STREAM, 0)
        guard fd >= 0 else {
            throw mapErrno(errno, context: "socket")
        }
        defer { close(fd) }

        var tv = timeval(
            tv_sec: Int(timeout),
            tv_usec: Int32((timeout - Double(Int(timeout))) * 1_000_000)
        )
        _ = setsockopt(fd, SOL_SOCKET, SO_RCVTIMEO, &tv, socklen_t(MemoryLayout<timeval>.size))
        _ = setsockopt(fd, SOL_SOCKET, SO_SNDTIMEO, &tv, socklen_t(MemoryLayout<timeval>.size))

        let connectResult = withUnsafePointer(to: &address) { pointer in
            pointer.withMemoryRebound(to: sockaddr.self, capacity: 1) {
                connect(fd, $0, socklen_t(MemoryLayout<sockaddr_un>.size))
            }
        }
        if connectResult != 0 {
            throw mapErrno(errno, context: "connect")
        }

        var request = Data()
        request.append(Data("\(method) \(path) HTTP/1.1\r\n".utf8))
        request.append(Data("Host: unix\r\n".utf8))
        request.append(Data("Accept: application/json\r\n".utf8))
        request.append(Data("User-Agent: TailgateApp/0.1\r\n".utf8))
        request.append(Data("Connection: close\r\n".utf8))
        if let body {
            request.append(Data("Content-Type: application/json\r\n".utf8))
            request.append(Data("Content-Length: \(body.count)\r\n".utf8))
            request.append(Data("\r\n".utf8))
            request.append(body)
        } else {
            request.append(Data("\r\n".utf8))
        }

        try writeAll(fd: fd, data: request)
        let responseData = try readAll(fd: fd)
        return try parse(responseData)
    }

    private static func writeAll(fd: Int32, data: Data) throws {
        var offset = 0
        while offset < data.count {
            let written = data.withUnsafeBytes { raw -> Int in
                guard let base = raw.baseAddress else { return 0 }
                return Darwin.write(fd, base.advanced(by: offset), data.count - offset)
            }
            if written > 0 {
                offset += written
                continue
            }
            if written < 0 {
                if errno == EINTR { continue }
                throw mapErrno(errno, context: "write")
            }
            throw UnixHTTPError.connectionFailed("socket write returned 0")
        }
    }

    private static func readAll(fd: Int32) throws -> Data {
        var buffer = Data()
        var chunk = [UInt8](repeating: 0, count: 65_536)
        while true {
            let count = chunk.withUnsafeMutableBytes { raw -> Int in
                guard let base = raw.baseAddress else { return 0 }
                return Darwin.read(fd, base, raw.count)
            }
            if count > 0 {
                buffer.append(contentsOf: chunk[0..<count])
                continue
            }
            if count == 0 {
                return buffer
            }
            if errno == EINTR { continue }
            if errno == ECONNRESET {
                // The server may close hard after sending the body; parse what
                // we have rather than discarding a valid response.
                return buffer
            }
            throw mapErrno(errno, context: "read")
        }
    }

    private static func mapErrno(_ code: Int32, context: String) -> UnixHTTPError {
        switch code {
        case ENOENT, ECONNREFUSED, ECONNRESET, EPIPE, ESHUTDOWN, ENETDOWN:
            return .daemonNotRunning
        case EAGAIN, EWOULDBLOCK, ETIMEDOUT:
            return .timedOut
        default:
            return .connectionFailed("\(context): \(String(cString: strerror(code))) (\(code))")
        }
    }

    private static func parse(_ data: Data) throws -> HTTPResponse {
        guard let headerRange = data.range(of: Data("\r\n\r\n".utf8)) else {
            throw UnixHTTPError.invalidResponse("missing header terminator")
        }
        let headerData = data[..<headerRange.lowerBound]
        var body = Data(data[headerRange.upperBound...])
        guard let headerText = String(data: headerData, encoding: .utf8) else {
            throw UnixHTTPError.invalidResponse("headers are not UTF-8")
        }
        let lines = headerText.components(separatedBy: "\r\n")
        guard let statusLine = lines.first else {
            throw UnixHTTPError.invalidResponse("empty response")
        }
        let parts = statusLine.split(separator: " ", maxSplits: 2, omittingEmptySubsequences: true)
        guard parts.count >= 2, parts[0].hasPrefix("HTTP/"), let status = Int(parts[1]) else {
            throw UnixHTTPError.invalidResponse("bad status line: \(statusLine)")
        }

        var headers: [String: String] = [:]
        for line in lines.dropFirst() {
            guard let colon = line.firstIndex(of: ":") else { continue }
            let key = line[..<colon].trimmingCharacters(in: .whitespaces).lowercased()
            let value = line[line.index(after: colon)...].trimmingCharacters(in: .whitespaces)
            headers[key] = value
        }

        if let transfer = headers["transfer-encoding"]?.lowercased(), transfer.contains("chunked") {
            body = try decodeChunked(body)
        } else if let contentLength = headers["content-length"].flatMap(Int.init),
                  body.count > contentLength {
            body = body.prefix(contentLength)
        }
        return HTTPResponse(status: status, data: body)
    }

    private static func decodeChunked(_ data: Data) throws -> Data {
        var output = Data()
        var index = data.startIndex
        while index < data.endIndex {
            guard let lineEnd = data[index...].range(of: Data("\r\n".utf8)) else {
                throw UnixHTTPError.invalidResponse("truncated chunk header")
            }
            let line = String(decoding: data[index..<lineEnd.lowerBound], as: UTF8.self)
            let sizeString = line.split(separator: ";").first.map(String.init) ?? ""
            guard let size = Int(sizeString.trimmingCharacters(in: .whitespaces), radix: 16) else {
                throw UnixHTTPError.invalidResponse("bad chunk size: \(line)")
            }
            index = lineEnd.upperBound
            if size == 0 {
                return output
            }
            guard data.distance(from: index, to: data.endIndex) >= size + 2 else {
                throw UnixHTTPError.invalidResponse("truncated chunk body")
            }
            let end = data.index(index, offsetBy: size)
            output.append(data[index..<end])
            index = data.index(end, offsetBy: 2)
        }
        return output
    }
}
