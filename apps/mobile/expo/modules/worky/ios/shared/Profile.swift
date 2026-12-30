import Foundation
import Security

enum WorkyError: String, LocalizedError {
    case address = "PC 연결 주소를 확인하세요."
    case network = "PC의 모바일 연결과 로컬 네트워크 권한 또는 Relay 상태를 확인하세요."
    case keychain = "iPhone을 잠금 해제한 뒤 다시 시도하세요."
    case expired = "PC에서 새 연결 링크를 발급하세요."
    case invalid = "잘못된 요청 또는 PC 응답입니다."
    case busy = "진행 중인 작업을 먼저 마쳐 주세요."
    var errorDescription: String? { rawValue }
}

struct Profile: Equatable {
    let pin: String?
    let local: [URL]
    let relay: URL?

    init(_ address: String) throws {
        guard address.utf8.count <= 1024 else { throw WorkyError.address }
        if !address.hasPrefix("worky:") {
            guard var parts = URLComponents(string: address), parts.scheme == "https",
                  let host = parts.host, !host.isEmpty, parts.user == nil, parts.password == nil,
                  parts.query == nil, parts.fragment == nil, ["", "/"].contains(parts.path),
                  (1...65535).contains(parts.port ?? 443) else { throw WorkyError.address }
            parts.path = "/api"
            guard let url = parts.url else { throw WorkyError.address }
            pin = nil
            local = [url]
            relay = nil
            return
        }
        let fields = address.components(separatedBy: "|")
        guard fields.count == 3 else { throw WorkyError.address }
        let hash = String(fields[0].dropFirst(6))
        guard Self.isHex(hash, length: 64) else { throw WorkyError.address }
        pin = hash
        let hosts = fields[1].isEmpty ? [] : fields[1].components(separatedBy: ",")
        guard hosts.count <= 6 else { throw WorkyError.address }
        local = try hosts.map { host in
            let ip = host.split(separator: ".").compactMap { UInt8($0) }
            guard ip.count == 4, ip.map({ String($0) }).joined(separator: ".") == host,
                  ip[0] == 10 || (ip[0] == 192 && ip[1] == 168) ||
                  (ip[0] == 172 && (16...31).contains(ip[1])) ||
                  (ip[0] == 100 && (64...127).contains(ip[1])),
                  let url = URL(string: "https://\(host):7464/api") else { throw WorkyError.address }
            return url
        }
        let name = fields[2]
        if name.isEmpty {
            guard !local.isEmpty else { throw WorkyError.address }
            relay = nil
        } else {
            guard name.utf8.count <= 253,
                  name.range(of: #"^(?:[a-z0-9][a-z0-9-]{0,62}\.)+[a-z]{2,63}\z"#, options: .regularExpression) != nil,
                  let url = URL(string: "https://\(name):7465/api") else { throw WorkyError.address }
            relay = url
        }
    }

    static func isHex(_ input: String, length: Int) -> Bool {
        input.utf8.count == length && input.utf8.allSatisfy { (48...57).contains($0) || (97...102).contains($0) }
    }

    func candidates(last: URL?, probe: Bool) -> [URL] {
        var list = local
        if let relay { list.append(relay) }
        if let last, list.contains(last), last != relay || !probe {
            list.removeAll { $0 == last }
            list.insert(last, at: 0)
        }
        return list
    }
}

struct DeviceKey: Codable {
    let address: String
    let token: String

    private static var query: [String: Any] {
        [kSecClass as String: kSecClassGenericPassword,
         kSecAttrService as String: Bundle.main.bundleIdentifier ?? "dev.sirin.worky",
         kSecAttrAccount as String: "paired-desktop"]
    }

    static func load() -> Self? {
        var options = query
        options[kSecReturnData as String] = true
        var result: CFTypeRef?
        guard SecItemCopyMatching(options as CFDictionary, &result) == errSecSuccess,
              let data = result as? Data else { return nil }
        return try? JSONDecoder().decode(Self.self, from: data)
    }

    func save() throws {
        let values: [String: Any] = [
            kSecValueData as String: try JSONEncoder().encode(self),
            kSecAttrAccessible as String: kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
        ]
        var status = SecItemUpdate(Self.query as CFDictionary, values as CFDictionary)
        if status == errSecItemNotFound {
            let add = Self.query.merging(values) { _, new in new }
            status = SecItemAdd(add as CFDictionary, nil)
        }
        guard status == errSecSuccess else { throw WorkyError.keychain }
    }

    static func delete() throws {
        let status = SecItemDelete(query as CFDictionary)
        guard status == errSecSuccess || status == errSecItemNotFound else { throw WorkyError.keychain }
    }
}
