// A native window around the workbench: it starts the bundled javelin and shows
// it in the system web view, so there is no browser engine to ship.
import Cocoa
import WebKit

final class App: NSObject, NSApplicationDelegate, WKNavigationDelegate, WKUIDelegate, WKScriptMessageHandler {
    var window: NSWindow!
    var web: WKWebView!
    let server = Process()
    let hold = Pipe() // px0 exits when this closes, even if we crash
    var origin = ""
    var home: URL? // the page the window shows
    var deaths: [Date] = [] // when the page's process was killed lately
    var quitting = false
    var titleWatch: NSKeyValueObservation?
    var mouseDown: NSEvent? // the last left click in our window

    func applicationDidFinishLaunching(_ note: Notification) {
        buildMenu()
        watchMouse()
        let config = WKWebViewConfiguration()
        // The page draws its tabs in the title bar and leaves room for the window buttons.
        config.userContentController.addUserScript(WKUserScript(source: "document.documentElement.classList.add('px0-desktop')", injectionTime: .atDocumentStart, forMainFrameOnly: true))
        config.userContentController.add(self, name: "drag")
        config.userContentController.add(self, name: "pick")
        config.userContentController.add(self, name: "save")
        web = WKWebView(frame: .zero, configuration: config)
        web.navigationDelegate = self
        web.uiDelegate = self
        window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 1400, height: 880), styleMask: [.titled, .closable, .miniaturizable, .resizable, .fullSizeContentView], backing: .buffered, defer: false)
        window.title = "Javelin"
        window.titleVisibility = .hidden
        window.titlebarAppearsTransparent = true
        window.backgroundColor = NSColor(red: 0.094, green: 0.094, blue: 0.145, alpha: 1)
        window.minSize = NSSize(width: 800, height: 500)
        window.contentView = web
        window.isReleasedWhenClosed = false
        window.center()
        window.setFrameAutosaveName("main")
        window.makeKeyAndOrderFront(nil)
        NSApp.activate(ignoringOtherApps: true)
        titleWatch = web.observe(\.title) { [weak self] v, _ in if let t = v.title, !t.isEmpty { self?.window.title = t } }
        start()
    }

    func start() {
        let out = Pipe()
        server.executableURL = Bundle.main.url(forResource: "javelin", withExtension: nil)
        server.arguments = ["-desktop"]
        server.currentDirectoryURL = FileManager.default.homeDirectoryForCurrentUser
        server.standardInput = hold
        server.standardOutput = out
        server.terminationHandler = { _ in DispatchQueue.main.async { self.fail("Javelin stopped unexpectedly.") } }
        do { try server.run() } catch { return fail(error.localizedDescription) }
        DispatchQueue.global().async {
            let ready = "javelin-ready "
            var text = ""
            var found = false
            while true { // keep reading, so it never blocks on a full pipe
                let d = out.fileHandleForReading.availableData
                if d.isEmpty { return }
                if found { continue }
                text += String(decoding: d, as: UTF8.self)
                for line in text.components(separatedBy: "\n").dropLast() where line.hasPrefix(ready) {
                    found = true
                    guard let url = URL(string: String(line.dropFirst(ready.count))) else { continue }
                    DispatchQueue.main.async {
                        self.origin = "http://\(url.host ?? ""):\(url.port ?? 0)/"
                        self.home = url
                        self.web.load(URLRequest(url: url))
                    }
                }
            }
        }
    }

    func fail(_ why: String) {
        if quitting { return }
        quitting = true
        let a = NSAlert(); a.messageText = "Javelin has to close"; a.informativeText = why; a.runModal()
        NSApp.terminate(nil)
    }

    // MARK: closing

    func applicationShouldTerminateAfterLastWindowClosed(_ app: NSApplication) -> Bool { true }
    func applicationShouldTerminate(_ app: NSApplication) -> NSApplication.TerminateReply {
        if quitting || origin.isEmpty { return .terminateNow }
        var answered = false
        func finish(_ why: String) {
            if answered { return }
            answered = true
            if !why.isEmpty {
                let a = NSAlert(); a.messageText = "Quit Javelin?"; a.informativeText = why
                a.addButton(withTitle: "Quit"); a.addButton(withTitle: "Cancel")
                if a.runModal() != .alertFirstButtonReturn {
                    window.makeKeyAndOrderFront(nil)
                    return app.reply(toApplicationShouldTerminate: false)
                }
            }
            app.reply(toApplicationShouldTerminate: true)
        }
        web.evaluateJavaScript("window.px0QuitWarning ? px0QuitWarning() : ''") { r, _ in finish(r as? String ?? "") }
        DispatchQueue.main.asyncAfter(deadline: .now() + 2) { finish("") } // the page hangs
        return .terminateLater
    }
    func applicationWillTerminate(_ note: Notification) { quitting = true } // px0 sees its stdin close, and stops running apps before it exits
    func applicationShouldHandleReopen(_ app: NSApplication, hasVisibleWindows: Bool) -> Bool { window.makeKeyAndOrderFront(nil); return true }

    @objc func closeTab(_ sender: Any?) {
        web.evaluateJavaScript("!!(window.px0CloseTab && px0CloseTab())") { r, _ in if r as? Bool != true { self.window.performClose(nil) } }
    }

    // MARK: the page

    // macOS kills the page's process to get memory back, mostly while the window
    // is left alone. Left to itself the web view reloads once and then stays
    // blank. The page finds its tabs again.
    func webViewWebContentProcessDidTerminate(_ v: WKWebView) {
        guard let home, !quitting else { return }
        let now = Date()
        deaths = deaths.filter { now.timeIntervalSince($0) < 60 } + [now]
        // One that dies again and again is not helped by loading it faster.
        DispatchQueue.main.asyncAfter(deadline: .now() + (deaths.count > 3 ? 10 : 0)) { self.web.load(URLRequest(url: home)) }
    }

    // The window shows px0 and nothing else; other links open in the browser.
    func webView(_ v: WKWebView, decidePolicyFor action: WKNavigationAction, decisionHandler: @escaping (WKNavigationActionPolicy) -> Void) {
        guard let url = action.request.url else { return decisionHandler(.cancel) }
        let local = url.scheme == "http" && (url.host == "127.0.0.1" || url.host == "localhost")
        if let f = action.targetFrame, f.isMainFrame ? url.absoluteString.hasPrefix(origin) && !origin.isEmpty : local || url.absoluteString == "about:blank" {
            return decisionHandler(.allow)
        }
        decisionHandler(.cancel)
        if action.navigationType == .linkActivated { openOutside(url) }
    }
    func webView(_ v: WKWebView, createWebViewWith c: WKWebViewConfiguration, for action: WKNavigationAction, windowFeatures: WKWindowFeatures) -> WKWebView? {
        if let url = action.request.url { openOutside(url) }
        return nil
    }
    func openOutside(_ url: URL) {
        if url.scheme == "http" || url.scheme == "https" { NSWorkspace.shared.open(url) }
    }
    func userContentController(_ c: WKUserContentController, didReceive m: WKScriptMessage) {
        guard m.frameInfo.isMainFrame else { return }
        if m.name == "pick" { return pick(m.body as? String ?? "open") }
        if m.name == "save" { return save(m.body as? [String: String] ?? [:]) }
        // The message comes some time after the click, so NSApp.currentEvent may
        // be anything by now, and asking a non-mouse event for its clicks aborts.
        guard let e = mouseDown else { return }
        mouseDown = nil
        if e.clickCount == 2 { window.performZoom(nil) } else if NSEvent.pressedMouseButtons & 1 != 0 { window.performDrag(with: e) }
    }
    func watchMouse() {
        NSEvent.addLocalMonitorForEvents(matching: .leftMouseDown) { [weak self] e in
            if let self, e.window === self.window { self.mouseDown = e }
            return e
        }
    }
    func webView(_ v: WKWebView, runJavaScriptAlertPanelWithMessage m: String, initiatedByFrame f: WKFrameInfo, completionHandler: @escaping () -> Void) {
        let a = NSAlert(); a.messageText = m
        a.beginSheetModal(for: window) { _ in completionHandler() }
    }
    func webView(_ v: WKWebView, runJavaScriptConfirmPanelWithMessage m: String, initiatedByFrame f: WKFrameInfo, completionHandler: @escaping (Bool) -> Void) {
        let a = NSAlert(); a.messageText = m
        a.addButton(withTitle: "OK"); a.addButton(withTitle: "Cancel")
        a.beginSheetModal(for: window) { r in completionHandler(r == .alertFirstButtonReturn) }
    }
    func webView(_ v: WKWebView, runJavaScriptTextInputPanelWithPrompt m: String, defaultText: String?, initiatedByFrame f: WKFrameInfo, completionHandler: @escaping (String?) -> Void) {
        let a = NSAlert(); a.messageText = m
        let field = NSTextField(frame: NSRect(x: 0, y: 0, width: 280, height: 24)); field.stringValue = defaultText ?? ""
        a.accessoryView = field
        a.addButton(withTitle: "OK"); a.addButton(withTitle: "Cancel")
        a.beginSheetModal(for: window) { r in completionHandler(r == .alertFirstButtonReturn ? field.stringValue : nil) }
    }

    // MARK: files the page asks for

    func webView(_ v: WKWebView, runOpenPanelWith parameters: WKOpenPanelParameters, initiatedByFrame f: WKFrameInfo, completionHandler: @escaping ([URL]?) -> Void) {
        guard window.attachedSheet == nil else { return completionHandler(nil) }
        let p = NSOpenPanel()
        p.allowsMultipleSelection = parameters.allowsMultipleSelection
        p.canChooseDirectories = parameters.allowsDirectories
        p.beginSheetModal(for: window) { r in completionHandler(r == .OK ? p.urls : nil) }
    }
    func save(_ file: [String: String]) {
        guard let text = file["text"], window.attachedSheet == nil else { return }
        let p = NSSavePanel()
        p.nameFieldStringValue = file["name"] ?? "javelin.json"
        p.message = "Run commands are saved as you typed them. Check for passwords before you share the file."
        p.beginSheetModal(for: window) { r in
            guard r == .OK, let url = p.url else { return }
            do { try text.write(to: url, atomically: true, encoding: .utf8) } catch { NSAlert(error: error).runModal() }
        }
    }

    // MARK: picking a folder

    // Javelin looks into a folder only once it was picked here or typed in.
    func pick(_ what: String) {
        guard !origin.isEmpty, window.attachedSheet == nil else { return }
        window.makeKeyAndOrderFront(nil)
        let p = NSOpenPanel()
        p.canChooseDirectories = true
        p.canChooseFiles = false
        p.prompt = what == "add" ? "Add" : what == "clone" ? "Use" : "Open"
        p.message = what == "add" ? "Choose a folder. Every Maven and Gradle project in it is added to the list." : what == "clone" ? "Choose your local clone." : "Choose a project folder."
        p.beginSheetModal(for: window) { r in
            guard r == .OK, let path = p.url?.path else { return }
            self.web.callAsyncJavaScript("px0Picked(what, path)", arguments: ["what": what, "path": path], in: nil, in: .page)
        }
    }
    @objc func openProject(_ sender: Any?) { pick("open") }
    @objc func addProjects(_ sender: Any?) { pick("add") }

    // MARK: menu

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
        add("Javelin", [("About Javelin", #selector(NSApplication.orderFrontStandardAboutPanel(_:)), ""), nil, ("Hide Javelin", #selector(NSApplication.hide(_:)), "h"), ("Quit Javelin", #selector(NSApplication.terminate(_:)), "q")])
        add("File", [("Open…", #selector(openProject(_:)), ""), ("Add Projects…", #selector(addProjects(_:)), "")])
        add("Edit", [("Undo", Selector(("undo:")), "z"), ("Redo", Selector(("redo:")), "Z"), nil, ("Cut", #selector(NSText.cut(_:)), "x"), ("Copy", #selector(NSText.copy(_:)), "c"), ("Paste", #selector(NSText.paste(_:)), "v"), ("Select All", #selector(NSText.selectAll(_:)), "a")])
        add("View", [("Reload Window", #selector(WKWebView.reload(_:)), ""), ("Full Screen", #selector(NSWindow.toggleFullScreen(_:)), "")])
        add("Window", [("Close Tab", #selector(closeTab(_:)), "w"), ("Minimize", #selector(NSWindow.performMiniaturize(_:)), "m")])
        NSApp.mainMenu = bar
    }
}

let app = NSApplication.shared
let delegate = App()
app.delegate = delegate
app.setActivationPolicy(.regular)
app.run()
