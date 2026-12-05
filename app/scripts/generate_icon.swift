import AppKit
import Foundation

// Generates the Tailgate app icon at every size macOS expects from
// icon-source.png (the transparent tail/gate cutout next to this script).
// Run: swift app/scripts/generate_icon.swift app/Tailgate/Resources/Assets.xcassets/AppIcon.appiconset

let args = CommandLine.arguments
let scriptDir = URL(fileURLWithPath: args[0]).deletingLastPathComponent()
let sourceURL = scriptDir.appendingPathComponent("icon-source.png")
let outDir = args.count > 1
    ? URL(fileURLWithPath: args[1], isDirectory: true)
    : URL(fileURLWithPath: "app/Tailgate/Resources/Assets.xcassets/AppIcon.appiconset", isDirectory: true)

guard let source = NSImage(contentsOf: sourceURL) else {
    fatalError("cannot read \(sourceURL.path)")
}

try FileManager.default.createDirectory(at: outDir, withIntermediateDirectories: true)

// Sunset-ray background: a warm sun glow low behind the door, fading through
// dusty rose into a deep plum/indigo night at the edges. Keeps the orange tail
// readable while making the scene feel like the gate is lit from behind.
let sunsetInner = NSColor(srgbRed: 242.0 / 255.0, green: 174.0 / 255.0, blue: 99.0 / 255.0, alpha: 1.0).cgColor
let sunsetMid = NSColor(srgbRed: 179.0 / 255.0, green: 86.0 / 255.0, blue: 107.0 / 255.0, alpha: 1.0).cgColor
let sunsetOuter = NSColor(srgbRed: 43.0 / 255.0, green: 27.0 / 255.0, blue: 63.0 / 255.0, alpha: 1.0).cgColor

func drawIcon(size: CGFloat) -> Data {
    let px = Int(size)
    let rep = NSBitmapImageRep(
        bitmapDataPlanes: nil,
        pixelsWide: px,
        pixelsHigh: px,
        bitsPerSample: 8,
        samplesPerPixel: 4,
        hasAlpha: true,
        isPlanar: false,
        colorSpaceName: .deviceRGB,
        bytesPerRow: 0,
        bitsPerPixel: 0
    )!
    rep.size = NSSize(width: size, height: size)

    NSGraphicsContext.saveGraphicsState()
    let ctx = NSGraphicsContext(bitmapImageRep: rep)!
    NSGraphicsContext.current = ctx
    ctx.imageInterpolation = .high

    let rect = NSRect(x: 0, y: 0, width: size, height: size)
    // macOS-style margin around the rounded plate, with the corner radius
    // relative to the plate rather than the canvas.
    let inset = size * 0.09
    let plate = rect.insetBy(dx: inset, dy: inset)
    let radius = plate.width * 0.225

    let path = NSBezierPath(roundedRect: plate, xRadius: radius, yRadius: radius)
    path.addClip()

    // Radial sunset glow. The center sits low, behind the open door, and the
    // gradient reaches the farthest corner of the canvas.
    let center = CGPoint(x: size * 0.52, y: size * 0.18)
    let maxRadius = hypot(max(center.x, size - center.x), max(center.y, size - center.y))
    if let gradient = CGGradient(
        colorsSpace: CGColorSpace(name: CGColorSpace.sRGB),
        colors: [sunsetInner, sunsetMid, sunsetOuter] as CFArray,
        locations: [0.0, 0.45, 1.0]
    ) {
        ctx.cgContext.drawRadialGradient(
            gradient,
            startCenter: center,
            startRadius: 0,
            endCenter: center,
            endRadius: maxRadius,
            options: [.drawsBeforeStartLocation, .drawsAfterEndLocation]
        )
    }

    // Fit the artwork to 66% of the canvas height and centre it, leaving
    // breathing room inside the rounded plate.
    let targetHeight = size * 0.66
    let aspect = source.size.width / source.size.height
    let targetWidth = targetHeight * aspect
    let target = NSRect(
        x: (size - targetWidth) / 2,
        y: (size - targetHeight) / 2,
        width: targetWidth,
        height: targetHeight
    )
    source.draw(in: target, from: .zero, operation: .sourceOver, fraction: 1)

    NSGraphicsContext.restoreGraphicsState()
    return rep.representation(using: .png, properties: [:])!
}

let entries: [(String, CGFloat)] = [
    ("icon_16x16.png", 16),
    ("icon_16x16@2x.png", 32),
    ("icon_32x32.png", 32),
    ("icon_32x32@2x.png", 64),
    ("icon_128x128.png", 128),
    ("icon_128x128@2x.png", 256),
    ("icon_256x256.png", 256),
    ("icon_256x256@2x.png", 512),
    ("icon_512x512.png", 512),
    ("icon_512x512@2x.png", 1024),
]

for (name, size) in entries {
    let data = drawIcon(size: size)
    try data.write(to: outDir.appendingPathComponent(name))
    print("wrote \(name) (\(Int(size))px)")
}
