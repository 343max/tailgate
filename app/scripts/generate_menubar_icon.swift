import AppKit
import Foundation

// Builds the menu-bar template icon from tail-source.png (the isolated tail
// artwork). The artwork is reduced to a clean two-tone shape: the silhouette is
// smoothed into a solid black form, and only the three strongest fur stripes are
// kept as transparent cuts, so the icon still reads at 16 pt.
//
// Run: swift app/scripts/generate_menubar_icon.swift \
//        app/Tailgate/Resources/Assets.xcassets/MenuBarIcon.imageset

let args = CommandLine.arguments
let scriptDir = URL(fileURLWithPath: args[0]).deletingLastPathComponent()
let sourceURL = scriptDir.appendingPathComponent("tail-source.png")
let outDir = args.count > 1
    ? URL(fileURLWithPath: args[1], isDirectory: true)
    : URL(fileURLWithPath: "app/Tailgate/Resources/Assets.xcassets/MenuBarIcon.imageset", isDirectory: true)

guard let sourceRep = NSBitmapImageRep(data: try Data(contentsOf: sourceURL)),
      let source = sourceRep.bitmapData else {
    fatalError("cannot read \(sourceURL.path)")
}

let srcW = sourceRep.pixelsWide
let srcH = sourceRep.pixelsHigh
let srcBpp = sourceRep.bitsPerPixel / 8
let srcRow = sourceRep.bytesPerRow

func srcAlpha(_ x: Int, _ y: Int) -> Double { Double(source[y * srcRow + x * srcBpp + 3]) / 255 }
func srcLuma(_ x: Int, _ y: Int) -> Double {
    let i = y * srcRow + x * srcBpp
    let r = Double(source[i]) / 255
    let g = Double(source[i + 1]) / 255
    let b = Double(source[i + 2]) / 255
    return 0.2126 * r + 0.7152 * g + 0.0722 * b
}

// Tight bounds of the opaque artwork.
var minX = srcW, minY = srcH, maxX = 0, maxY = 0
for y in 0..<srcH {
    for x in 0..<srcW where srcAlpha(x, y) > 0.5 {
        if x < minX { minX = x }
        if x > maxX { maxX = x }
        if y < minY { minY = y }
        if y > maxY { maxY = y }
    }
}
let bboxW = maxX - minX + 1
let bboxH = maxY - minY + 1

// Work at a few hundred pixels: enough detail for the 48 px asset, small enough
// to smooth the fur cleanly.
let workH = 480
let workW = max(1, Int((Double(workH) * Double(bboxW) / Double(bboxH)).rounded()))

var alpha = [Double](repeating: 0, count: workW * workH)
var stripe = [Double](repeating: 0, count: workW * workH)

let sx = Double(bboxW) / Double(workW)
let sy = Double(bboxH) / Double(workH)
for wy in 0..<workH {
    let y0 = minY + Int(Double(wy) * sy)
    let y1 = max(y0 + 1, minY + Int(Double(wy + 1) * sy))
    for wx in 0..<workW {
        let x0 = minX + Int(Double(wx) * sx)
        let x1 = max(x0 + 1, minX + Int(Double(wx + 1) * sx))
        var a = 0.0
        var s = 0.0
        var n = 0.0
        for y in y0..<min(y1, srcH) {
            for x in x0..<min(x1, srcW) {
                let av = srcAlpha(x, y)
                a += av
                if av > 0.5 && srcLuma(x, y) < 0.30 { s += 1 }
                n += 1
            }
        }
        alpha[wy * workW + wx] = n > 0 ? a / n : 0
        stripe[wy * workW + wx] = n > 0 ? s / n : 0
    }
}

func blur(_ input: [Double], _ w: Int, _ h: Int, radius: Int, passes: Int = 3) -> [Double] {
    guard radius > 0 else { return input }
    var src = input
    var dst = input
    for _ in 0..<passes {
        // horizontal
        for y in 0..<h {
            let row = y * w
            for x in 0..<w {
                var sum = 0.0
                var count = 0.0
                for dx in -radius...radius {
                    let nx = x + dx
                    guard nx >= 0 && nx < w else { continue }
                    sum += src[row + nx]
                    count += 1
                }
                dst[row + x] = sum / count
            }
        }
        // vertical
        for x in 0..<w {
            for y in 0..<h {
                var sum = 0.0
                var count = 0.0
                for dy in -radius...radius {
                    let ny = y + dy
                    guard ny >= 0 && ny < h else { continue }
                    sum += dst[ny * w + x]
                    count += 1
                }
                src[y * w + x] = sum / count
            }
        }
        // after horizontal (dst) and vertical (src), src holds the result
    }
    return src
}

