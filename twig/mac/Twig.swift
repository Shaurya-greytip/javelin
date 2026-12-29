// A native window around Twig: it starts the bundled server and shows it in the
// system web view, so there is no browser engine to ship.
import Cocoa
import WebKit

final class App: NSObject, NSApplicationDelegate, WKNavigationDelegate, WKScriptMessageHandlerWithReply {
    var window: NSWindow!
    var web: WKWebView!
    let server = Process()
    let hold = Pipe() // the server exits when this closes, even if we crash
    var origin = ""

    func applicationDidFinishLaunching(_ note: Notification) {
        buildMenu()
        let config = WKWebViewConfiguration()
        config.userContentController.addScriptMessageHandler(self, contentWorld: .page, name: "pickFolder")
        web = WKWebView(frame: .zero, configuration: config)
        web.navigationDelegate = self
        window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 1360, height: 860), styleMask: [.titled, .closable, .miniaturizable, .resizable], backing: .buffered, defer: false)
        window.title = "Twig"
        window.minSize = NSSize(width: 760, height: 480)
        window.contentView = web
        window.isReleasedWhenClosed = false
        window.center()
        window.setFrameAutosaveName("main")
        window.makeKeyAndOrderFront(nil)
        NSApp.activate(ignoringOtherApps: true)
        titleWatch = web.observe(\.title) { [weak self] v, _ in if let t = v.title, !t.isEmpty { self?.window.title = t } }
        start()
    }
    var titleWatch: NSKeyValueObservation?

    func start() {
        let out = Pipe()
        server.executableURL = Bundle.main.url(forResource: "twig", withExtension: nil)
        server.arguments = ["-app"]
        server.currentDirectoryURL = FileManager.default.homeDirectoryForCurrentUser
        server.standardInput = hold
        server.standardOutput = out
        server.terminationHandler = { _ in DispatchQueue.main.async { self.fail("Twig stopped unexpectedly.") } }
        do { try server.run() } catch { return fail(error.localizedDescription) }
        DispatchQueue.global().async {
            var text = ""
            while !text.contains("\n") {
                let d = out.fileHandleForReading.availableData
                if d.isEmpty { return }
                text += String(decoding: d, as: UTF8.self)
            }
            DispatchQueue.main.async {
                guard let url = URL(string: text.trimmingCharacters(in: .whitespacesAndNewlines)) else { return }
                self.origin = "http://127.0.0.1:\(url.port ?? 0)/"
                self.web.load(URLRequest(url: url))
            }
        }
    }

    func fail(_ why: String) {
        if quitting { return }
        let a = NSAlert(); a.messageText = "Twig has to close"; a.informativeText = why; a.runModal()
        NSApp.terminate(nil)
    }
    var quitting = false
    func applicationWillTerminate(_ note: Notification) { quitting = true; if server.isRunning { server.terminate() } }
    func applicationShouldTerminateAfterLastWindowClosed(_ app: NSApplication) -> Bool { true }

    // The window only ever shows Twig itself.
    func webView(_ v: WKWebView, decidePolicyFor action: WKNavigationAction, decisionHandler: @escaping (WKNavigationActionPolicy) -> Void) {
        decisionHandler(!origin.isEmpty && action.request.url?.absoluteString.hasPrefix(origin) == true ? .allow : .cancel)
    }
    func userContentController(_ c: WKUserContentController, didReceive m: WKScriptMessage, replyHandler: @escaping (Any?, String?) -> Void) {
        let p = NSOpenPanel()
        p.canChooseDirectories = true; p.canChooseFiles = false; p.canCreateDirectories = true
        p.message = m.body as? String ?? ""
        p.beginSheetModal(for: window) { r in replyHandler(r == .OK ? p.url?.path : NSNull(), nil) }
    }

    func buildMenu() {
        let bar = NSMenu()
        func add(_ title: String, _ items: [(String, Selector, String)?]) {
            let m = NSMenu(title: title), top = NSMenuItem()
            for i in items {
                if let (t, s, k) = i { m.addItem(withTitle: t, action: s, keyEquivalent: k) } else { m.addItem(.separator()) }
            }
            top.submenu = m
            bar.addItem(top)
        }
        add("Twig", [("About Twig", #selector(NSApplication.orderFrontStandardAboutPanel(_:)), ""), nil, ("Hide Twig", #selector(NSApplication.hide(_:)), "h"), ("Quit Twig", #selector(NSApplication.terminate(_:)), "q")])
        add("Edit", [("Cut", #selector(NSText.cut(_:)), "x"), ("Copy", #selector(NSText.copy(_:)), "c"), ("Paste", #selector(NSText.paste(_:)), "v"), ("Select All", #selector(NSText.selectAll(_:)), "a")])
        add("View", [("Reload", #selector(WKWebView.reload(_:)), "r"), ("Full Screen", #selector(NSWindow.toggleFullScreen(_:)), "")])
        add("Window", [("Minimize", #selector(NSWindow.performMiniaturize(_:)), "m"), ("Close", #selector(NSWindow.performClose(_:)), "w")])
        NSApp.mainMenu = bar
    }
}

let app = NSApplication.shared
let delegate = App()
app.delegate = delegate
app.setActivationPolicy(.regular)
app.run()
