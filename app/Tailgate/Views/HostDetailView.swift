import AppKit
import CoreImage
import SwiftUI

struct HostDetailView: View {
    private enum Tab: String, CaseIterable, Identifiable {
        case overview = "Overview"
        case logs = "Logs"
        var id: String { rawValue }
    }

    @Environment(AppModel.self) private var model
    let name: String

    @State private var tab: Tab = .overview
    @State private var showQR = false
    @State private var showEdit = false
    @State private var showRemoveConfirmation = false
    @State private var showForgetConfirmation = false
    @State private var accessDraft = AccessPolicy()
    @State private var accessCommitTask: Task<Void, Never>?
    @State private var working = false

    private var hostView: HostView? {
        model.host(named: name)
    }

    var body: some View {
        if let hostView {
            content(hostView)
                .navigationTitle(hostView.host.name)
                .onAppear {
                    accessDraft = hostView.host.access
                }
                .onChange(of: hostView.host.access) { _, newValue in
                    if newValue != accessDraft {
                        accessDraft = newValue
                    }
                }
                .alert("Remove “\(name)”?", isPresented: $showRemoveConfirmation) {
                    Button("Remove Host", role: .destructive) {
                        perform { try await model.removeHost(name) }
                    }
                    Button("Cancel", role: .cancel) {}
                } message: {
                    Text("The saved host is removed from the app. Its node identity is kept, so adding it again reuses the same node.")
                }
                .alert("Forget identity for “\(name)”?", isPresented: $showForgetConfirmation) {
                    Button("Forget Identity", role: .destructive) {
                        perform { try await model.forgetIdentity(name) }
                    }
                    Button("Cancel", role: .cancel) {}
                } message: {
                    Text("This deletes the persisted node identity. The next start registers a new node, which may get a new IP and MagicDNS record. Do this only when you want a fresh identity.")
                }
        } else {
            ContentUnavailableView(
                "Host not found",
                systemImage: "questionmark.circle",
                description: Text("This saved host no longer exists.")
            )
        }
    }

