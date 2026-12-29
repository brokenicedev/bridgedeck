import Foundation
import Observation

/// This Mac lends its VPN to other Macs, as bridgedeck.exe does on Windows. The engine
/// does the work; access ends with the sharing, so nobody ever needs the VPN's password.
@MainActor @Observable
final class Sharing {
    struct State: Decodable, Equatable {
        struct VPN: Decodable, Equatable, Identifiable {
            var id: String
            var client: String
            var saved: String
            var name: String
            var program: String
            var networks: Int
            var connected: Bool
            var inUse: Bool
            var canOpen: Bool
        }
        struct Hosts: Decodable, Equatable, Identifiable {
            var id: String
            var name: String
            var text: String
            var on: Bool
            var count: Int
            var unreachable: Int
            var taken: Int
            var by: String
        }
        struct Mac: Decodable, Equatable, Identifiable {
            var key: String
            var name: String
            var online: Bool
            var id: String { key }
        }
        var name: String
        var online: Bool
        var vpn: String
        var full: Bool
        var choose: Bool
        var networks: [String]
        var vpns: [VPN]?
        var hosts: [Hosts]?
        var macs: [Mac]
    }

    struct Code: Equatable {
        var mac: String
        var text: String
        var expires: Date
        var problem: String?
    }

    private struct Event: Decodable {
        var event: String
        var message: String?
        var state: State?
        var mac: String?
        var code: String?
        var paired: Bool?
        var expires: Double?
    }

    /// How long the sharing lasts, in hours; 0 until it is turned off.
    static let durations = [1, 2, 4, 0]

    private(set) var isOn = false
    private(set) var state: State?
    private(set) var code: Code?
    /// When the sharing ends by itself.
    private(set) var end: Date?
    private(set) var logLines: [String] = []
    var error: String?
    /// Result of the last save, for the editor.
    private(set) var saveResult: SaveResult?
    enum SaveResult: Equatable { case saved, failed(String) }

    @ObservationIgnored private var process: Process?
    @ObservationIgnored private var input: FileHandle?
    @ObservationIgnored private var reading: Task<Void, Never>?
    @ObservationIgnored private var timer: Task<Void, Never>?
    @ObservationIgnored private var awake: NSObjectProtocol?

    func start(file: URL, hours: Int) {
        guard !isOn else { return }
        error = nil
        let process = Process(), stdin = Pipe(), stdout = Pipe()
        process.executableURL = Bundle.main.bundleURL.appending(path: "Contents/Helpers/bridgeclient")
        process.arguments = ["-state", file.path, "condividi", Host.current().localizedName ?? ""]
        process.standardInput = stdin
        process.standardOutput = stdout
        process.standardError = FileHandle.nullDevice
        do { try process.run() } catch {
            self.error = error.localizedDescription
            return
        }
        // Writing to an engine that has just ended must not end the app too.
        _ = fcntl(stdin.fileHandleForWriting.fileDescriptor, F_SETNOSIGPIPE, 1)
        self.process = process
        input = stdin.fileHandleForWriting
        isOn = true
        awake = ProcessInfo.processInfo.beginActivity(options: .idleSystemSleepDisabled, reason: "Sharing the VPN")
        setEnd(hours: hours)
        let output = stdout.fileHandleForReading
        reading = Task {
            do {
                for try await line in output.bytes.lines { receive(line) }
            } catch { self.error = error.localizedDescription }
            finished()
        }
    }

    /// Ends the sharing and waits until the port is free.
    func stop() async {
        try? input?.close() // the engine ends with its input
        input = nil
        await reading?.value
    }

    func setEnd(hours: Int) {
        timer?.cancel()
        end = hours > 0 ? Date.now.addingTimeInterval(Double(hours) * 3600) : nil
        guard let end else { return }
        timer = Task {
            // Short waits: the Mac may sleep in between.
            while Date.now < end {
                do { try await Task.sleep(for: .seconds(min(20, max(0.1, end.timeIntervalSinceNow)))) } catch { return }
            }
            await stop()
        }
    }

    func openVPN(_ vpn: State.VPN) { send(["do": "vpn-open", "id": vpn.client]) }
    func use(_ vpn: State.VPN) { send(["do": "vpn-use", "id": vpn.id]) }
    func revoke(_ mac: State.Mac) { send(["do": "revoke", "id": mac.key]) }
    func setHosts(_ hosts: State.Hosts, on: Bool) { send(["do": on ? "hosts-on" : "hosts-off", "id": hosts.id]) }
    func deleteHosts(_ id: String) { send(["do": "hosts-delete", "id": id]) }

    func saveHosts(id: String, name: String, text: String) {
        saveResult = nil
        send(["do": "hosts-save", "id": id, "name": name, "text": text])
    }

    func clearSaveResult() { saveResult = nil }
    func clearLog() { logLines = [] }

    private func send(_ command: [String: String]) {
        guard var line = try? JSONEncoder().encode(command) else { return }
        line.append(0x0A)
        try? input?.write(contentsOf: line)
    }

    private func receive(_ line: String) {
        guard let event = try? JSONDecoder().decode(Event.self, from: Data(line.utf8)) else { return }
        switch event.event {
        case "state": state = event.state
        case "code":
            if let text = event.code, !text.isEmpty {
                code = Code(mac: event.mac ?? "", text: text, expires: Date(timeIntervalSince1970: event.expires ?? 0), problem: event.message)
            } else {
                code = nil
                if let message = event.message { log(message) }
            }
        case "saved": saveResult = .saved
        case "problem":
            let message = event.message ?? ""
            saveResult = .failed(message)
            log(message)
        case "error": error = event.message
        default: if let message = event.message { log(message) }
        }
    }

    private func finished() {
        timer?.cancel()
        if let awake { ProcessInfo.processInfo.endActivity(awake) }
        try? input?.close()
        (process, input, reading, timer, awake) = (nil, nil, nil, nil, nil)
        (isOn, state, code, end) = (false, nil, nil, nil)
    }

    private func log(_ text: String) {
        logLines.append(Date.now.formatted(date: .omitted, time: .standard) + "  " + text)
        if logLines.count > 500 { logLines.removeFirst(logLines.count - 500) }
    }
}
