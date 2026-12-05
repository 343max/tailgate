import SwiftUI

struct OnboardingView: View {
    @Environment(AppModel.self) private var model
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        VStack(spacing: 0) {
            VStack(spacing: 10) {
                Image(systemName: "door.left.hand.open")
                    .font(.system(size: 40, weight: .light))
                    .foregroundStyle(.tint)
                Text("Welcome to Tailgate")
                    .font(.title.weight(.semibold))
                Text("Publish local apps as browser-trusted HTTPS on your tailnet — private by default.")
                    .foregroundStyle(.secondary)
                    .multilineTextAlignment(.center)
                    .frame(maxWidth: 460)
            }
            .padding(.top, 28)
            .padding(.horizontal, 24)

            ScrollView {
                VStack(alignment: .leading, spacing: 18) {
                    if model.keyPresent {
                        VStack(alignment: .leading, spacing: 8) {
                            Label("Auth key configured", systemImage: "checkmark.seal.fill")
                                .font(.headline)
                                .foregroundStyle(.green)
                            Text(model.keyNeedsVerification
                                 ? "Format looks fine — not verified yet. It is verified on the first host registration."
                                 : "Your key is verified.")
                                .font(.callout)
                                .foregroundStyle(.secondary)
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .tailgateCard()
                    } else {
                        VStack(alignment: .leading, spacing: 10) {
                            Text("Add a personal reusable auth key")
                                .font(.headline)
                            Text("Tailgate stores the key in the macOS Keychain. It is checked locally for format now and verified by the control plane when the first host registers.")
                                .font(.callout)
                                .foregroundStyle(.secondary)
                                .fixedSize(horizontal: false, vertical: true)
                            KeySetupCard {
                                dismiss()
                            }
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .tailgateCard()
                    }

                    if !model.keyPresent {
                        Text("You can skip this and add a key later in Settings. Saved hosts get a pending badge until the tailnet is verified.")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                .padding(24)
            }

            Divider()

            HStack {
                if !model.keyPresent {
                    Button("Skip for Now") {
                        model.skipOnboarding()
                        dismiss()
                    }
                }
                Spacer()
                if model.keyPresent {
                    Button("Continue") {
                        model.skipOnboarding()
                        dismiss()
                    }
                    .keyboardShortcut(.defaultAction)
                    .buttonStyle(.borderedProminent)
                }
            }
            .padding(16)
        }
        .frame(width: 640, height: 700)
        .onAppear {
            NSApp.setActivationPolicy(.regular)
            NSApp.activate()
        }
    }
}
