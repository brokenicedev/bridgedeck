import DeckProcess
import Foundation

/// The Go program inside the app that holds the encrypted tunnel (`gateway/cmd/bridgeclient`).
enum Engine {
    /// One line of its `-json` output.
    struct Event: Decodable {
        var event: String
        var connected: Bool?
        var message: String?
        var gateway: String?
        var address: String?
        var reachable: Bool?
        var vpn: Bool?
        /// The PC runs a bridgedeck.exe older than this app expects.
        var outdated: Bool?
        var domain: String?
        /// The VPN program in use on the PC.
        var client: String?
        var networks: [String]?
        /// Public networks the PC offers, not used until the person accepts them.
        var ask: [String]?
        /// Server names saved on the PC for the VPN in use.
        var names: [String]?
        var conflicts: [String]?
        var pcs: [PC]?

        init?(line: String) {
            guard let event = try? JSONDecoder().decode(Event.self, from: Data(line.utf8)) else { return nil }
            self = event
        }
    }

    /// A Windows PC running bridgedeck.exe on the local network.
    struct PC: Decodable, Identifiable, Hashable {
        var name: String
        var key: String
        var id: String { key }
    }

    struct Failure: LocalizedError {
        let errorDescription: String?
    }

    /// Adds the network interface. macOS shows the text above its password request.
    /// With the helper the engine asks the app first, and for the password only if that fails.
    static func interfaceOptions(helper: Bool) -> [String] {
        (helper ? ["-aiutante"] : []) + ["-tun", tr("BridgeDeck wants to add a network interface, so that every program on this Mac reaches the customer.")]
    }

    static func spec(state: URL, options: [String] = [], arguments: [String]) -> ProcessSpec {
        ProcessSpec(executable: Bundle.main.bundleURL.appending(path: "Contents/Helpers/bridgeclient").path,
                    arguments: ["-json", "-state", state.path, "-socks", ""] + options + arguments)
    }

    /// PCs on the local network, updated until the consumer stops.
    static func search() -> AsyncStream<[PC]> {
        AsyncStream { continuation in
            let task = Task {
                let spec = spec(state: .temporaryDirectory.appending(path: "bridgedeck-search.json"), arguments: ["cerca"])
                if let handle = try? ProcessRunner.start(spec) {
                    await withTaskCancellationHandler {
                        var lines = LineSplitter()
                        for await case .stdout(let data) in handle.events {
                            for line in lines.append(data) {
                                if let event = Event(line: line), event.event == "found" { continuation.yield(event.pcs ?? []) }
                            }
                        }
                    } onCancel: { handle.terminate() }
                }
                continuation.finish()
            }
            continuation.onTermination = { _ in task.cancel() }
        }
    }

    /// Asks which PC is at an address, for networks where announcements do not arrive.
    static func find(at address: String) async throws -> PC {
        let state = URL.temporaryDirectory.appending(path: "bridgedeck-search.json")
        guard let pc = try await run(state: state, ["trova", address], expecting: "found").pcs?.first else {
            throw Failure(errorDescription: explain("the gateway does not answer"))
        }
        return pc
    }

    /// The option for an address typed by the user; empty when there is none.
    static func addressOption(_ address: String) -> [String] {
        address.isEmpty ? [] : ["-address", address]
    }

    /// Runs a short command and returns the event that means success.
    @discardableResult
    static func run(state: URL, options: [String] = [], _ arguments: [String], expecting name: String) async throws -> Event {
        var spec = spec(state: state, options: options, arguments: arguments)
        spec.timeout = .seconds(45)
        let output = try await ProcessRunner.capture(spec)
        let events = output.stdoutText.split(separator: "\n").compactMap { Event(line: String($0)) }
        if output.result.succeeded, let event = events.last(where: { $0.event == name }) { return event }
        throw Failure(errorDescription: explain(events.last { $0.event == "error" }?.message ?? output.stderrText))
    }

    /// Engine errors in the user's language. Unknown ones are shown as they are.
    static func explain(_ message: String) -> String {
        if message.hasPrefix("connection: ") {
            return tr("The PC cannot be reached. Check that bridgedeck.exe is open and that Windows Firewall allows it.")
        }
        let known = message.trimmingCharacters(in: .whitespacesAndNewlines)
        switch known {
        case "": return tr("The connection engine stopped unexpectedly.")
        case "wrong or expired code": return tr("Wrong or expired code. Check it on the PC, or go back to get a new one.")
        case "the gateway does not answer", "gateway not found on this network": return tr("The PC does not answer. Check that bridgedeck.exe is open.")
        case "bridgedeck.exe is too old": return tr("bridgedeck.exe on the PC must be updated.")
        case "not a local address": return tr("This is not the address of a computer in the office. Type one like 192.168.1.15.")
        case let text where text.hasPrefix("the code has 8"): return tr("The code has 8 letters and digits, like K7QF-29XM.")
        default: return known
        }
    }
}
