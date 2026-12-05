import AppKit
import SwiftUI

@main
struct TailgateApp: App {
    @NSApplicationDelegateAdaptor(AppDelegate.self) private var appDelegate
    @State private var model = AppModel.shared

    var body: some Scene {
        MenuBarExtra {
            MenuContent()
                .environment(model)
        } label: {
            MenuBarLabel()
                .environment(model)
        }
        .menuBarExtraStyle(.menu)

        Window("Tailgate", id: "dashboard") {
            DashboardView()
                .environment(model)
                .onAppear { appDelegate.dashboardDidAppear() }
        }
        .defaultSize(width: 1040, height: 700)
        .defaultLaunchBehavior(.suppressed)
        .commands {
            CommandGroup(replacing: .appSettings) {
                Button("Settings…") {
                    NSApp.setActivationPolicy(.regular)
                    NotificationCenter.default.post(name: .tailgateOpenSettings, object: nil)
                }
                .keyboardShortcut(",", modifiers: .command)
            }
        }

        Settings {
            SettingsView()
                .environment(model)
                .onAppear { appDelegate.settingsDidAppear() }
        }
    }
}
