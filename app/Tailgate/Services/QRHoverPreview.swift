import AppKit
import SwiftUI

/// A small non-interactive floating panel used for the dashboard QR hover
/// preview. It ignores mouse events, so the QR button keeps its click and the
/// preview never covers or blocks the panel's controls.
@MainActor
final class QRHoverPreview {
    static let shared = QRHoverPreview()

    private var panel: NSPanel?

    private init() {}

    func show(urlString: String, anchor: CGRect? = nil) {
        hide()

        let size = NSSize(width: 220, height: 260)
        let panel = NSPanel(
            contentRect: NSRect(origin: .zero, size: size),
            styleMask: [.borderless, .nonactivatingPanel],
            backing: .buffered,
            defer: false
        )
        panel.isOpaque = false
        panel.backgroundColor = .clear
        panel.hasShadow = true
        panel.level = .floating
        panel.ignoresMouseEvents = true
        panel.hidesOnDeactivate = true
        panel.collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary, .transient]
        panel.contentView = NSHostingView(rootView: QRHoverPreviewView(urlString: urlString))

        let mouse = NSEvent.mouseLocation
        let point = anchor.map { CGPoint(x: $0.midX, y: $0.midY) } ?? mouse
        let screen = NSScreen.screens.first { NSMouseInRect(point, $0.frame, false) } ?? NSScreen.main
        var origin: NSPoint
        if let anchor, anchor.width > 0, let visible = screen?.visibleFrame {
            // Bottom-left of the button: align the preview's top-left with the
            // button's bottom-left, keeping the cursor (which is over the
            // button) away from the QR.
            origin = NSPoint(x: anchor.minX, y: anchor.minY - size.height - 8)
            if origin.y < visible.minY + 8 {
                // No room below: open above the button instead.
                origin.y = anchor.maxY + 8
            }
            origin.x = min(max(visible.minX + 8, origin.x), visible.maxX - size.width - 8)
            origin.y = min(max(visible.minY + 8, origin.y), visible.maxY - size.height - 8)
        } else {
            origin = NSPoint(x: mouse.x + 14, y: mouse.y - size.height - 14)
            if let visible = screen?.visibleFrame {
                origin.x = min(max(visible.minX + 8, origin.x), visible.maxX - size.width - 8)
                origin.y = min(max(visible.minY + 8, origin.y), visible.maxY - size.height - 8)
            }
        }
        panel.setFrame(NSRect(origin: origin, size: size), display: false)
        panel.orderFrontRegardless()
        self.panel = panel
    }

    func hide() {
        panel?.orderOut(nil)
        panel = nil
    }
}

private struct QRHoverPreviewView: View {
    let urlString: String

    var body: some View {
        VStack(spacing: 10) {
            if let image = QRCodeImage.image(for: urlString) {
                Image(nsImage: image)
                    .interpolation(.none)
                    .resizable()
                    .scaledToFit()
                    .frame(width: 180, height: 180)
                    .padding(10)
                    .background(.white, in: RoundedRectangle(cornerRadius: 10))
            } else {
                Text("Could not generate a QR code.")
                    .foregroundStyle(.secondary)
            }
            Text(urlString)
                .font(.system(.caption2, design: .monospaced))
                .foregroundStyle(.secondary)
                .lineLimit(2)
                .multilineTextAlignment(.center)
        }
        .padding(12)
        .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 12))
        .overlay {
            RoundedRectangle(cornerRadius: 12)
                .strokeBorder(.separator.opacity(0.5), lineWidth: 1)
        }
        .padding(6)
    }
}


/// Reports the QR button's screen frame so the hover panel can anchor to it
/// instead of following the mouse cursor.
struct QRButtonAnchor: NSViewRepresentable {
    let onChange: (CGRect) -> Void

    func makeNSView(context: Context) -> NSView {
        let view = NSView()
        DispatchQueue.main.async { report(view) }
        return view
    }

    func updateNSView(_ nsView: NSView, context: Context) {
        DispatchQueue.main.async { report(nsView) }
    }

    private func report(_ view: NSView) {
        guard let window = view.window else { return }
        let rect = view.convert(view.bounds, to: nil)
        onChange(window.convertToScreen(rect))
    }
}
