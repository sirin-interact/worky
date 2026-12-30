import ExpoModulesCore
import UIKit
import UserNotifications

public final class WorkySubscriber: ExpoAppDelegateSubscriber {
    public func application(_ application: UIApplication, didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]? = nil) -> Bool {
        MainActor.assumeIsolated { ProgressMonitor.shared.register() }
        return true
    }

    public func applicationDidEnterBackground(_ application: UIApplication) {
        MainActor.assumeIsolated { ProgressMonitor.shared.schedule() }
    }
}

public final class WorkyModule: Module {
    public func definition() -> ModuleDefinition {
        Name("WorkyBridge")

        AsyncFunction("connected") { () async -> Bool in
            await MainActor.run { Desktop.shared.connected }
        }
        AsyncFunction("pair") { (address: String, code: String) async throws -> String in
            try await Desktop.shared.pair(address: address, code: code)
        }
        AsyncFunction("request") { (body: String) async throws -> [String: Any] in
            let reply = try await Desktop.shared.request(body)
            return ["status": reply.status, "body": String(decoding: reply.data, as: UTF8.self), "route": reply.path]
        }
        AsyncFunction("requestMonitored") { (body: String, expected: Int) async throws -> [String: Any] in
            let reply = try await ProgressMonitor.shared.send(body, expected: expected)
            return ["status": reply.status, "body": String(decoding: reply.data, as: UTF8.self), "route": reply.path]
        }
        AsyncFunction("clear") { () async throws in
            try await MainActor.run { try Desktop.shared.clear() }
        }
        AsyncFunction("stopMonitoring") { () async in
            await MainActor.run { ProgressMonitor.shared.disableAlerts() }
        }
        AsyncFunction("alerts") { () async throws -> Bool in
            try await UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .sound, .badge])
        }
        AsyncFunction("report") { (running: Int, waiting: Int, enabled: Bool) async in
            await MainActor.run {
                if Desktop.shared.connected {
                    ProgressMonitor.shared.update(running: running, waiting: waiting, enabled: enabled)
                    if UIApplication.shared.applicationState != .active {
                        ProgressMonitor.shared.schedule()
                    }
                }
            }
        }
    }
}
