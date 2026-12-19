import AppKit
import Foundation
import Observation

enum SidebarSelection: Hashable, Sendable {
    case host(String)
    case session(String)
}

struct PendingHostRemoval: Equatable, Sendable {
    let names: [String]

    var count: Int { names.count }
}

enum DaemonState: Equatable, Sendable {
    case starting
    case ready
    case unavailable(String)

    var isReady: Bool {
        if case .ready = self { return true }
        return false
    }
}

enum AppModelError: LocalizedError, Sendable {
    case invalidAccess
    case invalidName
    case invalidUpstream
    case duplicateName(String)

    var errorDescription: String? {
        switch self {
        case .invalidAccess: "Add at least one login for the “Specific users” access mode."
        case .invalidName: "Use lowercase letters, digits and hyphens; up to 40 characters."
        case .invalidUpstream: "Enter an upstream port, host:port, or http(s) URL."
        case .duplicateName(let name): "A host named \(name) already exists."
        }
    }
}

@MainActor
@Observable
final class AppModel {
    static let shared = AppModel()

    // MARK: Published UI state

    private(set) var daemonState: DaemonState = .starting
    private(set) var daemonVersion = "dev"
    private(set) var daemonPid = 0
    private(set) var daemonOwner = ""
    private(set) var daemonStartedAt: Date?
    private(set) var hosts: [HostView] = []
    private(set) var sessions: [Session] = []
    private(set) var tailnet = TailnetProfile.empty
    private(set) var keyPresent = false
    private(set) var keyMasked: String?
    private(set) var keyError: String?
    private(set) var warnings: [String] = []
    private(set) var lastStatusAt: Date?

    var selection: Set<SidebarSelection> = []
    var pendingRemoval: PendingHostRemoval?

    var showOnboarding = false
    var banner: String?
    var actionError: String?
    var notice: String?

    var isShuttingDown = false
    var isRefreshing = false

    // MARK: Private state

    @ObservationIgnored private let supervisor = DaemonSupervisor()
    @ObservationIgnored private let client = DaemonClient()
    @ObservationIgnored private var pollTask: Task<Void, Never>?
    @ObservationIgnored private var bootTask: Task<Void, Never>?
    @ObservationIgnored private var isFetching = false
    @ObservationIgnored private var hasLoadedOnce = false
    @ObservationIgnored private var didConsiderOnboarding = false
    @ObservationIgnored private var autoRestartCount = 0
    @ObservationIgnored private var lastAutoRestartAt: Date?
    @ObservationIgnored private var isRecoveringDaemon = false
    @ObservationIgnored private var previousHostPhases: [String: Phase] = [:]
    @ObservationIgnored private var previousSessions: [Session] = []
    @ObservationIgnored private var didRequestNotificationAuth = false

    private var onboardingSkipped: Bool {
        get { UserDefaults.standard.bool(forKey: "de.343max.tailgate.onboardingSkipped") }
        set { UserDefaults.standard.set(newValue, forKey: "de.343max.tailgate.onboardingSkipped") }
    }

    private init() {}

    // MARK: Derived

    var runningHosts: [HostView] { hosts.filter { $0.phase == .running } }
    var stoppedHosts: [HostView] { hosts.filter { $0.phase != .running } }
    var runningCount: Int { runningHosts.count }
    var activeSessions: [Session] { sessions }

    var keyNeedsVerification: Bool {
        keyPresent && !tailnet.isVerified
    }

    var daemonUnavailableMessage: String? {
        if case .unavailable(let message) = daemonState { return message }
        return nil
    }

    func host(named name: String) -> HostView? {
        hosts.first { $0.host.name == name }
    }

    func session(id: String) -> Session? {
        sessions.first { $0.id == id }
    }

    /// Selected saved hosts in sidebar display order.
    var selectedHostViews: [HostView] {
        hosts.filter { selection.contains(.host($0.host.name)) }
    }

    var selectedHostNames: [String] {
        selectedHostViews.map(\.host.name)
    }

    var selectedSessionCount: Int {
        selection.reduce(into: 0) { count, item in
            if case .session = item { count += 1 }
        }
    }

    func urlPreview(for name: String) -> String {
        if let suffix = tailnet.magicDNSSuffix, !suffix.isEmpty {
            return "https://\(name).\(suffix)/"
        }
        return "https://\(name)/"
    }

    var urlPreviewNote: String? {
        guard let suffix = tailnet.magicDNSSuffix, !suffix.isEmpty else {
            return "Full URL appears after first start."
        }
        _ = suffix
        return nil
    }

