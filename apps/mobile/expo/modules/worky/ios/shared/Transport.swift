import Foundation
import CryptoKit
import Network
import Security

// A session is scoped to one PC. Manual HTTPS uses system trust. For QR
// profiles the QR identifies the exact leaf, regardless of the transport.
private final class Trust: NSObject, URLSessionTaskDelegate, @unchecked Sendable {
    let pin: String?
    init(_ pin: String?) { self.pin = pin }

    func urlSession(_ session: URLSession, didReceive challenge: URLAuthenticationChallenge,
                    completionHandler: @escaping (URLSession.AuthChallengeDisposition, URLCredential?) -> Void) {
        guard let pin else { completionHandler(.performDefaultHandling, nil); return }
        let space = challenge.protectionSpace
        guard space.authenticationMethod == NSURLAuthenticationMethodServerTrust,
              let trust = space.serverTrust,
              let chain = SecTrustCopyCertificateChain(trust) as? [SecCertificate],
              let leaf = chain.first else {
            completionHandler(.cancelAuthenticationChallenge, nil)
            return
        }
        let hash = SHA256.hash(data: SecCertificateCopyData(leaf) as Data)
            .map { String(format: "%02x", $0) }.joined()
        guard hash == pin,
              SecTrustSetPolicies(trust, SecPolicyCreateSSL(true, "worky.local" as CFString)) == errSecSuccess,
              SecTrustSetAnchorCertificates(trust, [leaf] as CFArray) == errSecSuccess,
              SecTrustSetAnchorCertificatesOnly(trust, true) == errSecSuccess,
              SecTrustSetNetworkFetchAllowed(trust, false) == errSecSuccess,
              SecTrustEvaluateWithError(trust, nil) else {
            completionHandler(.cancelAuthenticationChallenge, nil)
            return
        }
        completionHandler(.useCredential, URLCredential(trust: trust))
    }

    func urlSession(_ session: URLSession, task: URLSessionTask,
                    willPerformHTTPRedirection response: HTTPURLResponse, newRequest request: URLRequest,
                    completionHandler: @escaping (URLRequest?) -> Void) {
        completionHandler(nil)
    }
}

struct Reply {
    let status: Int
    let data: Data
    let path: String
    var object: [String: Any]? { (try? JSONSerialization.jsonObject(with: data)) as? [String: Any] }
}

@MainActor
final class Transport {
    let profile: Profile
    private let session: URLSession
    private let monitor = NWPathMonitor()
    private var last: URL?
    private var probeAt = Date.distantPast

    init(_ profile: Profile) {
        self.profile = profile
        let config = URLSessionConfiguration.ephemeral
        config.urlCache = nil
        config.httpCookieStorage = nil
        config.urlCredentialStorage = nil
        config.timeoutIntervalForResource = 70
        config.waitsForConnectivity = false
        config.tlsMinimumSupportedProtocolVersion = .TLSv12
        session = URLSession(configuration: config, delegate: Trust(profile.pin), delegateQueue: nil)
        monitor.pathUpdateHandler = { [weak self] _ in
            Task { @MainActor in
                self?.last = nil
                self?.probeAt = .distantPast
            }
        }
        monitor.start(queue: .main)
    }

    deinit {
        monitor.cancel()
        session.invalidateAndCancel()
    }

    // Probe with an unauthenticated HEAD, never duplicate a POST if a request
    // is interrupted. The desktop's API deliberately rejects HEAD with 404.
    private func endpoint() async throws -> URL {
        for url in profile.candidates(last: last, probe: Date() >= probeAt) {
            try Task.checkCancellation()
            if url == last || profile.pin == nil {
                if url == profile.relay && Date() >= probeAt { probeAt = Date().addingTimeInterval(30) }
                return url
            }
            var request = URLRequest(url: url, timeoutInterval: url == profile.relay ? 7 : 2)
            request.httpMethod = "HEAD"
            if let (_, response) = try? await session.data(for: request),
               let http = response as? HTTPURLResponse, http.statusCode == 404 {
                if url == profile.relay { probeAt = Date().addingTimeInterval(30) }
                return url
            }
        }
        throw WorkyError.network
    }

    func send(_ body: Data, bearer: String) async throws -> Reply {
        guard body.count <= 6_500_000 else { throw WorkyError.invalid }
        let url = try await endpoint()
        var request = URLRequest(url: url, timeoutInterval: 65)
        request.httpMethod = "POST"
        request.httpBody = body
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        request.setValue("Bearer " + bearer, forHTTPHeaderField: "Authorization")
        do {
            let (data, response) = try await session.data(for: request)
            guard let http = response as? HTTPURLResponse, data.count <= 12_000_000,
                  !(300...399).contains(http.statusCode) else { throw WorkyError.invalid }
            last = url
            return Reply(status: http.statusCode, data: data, path: url == profile.relay ? "Relay" : "직접 연결")
        } catch {
            if last == url { last = nil }
            throw WorkyError.network
        }
    }
}

@MainActor
final class Desktop {
    static let shared = Desktop()
    private var device = DeviceKey.load()
    private var transport: Transport?
    private var pairing = false
    var connected: Bool { device != nil }

    func pair(address: String, code: String) async throws -> String {
        guard !pairing, !connected else { throw WorkyError.busy }
        guard Profile.isHex(code, length: 32) else { throw WorkyError.expired }
        pairing = true
        defer { pairing = false }
        let link = Transport(try Profile(address))
        let data = try JSONSerialization.data(withJSONObject: ["op": "pair", "model": "iPhone"])
        let reply = try await link.send(data, bearer: code)
        guard reply.status == 200, let token = reply.object?["key"] as? String,
              Profile.isHex(token, length: 64) else { throw WorkyError.expired }
        let key = DeviceKey(address: address, token: token)
        do { try key.save() } catch {
            _ = try? await link.send(Data(#"{"op":"forget"}"#.utf8), bearer: token)
            throw error
        }
        device = key
        transport = link
        return reply.path
    }

    func clear() throws {
        try DeviceKey.delete()
        device = nil
        transport = nil
        ProgressMonitor.shared.reset()
    }

    func request(_ body: String) async throws -> Reply {
        let data = Data(body.utf8)
        guard let object = try JSONSerialization.jsonObject(with: data) as? [String: Any],
              let op = object["op"] as? String, op != "pair" else { throw WorkyError.invalid }
        guard let key = device else { return Reply(status: 401, data: Data(), path: "") }
        if transport == nil { transport = Transport(try Profile(key.address)) }
        guard let link = transport else { throw WorkyError.network }
        let reply = try await link.send(data, bearer: key.token)
        guard device?.token == key.token else { throw WorkyError.expired }
        if reply.status == 401 { try clear() }
        if op == "sync", reply.status == 200, device?.address == key.address,
           let pin = link.profile.pin, let routes = reply.object?["routes"] as? [String: Any],
           let hosts = routes["l"] as? [String], let relay = routes["r"] as? String {
            let updated = "worky:" + pin + "|" + hosts.joined(separator: ",") + "|" + relay
            if updated != key.address, let profile = try? Profile(updated) {
                let next = DeviceKey(address: updated, token: key.token)
                try next.save()
                device = next
                transport = Transport(profile)
            }
        }
        return reply
    }
}
