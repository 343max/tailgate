import AppKit
import SwiftUI

@MainActor
final class AppDelegate: NSObject, NSApplicationDelegate {
    private var isTerminating = false

    func applicationDidFinishLaunching(_ notification: Notification) {
        NSApp.setActivationPolicy(.accessory)

        // The test host shares the app bundle identifier but must be allowed
        // to run alongside a developer's instance.
        if !AppModel.isRunningTests, activateExistingInstanceIfNeeded() {
            return
        }

        AppModel.shared.start()
        NotificationCenter.default.addObserver(
            self,
            selector: #selector(windowWillClose(_:)),
            name: NSWindow.willCloseNotification,
            object: nil
        )
    }

    private func activateExistingInstanceIfNeeded() -> Bool {
        let bundleID = Bundle.main.bundleIdentifier ?? "de.343max.tailgate"
        let currentPID = ProcessInfo.processInfo.processIdentifier
        let others = NSRunningApplication.runningApplications(withBundleIdentifier: bundleID)
            .filter { $0.processIdentifier != currentPID && !$0.isTerminated }
        guard let other = others.first else { return false }

        other.activate(options: [.activateAllWindows])
        // This instance has not initialized AppModel and has not spawned a
        // daemon. Calling NSApp.terminate synchronously this early can
        // deadlock inside AppKit's termination wait, so exit directly after
        // giving the existing instance a moment to come forward.
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.2) {
            exit(0)
        }
        return true
    }

    func applicationShouldHandleReopen(_ sender: NSApplication, hasVisibleWindows flag: Bool) -> Bool {
        showDashboard()
        return true
    }

    func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
        guard !isTerminating else { return .terminateNow }
        isTerminating = true
        Task { @MainActor in
            await AppModel.shared.prepareForQuit()
            sender.reply(toApplicationShouldTerminate: true)
        }
        return .terminateLater
    }

    func showDashboard() {
        activateRegular()
        NotificationCenter.default.post(name: .tailgateOpenDashboard, object: nil)
    }

    func dashboardDidAppear() {
        activateRegular()
    }

    func settingsDidAppear() {
        activateRegular()
    }

    func activateRegular() {
        NSApp.setActivationPolicy(.regular)
        NSApp.activate()
    }

    @objc private func windowWillClose(_ note: Notification) {
        guard let window = note.object as? NSWindow, isRelevantWindow(window) else { return }
        Task { @MainActor [weak self] in
            try? await Task.sleep(for: .milliseconds(120))
            self?.updateActivationPolicy()
        }
    }

    private func updateActivationPolicy() {
        let hasRelevantWindow = NSApp.windows.contains { window in
            window.isVisible && isRelevantWindow(window)
        }
        if !hasRelevantWindow {
            NSApp.setActivationPolicy(.accessory)
        }
    }

    private func isRelevantWindow(_ window: NSWindow) -> Bool {
        let identifier = window.identifier?.rawValue ?? ""
        if identifier == "dashboard" || identifier == "settings" { return true }
        return window.title == "Tailgate" || window.title == "Settings"
    }
}
