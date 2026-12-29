import Foundation

/// What the app may ask the system helper. Shared by the app and Helper/main.swift.
@objc protocol HelperProtocol {
    /// Starts the network part, which connects to the engine's private socket. Replies nil when it started.
    nonisolated func start(socket: String, reply: @escaping @Sendable (String?) -> Void)
}

nonisolated enum HelperIdentity {
    static let service = "it.brokenice.bridgedeck.helper"
    static let app = "it.brokenice.bridgedeck"
    static let engine = "bridgeclient"

    /// Only code signed by the same team, with this identifier.
    static func requirement(_ identifier: String, team: String) -> String {
        "anchor apple generic and identifier \"\(identifier)\" and certificate leaf[subject.OU] = \"\(team)\""
    }

    /// The team that signed the running program.
    static func ownTeam() -> String? {
        var code: SecCode?, file: SecStaticCode?, info: CFDictionary?
        guard SecCodeCopySelf([], &code) == errSecSuccess, let code,
              SecCodeCopyStaticCode(code, [], &file) == errSecSuccess, let file,
              SecCodeCopySigningInformation(file, SecCSFlags(rawValue: kSecCSSigningInformation), &info) == errSecSuccess
        else { return nil }
        return (info as? [String: Any])?[kSecCodeInfoTeamIdentifier as String] as? String
    }
}