// Silhouette: smooth away the fur, then threshold.
let smoothAlpha = blur(alpha, workW, workH, radius: 8, passes: 3)
var solid = [Bool](repeating: false, count: workW * workH)
for i in 0..<solid.count { solid[i] = smoothAlpha[i] > 0.5 }

// Stripes: only dark pixels inside the tail.
let smoothStripe = blur(stripe, workW, workH, radius: 2, passes: 2)
var stripeMask = [Bool](repeating: false, count: workW * workH)
for i in 0..<stripeMask.count { stripeMask[i] = solid[i] && smoothStripe[i] > 0.5 }

// Connected components, so we can keep a deliberate subset of the stripes.
var labels = [Int](repeating: 0, count: workW * workH)
struct Component {
    var pixels: [Int] = []
    var area: Int = 0
    var cx: Double = 0
    var cy: Double = 0
}
var components: [Component] = []
var nextLabel = 1
var stack: [Int] = []

for start in 0..<stripeMask.count where stripeMask[start] && labels[start] == 0 {
    var comp = Component()
    stack.removeAll(keepingCapacity: true)
    stack.append(start)
    labels[start] = nextLabel
    while let p = stack.popLast() {
        comp.pixels.append(p)
        comp.area += 1
        let x = p % workW
        let y = p / workW
        comp.cx += Double(x)
        comp.cy += Double(y)
        for (dx, dy) in [(1, 0), (-1, 0), (0, 1), (0, -1)] {
            let nx = x + dx, ny = y + dy
            guard nx >= 0, nx < workW, ny >= 0, ny < workH else { continue }
            let np = ny * workW + nx
            if stripeMask[np] && labels[np] == 0 {
                labels[np] = nextLabel
                stack.append(np)
            }
        }
    }
    comp.cx /= Double(max(comp.area, 1))
    comp.cy /= Double(max(comp.area, 1))
    components.append(comp)
    nextLabel += 1
}

// Fur specks are tiny.
let minArea = max(1, Int(Double(workW * workH) * 0.002))
components = components.filter { $0.area > minArea }

// Order the stripes around the curl and keep the ones that read best at 16 pt:
// the band under the mop, the next band, and the band near the root.
let centerX = Double(workW) / 2
let centerY = Double(workH) / 2
components.sort { a, b in
    let aa = atan2(a.cy - centerY, a.cx - centerX)
    let ba = atan2(b.cy - centerY, b.cx - centerX)
    return aa > ba
}
let keepIndices: Set<Int> = components.count >= 4 ? [0, 1, 2] : Set(0..<components.count)

var keptStripes = [Bool](repeating: false, count: workW * workH)
for (i, comp) in components.enumerated() where keepIndices.contains(i) {
    for p in comp.pixels { keptStripes[p] = true }
}

// Round the band edges.
var keptDouble = keptStripes.map { $0 ? 1.0 : 0.0 }
keptDouble = blur(keptDouble, workW, workH, radius: 4, passes: 3)
for i in 0..<keptStripes.count { keptStripes[i] = keptDouble[i] > 0.5 }

// Final mask: solid tail minus the kept stripes. Stripes only cut where the
// tail is solid.
var finalMask = [Bool](repeating: false, count: workW * workH)
for i in 0..<finalMask.count { finalMask[i] = solid[i] && !keptStripes[i] }

// Tight bounds of the cleaned shape.
var cMinX = workW, cMinY = workH, cMaxX = 0, cMaxY = 0
for y in 0..<workH {
    for x in 0..<workW where finalMask[y * workW + x] {
        if x < cMinX { cMinX = x }
        if x > cMaxX { cMaxX = x }
        if y < cMinY { cMinY = y }
        if y > cMaxY { cMaxY = y }
    }
}
let cw = cMaxX - cMinX + 1
let ch = cMaxY - cMinY + 1