    // MARK: Lifecycle

    static var isRunningTests: Bool {
        ProcessInfo.processInfo.environment["XCTestConfigurationFilePath"] != nil
    }

    func start() {
        guard !Self.isRunningTests else { return }
        guard bootTask == nil else { return }
        NotificationController.shared.configure()
        NotificationController.shared.onOpenRoute = { [weak self] route in
            self?.handleNotificationRoute(route)
        }
        supervisor.onUnexpectedExit = { [weak self] status in
            Task { @MainActor [weak self] in
                await self?.daemonExitedUnexpectedly(status: status)
            }
        }
        bootTask = Task { [weak self] in
            await self?.bootstrap()
        }
    }

    private func bootstrap() async {
        daemonState = .starting
        do {
            let health = try await supervisor.attachOrStart()
            daemonVersion = health.version
            daemonPid = health.pid
            daemonOwner = health.owner
            daemonStartedAt = health.startedAt
            daemonState = .ready
            autoRestartCount = 0
            await fetchStatus(notify: false)
            startPolling()
        } catch {
            daemonState = .unavailable(error.localizedDescription)
            banner = error.localizedDescription
        }
    }

    private func startPolling() {
        guard pollTask == nil else { return }
        pollTask = Task { [weak self] in
            while !Task.isCancelled {
                guard let self else { return }
                if self.isShuttingDown { return }
                await self.fetchStatus(notify: true)
                try? await Task.sleep(for: .seconds(1))
            }
        }
    }

    func refreshNow() async {
        await fetchStatus(notify: true)
    }

    private func fetchStatus(notify: Bool) async {
        guard !isShuttingDown else { return }
        guard !isFetching else { return }
        isFetching = true
        defer { isFetching = false }
        do {
            let status = try await client.status()
            if let lastAutoRestartAt, Date().timeIntervalSince(lastAutoRestartAt) > 60 {
                autoRestartCount = 0
                self.lastAutoRestartAt = nil
            }
            apply(status: status, notify: notify)
            if !daemonState.isReady {
                daemonState = .ready
                banner = nil
            }
        } catch let error as DaemonAPIError {
            if case .daemonNotRunning = error {
                await handleDaemonDown(reason: String(localized: "The Tailgate daemon stopped responding."))
            } else {
                actionError = error.localizedDescription
            }
        } catch let error as UnixHTTPError {
            if error == .daemonNotRunning {
                await handleDaemonDown(reason: String(localized: "The Tailgate daemon stopped responding."))
            } else {
                actionError = error.localizedDescription
            }
        } catch {
            actionError = error.localizedDescription
        }
    }

    private func daemonExitedUnexpectedly(status: Int32) async {
        guard !isShuttingDown else { return }
        await handleDaemonDown(reason: "The Tailgate daemon exited unexpectedly (status \(status)).")
    }

    private func handleDaemonDown(reason: String) async {
        guard !isShuttingDown else { return }
        daemonState = .unavailable(reason)
        banner = reason
        guard !isRecoveringDaemon else { return }
        isRecoveringDaemon = true
        defer { isRecoveringDaemon = false }

        guard autoRestartCount < 1 else {
            banner = "\(reason) Use Restart to try again."
            return
        }

        autoRestartCount += 1
        lastAutoRestartAt = Date()
        do {
            let health = try await supervisor.attachOrStart()
            daemonVersion = health.version
            daemonPid = health.pid
            daemonOwner = health.owner
            daemonStartedAt = health.startedAt
            daemonState = .ready
            banner = nil
            NotificationController.shared.post(
                title: "Daemon restarted",
                body: "The Tailgate daemon is available again.",
                route: .dashboard
            )
        } catch {
            daemonState = .unavailable(error.localizedDescription)
            banner = "\(error.localizedDescription) Use Restart to try again."
        }
    }

    func restartDaemon() async {
        isRecoveringDaemon = true
        defer { isRecoveringDaemon = false }
        daemonState = .starting
        banner = nil
        do {
            let health = try await supervisor.manualRestart()
            daemonVersion = health.version
            daemonPid = health.pid
            daemonOwner = health.owner
            daemonStartedAt = health.startedAt
            daemonState = .ready
            autoRestartCount = 0
            lastAutoRestartAt = nil
            await fetchStatus(notify: false)
            startPolling()
            if supervisor.lastManualRestartAttachedExternally {
                notice = "Reattached to a daemon managed by another Tailgate instance; it was not restarted."
            } else {
                NotificationController.shared.post(
                    title: "Daemon restarted",
                    body: "The Tailgate daemon is running again.",
                    route: .dashboard
                )
            }
        } catch {
            daemonState = .unavailable(error.localizedDescription)
            banner = error.localizedDescription
        }
    }

