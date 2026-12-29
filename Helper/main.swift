// The system helper: macOS runs it as root after one approval in System Settings.
//
// It does one thing: when the BridgeDeck app asks, it starts the network part of
// the engine (bridgeclient _scheda), which adds the interface and removes it when
// the engine closes. It accepts only the app signed by the same team, and runs only
// an engine signed by the same team, from a copy that nobody else can change.
import Foundation
import Security

struct Refusal: LocalizedError {
    let errorDescription: String?
    init(_ text: String) { errorDescription = text }
}

/// Copies the engine into `folder` and checks the copy, so it cannot change in between.
func verifiedEngine(_ source: URL, team: String, in folder: URL) throws -> URL {
    let copy = folder.appending(path: HelperIdentity.engine)
    try FileManager.default.copyItem(at: source, to: copy)
    var code: SecStaticCode?, requirement: SecRequirement?
    guard SecStaticCodeCreateWithPath(copy as CFURL, [], &code) == errSecSuccess, let code,
          SecRequirementCreateWithString(HelperIdentity.requirement(HelperIdentity.engine, team: team) as CFString, [], &requirement) == errSecSuccess
    else { throw Refusal("the engine cannot be checked") }
    let flags = SecCSFlags(rawValue: kSecCSStrictValidate | kSecCSCheckAllArchitectures)
    guard SecStaticCodeCheckValidity(code, flags, requirement) == errSecSuccess else { throw Refusal("the engine's signature is not valid") }
    return copy
}

func engineBesideHelper() -> URL {
    URL(filePath: Bundle.main.executablePath ?? CommandLine.arguments[0]).resolvingSymlinksInPath()
        .deletingLastPathComponent().appending(path: HelperIdentity.engine)
}

final class Helper: NSObject, NSXPCListenerDelegate, HelperProtocol {
    private let team: String
    private let queue = DispatchQueue(label: "helper")
    private var running: [Process] = []
    private var idle: DispatchWorkItem?

    init(team: String) { self.team = team }

    func listener(_ listener: NSXPCListener, shouldAcceptNewConnection connection: NSXPCConnection) -> Bool {
        connection.exportedInterface = NSXPCInterface(with: HelperProtocol.self)
        connection.exportedObject = self
        connection.resume()
        return true
    }

    func start(socket: String, reply: @escaping @Sendable (String?) -> Void) {
        let user = NSXPCConnection.current()?.effectiveUserIdentifier
        queue.async {
            do {
                try self.launch(socket: socket, user: user)
                reply(nil)
            } catch {
                NSLog("refused: %@", error.localizedDescription)
                reply(error.localizedDescription)
            }
            self.scheduleExit()
        }
    }

    private func launch(socket: String, user: uid_t?) throws {
        var info = stat()
        guard socket.wholeMatch(of: #//tmp/bridgedeck[0-9]+/s/#) != nil, lstat(socket, &info) == 0,
              info.st_mode & S_IFMT == S_IFSOCK, info.st_uid == user
        else { throw Refusal("not a BridgeDeck socket") }
        guard running.count < 4 else { throw Refusal("too many connections") }

        let folder = URL(filePath: "/private/var/run/\(HelperIdentity.service)-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: false, attributes: [.posixPermissions: 0o700])
        let process = Process()
        do {
            process.executableURL = try verifiedEngine(engineBesideHelper(), team: team, in: folder)
            process.arguments = ["_scheda", socket]
            process.environment = ["PATH": "/usr/bin:/bin:/usr/sbin:/sbin"]
            process.terminationHandler = { ended in
                try? FileManager.default.removeItem(at: folder)
                self.queue.async {
                    self.running.removeAll { $0 === ended }
                    self.scheduleExit()
                }
            }
            try process.run()
        } catch {
            try? FileManager.default.removeItem(at: folder)
            throw error
        }
        running.append(process)
    }

    /// macOS starts the helper again when needed: ending it lets updates of the app take effect.
    func scheduleExit() {
        idle?.cancel()
        let work = DispatchWorkItem { if self.running.isEmpty { exit(0) } }
        idle = work
        queue.asyncAfter(deadline: .now() + 20, execute: work)
    }
}

guard let team = HelperIdentity.ownTeam() else {
    NSLog("BridgeDeck's helper is not signed: it does not start")
    exit(78)
}

// For tests: "--check" verifies the engine as the helper would, without privileges.
if CommandLine.arguments.dropFirst().first == "--check" {
    let folder = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
    var code: Int32 = 0
    do {
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: false)
        let source = CommandLine.arguments.count > 2 ? URL(filePath: CommandLine.arguments[2]) : engineBesideHelper()
        _ = try verifiedEngine(source, team: team, in: folder)
        print("ok")
    } catch {
        print(error.localizedDescription)
        code = 1
    }
    try? FileManager.default.removeItem(at: folder)
    exit(code)
}

let helper = Helper(team: team)
let listener = NSXPCListener(machServiceName: HelperIdentity.service)
listener.setConnectionCodeSigningRequirement(HelperIdentity.requirement(HelperIdentity.app, team: team))
listener.delegate = helper
listener.resume()
helper.scheduleExit()
dispatchMain()