func smoothstep(_ edge0: Double, _ edge1: Double, _ x: Double) -> Double {
    let t = min(max((x - edge0) / (edge1 - edge0), 0), 1)
    return t * t * (3 - 2 * t)
}

func renderRep(size: Int) -> NSBitmapImageRep {
    let rep = NSBitmapImageRep(
        bitmapDataPlanes: nil,
        pixelsWide: size,
        pixelsHigh: size,
        bitsPerSample: 8,
        samplesPerPixel: 4,
        hasAlpha: true,
        isPlanar: false,
        colorSpaceName: .deviceRGB,
        bytesPerRow: 0,
        bitsPerPixel: 0
    )!
    guard let data = rep.bitmapData else { fatalError("no bitmap") }
    let row = rep.bytesPerRow

    // Same relative breathing room at every scale.
    let margin = max(1, size / 16)
    let content = Double(size - margin * 2)
    let scale = min(content / Double(cw), content / Double(ch))
    let drawW = Double(cw) * scale
    let drawH = Double(ch) * scale
    let originX = (Double(size) - drawW) / 2
    let originY = (Double(size) - drawH) / 2

    for oy in 0..<size {
        for ox in 0..<size {
            let i = oy * row + ox * 4
            data[i] = 0
            data[i + 1] = 0
            data[i + 2] = 0
            data[i + 3] = 0

            // Map the output pixel back onto the work mask and average.
            let fx0 = (Double(ox) - originX) / scale
            let fy0 = (Double(oy) - originY) / scale
            let fx1 = (Double(ox + 1) - originX) / scale
            let fy1 = (Double(oy + 1) - originY) / scale
            guard fx1 > 0, fy1 > 0, fx0 < Double(cw), fy0 < Double(ch) else { continue }

            let x0 = cMinX + max(0, Int(floor(fx0)))
            let x1 = cMinX + min(cw, Int(ceil(fx1)))
            let y0 = cMinY + max(0, Int(floor(fy0)))
            let y1 = cMinY + min(ch, Int(ceil(fy1)))
            guard x1 > x0, y1 > y0 else { continue }

            var hits = 0
            var total = 0
            for y in y0..<y1 {
                for x in x0..<x1 {
                    if finalMask[y * workW + x] { hits += 1 }
                    total += 1
                }
            }
            guard total > 0 else { continue }
            let coverage = Double(hits) / Double(total)
            let a = smoothstep(0.30, 0.70, coverage)
            data[i + 3] = UInt8((a * 255).rounded())
        }
    }

    return rep
}

try FileManager.default.createDirectory(at: outDir, withIntermediateDirectories: true)

// A PDF asset keeps the icon crisp on any display scale. The page is 16x16 pt
// and carries a high-resolution trace of the cleaned shape.
let pdfURL = outDir.appendingPathComponent("MenuBarIcon.pdf")
let trace = renderRep(size: 512)
guard let cgImage = trace.cgImage else { fatalError("no CGImage") }
var mediaBox = CGRect(x: 0, y: 0, width: 16, height: 16)
guard let consumer = CGDataConsumer(url: pdfURL as CFURL),
      let pdf = CGContext(consumer: consumer, mediaBox: &mediaBox, nil) else {
    fatalError("cannot create PDF")
}
pdf.beginPDFPage(nil)
pdf.interpolationQuality = .high
pdf.draw(cgImage, in: CGRect(x: 0, y: 0, width: 16, height: 16))
pdf.endPDFPage()
pdf.closePDF()
print("wrote MenuBarIcon.pdf")

let contents = """
{
  "images" : [
    {
      "filename" : "MenuBarIcon.pdf",
      "idiom" : "universal"
    }
  ],
  "info" : {
    "author" : "xcode",
    "version" : 1
  },
  "properties" : {
    "preserves-vector-representation" : true,
    "template-rendering-intent" : "template"
  }
}

"""
try contents.write(to: outDir.appendingPathComponent("Contents.json"), atomically: true, encoding: .utf8)
print("wrote Contents.json")
