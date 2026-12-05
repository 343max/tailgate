import SwiftUI

struct HostListView: View {
    @Environment(AppModel.self) private var model
    @Binding var showAddHost: Bool
    @State private var sessionsExpanded = true

    var body: some View {
        @Bindable var model = model

        List(selection: $model.selection) {
            if !model.runningHosts.isEmpty {
                Section("Running") {
                    ForEach(model.runningHosts) { hostView in
                        row(hostView)
                    }
                }
            }
            if !model.stoppedHosts.isEmpty {
                Section("Stopped") {
                    ForEach(model.stoppedHosts) { hostView in
                        row(hostView)
                    }
                }
            }
            if !model.activeSessions.isEmpty {
                Section {
                    if sessionsExpanded {
                        ForEach(model.activeSessions) { session in
                            sessionRow(session)
                        }
                    }
                } header: {
                    Button {
                        withAnimation(.easeInOut(duration: 0.15)) {
                            sessionsExpanded.toggle()
                        }
                    } label: {
                        HStack(spacing: 5) {
                            Image(systemName: "chevron.right")
                                .font(.caption2)
                                .rotationEffect(.degrees(sessionsExpanded ? 90 : 0))
                            Text("Ephemeral CLI sessions")
                            Spacer()
                            Text("\(model.activeSessions.count)")
                                .foregroundStyle(.secondary)
                        }
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                }
            }
        }
        .listStyle(.sidebar)
        .safeAreaInset(edge: .bottom) {
            sidebarFooter
        }
        .navigationTitle("Hosts")
    }

    @ViewBuilder
    private var sidebarFooter: some View {
        VStack(alignment: .leading, spacing: 8) {
            Divider()
            if !model.keyPresent {
                Button {
                    NSApp.setActivationPolicy(.regular)
                    model.showKeySetupAgain()
                    NotificationCenter.default.post(name: .tailgateOpenDashboard, object: nil)
                } label: {
                    Label("No auth key — add one", systemImage: "key.slash")
                        .foregroundStyle(.orange)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
                .buttonStyle(.plain)
            } else if model.keyNeedsVerification {
                Label("Key not verified yet", systemImage: "clock.badge.questionmark")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            } else {
                Label(
                    model.tailnet.magicDNSSuffix.map { "Tailnet: \($0)" } ?? "Tailnet ready",
                    systemImage: "checkmark.seal.fill"
                )
                .font(.caption)
                .foregroundStyle(.secondary)
                .lineLimit(1)
            }
        }
        .padding(.horizontal, 12)
        .padding(.bottom, 8)
        .background(.bar)
    }

    private func row(_ hostView: HostView) -> some View {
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
                .font(.caption2)
                .foregroundStyle(.secondary)
        }
        .tag(SidebarSelection.host(hostView.host.name))
        .contextMenu {
            if hostView.isRunning {
                Button("Stop") { perform { try await model.stopHost(hostView.host.name) } }
            } else {
                Button("Start") { perform { try await model.startHost(hostView.host.name) } }
            }
            Button("Restart") { perform { try await model.restartHost(hostView.host.name) } }
            Divider()
            Button("Copy URL") {
                copy(hostView.status.url ?? model.urlPreview(for: hostView.host.name))
            }
            .disabled(hostView.status.url == nil)
        }
    }

    private func sessionRow(_ session: Session) -> some View {
        HStack(spacing: 8) {
            StatusDot(phase: session.status.phase)
            VStack(alignment: .leading, spacing: 1) {
                Text(session.name)
                    .lineLimit(1)
                Text("CLI · \(session.upstream)")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
            }
            Spacer()
            Image(systemName: "terminal")
                .font(.caption)
                .foregroundStyle(.secondary)
        }
        .tag(SidebarSelection.session(session.id))
        .contextMenu {
            Button("Copy URL") {
                copy(session.status.url ?? model.urlPreview(for: session.name))
            }
            .disabled(session.status.url == nil)
        }
    }

    private func copy(_ string: String) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(string, forType: .string)
    }

    private func perform(_ operation: @escaping @MainActor () async throws -> Void) {
        Task { @MainActor in
            do { try await operation() } catch { model.report(error) }
        }
    }
}