    func prepareForQuit() async {
        isShuttingDown = true
        pollTask?.cancel()
        pollTask = nil
        await supervisor.shutdown()
    }

    // MARK: Applying status

    private func apply(status: StatusResponse, notify: Bool) {
        daemonVersion = status.version
        daemonPid = status.pid
        daemonOwner = status.owner
        daemonStartedAt = status.startedAt
        tailnet = status.tailnet
        keyPresent = status.keyPresent
        keyMasked = status.keyMasked ?? status.tailnet.keyMasked
        keyError = status.keyError
        warnings = status.warnings ?? []
        lastStatusAt = Date()

        let oldHostPhases = previousHostPhases
        let oldSessions = previousSessions
        let firstLoad = !hasLoadedOnce

        hosts = status.hosts
        sessions = status.sessions

        var newPhases: [String: Phase] = [:]
        for h in status.hosts {
            newPhases[h.host.name] = h.phase
        }
        previousHostPhases = newPhases
        previousSessions = status.sessions

        if notify && !firstLoad {
            diffNotifications(
                oldHostPhases: oldHostPhases,
                oldSessions: oldSessions,
                newHosts: status.hosts,
                newSessions: status.sessions
            )
        }

        if !firstLoad && oldSessions.isEmpty && !status.sessions.isEmpty && !didRequestNotificationAuth {
            didRequestNotificationAuth = true
            Task { await NotificationController.shared.requestAuthorizationIfNeeded() }
        }

        reconcileSelection()
        hasLoadedOnce = true
        considerOnboarding()
    }

    private func diffNotifications(
        oldHostPhases: [String: Phase],
        oldSessions: [Session],
        newHosts: [HostView],
        newSessions: [Session]
    ) {
        for hostView in newHosts {
            let name = hostView.host.name
            let newPhase = hostView.phase
            let oldPhase = oldHostPhases[name]
            guard oldPhase != newPhase else { continue }
            switch newPhase {
            case .running:
                NotificationController.shared.post(
                    title: "Host started",
                    body: "\(name) is live at \(hostView.status.url ?? name).",
                    route: .host(name)
                )
            case .stopped:
                if oldPhase != nil {
                    NotificationController.shared.post(
                        title: "Host stopped",
                        body: "\(name) is no longer published.",
                        route: .host(name)
                    )
                }
            case .error:
                NotificationController.shared.post(
                    title: "Host error",
                    body: "\(name): \(hostView.status.error ?? hostView.host.lastError ?? "unknown error")",
                    route: .host(name)
                )
            default:
                break
            }
        }

        let oldSessionIDs = Set(oldSessions.map(\.id))
        let newSessionIDs = Set(newSessions.map(\.id))
        for session in newSessions where !oldSessionIDs.contains(session.id) {
            NotificationController.shared.post(
                title: "Ephemeral CLI session started",
                body: "\(session.name) is live at \(session.status.url ?? session.name).",
                route: .host(session.name)
            )
        }
        for id in oldSessionIDs.subtracting(newSessionIDs) {
            let name = oldSessions.first { $0.id == id }?.name ?? "An ephemeral CLI session"
            NotificationController.shared.post(
                title: "Ephemeral CLI session ended",
                body: "\(name) is no longer published.",
                route: .dashboard
            )
        }
    }

    private func reconcileSelection() {
        let valid = Set(hosts.map { SidebarSelection.host($0.host.name) })
            .union(sessions.map { SidebarSelection.session($0.id) })
        selection.formIntersection(valid)
        if selection.isEmpty {
            if let firstHost = hosts.first {
                selection = [.host(firstHost.host.name)]
            } else if let firstSession = sessions.first {
                selection = [.session(firstSession.id)]
            }
        }
    }

    private func considerOnboarding() {
        guard !didConsiderOnboarding else { return }
        didConsiderOnboarding = true
        guard !keyPresent, !onboardingSkipped else { return }
        showOnboarding = true
        NotificationCenter.default.post(name: .tailgateOpenDashboard, object: nil)
    }

    // MARK: Host actions

