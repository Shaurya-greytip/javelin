// Draws the app icon: swift icon.swift out.iconset
import Cocoa
let dir = CommandLine.arguments[1]
try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
func draw(_ px: Int, _ name: String) {
    let r = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: px, pixelsHigh: px, bitsPerSample: 8, samplesPerPixel: 4, hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0)!
    NSGraphicsContext.current = NSGraphicsContext(bitmapImageRep: r)
    let s = CGFloat(px) / 80
    NSColor(red: 0.118, green: 0.118, blue: 0.18, alpha: 1).setFill()
    NSBezierPath(roundedRect: NSRect(x: 8 * s, y: 8 * s, width: 64 * s, height: 64 * s), xRadius: 14 * s, yRadius: 14 * s).fill()
    // The same javelin as web/icon.svg, whose 64 units run downwards.
    func p(_ x: CGFloat, _ y: CGFloat) -> NSPoint { NSPoint(x: (8 + x) * s, y: (72 - y) * s) }
    let gold = NSColor(red: 0.96, green: 0.75, blue: 0.26, alpha: 1)
    func line(_ a: NSPoint, _ b: NSPoint, _ c: NSColor) {
        let l = NSBezierPath(); l.move(to: a); l.line(to: b); l.lineWidth = 4.5 * s; l.lineCapStyle = .round; c.setStroke(); l.stroke()
    }
    line(p(13, 51), p(41, 23), .white)
    line(p(23, 35), p(29, 41), gold)
    let head = NSBezierPath(); head.move(to: p(53, 11)); head.line(to: p(46.5, 28.5)); head.line(to: p(35.5, 17.5)); head.close(); gold.setFill(); head.fill()
    try! r.representation(using: .png, properties: [:])!.write(to: URL(fileURLWithPath: "\(dir)/\(name).png"))
}
for s in [16, 32, 128, 256, 512] { draw(s, "icon_\(s)x\(s)"); draw(s * 2, "icon_\(s)x\(s)@2x") }
