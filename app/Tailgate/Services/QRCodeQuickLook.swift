import AppKit
import Foundation

enum QRCodeQuickLook {
    private static var directory: URL {
        FileManager.default.temporaryDirectory
            .appendingPathComponent("de.343max.tailgate-qr", isDirectory: true)
    }

    static func open(urlString: String) {
        guard let image = QRCodeSheet.qrImage(for: urlString),
              let tiff = image.tiffRepresentation,
              let bitmap = NSBitmapImageRep(data: tiff),
              let png = bitmap.representation(using: .png, properties: [:]) else {
            return
        }

        let fm = FileManager.default
        try? fm.createDirectory(at: directory, withIntermediateDirectories: true)
        cleanupOldFiles()

        let file = directory.appendingPathComponent("QR-\(UUID().uuidString).png")
        do {
            try png.write(to: file, options: .atomic)
            try fm.setAttributes([.posixPermissions: 0o600], ofItemAtPath: file.path)
        } catch {
            return
        }

        let process = Process()
        process.executableURL = URL(fileURLWithPath: "/usr/bin/qlmanage")
        process.arguments = ["-p", file.path]
        do {
            try process.run()
        } catch {
            NSWorkspace.shared.open(file)
        }
    }

    private static func cleanupOldFiles() {
        let fm = FileManager.default
        guard let files = try? fm.contentsOfDirectory(
            at: directory,
            includingPropertiesForKeys: [.contentModificationDateKey]
        ) else { return }
        let cutoff = Date().addingTimeInterval(-60 * 60)
        for file in files {
            let modified = (try? file.resourceValues(forKeys: [.contentModificationDateKey]).contentModificationDate) ?? .distantPast
            if modified < cutoff {
                try? fm.removeItem(at: file)
            }
        }
    }
}
