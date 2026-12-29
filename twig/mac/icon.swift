// Draws the app icon: swift icon.swift out.iconset
import Cocoa
let dir = CommandLine.arguments[1]
try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
func draw(_ px: Int, _ name: String) {
    let r = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: px, pixelsHigh: px, bitsPerSample: 8, samplesPerPixel: 4, hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0)!
    NSGraphicsContext.current = NSGraphicsContext(bitmapImageRep: r)
    let c = NSGraphicsContext.current!.cgContext
    c.scaleBy(x: CGFloat(px) / 80, y: -CGFloat(px) / 80); c.translateBy(x: 8, y: -72) // 64-unit art with a margin
    c.setFillColor(red: 0.184, green: 0.42, blue: 0.263, alpha: 1)
    c.addPath(CGPath(roundedRect: CGRect(x: 0, y: 0, width: 64, height: 64), cornerWidth: 14, cornerHeight: 14, transform: nil)); c.fillPath()
    let pale = CGColor(red: 0.953, green: 0.969, blue: 0.933, alpha: 1)
    c.setStrokeColor(pale); c.setLineWidth(5); c.setLineCap(.round)
    c.move(to: CGPoint(x: 24, y: 52)); c.addLine(to: CGPoint(x: 24, y: 14))
    c.move(to: CGPoint(x: 24, y: 42)); c.addCurve(to: CGPoint(x: 42, y: 24), control1: CGPoint(x: 24, y: 32), control2: CGPoint(x: 42, y: 36)); c.strokePath()
    for (x, y, f) in [(24.0, 14.0, pale), (24, 50, pale), (42, 22, CGColor(red: 0.725, green: 0.863, blue: 0.549, alpha: 1))] { c.setFillColor(f); c.fillEllipse(in: CGRect(x: x - 6, y: y - 6, width: 12, height: 12)) }
    try! r.representation(using: .png, properties: [:])!.write(to: URL(fileURLWithPath: "\(dir)/\(name).png"))
}
for s in [16, 32, 128, 256, 512] { draw(s, "icon_\(s)x\(s)"); draw(s * 2, "icon_\(s)x\(s)@2x") }
