import DeckDesign
import DeckProcess
import Foundation
import Observation

@Observable
final class AppState {
    struct Notice: Equatable {
        var tone: NoticeBanner.Tone
        var message: String
    }

    static let connectAtLaunchKey = "connectAtLaunch"
    static let lastConnectionKey = "lastConnection"
    private static let maxLogLines = 1000

    private let store: ConnectionStore
    private(set) var connections: [Connection] = []
    var selection: String?
    var showingPairing = false
    var showingPrepare = false
    var notice: Notice?
    let localNetwork = LocalNetworkPermission()
    let helper = NetworkHelper()
    let sharing = Sharing()
    /// Sidebar selection of the page that shares this Mac's VPN.
    static let sharePage = "share"

    /// The connection in use: one at a time, because customers may use the same addresses.
    private(set) var activeID: String?
    private(set) var status: ConnectionStatus = .off
    @ObservationIgnored private var linked = false
    private(set) var reachable = false
    private(set) var vpnUp = false
    private(set) var vpnClient: String?
    /// The PC runs a bridgedeck.exe older than this app expects.
    private(set) var pcOutdated = false
    /// The network interface is ready; nil while macOS asks for the password.
    @ObservationIgnored private var interfaceUp: Bool?
    /// Customer networks that are also networks of this Mac.
    private(set) var conflicts: [String] = []
    /// Public networks offered by the PC, waiting for consent.
    private(set) var publicNetworks: [String] = []
    private(set) var logLines: [String] = []

    @ObservationIgnored private var handle: ProcessHandle?
    @ObservationIgnored private var runTask: Task<Void, Never>?
    @ObservationIgnored private var transition: Task<Void, Never>?

    /// Interface language (Settings › General). Views rebuild on change through `.id(language)`.
    var language: AppLanguage {
        didSet {
            UserDefaults.standard.set(language.rawValue, forKey: AppLocalization.languageKey)
            Localization.language = language
        }
    }

    init(store: ConnectionStore = ConnectionStore()) {
        AppLocalization.start()
        language = Localization.language
        self.store = store
        connections = store.load()
        selection = connections.first?.id
        let defaults = UserDefaults.standard
        #if DEBUG
        // Tests of the sharing page: -startSharing YES
        if defaults.bool(forKey: "startSharing") {
            selection = Self.sharePage
            startSharing(hours: 1)
            return
        }
        #endif
        if defaults.bool(forKey: Self.connectAtLaunchKey) {
            let last = defaults.string(forKey: Self.lastConnectionKey)
            if let connection = connections.first(where: { $0.id == last }) ?? connections.first {
                selection = connection.id
                connect(connection.id)
            }
        }
    }

    var selected: Connection? { connection(selection) }
    var active: Connection? { connection(activeID) }
    func connection(_ id: String?) -> Connection? { connections.first { $0.id == id } }
    func status(of id: String) -> ConnectionStatus { id == activeID ? status : .off }

    // MARK: Pairing

    /// Step 1: the PC shows a code. The new connection's key is saved, but it is not listed yet.
    func askCode(_ id: String, pc: Engine.PC, address: String = "") async throws {
        try await Engine.run(state: store.file(id), options: Engine.addressOption(address), ["chiedi", pc.key], expecting: "asked")
    }

    /// Step 2: the code completes the pairing, then the connection starts.
    func pair(_ id: String, pc: Engine.PC, address: String = "", code: String) async throws {
        try await Engine.run(state: store.file(id), options: Engine.addressOption(address), ["associa", pc.key, code], expecting: "paired")
        connections = store.load()
        selection = id
        connect(id, address: address)
    }

    /// Removes the file of a pairing that was not completed.
    func discardPairing(_ id: String) {
        guard !connections.contains(where: { $0.id == id }) else { return }
        try? store.delete(id)
    }

    func rename(_ id: String, to name: String) {
        let name = name.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !name.isEmpty else { return }
        store.rename(id, to: name)
        connections = store.load()
    }

    func remove(_ id: String) {
        enqueue { [self] in
            if activeID == id { await stop() }
            do {
                try store.delete(id)
            } catch {
                notice = Notice(tone: .error, message: error.localizedDescription)
            }
            connections = store.load()
            if selection == id { selection = connections.first?.id }
        }
    }

    // MARK: Connection

    /// The address is needed only once: the engine remembers where the PC answered.
    func connect(_ id: String, address: String = "") {
        if sharing.isOn, !RoleChange.confirmConnecting(to: connection(id)?.name ?? "", macs: sharing.state?.macs.count ?? 0) { return }
        enqueue { [self] in
            await stop()
            await sharing.stop()
            start(id, address: address)
        }
    }

    /// Accepts the public networks offered now, and connects again to use them.
    func acceptPublicNetworks() {
        guard let id = activeID, !publicNetworks.isEmpty else { return }
        let networks = publicNetworks
        enqueue { [self] in
            await stop()
            start(id, address: "", accepting: networks)
        }
    }

