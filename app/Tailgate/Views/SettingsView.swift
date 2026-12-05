import AppKit
import SwiftUI

struct SettingsView: View {
    @Environment(AppModel.self) private var model

    @State private var launchAtLogin = false
    @State private var launchError: String?
    @State private var showKeychainHelp = false
    @State private var cliCommandCopied = false

    private var appVersion: String {
        let short = Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "0.1.0"
        let build = Bundle.main.object(forInfoDictionaryKey: "CFBundleVersion") as? String ?? "1"
        return "\(short) (\(build))"
    }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 18) {
                Text("Settings")
                    .font(.title.weight(.semibold))

                section("Auth key") {
                    KeySetupCard()
                }

                section("Tailnet profile") {
                    profile
                }

                section("Command-line tool") {
                    Text("To use the tailgate CLI, cd into a folder that is in your $PATH and run:")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)

                    HStack(spacing: 8) {
                        Text(CLIInstallCommand.make(helperPath: CLIInstallCommand.helperPath()))
                            .font(.system(.caption, design: .monospaced))
                            .textSelection(.enabled)
                        Spacer(minLength: 8)
                        Button {
                            copyCLIInstallCommand()
                        } label: {
                            Image(systemName: cliCommandCopied ? "checkmark" : "doc.on.doc")
                        }
                        .buttonStyle(.borderless)
                        .help(cliCommandCopied ? "Copied" : "Copy command")
                    }
                    .padding(10)
                    .background(.background.secondary, in: RoundedRectangle(cornerRadius: 8))

                    if CLIInstallCommand.isTranslocated() {
                        Label("Move Tailgate.app to /Applications before running this. The current path is temporary and the link would stop working.", systemImage: "exclamationmark.triangle")
                            .font(.caption)
                            .foregroundStyle(.orange)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }

                section("General") {
                    Toggle("Launch Tailgate at login", isOn: launchAtLoginBinding)
                    if LaunchAtLogin.shared.requiresApproval {
                        Text("Login item registration needs approval in System Settings › General › Login Items.")
                            .font(.caption)
                            .foregroundStyle(.orange)
                    }
                    if let launchError {
                        Text(launchError)
                            .font(.caption)
                            .foregroundStyle(.red)
                    }

                    Divider()

                    HStack(alignment: .firstTextBaseline) {
                        VStack(alignment: .leading, spacing: 2) {
                            Text("Logs folder")
                            Text(DaemonPaths.baseDirectory.path)
                                .font(.system(.caption, design: .monospaced))
                                .foregroundStyle(.secondary)
                                .textSelection(.enabled)
                        }
                        Spacer()
                        Button("Show in Finder") {
                            revealLogs()
                        }
                    }

                    Divider()

                    Grid(alignment: .leading, horizontalSpacing: 16, verticalSpacing: 6) {
                        GridRow {
                            Text("App").foregroundStyle(.secondary)
                            Text("Tailgate \(appVersion)")
                        }
                        GridRow {
                            Text("Daemon").foregroundStyle(.secondary)
                            Text("\(model.daemonVersion) (protocol 1)")
                        }
                        GridRow {
                            Text("Bundle").foregroundStyle(.secondary)
                            Text("de.343max.tailgate")
                                .font(.system(.caption, design: .monospaced))
                        }
                    }
                }

                section("Keychain") {
                    Text("If the daemon reports a Keychain error, allow Tailgate.app to read its item in Keychain Access. If the key cannot be read, choose Replace Key and paste it again.")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                    HStack {
                        Button("Repair Keychain Access") {
                            showKeychainHelp = true
                        }
                        .disabled(!model.keyPresent)
                        if !model.keyPresent {
                            Text("Add a key first.")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                    }
                    if showKeychainHelp {
                        VStack(alignment: .leading, spacing: 4) {
                            Text("Open Keychain Access, search for “de.343max.tailgate”, and choose Always Allow for Tailgate.app. If the key is gone, use Replace Key above.")
                                .font(.caption)
                            Button("Open Keychain Access") {
                                openKeychainAccess()
                            }
                            .controlSize(.small)
                        }
                        .padding(10)
                        .background(.background.secondary, in: RoundedRectangle(cornerRadius: 8))
                    }
                }

                if !model.warnings.isEmpty {
                    section("Warnings") {
                        ForEach(model.warnings, id: \.self) { warning in
                            Label(warning, systemImage: "exclamationmark.triangle")
                                .font(.caption)
                                .foregroundStyle(.orange)
                        }
                    }
                }
            }
            .padding(24)
            .frame(maxWidth: 640, alignment: .leading)
        }
        .frame(width: 660, height: 720)
        .onAppear {
            LaunchAtLogin.shared.refresh()
            launchAtLogin = LaunchAtLogin.shared.isEnabled
            launchError = LaunchAtLogin.shared.error
        }
    }

    private var launchAtLoginBinding: Binding<Bool> {
        Binding(
            get: { launchAtLogin },
            set: { newValue in
                launchAtLogin = newValue
                Task { @MainActor in
                    await LaunchAtLogin.shared.setEnabled(newValue)
                    launchAtLogin = LaunchAtLogin.shared.isEnabled
                    launchError = LaunchAtLogin.shared.error
                }
            }
        )
    }

    @ViewBuilder
    private var profile: some View {
        if !model.keyPresent && !model.tailnet.isVerified {
            VStack(alignment: .leading, spacing: 4) {
                Text("No tailnet yet")
                    .font(.callout)
                Text("Add an auth key to discover your tailnet. Hosts can be saved before that; their URLs appear after the first successful start.")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
        } else {
            VStack(alignment: .leading, spacing: 12) {
                HStack(spacing: 12) {
                    avatar
                    VStack(alignment: .leading, spacing: 2) {
                        Text(model.tailnet.displayName)
                            .font(.headline)
                        if let login = model.tailnet.userLogin, !login.isEmpty {
                            Text(login)
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                        Text(model.tailnet.providerTitle)
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                    Spacer()
                    if model.tailnet.isVerified {
                        Label("Verified", systemImage: "checkmark.seal.fill")
                            .font(.caption)
                            .foregroundStyle(.green)
                    } else {
                        Label("Not verified yet", systemImage: "clock.badge.questionmark")
                            .font(.caption)
                            .foregroundStyle(.orange)
                    }
                }

                Grid(alignment: .leading, horizontalSpacing: 16, verticalSpacing: 7) {
                    GridRow {
                        Text("Tailnet").foregroundStyle(.secondary)
                        Text(model.tailnet.name?.isEmpty == false ? model.tailnet.name! : "—")
                    }
                    GridRow {
                        Text("MagicDNS").foregroundStyle(.secondary)
                        if let suffix = model.tailnet.magicDNSSuffix, !suffix.isEmpty {
                            Text("\(suffix)\(model.tailnet.magicDNSEnabled == true ? "" : " (disabled)")")
                                .font(.system(.caption, design: .monospaced))
                        } else {
                            Text("Not known yet")
                        }
                    }
                    GridRow {
                        Text("Control").foregroundStyle(.secondary)
                        Text(model.tailnet.controlURL.isEmpty ? "—" : model.tailnet.controlURL)
                            .font(.system(.caption, design: .monospaced))
                            .textSelection(.enabled)
                    }
                    GridRow {
                        Text("Key").foregroundStyle(.secondary)
                        Text(model.keyMasked ?? model.tailnet.keyMasked ?? "—")
                            .font(.system(.caption, design: .monospaced))
                    }
                    GridRow {
                        Text("Verified").foregroundStyle(.secondary)
                        Text(DateText.absolute(model.tailnet.verifiedAt))
                    }
                }

                if model.keyNeedsVerification {
                    Label("Format looks fine — not verified yet. The profile is filled in at the first host registration.", systemImage: "clock.badge.questionmark")
                        .font(.caption)
                        .foregroundStyle(.orange)
                        .fixedSize(horizontal: false, vertical: true)
                }

                if let error = model.tailnet.lastError, !error.isEmpty {
                    Label(error, systemImage: "exclamationmark.triangle.fill")
                        .font(.caption)
                        .foregroundStyle(.red)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
        }
    }

    @ViewBuilder
    private var avatar: some View {
        if let raw = model.tailnet.userAvatarURL, let url = URL(string: raw), !raw.isEmpty {
            AsyncImage(url: url) { image in
                image.resizable().scaledToFill()
            } placeholder: {
                Image(systemName: "person.crop.circle.fill")
                    .resizable()
                    .foregroundStyle(.secondary)
            }
            .frame(width: 44, height: 44)
            .clipShape(Circle())
        } else {
            Image(systemName: "person.crop.circle.fill")
                .resizable()
                .foregroundStyle(.secondary)
                .frame(width: 44, height: 44)
        }
    }

    @ViewBuilder
    private func section<Content: View>(
        _ title: String,
        @ViewBuilder content: () -> Content
    ) -> some View {
        VStack(alignment: .leading, spacing: 12) {
            Text(title)
                .font(.headline)
            content()
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .tailgateCard()
    }

    private func revealLogs() {
        let log = DaemonPaths.logURL
        if FileManager.default.fileExists(atPath: log.path) {
            NSWorkspace.shared.activateFileViewerSelecting([log])
        } else {
            NSWorkspace.shared.open(DaemonPaths.baseDirectory)
        }
    }

    private func copyCLIInstallCommand() {
        let command = CLIInstallCommand.make(helperPath: CLIInstallCommand.helperPath())
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(command, forType: .string)
        cliCommandCopied = true
        Task { @MainActor in
            try? await Task.sleep(for: .seconds(1.5))
            cliCommandCopied = false
        }
    }

    private func openKeychainAccess() {
        let url = URL(fileURLWithPath: "/System/Applications/Utilities/Keychain Access.app")
        NSWorkspace.shared.openApplication(at: url, configuration: NSWorkspace.OpenConfiguration())
    }
}
