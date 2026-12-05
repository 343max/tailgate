import AppKit
import SwiftUI

/// A floating QR code window shown from the menu bar. It is a regular app
/// window so the Dock icon appears while it is open, just like the dashboard.
@MainActor
final class QRCodePreview {
    static let shared = QRCodePreview()

    private var window: NSWindow?

    private init() {}

    func show(urlString: String) {
        NSApp.setActivationPolicy(.regular)

        let window = self.window ?? makeWindow()
        self.window = window

        let content = QRCodePreviewView(urlString: urlString) { [weak self] in
            self?.hide()
        }
        let hosting = NSHostingView(rootView: content)
        hosting.setFrameSize(hosting.fittingSize)
        window.contentView = hosting
        window.setContentSize(hosting.fittingSize)
        window.center()
        window.makeKeyAndOrderFront(nil)
        NSApp.activate()

        // The status-item menu is still tracking while its action runs, so
        // activation-policy changes and activation are ignored. Retry after
        // the menu has closed and the app can come forward again.
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.25) { [weak self] in
            guard let window = self?.window else { return }
            NSApp.setActivationPolicy(.regular)
            NSApp.activate()
            window.makeKeyAndOrderFront(nil)
        }
    }

    func hide() {
        window?.close()
        window = nil
    }

    private func makeWindow() -> NSWindow {
        let window = NSWindow(
            contentRect: NSRect(x: 0, y: 0, width: 340, height: 420),
            styleMask: [.titled, .closable, .miniaturizable],
            backing: .buffered,
            defer: false
        )
        window.title = "QR Code"
        window.isReleasedWhenClosed = false
        window.collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary]
        return window
    }
}

private struct QRCodePreviewView: View {
    let urlString: String
    let onClose: () -> Void

    var body: some View {
        VStack(spacing: 14) {
            if let image = QRCodeImage.image(for: urlString) {
                Image(nsImage: image)
                    .interpolation(.none)
                    .resizable()
                    .scaledToFit()
                    .frame(width: 260, height: 260)
                    .padding(12)
                    .background(.white, in: RoundedRectangle(cornerRadius: 10))
            } else {
                ContentUnavailableView("Could not generate a QR code.", systemImage: "qrcode")
                    .frame(width: 260, height: 260)
            }

            HStack(spacing: 8) {
                Text(urlString)
                    .font(.system(.caption, design: .monospaced))
                    .textSelection(.enabled)
                    .lineLimit(1)
                    .truncationMode(.middle)
                    .frame(maxWidth: .infinity, alignment: .leading)

                if let url = URL(string: urlString) {
                    ShareLink(item: url) {
                        Image(systemName: "square.and.arrow.up")
                    }
                    .buttonStyle(.borderless)
                    .help("Share URL")
                }
            }

        }
        .padding(20)
        .frame(width: 340)
        .onExitCommand(perform: onClose)
    }
}