    func addHost(name: String, upstream: String, access: AccessPolicy,
                 httpRedirect: Bool, upstreamInsecure: Bool) async throws {
        let cleanedName = name.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        guard Self.isValidName(cleanedName) else { throw AppModelError.invalidName }
        let cleanedUpstream = upstream.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !cleanedUpstream.isEmpty else { throw AppModelError.invalidUpstream }
        let policy = access.normalized()
        guard policy.isValid else { throw AppModelError.invalidAccess }

        let wasEmpty = hosts.isEmpty
        let request = AddHostRequest(
            name: cleanedName,
            upstream: cleanedUpstream,
            access: policy,
            httpRedirect: httpRedirect,
            upstreamInsecure: upstreamInsecure,
            start: true
        )
        let status = try await client.addHost(request)
        apply(status: status, notify: true)
        selection = [.host(cleanedName)]
        notice = "Added \(cleanedName)."
        if wasEmpty || !didRequestNotificationAuth {
            didRequestNotificationAuth = true
            await NotificationController.shared.requestAuthorizationIfNeeded()
        }
    }

    func updateHost(originalName: String, name: String, upstream: String,
                    access: AccessPolicy, httpRedirect: Bool, upstreamInsecure: Bool) async throws {
        let cleanedName = name.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        guard Self.isValidName(cleanedName) else { throw AppModelError.invalidName }
        let cleanedUpstream = upstream.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !cleanedUpstream.isEmpty else { throw AppModelError.invalidUpstream }
        let policy = access.normalized()
        guard policy.isValid else { throw AppModelError.invalidAccess }

        let existing = host(named: originalName)
        let wasDesiredRunning = existing?.host.desiredRunning ?? false

        if cleanedName != originalName, host(named: cleanedName) != nil {
            throw AppModelError.duplicateName(cleanedName)
        }

        if cleanedName == originalName {
            try await client.addHost(AddHostRequest(
                name: cleanedName,
                upstream: cleanedUpstream,
                access: policy,
                httpRedirect: httpRedirect,
                upstreamInsecure: upstreamInsecure,
                start: false
            ))
            await refreshNow()
            notice = "Updated \(cleanedName)."
            return
        }

        // Add the new name first so a failure leaves the old host intact.
        try await client.addHost(AddHostRequest(
            name: cleanedName,
            upstream: cleanedUpstream,
            access: policy,
            httpRedirect: httpRedirect,
            upstreamInsecure: upstreamInsecure,
            start: false
        ))
        try await client.removeHost(name: originalName, forget: false)
        if wasDesiredRunning {
            _ = try await client.startHost(name: cleanedName, wait: false)
        }
        selection = [.host(cleanedName)]
        await refreshNow()
        notice = "Renamed \(originalName) to \(cleanedName)."
    }

    func startHost(_ name: String) async throws {
        let status = try await client.startHost(name: name)
        apply(status: status, notify: true)
    }

    func stopHost(_ name: String) async throws {
        let status = try await client.stopHost(name: name)
        apply(status: status, notify: true)
    }

    func restartHost(_ name: String) async throws {
        let status = try await client.restartHost(name: name)
        apply(status: status, notify: true)
    }

    func setAccess(_ name: String, policy: AccessPolicy) async throws {
        let normalized = policy.normalized()
        guard normalized.isValid else { throw AppModelError.invalidAccess }
        let status = try await client.setAccess(name: name, policy: normalized)
        apply(status: status, notify: true)
    }

    func stopSession(_ id: String) async throws {
        try await client.deleteSession(id: id)
        await refreshNow()
    }

    func requestRemoveHosts(_ names: [String]) {
        var seen = Set<String>()
        let existing = names.filter { host(named: $0) != nil && seen.insert($0).inserted }
        guard !existing.isEmpty else { return }
        pendingRemoval = PendingHostRemoval(names: existing)
    }

    func requestRemoveSelectedHosts() {
        requestRemoveHosts(selectedHostNames)
    }

    func clearPendingRemoval() {
        pendingRemoval = nil
    }

    func removeHost(_ name: String) async throws {
        try await removeHosts([name])
    }

    func removeHosts(_ names: [String]) async throws {
        var seen = Set<String>()
        let names = names.filter { host(named: $0) != nil && seen.insert($0).inserted }
        guard !names.isEmpty else { return }

        var latestStatus: StatusResponse?
        var removed: [String] = []
        var firstError: Error?
        for name in names {
            do {
                latestStatus = try await client.removeHost(name: name, forget: false)
                removed.append(name)
            } catch {
                if firstError == nil { firstError = error }
            }
        }

        if let latestStatus {
            apply(status: latestStatus, notify: true)
        } else {
            await refreshNow()
        }

        if !removed.isEmpty {
            if removed.count == 1 {
                notice = "Removed \(removed[0]). Its node identity was kept."
            } else {
                notice = "Removed \(removed.count) hosts. Their node identities were kept."
            }
        }

        if let firstError { throw firstError }
    }

