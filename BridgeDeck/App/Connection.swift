import Foundation

/// A customer reached through a paired Windows PC. The engine owns the file on disk, which
/// also holds this Mac's private key: the app reads only what it shows.
struct Connection: Identifiable, Hashable {
    let id: String
    var name: String
    var gateway: String
    var networks: [String]
    var domain: String
    var names: [String]
}

/// Files of the paired connections, one per customer, plus the names given by the user.
struct ConnectionStore {
    private static let namesKey = "connectionNames"
    let folder: URL

    init(folder: URL? = nil) {
        self.folder = folder ?? Self.supportFolder.appending(path: "connections")
    }

    static var supportFolder: URL {
        #if DEBUG
        // Tests with a separate folder: -supportFolder /path
        if let path = UserDefaults.standard.string(forKey: "supportFolder") { return URL(filePath: path) }
        #endif
        return URL.applicationSupportDirectory.appending(path: "BridgeDeck")
    }

    /// State of the sharing, outside the folder of the customers.
    var shareFile: URL { folder.deletingLastPathComponent().appending(path: "share.json") }

    func file(_ id: String) -> URL { folder.appending(path: id + ".json") }

    private struct Saved: Decodable {
        var gateway_name: String
        var networks: [String]?
        var domain: String?
        var names: [String]?
    }

    func load() -> [Connection] {
        let names = UserDefaults.standard.dictionary(forKey: Self.namesKey) as? [String: String] ?? [:]
        let files = (try? FileManager.default.contentsOfDirectory(at: folder, includingPropertiesForKeys: nil)) ?? []
        return files.filter { $0.pathExtension == "json" }.compactMap { url -> Connection? in
            guard let data = try? Data(contentsOf: url), let saved = try? JSONDecoder().decode(Saved.self, from: data),
                  !saved.gateway_name.isEmpty else { return nil }
            let id = url.deletingPathExtension().lastPathComponent
            return Connection(id: id, name: names[id] ?? saved.gateway_name, gateway: saved.gateway_name,
                              networks: saved.networks ?? [], domain: saved.domain ?? "", names: saved.names ?? [])
        }
        .sorted { $0.name.localizedStandardCompare($1.name) == .orderedAscending }
    }

    func rename(_ id: String, to name: String?) {
        var names = UserDefaults.standard.dictionary(forKey: Self.namesKey) as? [String: String] ?? [:]
        names[id] = name
        UserDefaults.standard.set(names, forKey: Self.namesKey)
    }

    func delete(_ id: String) throws {
        try FileManager.default.removeItem(at: file(id))
        rename(id, to: nil)
    }
}
