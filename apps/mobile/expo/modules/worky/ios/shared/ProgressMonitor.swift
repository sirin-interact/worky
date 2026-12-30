import ActivityKit
import BackgroundTasks
import UIKit
import UserNotifications
import WidgetKit

@MainActor
final class ProgressMonitor {
    static let shared = ProgressMonitor()
    private let taskID = (Bundle.main.bundleIdentifier ?? "dev.sirin.worky") + ".refresh"
    private let alertsKey = "worky.notifications"
    private var enabled: Bool { UserDefaults.standard.bool(forKey: alertsKey) }
    private var previous = WorkStatus.latest
    private var pending: Set<UUID> = []
    private var leases: [UUID: UIBackgroundTaskIdentifier] = [:]

    private func endLease(_ id: UUID) {
        if let task = leases.removeValue(forKey: id), task != .invalid {
            UIApplication.shared.endBackgroundTask(task)
        }
    }

    // Called only for opted-in sends. JS may be suspended before receiving
    // the reply, so keep the request and the refresh handoff on the main actor.
    func send(_ body: String, expected: Int) async throws -> Reply {
        guard let request = try JSONSerialization.jsonObject(with: Data(body.utf8)) as? [String: Any],
              let operation = request["op"] as? String,
              operation == "send" || operation == "resumeQueue" else { throw WorkyError.invalid }
        let id = UUID()
        pending.insert(id)
        UserDefaults.standard.set(true, forKey: alertsKey)
        leases[id] = UIApplication.shared.beginBackgroundTask(withName: "Worky send") { [weak self] in
            Task { @MainActor in self?.endLease(id) }
        }
        defer {
            pending.remove(id)
            if UIApplication.shared.applicationState != .active { schedule() }
            endLease(id)
        }
        let reply = try await Desktop.shared.request(body)
        if pending.contains(id), enabled, reply.status == 200, (reply.object?["busy"] as? Bool == true || reply.object?["monitorPending"] as? Bool == true) {
            update(running: max(previous?.running ?? 0, expected), waiting: previous?.waiting ?? 0, enabled: true)
        }
        return reply
    }

    func register() {
        BGTaskScheduler.shared.register(forTaskWithIdentifier: taskID, using: .main) { [weak self] task in
            let job = Task { @MainActor in
                let success = await self?.refresh() ?? false
                task.setTaskCompleted(success: success && !Task.isCancelled)
            }
            task.expirationHandler = { job.cancel() }
        }
    }

    func schedule() {
        guard enabled, Desktop.shared.connected,
              !pending.isEmpty || (previous?.running ?? 0) + (previous?.waiting ?? 0) > 0 else {
            BGTaskScheduler.shared.cancel(taskRequestWithIdentifier: taskID)
            return
        }
        let request = BGAppRefreshTaskRequest(identifier: taskID)
        request.earliestBeginDate = Date().addingTimeInterval(15 * 60)
        try? BGTaskScheduler.shared.submit(request)
    }

    private func refresh() async -> Bool {
        defer { schedule() }
        guard enabled, Desktop.shared.connected else { return true }
        let started = Date()
        guard let result = try? await Desktop.shared.request(#"{"op":"status"}"#),
              result.status == 200, let values = result.object,
              let running = values["running"] as? Int, let waiting = values["waiting"] as? Int,
              enabled, !Task.isCancelled else { return false }
        if let current = previous, current.checkedAt > started { return true }
        update(running: running, waiting: waiting, enabled: true)
        return true
    }

    func update(running: Int, waiting: Int, enabled allow: Bool) {
        if !allow { pending.removeAll() }
        let old = previous
        let changed = old?.running != running || old?.waiting != waiting
        let toggle = enabled != allow
        let now = Date()
        let missingActivity = allow && running + waiting > 0 &&
            UIApplication.shared.applicationState == .active &&
            ActivityAuthorizationInfo().areActivitiesEnabled && Activity<WorkActivity>.activities.isEmpty
        guard toggle || changed || missingActivity || now.timeIntervalSince(old?.checkedAt ?? .distantPast) >= 60 else { return }
        UserDefaults.standard.set(allow, forKey: alertsKey)
        let status = WorkStatus(running: running, waiting: waiting, checkedAt: now)
        previous = status
        WorkStatus.latest = status
        if changed || toggle { WidgetCenter.shared.reloadTimelines(ofKind: "WorkyStatus") }
        if allow {
            if waiting > (old?.waiting ?? 0) {
                notify(id: "approval", title: "답변이 필요해요", body: "Worky에서 요청을 확인하세요.")
            } else if running < (old?.running ?? 0) {
                notify(id: "finished", title: "작업이 끝났어요", body: "Worky에서 결과를 확인하세요.")
            }
        }
        if waiting == 0 || !allow {
            UNUserNotificationCenter.current().removeDeliveredNotifications(withIdentifiers: ["approval"])
        }
        if !allow || running + waiting == 0 {
            endActivities()
            if pending.isEmpty { BGTaskScheduler.shared.cancel(taskRequestWithIdentifier: taskID) }
        } else {
            updateActivity(status)
        }
    }

    private func notify(id: String, title: String, body: String) {
        let content = UNMutableNotificationContent()
        content.title = title
        content.body = body
        content.sound = .default
        UNUserNotificationCenter.current().add(
            UNNotificationRequest(identifier: id, content: content, trigger: nil), withCompletionHandler: nil)
    }

    private func updateActivity(_ state: WorkStatus) {
        guard ActivityAuthorizationInfo().areActivitiesEnabled else { return }
        let content = ActivityContent(state: state, staleDate: state.checkedAt.addingTimeInterval(120))
        if let current = Activity<WorkActivity>.activities.first {
            Task { await current.update(content) }
        } else if UIApplication.shared.applicationState == .active {
            _ = try? Activity.request(attributes: WorkActivity(), content: content, pushType: nil)
        }
    }

    private func endActivities() {
        for activity in Activity<WorkActivity>.activities {
            Task { await activity.end(nil, dismissalPolicy: .immediate) }
        }
    }

    func disableAlerts() {
        pending.removeAll()
        UserDefaults.standard.set(false, forKey: alertsKey)
        BGTaskScheduler.shared.cancel(taskRequestWithIdentifier: taskID)
        UNUserNotificationCenter.current().removeDeliveredNotifications(withIdentifiers: ["approval", "finished"])
        endActivities()
    }

    func reset() {
        pending.removeAll()
        previous = nil
        WorkStatus.latest = nil
        UserDefaults.standard.removeObject(forKey: alertsKey)
        BGTaskScheduler.shared.cancel(taskRequestWithIdentifier: taskID)
        UNUserNotificationCenter.current().removeAllDeliveredNotifications()
        WidgetCenter.shared.reloadTimelines(ofKind: "WorkyStatus")
        endActivities()
    }
}
