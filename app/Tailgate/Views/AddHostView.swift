import AppKit
import SwiftUI

struct AddHostView: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss

    let editingHost: HostView?

    @State private var name: String
    @State private var upstream: String
    @State private var access: AccessPolicy
    @State private var httpRedirect: Bool
    @State private var upstreamInsecure: Bool
    @State private var isSubmitting = false
    @State private var error: String?

    init(host: HostView? = nil) {
        editingHost = host
        _name = State(initialValue: host?.host.name ?? "")
        _upstream = State(initialValue: host?.host.upstream ?? "")
        _access = State(initialValue: host?.host.access ?? AccessPolicy(mode: .me))
        _httpRedirect = State(initialValue: host?.host.httpRedirect ?? true)
        _upstreamInsecure = State(initialValue: host?.host.upstreamInsecure ?? false)
    }

    private var isEditing: Bool { editingHost != nil }
    private var nameChanged: Bool { isEditing && name != editingHost?.host.name }

    var body: some View {
        VStack(spacing: 0) {
            VStack(alignment: .leading, spacing: 4) {
                Text(isEditing ? "Edit Host" : "Add Host")
                    .font(.title2.weight(.semibold))
                Text(isEditing ? "Update this host. Changes to a running host restart it." : "Publish a local upstream as HTTPS on your tailnet.")
                    .foregroundStyle(.secondary)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(20)

            Divider()

            ScrollView {
                VStack(alignment: .leading, spacing: 18) {
                    fieldGroup("Host") {
                        VStack(alignment: .leading, spacing: 6) {
                            TextField("Name", text: $name)
                                .textFieldStyle(.roundedBorder)
                                .onChange(of: name) { _, newValue in
                                    let cleaned = newValue.lowercased()
                                    if cleaned != newValue {
                                        name = String(cleaned.prefix(40))
                                    }
                                }
                            Text("Lowercase letters, digits and hyphens. This becomes the MagicDNS name.")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                            if nameChanged {
                                Label("Renaming creates a new node and URL. The old node stays registered.", systemImage: "exclamationmark.triangle")
                                    .font(.caption)
                                    .foregroundStyle(.orange)
                                    .fixedSize(horizontal: false, vertical: true)
                            }
                        }

                        VStack(alignment: .leading, spacing: 6) {
                            TextField("Upstream", text: $upstream)
                                .textFieldStyle(.roundedBorder)
                            Text("A port (5173) means localhost:5173; or use host:port or an http(s) URL.")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }

                        HStack(spacing: 6) {
                            Image(systemName: "link")
                                .foregroundStyle(.secondary)
                            Text(model.urlPreview(for: name.isEmpty ? "<name>" : name))
                                .font(.system(.caption, design: .monospaced))
                                .textSelection(.enabled)
                            if let note = model.urlPreviewNote {
                                Text("— \(note)")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                            }
                            Spacer(minLength: 8)
                            Button {
                                copyURLPreview()
                            } label: {
                                Image(systemName: "doc.on.doc")
                            }
                            .buttonStyle(.borderless)
                            .disabled(!AppModel.isValidName(name))
                            .help("Copy URL")
                        }
                    }

                    fieldGroup("Access") {
                        AccessEditor(policy: $access, title: "")
                    }

                    fieldGroup("Advanced") {
                        VStack(alignment: .leading, spacing: 10) {
                            Toggle("Redirect HTTP to HTTPS", isOn: $httpRedirect)
                            Text("Listen on port 80 as well and redirect to the HTTPS URL.")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                            Divider()
                            Toggle("Allow insecure upstream TLS", isOn: $upstreamInsecure)
                            Text("Skip certificate verification when the upstream is an https:// URL.")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                    }

                    if let error {
                        Label(error, systemImage: "exclamationmark.triangle.fill")
                            .font(.callout)
                            .foregroundStyle(.red)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                .padding(20)
            }

            Divider()

            HStack {
                Spacer()
                Button("Cancel") { dismiss() }
                    .keyboardShortcut(.cancelAction)
                Button {
                    submit()
                } label: {
                    if isSubmitting {
                        ProgressView().controlSize(.small)
                    } else {
                        Text(isEditing ? "Save Changes" : "Add & Start")
                    }
                }
                .keyboardShortcut(.defaultAction)
                .buttonStyle(.borderedProminent)
                .disabled(!isValid || isSubmitting)
            }
            .padding(16)
        }
        .frame(width: 580, height: 660)
    }

    private var isValid: Bool {
        AppModel.isValidName(name)
            && !upstream.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            && access.isValid
    }

    @ViewBuilder
    private func fieldGroup<Content: View>(
        _ title: String,
        @ViewBuilder content: () -> Content
    ) -> some View {
        VStack(alignment: .leading, spacing: 12) {
            Text(title)
                .font(.headline)
            content()
        }
        .padding(14)
        .background(.background.secondary, in: RoundedRectangle(cornerRadius: 10))
    }

    private func copyURLPreview() {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(model.urlPreview(for: name), forType: .string)
    }

    private func submit() {
        guard isValid else { return }
        isSubmitting = true
        error = nil
        Task { @MainActor in
            do {
                if let editingHost {
                    try await model.updateHost(
                        originalName: editingHost.host.name,
                        name: name,
                        upstream: upstream,
                        access: access,
                        httpRedirect: httpRedirect,
                        upstreamInsecure: upstreamInsecure
                    )
                } else {
                    try await model.addHost(
                        name: name,
                        upstream: upstream,
                        access: access,
                        httpRedirect: httpRedirect,
                        upstreamInsecure: upstreamInsecure
                    )
                }
                dismiss()
            } catch {
                self.error = error.localizedDescription
                isSubmitting = false
            }
        }
    }
}
