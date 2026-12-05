import AppKit
import Foundation

// Renders a review sheet from the compiled MenuBarIcon PDF asset.
// Run after `make app`: swift app/scripts/preview_menubar_icon.swift

let appPath = "/Users/max/Projects/tailgate/app/build/Build/Products/Debug/Tailgate.app"
guard let bundle = Bundle(path: appPath),
      let icon = bundle.image(forResource: "MenuBarIcon") else {
    fatalError("missing asset")
}

func colored(_ image: NSImage, _ color: NSColor, size: CGFloat) -> NSImage {
    let out = NSImage(size: NSSize(width: size, height: size))
    out.lockFocus()
    image.draw(in: CGRect(x: 0, y: 0, width: size, height: size))
    color.set()
    CGRect(x: 0, y: 0, width: size, height: size).fill(using: .sourceAtop)
    out.unlockFocus()
    return out
}

func sf(_ name: String, _ size: CGFloat, _ color: NSColor) -> NSImage? {
    guard let base = NSImage(systemSymbolName: name, accessibilityDescription: nil)?
        .withSymbolConfiguration(.init(pointSize: size, weight: .regular)) else { return nil }
    return colored(base, color, size: size)
}

let scale: CGFloat = 2
let width: CGFloat = 720
let height: CGFloat = 520
let rep = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: Int(width * scale), pixelsHigh: Int(height * scale), bitsPerSample: 8, samplesPerPixel: 4, hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0)!
rep.size = NSSize(width: width, height: height)
let graphics = NSGraphicsContext(bitmapImageRep: rep)!
NSGraphicsContext.saveGraphicsState()
NSGraphicsContext.current = graphics
graphics.imageInterpolation = .high
let ctx = graphics.cgContext

ctx.setFillColor(NSColor(white: 0.965, alpha: 1).cgColor)
ctx.fill(CGRect(x: 0, y: 0, width: width, height: height))

// y measured from the top of the sheet
func rect(_ x: CGFloat, _ top: CGFloat, _ w: CGFloat, _ h: CGFloat) -> CGRect {
    CGRect(x: x, y: height - top - h, width: w, height: h)
}

func label(_ text: String, _ x: CGFloat, _ top: CGFloat) {
    (text as NSString).draw(at: CGPoint(x: x, y: height - top - 14), withAttributes: [
        .font: NSFont.systemFont(ofSize: 11, weight: .medium),
        .foregroundColor: NSColor(white: 0.4, alpha: 1),
    ])
}

func image(_ img: NSImage, _ x: CGFloat, _ top: CGFloat, _ size: CGFloat) {
    img.draw(in: rect(x, top, size, size))
}

func bar(_ top: CGFloat, dark: Bool) {
    let r = rect(30, top, 660, 30)
    let bg = dark ? NSColor(white: 0.17, alpha: 1) : NSColor(white: 0.94, alpha: 1)
    let fg = dark ? NSColor.white : NSColor.black
    ctx.setFillColor(bg.cgColor)
    ctx.fill(r)
    ctx.setStrokeColor((dark ? NSColor(white: 0.05, alpha: 1) : NSColor(white: 0.82, alpha: 1)).cgColor)
    ctx.setLineWidth(0.5)
    ctx.stroke(r)
    var x = r.maxX - 24
    let cy = r.midY
    for (name, size) in [("wifi", 16.0), ("battery.75", 19.0), ("clock", 15.0)] {
        if let img = sf(name, size, fg) {
            image(img, x - size, top + (30 - size) / 2, size)
            x -= size + 13
        }
    }
    image(colored(icon, fg, size: 16), x - 16, top + 7, 16)
    ctx.setFillColor(NSColor.systemGreen.cgColor)
    ctx.fillEllipse(in: rect(x - 2, top + 20.5, 5.5, 5.5))
    _ = cy
}

label("menu bar, light", 30, 24)
bar(38, dark: false)
label("menu bar, dark", 30, 78)
bar(92, dark: true)

label("16 pt, enlarged 5x", 30, 142)
ctx.setFillColor(NSColor(white: 0.94, alpha: 1).cgColor)
ctx.fill(rect(30, 162, 120, 110))
image(colored(icon, .black, size: 16), 62, 184, 80)
ctx.setFillColor(NSColor(white: 0.17, alpha: 1).cgColor)
ctx.fill(rect(170, 162, 120, 110))
image(colored(icon, .white, size: 16), 202, 184, 80)

label("full size, next to system icons", 30, 288)
image(colored(icon, .black, size: 16), 30, 312, 16)
image(sf("wifi", 16, .black)!, 58, 312, 16)
image(sf("battery.75", 19, .black)!, 86, 310.5, 19)
image(sf("clock", 15, .black)!, 118, 312.5, 15)

label("the source tail, for reference", 30, 360)
if let source = NSImage(contentsOfFile: "/Users/max/Projects/tailgate/app/scripts/tail-source.png") {
    let aspect = source.size.width / source.size.height
    let h: CGFloat = 120
    source.draw(in: rect(30, 382, h * aspect, h))
}

NSGraphicsContext.restoreGraphicsState()

let out = URL(fileURLWithPath: "/Users/max/Projects/tailgate/app/build/menubar-final.png")
try rep.representation(using: .png, properties: [:])!.write(to: out)
print(out.path)
