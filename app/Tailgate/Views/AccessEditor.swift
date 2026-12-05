import SwiftUI

struct AccessEditor: View {
    @Binding var policy: AccessPolicy
    var onCommit: ((AccessPolicy) -> Void)?
    var isDisabled = false
    var title = "Access"

    @State private var usersText: String

    init(
        policy: Binding<AccessPolicy>,
        onCommit: ((AccessPolicy) -> Void)? = nil,
        isDisabled: Bool = false,
        title: String = "Access"
    ) {
        _policy = policy
        self.onCommit = onCommit
        self.isDisabled = isDisabled
        self.title = title
        _usersText = State(initialValue: policy.wrappedValue.users.joined(separator: ", "))
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            if !title.isEmpty {
                Text(title)
                    .font(.headline)
            }
            Picker(title, selection: modeBinding) {
                ForEach(AccessMode.allCases) { mode in
                    Label(mode.shortTitle, systemImage: mode.symbol)
                        .tag(mode)
                }
            }
            .pickerStyle(.menu)
            .labelsHidden()
            .disabled(isDisabled)

            Text(policy.mode.detail)
                .font(.caption)
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)

            if policy.mode == .users {
                TextField("logins, comma separated", text: $usersText)
                    .textFieldStyle(.roundedBorder)
                    .disabled(isDisabled)
                    .onSubmit { commitIfValid() }
                if parsedUsers.isEmpty {
                    Label("At least one login is required.", systemImage: "exclamationmark.triangle")
                        .font(.caption)
                        .foregroundStyle(.orange)
                } else {
                    Text("Logins are matched case-insensitively. Example: max@example.com, anna@example.com")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
            }
        }
        .onChange(of: usersText) { _, _ in
            guard policy.mode == .users else { return }
            let parsed = parsedUsers
            if policy.users != parsed {
                policy = AccessPolicy(mode: .users, users: parsed)
            }
            if !parsed.isEmpty {
                onCommit?(AccessPolicy(mode: .users, users: parsed))
            }
        }
        .onChange(of: policy) { _, newValue in
            guard newValue.mode == .users else { return }
            let parsed = parsedUsers
            if parsed != newValue.users {
                usersText = newValue.users.joined(separator: ", ")
            }
        }
    }

    private var modeBinding: Binding<AccessMode> {
        Binding(
            get: { policy.mode },
            set: { newMode in
                let parsed = parsedUsers
                let newPolicy = newMode == .users
                    ? AccessPolicy(mode: .users, users: parsed)
                    : AccessPolicy(mode: newMode)
                policy = newPolicy
                if newPolicy.isValid {
                    onCommit?(newPolicy)
                }
            }
        )
    }

    private var parsedUsers: [String] {
        usersText
            .split(separator: ",", omittingEmptySubsequences: false)
            .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty }
    }

    private func commitIfValid() {
        let normalized = policy.normalized()
        guard normalized.isValid else { return }
        onCommit?(normalized)
    }
}
