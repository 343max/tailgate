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

        let center = NotificationCenter.default
        for name in [NSWindow.didBecomeKeyNotification, NSWindow.didBecomeMainNotification] {
            center.addObserver(
                self,
                selector: #selector(appWindowDidBecomeActive(_:)),
                name: name,
                object: nil
            )
        }
        center.addObserver(
            self,
            selector: #selector(windowWillClose(_:)),
            name: NSWindow.willCloseNotification,
            object: nil
        )

        AppModel.shared.start()
        updateActivationPolicy()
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
        if NSApp.activationPolicy() != .regular {
            NSApp.setActivationPolicy(.regular)
        }
        NSApp.activate()
    }

    @objc private func appWindowDidBecomeActive(_ note: Notification) {
        guard let window = note.object as? NSWindow, isAppWindow(window) else { return }
        activateRegular()
    }

    @objc private func windowWillClose(_ note: Notification) {
        guard note.object is NSWindow else { return }
        // Wait for the closing window to leave the screen before deciding
        // whether any app window remains.
        Task { @MainActor [weak self] in
            try? await Task.sleep(for: .milliseconds(120))
            self?.updateActivationPolicy()
        }
    }

    private func updateActivationPolicy() {
        guard !isTerminating else { return }
        if NSApp.windows.contains(where: isAppWindow) {
            if NSApp.activationPolicy() != .regular {
                NSApp.setActivationPolicy(.regular)
            }
        } else if NSApp.activationPolicy() != .accessory {
            NSApp.setActivationPolicy(.accessory)
        }
    }

    /// Only real app windows count towards the activation policy. The menu bar
    /// extra, hover previews, Quick Look panels and similar utility windows
    /// cannot become main and must not bring back the Dock icon.
    private func isAppWindow(_ window: NSWindow) -> Bool {
        guard !(window is NSPanel) else { return false }
        // A miniaturized window reports neither `isVisible` nor `canBecomeMain`
        // but is still open, so the Dock icon has to stay.
        return window.isMiniaturized || (window.isVisible && window.canBecomeMain)
    }
}
