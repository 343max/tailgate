import AppKit
import SwiftUI

private enum KeyProvider: String, CaseIterable, Identifiable {
    case tailscale
    case headscale

    var id: String { rawValue }
    var title: String {
        switch self {
        case .tailscale: "Tailscale"
        case .headscale: "Self-hosted headscale"
        }
    }
}

struct KeySetupCard: View {
    @Environment(AppModel.self) private var model
    var onSaved: (() -> Void)?

    @State private var keyInput = ""
    @State private var controlURLInput = ""
    @State private var editing = false
    @State private var saving = false
    @State private var error: String?
    @State private var showRemoveConfirmation = false
    @State private var showHowTo = true
    @State private var provider: KeyProvider = .tailscale

    private var showForm: Bool {
        !model.keyPresent || editing
    }

    private var trimmedKey: String {
        keyInput.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    /// Unknown prefixes and `hskey-` both use headscale, which has no
    /// built-in default control plane. Tailscale keys do.
    private var needsHeadscaleControlURL: Bool {
        !trimmedKey.isEmpty && !trimmedKey.hasPrefix("tskey-auth-")
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            if showForm {
                form
            } else {
                configured
            }

            Button {
                withAnimation(.easeInOut(duration: 0.15)) {
                    showHowTo.toggle()
                }
            } label: {
                HStack(spacing: 8) {
                    Image(systemName: showHowTo ? "chevron.down" : "chevron.right")
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(.secondary)
                    Text("How to create this key")
                        .font(.callout.weight(.medium))
                    Spacer()
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel("How to create this key")
            .accessibilityValue(showHowTo ? "expanded" : "collapsed")

            if showHowTo {
                howTo
                    .padding(.top, 8)
            }
        }
        .onAppear {
            if controlURLInput.isEmpty, model.tailnet.provider == "headscale" {
                controlURLInput = model.tailnet.controlURL
            }
            if model.tailnet.provider == "headscale" {
                provider = .headscale
            }
        }
        .onChange(of: keyInput) { _, newValue in
            let trimmed = newValue.trimmingCharacters(in: .whitespacesAndNewlines)
            if trimmed.hasPrefix("hskey-") {
                provider = .headscale
            } else if trimmed.hasPrefix("tskey-auth-") {
                provider = .tailscale
            }
        }
        .alert("Remove auth key?", isPresented: $showRemoveConfirmation) {
            Button("Remove Key", role: .destructive) {
                removeKey()
            }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text("The key is deleted from the Keychain. The discovered tailnet profile and URLs stay, and saved hosts stop being able to register until a key is added again.")
        }
    }

    @ViewBuilder
    private var form: some View {
        VStack(alignment: .leading, spacing: 10) {
            SecureField("Paste your personal reusable auth key", text: $keyInput)
                .textFieldStyle(.roundedBorder)
                .onSubmit { saveKey() }

            VStack(alignment: .leading, spacing: 4) {
                Text("Control server URL (headscale)")
                    .font(.callout)
                TextField(
                    "Control server URL (headscale)",
                    text: $controlURLInput,
                    prompt: Text("Leave empty for Tailscale")
                )
                .textFieldStyle(.roundedBorder)
                .onSubmit { saveKey() }
                Text("Only needed for headscale, e.g. https://headscale.example.com. Leave empty to use the default Tailscale control plane.")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }

            HStack(spacing: 8) {
                Button {
                    saveKey()
                } label: {
                    if saving {
                        ProgressView().controlSize(.small)
                    } else {
                        Text(model.keyPresent ? "Save Replacement" : "Save Key")
                    }
                }
                .buttonStyle(.borderedProminent)
                .disabled(trimmedKey.isEmpty || saving)

                if model.keyPresent {
                    Button("Cancel") {
                        editing = false
                        keyInput = ""
                        error = nil
                    }
                    Spacer()
                    Button("Remove Key", role: .destructive) {
                        showRemoveConfirmation = true
                    }
                }
            }

            if let error {
                Label(error, systemImage: "exclamationmark.triangle.fill")
                    .font(.caption)
                    .foregroundStyle(.red)
                    .fixedSize(horizontal: false, vertical: true)
            }

            if model.keyPresent && editing {
                Text("Replacing the key affects the next registration. Existing nodes keep running with their current identity.")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
        }
    }

    @ViewBuilder
    private var configured: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 10) {
                Image(systemName: "key.horizontal.fill")
                    .foregroundStyle(.secondary)
                VStack(alignment: .leading, spacing: 2) {
                    Text(model.keyMasked ?? "Auth key stored")
                        .font(.system(.body, design: .monospaced))
                        .textSelection(.enabled)
                    Text(model.tailnet.providerTitle)
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
                Spacer()
                Button("Replace Key") {
                    editing = true
                    keyInput = ""
                    controlURLInput = model.tailnet.provider == "headscale" ? model.tailnet.controlURL : ""
                    error = nil
                }
                Button("Remove Key", role: .destructive) {
                    showRemoveConfirmation = true
                }
            }

            if model.keyNeedsVerification {
                Label("Format looks fine — not verified yet.", systemImage: "clock.badge.questionmark")
                    .font(.callout)
                    .foregroundStyle(.orange)
                Text("Verification happens on the first real host registration. The tailnet profile appears once the control plane accepts the key.")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            } else if model.tailnet.isVerified {
                Label("Key verified with \(model.tailnet.providerTitle).", systemImage: "checkmark.seal.fill")
                    .font(.callout)
                    .foregroundStyle(.green)
            }

            if let keyError = model.keyError, !keyError.isEmpty {
                Label(keyError, systemImage: "exclamationmark.triangle.fill")
                    .font(.caption)
                    .foregroundStyle(.red)
            }
        }
    }

    @ViewBuilder
    private var howTo: some View {
        VStack(alignment: .leading, spacing: 14) {
            Picker("Provider", selection: $provider) {
                ForEach(KeyProvider.allCases) { provider in
                    Text(provider.title).tag(provider)
                }
            }
            .pickerStyle(.segmented)
            .labelsHidden()

            switch provider {
            case .tailscale:
                VStack(alignment: .leading, spacing: 6) {
                    Text("1. Open the Tailscale admin console → Settings → Keys.")
                    Text("2. Generate an auth key with **Reusable on**, **Ephemeral off**, and **Tags none**.")
                    Text("3. Copy the key beginning with `tskey-auth-…` and paste it here.")
                    Text("Leave the control server URL empty for Tailscale.")
                        .foregroundStyle(.secondary)
                }
            case .headscale:
                VStack(alignment: .leading, spacing: 6) {
                    Text("Create a reusable, non-ephemeral key for your user:")
                    Text("headscale auth keys create <user>")
                        .font(.system(.caption, design: .monospaced))
                        .textSelection(.enabled)
                    Text("Older headscale versions:")
                        .foregroundStyle(.secondary)
                    Text("headscale preauthkeys create --reusable --expiration 1y --user <user>")
                        .font(.system(.caption, design: .monospaced))
                        .textSelection(.enabled)
                    Text("Do not add tags. Paste the `hskey-…` key here and enter your control server URL above.")
                        .foregroundStyle(.secondary)
                }
            }

            Text("Use a personal reusable auth key — not an OAuth client secret or API token.")
                .font(.caption)
                .foregroundStyle(.secondary)
        }
    }

    private func saveKey() {
        guard !trimmedKey.isEmpty else {
            error = "Paste an auth key first."
            return
        }
        let controlURL = controlURLInput.trimmingCharacters(in: .whitespacesAndNewlines)
        if needsHeadscaleControlURL && controlURL.isEmpty {
            error = "A headscale control server URL is required."
            return
        }
        saving = true
        error = nil
        Task { @MainActor in
            defer { saving = false }
            do {
                try await model.saveKey(trimmedKey, controlURL: controlURL)
                keyInput = ""
                editing = false
                onSaved?()
            } catch {
                self.error = error.localizedDescription
            }
        }
    }

    private func removeKey() {
        error = nil
        Task { @MainActor in
            do {
                try await model.removeKey()
            } catch {
                self.error = error.localizedDescription
            }
        }
    }
}
