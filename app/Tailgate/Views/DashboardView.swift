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
        .toolbar {
            ToolbarItemGroup(placement: .primaryAction) {
                Button(role: .destructive) {
                    model.requestRemoveSelectedHosts()
                } label: {
                    Label(
                        model.selectedHostNames.count == 1 ? "Remove Host" : "Remove Hosts",
                        systemImage: "trash"
                    )
                }
                .disabled(model.selectedHostNames.isEmpty)
                .keyboardShortcut(.delete, modifiers: .command)
                .help("Remove selected hosts (⌘⌫)")

                Button {
                    showAddHost = true
                } label: {
                    Label("Add Host", systemImage: "plus")
                }
                .help("Add a saved host")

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
        .alert(
            removalAlertTitle,
            isPresented: removalAlertBinding,
            presenting: model.pendingRemoval
        ) { pending in
            Button(removalButtonTitle(for: pending), role: .destructive) {
                model.clearPendingRemoval()
                perform { try await model.removeHosts(pending.names) }
            }
            Button("Cancel", role: .cancel) {
                model.clearPendingRemoval()
            }
        } message: { pending in
            Text(removalAlertMessage(for: pending))
        }
    }

    private var removalAlertBinding: Binding<Bool> {
        Binding(
            get: { model.pendingRemoval != nil },
            set: { isPresented in
                if !isPresented { model.clearPendingRemoval() }
            }
        )
    }

    private var removalAlertTitle: String {
        guard let pending = model.pendingRemoval else { return "Remove Host?" }
        if pending.count == 1, let name = pending.names.first {
            return "Remove “\(name)”?"
        }
        return "Remove \(pending.count) Hosts?"
    }

    private func removalButtonTitle(for pending: PendingHostRemoval) -> String {
        pending.count == 1 ? "Remove Host" : "Remove \(pending.count) Hosts"
    }

    private func removalAlertMessage(for pending: PendingHostRemoval) -> String {
        if pending.count == 1 {
            return "The saved host is removed from the app. Its node identity is kept, so adding it again reuses the same node."
        }
        return "The \(pending.count) saved hosts are removed from the app. Their node identities are kept, so adding them again reuses the same nodes."
    }

    private var onboardingBinding: Binding<Bool> {
        Binding(
            get: { model.showOnboarding },
            set: { model.showOnboarding = $0 }
        )
    }

    @ViewBuilder
    private var detailPane: some View {
        VStack(spacing: 0) {
            if let actionError = model.actionError {
                inlineError(actionError)
            }
            detailContent
        }
    }

    @ViewBuilder
    private var detailContent: some View {
        if model.selection.count > 1 {
            MultiSelectionDetailView(
                hosts: model.selectedHostViews,
                sessionCount: model.selectedSessionCount
            )
        } else if let selection = model.selection.first {
            switch selection {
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
            }
        } else {
            if model.hosts.isEmpty && model.sessions.isEmpty {
                EmptyDashboardView(showAddHost: $showAddHost)
            } else {
                ContentUnavailableView(
                    "Select a host",
                    systemImage: "sidebar.left",
                    description: Text("Choose a saved host or ephemeral CLI session in the sidebar.")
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

    private func inlineError(_ message: String) -> some View {
        HStack(alignment: .top, spacing: 10) {
            Image(systemName: "exclamationmark.triangle.fill")
                .foregroundStyle(.red)
            Text(message)
                .font(.callout)
                .fixedSize(horizontal: false, vertical: true)
                .textSelection(.enabled)
            Spacer(minLength: 12)
            Button("Dismiss") {
                model.actionError = nil
            }
            .buttonStyle(.borderless)
            .controlSize(.small)
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 8)
        .background(.red.opacity(0.08))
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

struct MultiSelectionDetailView: View {
    @Environment(AppModel.self) private var model
    let hosts: [HostView]
    let sessionCount: Int

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 18) {
                HStack(alignment: .firstTextBaseline) {
                    VStack(alignment: .leading, spacing: 4) {
                        Text(title)
                            .font(.largeTitle.weight(.semibold))
                        Text(subtitle)
                            .foregroundStyle(.secondary)
                    }
                    Spacer()
                    if !hosts.isEmpty {
                        Button(role: .destructive) {
                            model.requestRemoveHosts(hosts.map(\.host.name))
                        } label: {
                            Label(
                                hosts.count == 1 ? "Remove Host…" : "Remove \(hosts.count) Hosts…",
                                systemImage: "trash"
                            )
                        }
                    }
                }

                if hosts.isEmpty {
                    ContentUnavailableView(
                        "Select a single session",
                        systemImage: "terminal",
                        description: Text("Ephemeral CLI sessions can only be inspected one at a time.")
                    )
                    .frame(maxWidth: .infinity)
                } else {
                    VStack(spacing: 0) {
                        ForEach(hosts) { hostView in
                            Button {
                                model.selection = [.host(hostView.host.name)]
                            } label: {
                                HStack(spacing: 8) {
                                    StatusDot(phase: hostView.phase)
                                    VStack(alignment: .leading, spacing: 1) {
                                        Text(hostView.host.name)
                                            .lineLimit(1)
                                        Text(hostView.host.upstream)
                                            .font(.caption)
                                            .foregroundStyle(.secondary)
                                            .lineLimit(1)
                                    }
                                    Spacer()
                                    Text(hostView.phase.title)
                                        .font(.caption)
                                        .foregroundStyle(.secondary)
                                }
                                .padding(.horizontal, 14)
                                .padding(.vertical, 10)
                                .contentShape(Rectangle())
                            }
                            .buttonStyle(.plain)
                            if hostView.id != hosts.last?.id {
                                Divider()
                            }
                        }
                    }
                    .background(.background.secondary, in: RoundedRectangle(cornerRadius: 10))
                    .overlay {
                        RoundedRectangle(cornerRadius: 10)
                            .strokeBorder(.separator.opacity(0.55), lineWidth: 1)
                    }

                    Text("Press ⌘⌫ to remove the selected hosts, or select one host to view its details.")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
            }
            .padding(24)
            .frame(maxWidth: 760, alignment: .leading)
        }
        .navigationTitle(title)
    }

    private var title: String {
        if hosts.isEmpty {
            return sessionCount == 1 ? "1 Session Selected" : "\(sessionCount) Sessions Selected"
        }
        if sessionCount == 0 {
            return hosts.count == 1 ? "1 Host Selected" : "\(hosts.count) Hosts Selected"
        }
        return "\(hosts.count + sessionCount) Items Selected"
    }

    private var subtitle: String {
        if hosts.isEmpty {
            return "Ephemeral CLI sessions are managed by the CLI."
        }
        if sessionCount > 0 {
            return "\(hosts.count) host\(hosts.count == 1 ? "" : "s") and \(sessionCount) session\(sessionCount == 1 ? "" : "s") selected."
        }
        return "Remove the selected hosts together, or select one host to view its details."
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
                    Button("Stop Session") {
                        Task {
                            do { try await model.stopSession(session.id) }
                            catch { model.report(error) }
                        }
                    }
                    .buttonStyle(.borderedProminent)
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
