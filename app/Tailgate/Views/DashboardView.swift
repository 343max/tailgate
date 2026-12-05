import AppKit
import SwiftUI

struct DashboardView: View {
    @Environment(AppModel.self) private var model
    @State private var showAddHost = false

    var body: some View {
        NavigationSplitView {
            HostListView(showAddHost: $showAddHost)
                .navigationSplitViewColumnWidth(min: 240, ideal: 290, max: 360)
        } detail: {
            detailPane
        }
        .frame(minWidth: 900, minHeight: 600)
        .safeAreaInset(edge: .top, spacing: 0) {
            banners
        }
        .toolbar {
            ToolbarItemGroup(placement: .primaryAction) {
                Button {
                    showAddHost = true
                } label: {
                    Label("Add Host", systemImage: "plus")
                }
                .help("Add a saved host")

                Button {
                    perform { try await model.startAll() }
                } label: {
                    Label("Start All", systemImage: "play.fill")
                }
                .disabled(model.hosts.isEmpty || !model.daemonState.isReady)
                .help("Start every saved host")

                Button {
                    perform { try await model.stopAll() }
                } label: {
                    Label("Stop All", systemImage: "stop.fill")
                }
                .disabled(model.hosts.isEmpty || !model.daemonState.isReady)
                .help("Stop every saved host and clear desired state")

                DaemonStatusView()
            }
        }
        .sheet(isPresented: onboardingBinding) {
            OnboardingView()
                .environment(model)
        }
        .sheet(isPresented: $showAddHost) {
            AddHostView()
                .environment(model)
        }
        .navigationTitle("Tailgate")
    }

    private var onboardingBinding: Binding<Bool> {
        Binding(
            get: { model.showOnboarding },
            set: { model.showOnboarding = $0 }
        )
    }

    @ViewBuilder
    private var detailPane: some View {
        switch model.selection {
        case .host(let name):
            if model.host(named: name) != nil {
                HostDetailView(name: name)
            } else {
                missingSelection
            }
        case .session(let id):
            if let session = model.session(id: id) {
                SessionDetailView(session: session)
            } else {
                missingSelection
            }
        case nil:
            if model.hosts.isEmpty && model.sessions.isEmpty {
                EmptyDashboardView(showAddHost: $showAddHost)
            } else {
                ContentUnavailableView(
                    "Select a host",
                    systemImage: "sidebar.left",
                    description: Text("Choose a saved host or CLI session in the sidebar.")
                )
            }
        }
    }

    private var missingSelection: some View {
        ContentUnavailableView(
            "Not available",
            systemImage: "questionmark.circle",
            description: Text("That host or session is gone.")
        )
    }

    @ViewBuilder
    private var banners: some View {
        if let message = model.daemonUnavailableMessage {
            banner(
                icon: "exclamationmark.octagon.fill",
                title: "Daemon unavailable",
                message: message,
                tint: .red
            ) {
                Button("Restart") {
                    Task { await model.restartDaemon() }
                }
                .buttonStyle(.borderedProminent)
            }
        } else if case .starting = model.daemonState {
            banner(
                icon: "hourglass",
                title: "Starting daemon…",
                message: "Connecting to the Tailgate daemon.",
                tint: .secondary,
                actions: { EmptyView() }
            )
        }

        if let bannerMessage = model.banner {
            banner(
                icon: "exclamationmark.triangle.fill",
                title: "Daemon message",
                message: bannerMessage,
                tint: .orange
            ) {
                Button("Dismiss") { model.banner = nil }
            }
        }

        if let actionError = model.actionError {
            banner(
                icon: "exclamationmark.triangle.fill",
                title: "Action failed",
                message: actionError,
                tint: .red
            ) {
                Button("Dismiss") { model.actionError = nil }
            }
        }

        if let notice = model.notice {
            banner(
                icon: "checkmark.circle.fill",
                title: "Done",
                message: notice,
                tint: .green
            ) {
                Button("Dismiss") { model.notice = nil }
            }
        }

        if model.keyNeedsVerification {
            banner(
                icon: "key.horizontal.fill",
                title: "Auth key not verified",
                message: "Format looks fine — not verified yet. Verification happens on the first host registration.",
                tint: .orange
            ) {
                Button("Key Settings") {
                    NSApp.setActivationPolicy(.regular)
                    NotificationCenter.default.post(name: .tailgateOpenSettings, object: nil)
                }
            }
        }

        if !model.warnings.isEmpty {
            banner(
                icon: "exclamationmark.circle",
                title: "Warnings",
                message: model.warnings.joined(separator: "\n"),
                tint: .orange
            ) {
                EmptyView()
            }
        }
    }

