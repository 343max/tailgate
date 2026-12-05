import SwiftUI

struct DaemonStatusView: View {
    @Environment(AppModel.self) private var model
    @State private var showDetails = false

    private var color: Color {
        switch model.daemonState {
        case .ready:
            return .green
        case .starting:
            return .orange
        case .unavailable:
            return .red
        }
    }

    private var stateTitle: String {
        switch model.daemonState {
        case .ready:
            return "Ready"
        case .starting:
            return "Starting"
        case .unavailable:
            return "Unavailable"
        }
    }

    var body: some View {
        HStack(spacing: 6) {
            Circle()
                .fill(color)
                .frame(width: 8, height: 8)
            Text("daemon")
                .font(.caption)
                .foregroundStyle(.secondary)
        }
        .padding(.horizontal, 8)
        .padding(.vertical, 4)
        .background(.background.secondary, in: Capsule())
        .overlay {
            Capsule()
                .strokeBorder(.separator.opacity(0.55), lineWidth: 1)
        }
        .contentShape(Capsule())
        .onHover { hovering in
            showDetails = hovering
        }
        .popover(isPresented: $showDetails, arrowEdge: .bottom) {
            details
        }
        .help("Tailgate daemon: \(stateTitle)")
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Tailgate daemon status: \(stateTitle)")
    }

    private var details: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 8) {
                Circle().fill(color).frame(width: 9, height: 9)
                Text(stateTitle)
                    .font(.headline)
                Spacer()
            }

            if case .unavailable(let message) = model.daemonState {
                Text(message)
                    .font(.caption)
                    .foregroundStyle(.red)
                    .fixedSize(horizontal: false, vertical: true)
                Button("Restart Daemon") {
                    Task { await model.restartDaemon() }
                }
                .buttonStyle(.borderedProminent)
                .controlSize(.small)
            } else {
                Grid(alignment: .leading, horizontalSpacing: 14, verticalSpacing: 6) {
                    GridRow {
                        Text("Version").foregroundStyle(.secondary)
                        Text(model.daemonVersion)
                    }
                    GridRow {
                        Text("Protocol").foregroundStyle(.secondary)
                        Text("1")
                    }
                    GridRow {
                        Text("PID").foregroundStyle(.secondary)
                        Text("\(model.daemonPid)")
                    }
                    if !model.daemonOwner.isEmpty {
                        GridRow {
                            Text("Owner").foregroundStyle(.secondary)
                            Text(model.daemonOwner)
                        }
                    }
                    if let startedAt = model.daemonStartedAt {
                        GridRow {
                            Text("Started").foregroundStyle(.secondary)
                            Text(DateText.absolute(startedAt))
                        }
                    }
                }
                .font(.caption)

                if !model.warnings.isEmpty {
                    Divider()
                    Label("\(model.warnings.count) warning\(model.warnings.count == 1 ? "" : "s")", systemImage: "exclamationmark.triangle")
                        .font(.caption)
                        .foregroundStyle(.orange)
                }
            }
        }
        .padding(14)
        .frame(width: 260)
    }
}
