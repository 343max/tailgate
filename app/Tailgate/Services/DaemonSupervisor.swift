import Foundation

enum DaemonSupervisorError: LocalizedError, Sendable {
    case helperMissing(String)
    case launchFailed(String)
    case exitedDuringStartup(Int32)
    case startupTimedOut
    case managedExternally

    var errorDescription: String? {
        switch self {
        case .helperMissing(let path):
            "The bundled daemon helper is missing at \(path). Rebuild the app."
        case .launchFailed(let detail):
            "Could not launch the Tailgate daemon: \(detail)"
        case .exitedDuringStartup(let status):
            "The Tailgate daemon exited during startup (status \(status)). See \(DaemonPaths.logURL.path)."
        case .startupTimedOut:
            "The Tailgate daemon did not become healthy in time. See \(DaemonPaths.logURL.path)."
        case .managedExternally:
            "The running daemon is managed by another Tailgate instance. Quit that instance before restarting it here."
        }
    }
}

/// Owns the lifecycle of the Go helper process. The app can also attach to a
/// healthy daemon that a previous app instance left behind, but it never
/// manages CLI sessions or user commands.
@MainActor
final class DaemonSupervisor {
    private(set) var child: Process?
    private(set) var didSpawnChild = false
    private(set) var isShuttingDown = false
    private(set) var lastManualRestartAttachedExternally = false

    /// Called on the main actor when a child process exits without shutdown
    /// having been requested.
    var onUnexpectedExit: ((Int32) -> Void)?

    private var logHandle: FileHandle?
    private let client = DaemonClient()

    var helperURL: URL {
        Bundle.main.bundleURL
            .appendingPathComponent("Contents", isDirectory: true)
            .appendingPathComponent("Helpers", isDirectory: true)
            .appendingPathComponent("tailgate", isDirectory: false)
    }

    var isChildRunning: Bool {
        child?.isRunning ?? false
    }

    /// True only when this app instance spawned the currently running helper.
    var ownsDaemon: Bool {
        didSpawnChild && child?.isRunning == true
    }

    func health() async -> Health? {
        try? await client.health()
    }

    /// Attach to an existing healthy daemon or spawn a new one. Returns once
    /// the daemon answers `GET /v1/health`.
    func attachOrStart() async throws -> Health {
        if let health = try? await client.health() {
            return health
        }
        return try await spawnAndWait()
    }

    func manualRestart() async throws -> Health {
        lastManualRestartAttachedExternally = false

        // If this app only attached to a daemon it did not spawn, never start
        // a competing daemon. Re-attach when it is healthy, otherwise explain
        // that the daemon is managed elsewhere.
        if child == nil && !didSpawnChild {
            if let health = try? await client.health() {
                lastManualRestartAttachedExternally = true
                return health
            }
            throw DaemonSupervisorError.managedExternally
        }

        await stopOwnedChild()
        return try await spawnAndWait()
    }

    private func spawnAndWait() async throws -> Health {
        let helper = helperURL.path
        guard FileManager.default.isExecutableFile(atPath: helper) else {
            throw DaemonSupervisorError.helperMissing(helper)
        }

        try? FileManager.default.createDirectory(
            at: DaemonPaths.baseDirectory,
            withIntermediateDirectories: true
        )
        prepareLogHandle()

        if child?.isRunning != true {
            let process = Process()
            process.executableURL = URL(fileURLWithPath: helper)
            process.arguments = [
                "daemon",
                "--owner", "app",
                "--parent-pid", String(ProcessInfo.processInfo.processIdentifier),
            ]
            if let logHandle {
                process.standardOutput = logHandle
                process.standardError = logHandle
            }
            process.terminationHandler = { [weak self] finished in
                let status = finished.terminationStatus
                Task { @MainActor [weak self] in
                    self?.childExited(status: status)
                }
            }
            do {
                try process.run()
            } catch {
                throw DaemonSupervisorError.launchFailed(error.localizedDescription)
            }
            child = process
            didSpawnChild = true
        }

        for _ in 0..<120 {
            if let health = try? await client.health() {
                return health
            }
            if let child, !child.isRunning {
                throw DaemonSupervisorError.exitedDuringStartup(child.terminationStatus)
            }
            try? await Task.sleep(for: .milliseconds(100))
        }
        throw DaemonSupervisorError.startupTimedOut
    }

    private func prepareLogHandle() {
        guard logHandle == nil else { return }
        let path = DaemonPaths.logURL.path
        if !FileManager.default.fileExists(atPath: path) {
            FileManager.default.createFile(
                atPath: path,
                contents: Data(),
                attributes: [.posixPermissions: 0o600]
            )
        }
        logHandle = try? FileHandle(forWritingTo: DaemonPaths.logURL)
        logHandle?.seekToEndOfFile()
    }

    private func childExited(status: Int32) {
        let wasExpected = isShuttingDown
        child = nil
        didSpawnChild = false
        if !wasExpected {
            onUnexpectedExit?(status)
        }
    }

    private func stopOwnedChild() async {
        guard let process = child else {
            child = nil
            didSpawnChild = false
            return
        }
        if process.isRunning {
            process.terminate()
            for _ in 0..<20 {
                if !process.isRunning { break }
                try? await Task.sleep(for: .milliseconds(100))
            }
            if process.isRunning {
                kill(process.processIdentifier, SIGKILL)
            }
        }
        child = nil
        didSpawnChild = false
    }

    /// Ask the daemon to shut down only when this app instance owns it. An
    /// attached external daemon (for example one left by another app
    /// instance) must keep running when this app quits.
    func shutdown() async {
        isShuttingDown = true

        if didSpawnChild, let process = child {
            try? await client.shutdown()
            for _ in 0..<20 {
                if !process.isRunning { break }
                try? await Task.sleep(for: .milliseconds(100))
            }
            if process.isRunning {
                process.terminate()
                for _ in 0..<10 {
                    if !process.isRunning { break }
                    try? await Task.sleep(for: .milliseconds(100))
                }
            }
            if process.isRunning {
                kill(process.processIdentifier, SIGKILL)
            }
        }

        child = nil
        didSpawnChild = false
        try? logHandle?.close()
        logHandle = nil
    }

    func closeLogFile() {
        try? logHandle?.close()
        logHandle = nil
    }
}