    private func content(_ hostView: HostView) -> some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 18) {
                header(hostView)

                tabSelector

                switch tab {
                case .overview:
                    overview(hostView)
                case .logs:
                    LogsView(hostName: name)
                }
            }
            .padding(24)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .sheet(isPresented: $showQR) {
            if let url = hostView.status.url {
                QRCodeSheet(urlString: url)
            }
        }
        .sheet(isPresented: $showEdit) {
            AddHostView(host: hostView)
                .environment(model)
        }
        .onDisappear {
            QRHoverPreview.shared.hide()
        }
    }

    private var tabSelector: some View {
        HStack(spacing: 2) {
            ForEach(Tab.allCases) { item in
                Button {
                    withAnimation(.easeInOut(duration: 0.15)) {
                        tab = item
                    }
                } label: {
                    Text(item.rawValue)
                        .font(.callout.weight(tab == item ? .semibold : .regular))
                        .foregroundStyle(tab == item ? Color.white : Color.primary)
                        .frame(maxWidth: .infinity)
                        .padding(.vertical, 5)
                        .contentShape(Rectangle())
                        .background(
                            RoundedRectangle(cornerRadius: 6)
                                .fill(tab == item ? Color.accentColor : Color.clear)
                        )
                }
                .buttonStyle(.plain)
                .accessibilityAddTraits(tab == item ? .isSelected : [])
            }
        }
        .padding(3)
        .background(Color(nsColor: .controlBackgroundColor), in: RoundedRectangle(cornerRadius: 8))
        .overlay {
            RoundedRectangle(cornerRadius: 8)
                .strokeBorder(.separator.opacity(0.55), lineWidth: 1)
        }
    }

    @ViewBuilder
    private func header(_ hostView: HostView) -> some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack(alignment: .firstTextBaseline) {
                VStack(alignment: .leading, spacing: 4) {
                    Text(hostView.host.name)
                        .font(.largeTitle.weight(.semibold))
                        .textSelection(.enabled)
                    HStack(spacing: 8) {
                        PhaseBadge(phase: hostView.phase)
                        Text("·")
                            .foregroundStyle(.tertiary)
                        Label(hostView.host.access.mode.shortTitle, systemImage: hostView.host.access.mode.symbol)
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                }
                Spacer()
                actionButtons(hostView)
            }

            urlCard(hostView)

            if let error = hostView.status.error, !error.isEmpty {
                errorCard(error, title: "Host error")
            } else if let error = hostView.host.lastError, !error.isEmpty, hostView.phase == .error {
                errorCard(error, title: "Last error")
            }
        }
    }

    @ViewBuilder
    private func urlCard(_ hostView: HostView) -> some View {
        let url = hostView.status.url
        HStack(spacing: 10) {
            Image(systemName: url == nil ? "link.badge.plus" : "lock.fill")
                .foregroundStyle(url == nil ? Color.secondary : Color.green)
            VStack(alignment: .leading, spacing: 2) {
                if let url {
                    Text(url)
                        .font(.system(.body, design: .monospaced))
                        .textSelection(.enabled)
                } else {
                    Text(model.urlPreview(for: hostView.host.name))
                        .font(.system(.body, design: .monospaced))
                        .foregroundStyle(.secondary)
                    if let note = model.urlPreviewNote {
                        Text(note)
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                }
            }
            Spacer()
            if let url {
                Button {
                    copyToPasteboard(url)
                } label: {
                    Image(systemName: "doc.on.doc")
                }
                .help("Copy URL")

                Button {
                    if let u = URL(string: url) { NSWorkspace.shared.open(u) }
                } label: {
                    Image(systemName: "arrow.up.right.square")
                }
                .help("Open URL")

                Button {
                    QRHoverPreview.shared.hide()
                    showQR = true
                } label: {
                    Image(systemName: "qrcode")
                }
                .accessibilityLabel("Show QR code")
                .onHover { hovering in
                    if hovering {
                        QRHoverPreview.shared.show(urlString: url)
                    } else {
                        QRHoverPreview.shared.hide()
                    }
                }
            }
        }
        .buttonStyle(.borderless)
        .padding(12)
        .background(.background.secondary, in: RoundedRectangle(cornerRadius: 10))
        .overlay {
            RoundedRectangle(cornerRadius: 10)
                .strokeBorder(.separator.opacity(0.55), lineWidth: 1)
        }
    }

    @ViewBuilder
    private func actionButtons(_ hostView: HostView) -> some View {
        HStack(spacing: 8) {
            if hostView.phase.isRunning {
                Button {
                    perform { try await model.stopHost(name) }
                } label: {
                    Label("Stop", systemImage: "stop.fill")
                }
                .disabled(working || hostView.phase.isBusy)
            } else {
                Button {
                    perform { try await model.startHost(name) }
                } label: {
                    Label("Start", systemImage: "play.fill")
                }
                .disabled(working || hostView.phase.isBusy)
            }

            Button {
                showEdit = true
            } label: {
                Label("Edit", systemImage: "pencil")
            }
            .disabled(working)

            Menu {
                Button("Remove Host…", role: .destructive) {
                    showRemoveConfirmation = true
                }
                Button("Forget Identity…", role: .destructive) {
                    showForgetConfirmation = true
                }
            } label: {
                Image(systemName: "ellipsis.circle")
            }
            .menuStyle(.borderlessButton)
            .fixedSize()
            .help("More actions")
        }
    }

    @ViewBuilder
    private func overview(_ hostView: HostView) -> some View {
        VStack(alignment: .leading, spacing: 18) {
            Grid(alignment: .leading, horizontalSpacing: 18, verticalSpacing: 10) {
                GridRow {
                    Text("Upstream").foregroundStyle(.secondary)
                    Text(hostView.host.upstream)
                        .textSelection(.enabled)
                }
                GridRow {
                    Text("Desired state").foregroundStyle(.secondary)
                    Text(hostView.host.desiredRunning ? "Running" : "Stopped")
                }
                GridRow {
                    Text("HTTP redirect").foregroundStyle(.secondary)
                    Text(hostView.host.httpRedirect ? "On" : "Off")
                }
                GridRow {
                    Text("Upstream TLS").foregroundStyle(.secondary)
                    Text(hostView.host.upstreamInsecure ? "Verification disabled" : "Verified")
                }
                GridRow {
                    Text("Started").foregroundStyle(.secondary)
                    Text(DateText.absolute(hostView.status.startedAt))
                }
                GridRow {
                    Text("Certificate").foregroundStyle(.secondary)
                    if let certExpiry = hostView.status.certExpiry {
                        VStack(alignment: .leading, spacing: 2) {
                            Text("Expires \(DateText.absolute(certExpiry))")
                            Text(DateText.relative(certExpiry))
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                    } else {
                        Text("—")
                    }
                }
                GridRow {
                    Text("Cert cache").foregroundStyle(.secondary)
                    Text(hostView.status.certCached == true ? "Cached" : "Not cached")
                }
                if let ips = hostView.status.ips, !ips.isEmpty {
                    GridRow {
                        Text("Tailnet IPs").foregroundStyle(.secondary)
                        Text(ips.joined(separator: ", "))
                            .font(.system(.caption, design: .monospaced))
                            .textSelection(.enabled)
                    }
                }
            }
            .tailgateCard()

            VStack(alignment: .leading, spacing: 12) {
                AccessEditor(policy: $accessDraft, onCommit: commitAccess, title: "Access")
                Text("Changes apply immediately while the host is running.")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
            .tailgateCard()

            if hostView.phase == .error, let error = hostView.status.error, !error.isEmpty {
                errorCard(error, title: "Error")
            }
        }
    }

    private func errorCard(_ message: String, title: String) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Label(title, systemImage: "exclamationmark.triangle.fill")
                .font(.headline)
                .foregroundStyle(.red)
            Text(message)
                .font(.callout)
                .textSelection(.enabled)
                .fixedSize(horizontal: false, vertical: true)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(14)
        .background(Color.red.opacity(0.09), in: RoundedRectangle(cornerRadius: 10))
        .overlay {
            RoundedRectangle(cornerRadius: 10)
                .strokeBorder(Color.red.opacity(0.25), lineWidth: 1)
        }
    }

    private func commitAccess(_ policy: AccessPolicy) {
        accessCommitTask?.cancel()
        accessCommitTask = Task { @MainActor in
            try? await Task.sleep(for: .milliseconds(450))
            guard !Task.isCancelled else { return }
            let normalized = policy.normalized()
            guard normalized.isValid else { return }
            do {
                try await model.setAccess(name, policy: normalized)
            } catch {
                model.report(error)
            }
        }
    }

    private func copyToPasteboard(_ string: String) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(string, forType: .string)
    }

    private func perform(_ operation: @escaping @MainActor () async throws -> Void) {
        working = true
        Task { @MainActor in
            defer { working = false }
            do {
                try await operation()
            } catch {
                model.report(error)
            }
        }
    }
}