    private func banner<Actions: View>(
        icon: String,
        title: String,
        message: String,
        tint: Color,
        @ViewBuilder actions: () -> Actions
    ) -> some View {
        HStack(alignment: .top, spacing: 10) {
            Image(systemName: icon)
                .foregroundStyle(tint)
            VStack(alignment: .leading, spacing: 2) {
                Text(title).font(.callout.weight(.semibold))
                Text(message)
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .textSelection(.enabled)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Spacer(minLength: 12)
            actions()
                .buttonStyle(.bordered)
                .controlSize(.small)
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 8)
        .background(.bar)
        .overlay(alignment: .bottom) { Divider() }
    }

    private func perform(_ operation: @escaping @MainActor () async throws -> Void) {
        Task { @MainActor in
            do { try await operation() } catch { model.report(error) }
        }
    }
}

struct EmptyDashboardView: View {
    @Environment(AppModel.self) private var model
    @Binding var showAddHost: Bool

    private let example = "tailgate serve --name <name> --allow-me 5173"

    var body: some View {
        VStack(spacing: 18) {
            Image(systemName: "door.left.hand.open")
                .font(.system(size: 52, weight: .light))
                .foregroundStyle(.secondary)
            VStack(spacing: 6) {
                Text("No saved hosts")
                    .font(.title2.weight(.semibold))
                Text("Publish a local upstream as browser-trusted HTTPS on your tailnet.")
                    .foregroundStyle(.secondary)
                    .multilineTextAlignment(.center)
            }
            Button {
                showAddHost = true
            } label: {
                Label("Add Host", systemImage: "plus")
            }
            .buttonStyle(.borderedProminent)
            .controlSize(.large)

            VStack(alignment: .leading, spacing: 8) {
                Text("Or publish a one-off session from the CLI:")
                    .font(.callout)
                    .foregroundStyle(.secondary)
                HStack(spacing: 8) {
                    Text(example)
                        .font(.system(.caption, design: .monospaced))
                        .textSelection(.enabled)
                        .lineLimit(1)
                    Spacer(minLength: 8)
                    Button {
                        NSPasteboard.general.clearContents()
                        NSPasteboard.general.setString(example, forType: .string)
                    } label: {
                        Image(systemName: "doc.on.doc")
                    }
                    .buttonStyle(.borderless)
                    .help("Copy example")
                }
                .padding(10)
                .background(.background.secondary, in: RoundedRectangle(cornerRadius: 8))
            }
            .frame(maxWidth: 460)
            .tailgateCard()

            if !model.keyPresent {
                Button("Set up your auth key…") {
                    model.showKeySetupAgain()
                }
                .buttonStyle(.link)
            }
        }
        .padding(40)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}

struct SessionDetailView: View {
    @Environment(AppModel.self) private var model
    let session: Session

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                HStack(alignment: .firstTextBaseline) {
                    VStack(alignment: .leading, spacing: 4) {
                        Text(session.name)
                            .font(.largeTitle.weight(.semibold))
                        Text("Ephemeral CLI session")
                            .foregroundStyle(.secondary)
                    }
                    Spacer()
                    PhaseBadge(phase: session.status.phase)
                }

                if let url = session.status.url, !url.isEmpty {
                    HStack(spacing: 8) {
                        Text(url)
                            .font(.system(.body, design: .monospaced))
                            .textSelection(.enabled)
                        Spacer()
                        Button {
                            NSPasteboard.general.clearContents()
                            NSPasteboard.general.setString(url, forType: .string)
                        } label: {
                            Label("Copy", systemImage: "doc.on.doc")
                        }
                        Button {
                            if let u = URL(string: url) { NSWorkspace.shared.open(u) }
                        } label: {
                            Label("Open", systemImage: "arrow.up.right.square")
                        }
                    }
                    .tailgateCard()
                }

                Grid(alignment: .leading, horizontalSpacing: 18, verticalSpacing: 8) {
                    GridRow {
                        Text("Upstream").foregroundStyle(.secondary)
                        Text(session.upstream).textSelection(.enabled)
                    }
                    GridRow {
                        Text("Access").foregroundStyle(.secondary)
                        Text(session.status.access.mode.shortTitle)
                    }
                    GridRow {
                        Text("Started").foregroundStyle(.secondary)
                        Text(DateText.absolute(session.status.startedAt ?? session.createdAt))
                    }
                }
                .tailgateCard()

                Text("This session is owned by the tailgate CLI. It ends when the CLI exits; the app only displays it.")
                    .font(.callout)
                    .foregroundStyle(.secondary)
            }
            .padding(24)
            .frame(maxWidth: 760, alignment: .leading)
        }
        .navigationTitle(session.name)
    }
}
