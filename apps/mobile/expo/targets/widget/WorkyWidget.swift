import ActivityKit
import SwiftUI
import WidgetKit

private let mint = Color(red: 0.42, green: 0.89, blue: 0.8)
private let graphite = Color(red: 0.08, green: 0.094, blue: 0.11)

struct Entry: TimelineEntry {
    let date: Date
    let status: WorkStatus?
}

struct Provider: TimelineProvider {
    func placeholder(in context: Context) -> Entry {
        Entry(date: Date(), status: WorkStatus(running: 2, waiting: 1, checkedAt: Date()))
    }
    func getSnapshot(in context: Context, completion: @escaping (Entry) -> Void) {
        completion(context.isPreview ? placeholder(in: context) : Entry(date: Date(), status: WorkStatus.latest))
    }
    func getTimeline(in context: Context, completion: @escaping (Timeline<Entry>) -> Void) {
        completion(Timeline(entries: [Entry(date: Date(), status: WorkStatus.latest)],
                            policy: .after(Date().addingTimeInterval(900))))
    }
}

struct StatusView: View {
    let state: WorkStatus?
    var stale = false
    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Label("Worky", systemImage: "terminal.fill").font(.headline).foregroundStyle(mint)
            if let state {
                Text(state.label).font(.subheadline.bold()).foregroundStyle(state.waiting > 0 ? Color.orange : Color.white)
                    .lineLimit(2).minimumScaleFactor(0.8)
                if state.waiting > 0 {
                    Text("진행 중 \(state.running)건").font(.caption)
                }
                HStack(spacing: 3) {
                    Text(stale ? "마지막 확인" : "확인")
                    Text(state.checkedAt, style: .relative)
                    Text("전")
                }.font(.caption2).foregroundStyle(.secondary).lineLimit(1).minimumScaleFactor(0.7)
            } else {
                Text("앱에서 PC를 연결하세요").font(.subheadline)
            }
        }.frame(maxWidth: .infinity, alignment: .leading).foregroundStyle(.white)
    }
}

struct WorkyWidget: Widget {
    var body: some WidgetConfiguration {
        StaticConfiguration(kind: "WorkyStatus", provider: Provider()) { entry in
            StatusView(state: entry.status).containerBackground(graphite, for: .widget)
        }
        .configurationDisplayName("Worky 작업 현황")
        .description("마지막으로 확인한 작업 및 승인 요청 수를 표시합니다.")
        .supportedFamilies([.systemSmall, .systemMedium])
    }
}

struct WorkyLive: Widget {
    var body: some WidgetConfiguration {
        ActivityConfiguration(for: WorkActivity.self) { context in
            StatusView(state: context.state, stale: context.isStale)
                .padding(16).activityBackgroundTint(graphite).activitySystemActionForegroundColor(mint)
        } dynamicIsland: { context in
            DynamicIsland {
                DynamicIslandExpandedRegion(.leading) {
                    Label("Worky", systemImage: "terminal.fill").foregroundStyle(mint)
                }
                DynamicIslandExpandedRegion(.trailing) {
                    Text(context.state.checkedAt, style: .time).font(.caption)
                }
                DynamicIslandExpandedRegion(.bottom) {
                    Text(context.isStale ? "앱에서 최신 상태 확인" : context.state.label)
                }
            } compactLeading: {
                Image(systemName: "terminal.fill").foregroundStyle(mint)
            } compactTrailing: {
                Text(context.isStale ? "…" : String(context.state.running))
            } minimal: {
                Image(systemName: context.state.waiting > 0 ? "exclamationmark.bubble.fill" : "terminal.fill")
            }
        }
    }
}

@main
struct WorkyWidgets: WidgetBundle {
    var body: some Widget {
        WorkyWidget()
        WorkyLive()
    }
}
