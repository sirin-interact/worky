import ActivityKit
import Foundation

// The extension reads counts and a timestamp only. Never share a device key,
// project names, prompts, or a network endpoint with the widget.
struct WorkStatus: Codable, Hashable {
    var running: Int
    var waiting: Int
    var checkedAt: Date

    var label: String {
        if waiting > 0 { return "답변 필요 \(waiting)건" }
        if running > 0 { return "작업 중 \(running)건" }
        return "진행 중인 작업 없음"
    }

    private static let store = (Bundle.main.object(forInfoDictionaryKey: "WorkyAppGroup") as? String)
        .flatMap { UserDefaults(suiteName: $0) }
    static var latest: WorkStatus? {
        get {
            guard let data = store?.data(forKey: "workStatus") else { return nil }
            return try? JSONDecoder().decode(Self.self, from: data)
        }
        set {
            if let value = newValue, let data = try? JSONEncoder().encode(value) {
                store?.set(data, forKey: "workStatus")
            } else {
                store?.removeObject(forKey: "workStatus")
            }
        }
    }
}

struct WorkActivity: ActivityAttributes {
    typealias ContentState = WorkStatus
}
