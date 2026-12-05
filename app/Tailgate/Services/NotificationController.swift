import Foundation
import UserNotifications

enum NotificationRoute: Sendable, Equatable {
    case host(String)
    case dashboard
    case settings

    var userInfo: [String: String] {
        switch self {
        case .host(let name): ["route": "host", "host": name]
        case .dashboard: ["route": "dashboard"]
        case .settings: ["route": "settings"]
        }
    }

    init(userInfo: [AnyHashable: Any]) {
        switch userInfo["route"] as? String {
        case "host":
            self = .host(userInfo["host"] as? String ?? "")
        case "settings":
            self = .settings
        default:
            self = .dashboard
        }
    }
}

@MainActor
final class NotificationController: NSObject {
    static let shared = NotificationController()

    var onOpenRoute: ((NotificationRoute) -> Void)?

    private var requestedThisLaunch = false

    func configure() {
        UNUserNotificationCenter.current().delegate = self
    }

    func requestAuthorizationIfNeeded() async {
        guard !requestedThisLaunch else { return }
        requestedThisLaunch = true
        let center = UNUserNotificationCenter.current()
        let settings = await center.notificationSettings()
        guard settings.authorizationStatus == .notDetermined else { return }
        _ = try? await center.requestAuthorization(options: [.alert])
    }

    func post(title: String, body: String, route: NotificationRoute) {
        let content = UNMutableNotificationContent()
        content.title = title
        content.body = body
        content.userInfo = route.userInfo
        content.sound = nil
        let request = UNNotificationRequest(
            identifier: "de.343max.tailgate.\(UUID().uuidString)",
            content: content,
            trigger: nil
        )
        UNUserNotificationCenter.current().add(request)
    }
}

extension NotificationController: UNUserNotificationCenterDelegate {
    nonisolated func userNotificationCenter(
        _ center: UNUserNotificationCenter,
        willPresent notification: UNNotification,
        withCompletionHandler completionHandler: @escaping (UNNotificationPresentationOptions) -> Void
    ) {
        // Banners only: no sounds, no Notification Center list entries.
        completionHandler([.banner])
    }

    nonisolated func userNotificationCenter(
        _ center: UNUserNotificationCenter,
        didReceive response: UNNotificationResponse,
        withCompletionHandler completionHandler: @escaping () -> Void
    ) {
        let route = NotificationRoute(userInfo: response.notification.request.content.userInfo)
        Task { @MainActor in
            self.onOpenRoute?(route)
        }
        completionHandler()
    }
}
