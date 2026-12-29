import SwiftUI

/// Connect or disconnect, shared by the menu bar icon and the Connection menu.
struct ConnectionMenuItems: View {
    @Environment(AppState.self) private var appState

    var body: some View {
        if let active = appState.active {
            Text(active.name + ": " + appState.status.title)
            Button(tr("Disconnect")) { appState.disconnect() }
        } else if appState.connections.isEmpty {
            Text(tr("No PC paired yet"))
        } else {
            ForEach(appState.connections) { connection in
                Button(tr("Connect to {1}", connection.name)) {
                    appState.selection = connection.id
                    appState.connect(connection.id)
                }
            }
        }
    }
}

struct MenuBarView: View {
    @Environment(\.openWindow) private var openWindow

    var body: some View {
        ConnectionMenuItems()
        Divider()
        Button(tr("Open BridgeDeck")) {
            openWindow(id: "main")
            NSApp.activate()
        }
        Button(tr("Quit BridgeDeck")) { NSApp.terminate(nil) }
    }
}