    func turnOnHelper() {
        do {
            try helper.turnOn()
        } catch {
            notice = Notice(tone: .error, message: tr("macOS did not accept the request: {1}", error.localizedDescription))
        }
    }

    /// One role at a time: a Mac that lends its VPN does not use another's.
    func startSharing(hours: Int) {
        if let active, !RoleChange.confirmSharing(insteadOf: active.name) { return }
        enqueue { [self] in
            await stop()
            sharing.start(file: store.shareFile, hours: hours)
        }
    }

    func stopSharing() {
        enqueue { [self] in await sharing.stop() }
    }

    func disconnect() {
        enqueue { [self] in await stop() }
    }

    /// One change at a time: the old engine must remove its routes before a new one starts.
    private func enqueue(_ work: @escaping @MainActor () async -> Void) {
        let previous = transition
        transition = Task {
            await previous?.value
            await work()
        }
    }

    private func start(_ id: String, address: String, accepting networks: [String] = []) {
        guard let connection = connection(id) else { return }
        notice = nil
        helper.refresh()
        do {
            let handle = try ProcessRunner.start(Engine.spec(state: store.file(id), options: Engine.interfaceOptions(helper: helper.status == .on) + Engine.addressOption(address)
                + (networks.isEmpty ? [] : ["-consenti", networks.joined(separator: ",")]), arguments: ["connetti"]))
            self.handle = handle
            activeID = id
            status = .connecting
            UserDefaults.standard.set(id, forKey: Self.lastConnectionKey)
            log(tr("Connecting to {1}…", connection.name))
            runTask = Task { await self.follow(handle) }
        } catch {
            notice = Notice(tone: .error, message: error.localizedDescription)
        }
    }

    private func stop() async {
        guard let handle else { return }
        self.handle = nil // marks the exit as wanted
        handle.terminate()
        await runTask?.value
    }

    private func follow(_ handle: ProcessHandle) async {
        var output = LineSplitter(), errors = LineSplitter()
        var failure = ""
        for await event in handle.events {
            switch event {
            case .started: break
            case .stdout(let data):
                for line in output.append(data) {
                    guard let event = Engine.Event(line: line) else { continue }
                    if event.event == "error" { failure = event.message ?? "" } else { apply(event) }
                }
            case .stderr(let data):
                errors.append(data).forEach(log)
            case .exited: break
            }
        }
        let unexpected = self.handle === handle
        if unexpected { self.handle = nil }
        activeID = nil
        status = .off
        vpnClient = nil
        pcOutdated = false
        publicNetworks = []
        (linked, reachable, vpnUp, interfaceUp, conflicts) = (false, false, false, nil, [])
        if unexpected {
            let message = Engine.explain(failure)
            log("Error: " + message)
            notice = Notice(tone: .error, message: message)
        } else {
            log(tr("Disconnected."))
        }
    }

    private func apply(_ event: Engine.Event) {
        switch event.event {
        case "relay":
            linked = event.connected ?? false
            if linked {
                log(tr("PC found."))
                if status == .pcNotFound { status = .connecting }
            } else {
                if status != .pcNotFound { log(tr("PC not found, still looking. {1}", event.message ?? "")) }
                (reachable, vpnUp) = (false, false)
                status = .pcNotFound
            }
        case "status":
            reachable = event.reachable ?? false
            vpnUp = event.vpn ?? false
            vpnClient = event.client
            if reachable { pcOutdated = event.outdated ?? false }
            conflicts = event.conflicts ?? []
            publicNetworks = event.ask ?? []
            if let id = activeID, let index = connections.firstIndex(where: { $0.id == id }) {
                connections[index].networks = event.networks ?? []
                connections[index].domain = event.domain ?? ""
                connections[index].names = event.names ?? []
            }
            updateStatus()
        case "peer_gone":
            log(tr("This Mac is no longer paired with the PC."))
        case "helper":
            guard let socket = event.message else { return }
            Task {
                if let problem = await NetworkHelper.start(socket: socket) {
                    log(tr("The system helper did not start, so macOS asks for the password. {1}", problem))
                }
            }
        case "tun":
            interfaceUp = event.connected ?? false
            if let message = event.message {
                log(message)
                if interfaceUp == true {
                    notice = Notice(tone: .warning, message: tr("Some customer networks may not be reachable. Details are in the log."))
                }
            } else {
                log(tr("Every program on this Mac now reaches the customer."))
            }
            updateStatus()
        default:
            if let message = event.message { log(message) }
        }
    }

    private func updateStatus() {
        let new: ConnectionStatus = !linked || !reachable ? .pcNotFound
            : interfaceUp == false ? .noInterface
            : !vpnUp ? .vpnDown
            : interfaceUp == nil ? .connecting : .ready
        if new != status { log(new.title + ".") }
        status = new
    }

    private func log(_ text: String) {
        logLines.append(Date.now.formatted(date: .omitted, time: .standard) + "  " + text)
        if logLines.count > Self.maxLogLines { logLines.removeFirst(logLines.count - Self.maxLogLines) }
    }

    func clearLog() { logLines = [] }
}
