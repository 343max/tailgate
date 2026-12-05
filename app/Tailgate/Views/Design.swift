import SwiftUI

extension Phase {
    var color: Color {
        switch self {
        case .running: .green
        case .stopped: .secondary
        case .queued: .orange
        case .starting, .registering, .certifying: .blue
        case .stopping: .orange
        case .error: .red
        case .unknown: .gray
        }
    }

    var symbol: String {
        switch self {
        case .running: "checkmark.circle.fill"
        case .stopped: "pause.circle"
        case .queued: "clock"
        case .starting: "arrow.triangle.2.circlepath"
        case .registering: "person.badge.key"
        case .certifying: "lock.shield"
        case .stopping: "stop.circle"
        case .error: "exclamationmark.triangle.fill"
        case .unknown: "questionmark.circle"
        }
    }
}

extension AccessMode {
    var symbol: String {
        switch self {
        case .me: "person.fill"
        case .users: "person.2.fill"
        case .everyone: "globe"
        }
    }
}

extension View {
    func tailgateCard(padding: CGFloat = 16) -> some View {
        self
            .padding(padding)
            .background(.background.secondary, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
            .overlay {
                RoundedRectangle(cornerRadius: 12, style: .continuous)
                    .strokeBorder(.separator.opacity(0.55), lineWidth: 1)
            }
    }
}

struct PhaseBadge: View {
    let phase: Phase
    var compact = false

    var body: some View {
        HStack(spacing: 5) {
            Circle()
                .fill(phase.color)
                .frame(width: compact ? 6 : 8, height: compact ? 6 : 8)
            Text(phase.title)
                .font(compact ? .caption2 : .caption)
                .foregroundStyle(.secondary)
        }
    }
}

struct StatusDot: View {
    let phase: Phase
    var size: CGFloat = 8

    var body: some View {
        Circle()
            .fill(phase.color)
            .frame(width: size, height: size)
            .accessibilityLabel(phase.title)
    }
}

/// Formats a Go-supplied date for display; relative dates read better for
/// certificates, absolute dates for "verified at".
enum DateText {
    static func absolute(_ date: Date?) -> String {
        guard let date else { return "—" }
        return date.formatted(date: .abbreviated, time: .shortened)
    }

    static func relative(_ date: Date?) -> String {
        guard let date else { return "—" }
        return date.formatted(.relative(presentation: .named))
    }
}