    func forgetIdentity(_ name: String) async throws {
        let status = try await client.forgetIdentity(name: name)
        apply(status: status, notify: true)
        notice = "Forgot the node identity for \(name). The next start registers a new node."
    }

    func startAll() async throws {
        let result = try await client.startAll()
        if let status = result.status { apply(status: status, notify: true) } else { await refreshNow() }
        if let errors = result.errors, !errors.isEmpty {
            banner = errors.joined(separator: "\n")
        }
    }

    func stopAll() async throws {
        let result = try await client.stopAll()
        if let status = result.status { apply(status: status, notify: true) } else { await refreshNow() }
        if let errors = result.errors, !errors.isEmpty {
            banner = errors.joined(separator: "\n")
        }
    }

    func logs(for name: String, tail: Int = 200) async throws -> [String] {
        try await client.logs(name: name, tail: tail)
    }

    // MARK: Key actions

    func saveKey(_ authKey: String, controlURL: String) async throws {
        let hadKey = keyPresent
        let response = try await client.putTailnet(
            authKey: authKey.trimmingCharacters(in: .whitespacesAndNewlines),
            controlURL: controlURL.trimmingCharacters(in: .whitespacesAndNewlines)
        )
        tailnet = response.tailnet
        keyPresent = response.keyPresent
        keyMasked = response.keyMasked
        keyError = response.keyError
        notice = response.tailnet.isVerified
            ? "Key saved."
            : "Format looks fine — not verified yet."
        showOnboarding = false
        onboardingSkipped = false
        await refreshNow()
        NotificationController.shared.post(
            title: hadKey ? "Auth key replaced" : "Auth key saved",
            body: keyMasked.map { "Stored \($0)." } ?? "The key was stored in the Keychain.",
            route: .settings
        )
    }

    func removeKey() async throws {
        let response = try await client.deleteTailnetKey()
        tailnet = response.tailnet
        keyPresent = response.keyPresent
        keyMasked = response.keyMasked
        keyError = response.keyError
        notice = "Auth key removed."
        await refreshNow()
        NotificationController.shared.post(
            title: "Auth key removed",
            body: "Saved hosts keep their discovered tailnet profile until a key is added again.",
            route: .settings
        )
    }

    func skipOnboarding() {
        onboardingSkipped = true
        showOnboarding = false
    }

    func showKeySetupAgain() {
        showOnboarding = true
    }

    // MARK: Notifications

    private func handleNotificationRoute(_ route: NotificationRoute) {
        switch route {
        case .host(let name):
            if let h = host(named: name) {
                selection = [.host(h.host.name)]
            } else if let s = sessions.first(where: { $0.name == name }) {
                selection = [.session(s.id)]
            }
            NotificationCenter.default.post(name: .tailgateOpenDashboard, object: nil)
        case .dashboard:
            NotificationCenter.default.post(name: .tailgateOpenDashboard, object: nil)
        case .settings:
            NotificationCenter.default.post(name: .tailgateOpenSettings, object: nil)
        }
    }

    // MARK: Quit

    func confirmQuit() {
        NSApp.activate(ignoringOtherApps: true)
        let alert = NSAlert()
        alert.messageText = "Quit Tailgate?"
        alert.informativeText = "This stops \(runningCount) host\(runningCount == 1 ? "" : "s") and any ephemeral CLI sessions. They will be restored next time."
        alert.alertStyle = .warning
        alert.addButton(withTitle: "Quit Tailgate")
        alert.addButton(withTitle: "Cancel")
        if alert.runModal() == .alertFirstButtonReturn {
            NSApp.terminate(nil)
        }
    }

    // MARK: Helpers

    static func isValidName(_ name: String) -> Bool {
        guard (1...40).contains(name.count) else { return false }
        return name.range(of: #"^[a-z0-9](?:[a-z0-9-]{0,38}[a-z0-9])?$"#, options: .regularExpression) != nil
    }

    func report(_ error: Error) {
        actionError = error.localizedDescription
    }

    func clearBanner() {
        actionError = nil
    }

    func clearNotice() {
        notice = nil
    }
}

extension Notification.Name {
    static let tailgateOpenDashboard = Notification.Name("de.343max.tailgate.openDashboard")
    static let tailgateOpenSettings = Notification.Name("de.343max.tailgate.openSettings")
}
