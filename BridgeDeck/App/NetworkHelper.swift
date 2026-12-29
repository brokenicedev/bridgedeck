import Foundation
import Observation
import os
import ServiceManagement

/// The system helper that replaces the password request at every connection.
/// The person approves it once, in System Settings › Login Items.
@MainActor @Observable
final class NetworkHelper {
    enum Status { case off, needsApproval, on }

    private(set) var status: Status = .off
    @ObservationIgnored private let service = SMAppService.daemon(plistName: HelperIdentity.service + ".plist")
    private static let log = Logger(subsystem: "it.brokenice.bridgedeck", category: "helper")

    init() { refresh() }

    func refresh() {
        let new: Status = switch service.status {
        case .enabled: .on
        case .requiresApproval: .needsApproval
        default: .off
        }
        if new != status { status = new }
    }

    /// Notices the approval given in System Settings.
    func watch() async {
        while !Task.isCancelled {
            refresh()
            try? await Task.sleep(for: .seconds(2))
        }
    }

    /// Asks macOS to add the helper, then shows where to approve it.
    func turnOn() throws {
        do {
            try service.register()
        } catch {
            refresh()
            // Registering fails by design until the person approves.
            guard status == .needsApproval else {
                Self.log.error("register: \(error.localizedDescription, privacy: .public)")
                throw error
            }
        }
        refresh()
        if status == .needsApproval { SMAppService.openSystemSettingsLoginItems() }
    }

    func turnOff() async throws {
        try await service.unregister()
        refresh()
    }

    /// Returns what went wrong, or nil. The engine asks for the password by itself if nobody comes.
    nonisolated static func start(socket: String) async -> String? {
        guard let team = HelperIdentity.ownTeam() else { return "not signed" }
        let connection = NSXPCConnection(machServiceName: HelperIdentity.service, options: .privileged)
        connection.remoteObjectInterface = NSXPCInterface(with: HelperProtocol.self)
        connection.setCodeSigningRequirement(HelperIdentity.requirement("bridgedeck-helper", team: team))
        connection.resume()
        defer { connection.invalidate() }
        return await withCheckedContinuation { continuation in
            // XPC calls exactly one of the two.
            let proxy = connection.remoteObjectProxyWithErrorHandler { continuation.resume(returning: $0.localizedDescription) }
            guard let helper = proxy as? HelperProtocol else { return continuation.resume(returning: "no helper") }
            helper.start(socket: socket) { continuation.resume(returning: $0) }
        }
    }
}
