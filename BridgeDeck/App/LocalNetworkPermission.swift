import AppKit
import Network
import Observation
import os

/// The macOS "Local Network" permission. macOS has no call to read it, so BridgeDeck
/// announces a service and looks for it: finding it means the permission is there.
/// The first attempt also makes macOS show its own request.
@MainActor @Observable
final class LocalNetworkPermission {
    enum Status: String { case unknown, granted, denied }

    private(set) var status: Status = .unknown
    @ObservationIgnored private var watching = false
    private static let log = Logger(subsystem: "it.brokenice.bridgedeck", category: "local-network")

    /// Checks until the permission is granted, so that turning it on is noticed by itself.
    func watch() async {
        guard !watching else { return }
        watching = true
        defer { watching = false }
        while !Task.isCancelled {
            let result = await Self.probe()
            // An inconclusive check does not hide a refusal already seen.
            if result != .unknown, result != status {
                status = result
                Self.log.notice("status: \(result.rawValue, privacy: .public)")
            }
            if result == .granted { return }
            try? await Task.sleep(for: .seconds(2))
        }
    }

    static func openSystemSettings() {
        for string in [
            "x-apple.systempreferences:com.apple.settings.PrivacySecurity.extension?Privacy_LocalNetwork",
            "x-apple.systempreferences:com.apple.preference.security?Privacy_LocalNetwork",
        ] {
            if let url = URL(string: string), NSWorkspace.shared.open(url) { return }
        }
    }

    private static func probe() async -> Status {
        let type = "_bridgedeck._tcp"
        let name = UUID().uuidString
        guard let listener = try? NWListener(using: .tcp) else { return .unknown }
        let browser = NWBrowser(for: .bonjour(type: type, domain: nil), using: .tcp)
        let (results, output) = AsyncStream.makeStream(of: Status.self)
        listener.service = .init(name: name, type: type)
        listener.newConnectionHandler = { $0.cancel() } // only the announcement matters
        listener.stateUpdateHandler = { state in
            if case .waiting(let error) = state, isDenied(error) { output.yield(.denied) }
        }
        browser.stateUpdateHandler = { state in
            if case .waiting(let error) = state, isDenied(error) { output.yield(.denied) }
        }
        browser.browseResultsChangedHandler = { found, _ in
            let own = found.contains { if case .service(name, _, _, _) = $0.endpoint { true } else { false } }
            if own { output.yield(.granted) }
        }
        listener.start(queue: .main)
        browser.start(queue: .main)
        let timeout = Task {
            try? await Task.sleep(for: .seconds(5))
            output.finish()
        }
        defer {
            timeout.cancel()
            listener.cancel()
            browser.cancel()
        }
        for await result in results { return result }
        return .unknown
    }

    private nonisolated static func isDenied(_ error: NWError) -> Bool {
        if case .dns(let code) = error { return code == DNSServiceErrorType(kDNSServiceErr_PolicyDenied) }
        return false
    }
}
