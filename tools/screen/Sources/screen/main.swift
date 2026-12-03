import AppKit
import ScreenCore

final class ScreenApp: NSObject, NSApplicationDelegate {
    private let connection = SatelliteConnection()
    private var panel: Panel!
    private var device: Device?
    private var plugged = false
    private var asleep = false
    private var mouseMonitors: [Any] = []
    private var dwellWork: DispatchWorkItem?
    private var terminating = false
    private var cleanupComplete = false
    private var signals: [DispatchSourceSignal] = []

    func applicationDidFinishLaunching(_ notification: Notification) {
        panel = Panel(connection: connection)
        connection.onFrame = { [weak self] id, data, image in
            self?.panel.frame(id: id, data: data, image: image)
            if CommandLine.arguments.contains("--probe") { log("KEY-STATE \(id.id)") }
        }
        for number in [SIGINT, SIGTERM] {
            signal(number, SIG_IGN)
            let source = DispatchSource.makeSignalSource(signal: number, queue: .main)
            source.setEventHandler { NSApp.terminate(nil) }
            source.resume()
            signals.append(source)
        }
        if CommandLine.arguments.contains("--probe") {
            connection.connect()
            DispatchQueue.main.asyncAfter(deadline: .now() + 5) { NSApp.terminate(nil) }
        } else {
            let workspace = NSWorkspace.shared.notificationCenter
            workspace.addObserver(forName: NSWorkspace.willSleepNotification, object: nil, queue: .main) { [weak self] _ in
                guard let self else { return }
                log("sleep")
                self.asleep = true
                self.stopWatchingCorner()
                self.connection.disconnect()
            }
            workspace.addObserver(forName: NSWorkspace.didWakeNotification, object: nil, queue: .main) { [weak self] _ in
                guard let self else { return }
                log("wake")
                self.asleep = false
                if !self.plugged {
                    self.connection.connect()
                    self.watchCorner()
                }
            }
            NotificationCenter.default.addObserver(forName: NSApplication.didChangeScreenParametersNotification, object: nil, queue: .main) { [weak self] _ in
                self?.cancelDwell()
                self?.cursorMoved()
            }
            device = Device { [weak self] in self?.deviceChanged($0) }
        }
    }

    private func deviceChanged(_ isPlugged: Bool) {
        log("device plugged=\(isPlugged)")
        plugged = isPlugged
        if isPlugged {
            stopWatchingCorner()
            connection.disconnect()
        } else if !asleep {
            connection.connect()
            watchCorner()
        }
    }

    private func watchCorner() {
        guard !terminating, mouseMonitors.isEmpty else { return }
        let movement: NSEvent.EventTypeMask = [.mouseMoved, .leftMouseDragged, .rightMouseDragged, .otherMouseDragged]
        guard let global = NSEvent.addGlobalMonitorForEvents(matching: movement, handler: { [weak self] _ in
            self?.cursorMoved()
        }), let local = NSEvent.addLocalMonitorForEvents(matching: movement, handler: { [weak self] event in
            self?.cursorMoved()
            return event
        }) else { fail("cannot install hot-corner mouse monitors") }
        mouseMonitors = [global, local]
        cursorMoved()
    }

    private func cursorMoved() {
        guard !mouseMonitors.isEmpty, panel.isHidden else { return }
        guard cursorInCorner() else {
            cancelDwell()
            return
        }
        guard dwellWork == nil else { return }
        let work = DispatchWorkItem { [weak self] in
            guard let self else { return }
            self.dwellWork = nil
            if self.cursorInCorner() { self.panel.show() }
        }
        dwellWork = work
        DispatchQueue.main.asyncAfter(deadline: .now() + HotCorner.dwell, execute: work)
    }

    private func cursorInCorner() -> Bool {
        guard let screen = NSScreen.screens.first else { return false }
        return HotCorner.contains(NSEvent.mouseLocation, in: screen.frame)
    }

    private func cancelDwell() {
        dwellWork?.cancel()
        dwellWork = nil
    }

    private func stopWatchingCorner() {
        mouseMonitors.forEach(NSEvent.removeMonitor)
        mouseMonitors.removeAll()
        cancelDwell()
        panel?.hide()
    }

    func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
        if cleanupComplete { return .terminateNow }
        guard !terminating else { return .terminateCancel }
        terminating = true
        stopWatchingCorner()
        connection.disconnect { [weak self] in
            self?.cleanupComplete = true
            sender.terminate(nil)
        }
        return .terminateCancel
    }
}

let application = NSApplication.shared
let delegate = ScreenApp()
application.setActivationPolicy(.accessory)
application.delegate = delegate
application.run()
