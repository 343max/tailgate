import AppKit
import SwiftUI

struct MenuBarLabel: View {
    @Environment(AppModel.self) private var model
    @Environment(\.openWindow) private var openWindow
    @Environment(\.openSettings) private var openSettings

    var body: some View {
        Image(systemName: "door.left.hand.open")
            .renderingMode(.template)
            .overlay(alignment: .bottomTrailing) {
                Circle()
                    .fill(badgeColor)
                    .frame(width: 5.5, height: 5.5)
                    .offset(x: 3.5, y: 2.5)
            }
            .accessibilityLabel("Tailgate — \(model.runningCount) hosts running")
            .onReceive(NotificationCenter.default.publisher(for: .tailgateOpenDashboard)) { _ in
                openDashboard()
            }
            .onReceive(NotificationCenter.default.publisher(for: .tailgateOpenSettings)) { _ in
                openSettingsWindow()
            }
            .task {
                model.start()
            }
    }

    private var badgeColor: Color {
        if model.daemonUnavailableMessage != nil { return .red }
        if model.runningCount > 0 { return .green }
        if model.keyNeedsVerification { return .orange }
        return .secondary
    }

    private func openDashboard() {
        NSApp.setActivationPolicy(.regular)
        openWindow(id: "dashboard")
        NSApp.activate()
    }

    private func openSettingsWindow() {
        NSApp.setActivationPolicy(.regular)
        openSettings()
        NSApp.activate()
    }
}

struct MenuContent: View {
    @Environment(AppModel.self) private var model
    @Environment(\.openWindow) private var openWindow
    @Environment(\.openSettings) private var openSettings

    var body: some View {
        Group {
            daemonSection

            Text(summary)
                .font(.headline)

            if model.hosts.isEmpty {
                Text("No saved hosts")
                    .foregroundStyle(.secondary)
            } else {
                ForEach(model.hosts) { hostView in
                    hostMenu(hostView)
                }
            }

            if !model.activeSessions.isEmpty {
                Divider()
                Text("CLI sessions")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                ForEach(model.activeSessions) { session in
                    sessionMenu(session)
                }
            }

            Divider()

            Button("Open Dashboard…") {
                openDashboard()
            }
            Button("Settings…") {
                openSettingsWindow()
            }

            Divider()

            Button("Start All") {
                run { try await model.startAll() }
            }
            .disabled(model.hosts.isEmpty || !model.daemonState.isReady)

            Button("Stop All") {
                run { try await model.stopAll() }
            }
            .disabled(model.hosts.isEmpty || !model.daemonState.isReady)

            Divider()

            Button("Quit Tailgate") {
                model.confirmQuit()
            }
        }
    }

    @ViewBuilder
    private var daemonSection: some View {
        if let message = model.daemonUnavailableMessage {
            Text("Daemon unavailable")
                .foregroundStyle(.red)
            Text(message)
                .font(.caption)
                .foregroundStyle(.secondary)
            Button("Restart Daemon") {
                Task { await model.restartDaemon() }
            }
            Divider()
        } else if case .starting = model.daemonState {
            Text("Starting daemon…")
                .foregroundStyle(.secondary)
            Divider()
        }
    }

    private var summary: String {
        let n = model.runningCount
        let hosts = "\(n) host\(n == 1 ? "" : "s") running"
        if model.activeSessions.isEmpty { return hosts }
        let s = model.activeSessions.count
        return "\(hosts) · \(s) CLI session\(s == 1 ? "" : "s")"
    }

    @ViewBuilder
    private func hostMenu(_ hostView: HostView) -> some View {
        Menu {
            Button("Show in Dashboard") {
                model.selection = .host(hostView.host.name)
                openDashboard()
            }
            Button("Copy URL") {
                copyToPasteboard(hostView.status.url ?? model.urlPreview(for: hostView.host.name))
            }
            .disabled(hostView.status.url == nil)
            Divider()
            Button(hostView.isRunning ? "Stop" : "Start") {
                run {
                    if hostView.isRunning {
                        try await model.stopHost(hostView.host.name)
                    } else {
                        try await model.startHost(hostView.host.name)
                    }
                }
            }
            .disabled(hostView.phase.isBusy || !model.daemonState.isReady)
            Text("Phase: \(hostView.phase.title)")
            Text("Upstream: \(hostView.host.upstream)")
            Text("Access: \(hostView.host.access.mode.shortTitle)")
        } label: {
            HStack(spacing: 7) {
                StatusDot(phase: hostView.phase, size: 7)
                Text(hostView.host.name)
                Spacer()
                Text(hostView.phase.title)
                    .foregroundStyle(.secondary)
            }
        }
    }

    @ViewBuilder
    private func sessionMenu(_ session: Session) -> some View {
        Menu {
            Button("Show in Dashboard") {
                model.selection = .session(session.id)
                openDashboard()
            }
            Button("Copy URL") {
                copyToPasteboard(session.status.url ?? model.urlPreview(for: session.name))
            }
            .disabled(session.status.url == nil)
            Divider()
            Text("Upstream: \(session.upstream)")
            Text("Managed by the tailgate CLI")
        } label: {
            HStack(spacing: 7) {
                StatusDot(phase: session.status.phase, size: 7)
                Text(session.name)
                Spacer()
                Text("CLI")
                    .foregroundStyle(.secondary)
            }
        }
    }

    private func openDashboard() {
        NSApp.setActivationPolicy(.regular)
        openWindow(id: "dashboard")
        NSApp.activate()
    }

    private func openSettingsWindow() {
        NSApp.setActivationPolicy(.regular)
        openSettings()
        NSApp.activate()
    }

    private func copyToPasteboard(_ string: String) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(string, forType: .string)
    }

    private func run(_ operation: @escaping @MainActor () async throws -> Void) {
        Task { @MainActor in
            do {
                try await operation()
            } catch {
                model.report(error)
            }
        }
    }
}