struct QRCodeSheet: View {
    @Environment(\.dismiss) private var dismiss
    let urlString: String

    var body: some View {
        VStack(spacing: 16) {
            Text("Open on another device")
                .font(.title3.weight(.semibold))
            Text(urlString)
                .font(.system(.caption, design: .monospaced))
                .textSelection(.enabled)
                .multilineTextAlignment(.center)
            if let image = Self.qrImage(for: urlString) {
                Image(nsImage: image)
                    .interpolation(.none)
                    .resizable()
                    .scaledToFit()
                    .frame(width: 260, height: 260)
                    .padding(12)
                    .background(.white, in: RoundedRectangle(cornerRadius: 12))
            } else {
                Text("Could not generate a QR code.")
                    .foregroundStyle(.secondary)
            }
            HStack {
                Button("Copy URL") {
                    NSPasteboard.general.clearContents()
                    NSPasteboard.general.setString(urlString, forType: .string)
                }
                Button("Done") { dismiss() }
                    .keyboardShortcut(.defaultAction)
            }
        }
        .padding(24)
        .frame(width: 360)
    }

    static func qrImage(for string: String) -> NSImage? {
        guard let filter = CIFilter(name: "CIQRCodeGenerator") else { return nil }
        filter.setValue(Data(string.utf8), forKey: "inputMessage")
        filter.setValue("M", forKey: "inputCorrectionLevel")
        guard let output = filter.outputImage else { return nil }
        let transformed = output.transformed(by: CGAffineTransform(scaleX: 12, y: 12))
        let rep = NSCIImageRep(ciImage: transformed)
        let image = NSImage(size: rep.size)
        image.addRepresentation(rep)
        return image
    }
}
