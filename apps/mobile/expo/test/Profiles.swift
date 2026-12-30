import Foundation

@main
struct ProfileTests {
    static func main() throws {
        let pin = String(repeating: "1", count: 64)
        let pc = try Profile("worky:\(pin)|192.168.1.2,100.70.1.2|relay.example.com")
        let relay = URL(string: "https://relay.example.com:7465/api")!
        let lan = URL(string: "https://192.168.1.2:7464/api")!
        precondition(pc.pin == pin && pc.local.count == 2 && pc.relay == relay)
        precondition(pc.candidates(last: nil, probe: false).first == lan)
        precondition(pc.candidates(last: relay, probe: false).first == relay)
        precondition(pc.candidates(last: relay, probe: true).first == lan)
        let manual = try Profile("https://private.example.org:7443/")
        precondition(manual.pin == nil && manual.local[0].path == "/api")
        for invalid in [
            "worky:\(pin)||", "worky:abc|10.0.0.1|", "worky:\(pin)|8.8.8.8|",
            "worky:\(pin)|10.0.0.1|bad.example/path", "worky:\(pin)|10.0.0.1|user@relay.example",
            "worky:\(pin)|127.0.0.1|", "worky:\(pin)|172.32.0.1|",
            "https://host.example/extra", "http://host.example", "https://host.example?x=1"
        ] {
            precondition((try? Profile(invalid)) == nil, "Invalid endpoint accepted")
        }
        print("Worky iOS profile checks passed")
    }
}
