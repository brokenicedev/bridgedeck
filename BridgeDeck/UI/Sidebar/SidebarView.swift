import DeckDesign
import SwiftUI

struct SidebarView: View {
    @Environment(AppState.self) private var appState
    @State private var renaming: Connection?
    @State private var removing: Connection?
    @State private var newName = ""

    var body: some View {
        @Bindable var appState = appState
        List(selection: $appState.selection) {
            Section(tr("Customers")) {
                if appState.connections.isEmpty {
                    Text(tr("No PC paired yet"))
                        .font(.callout)
                        .foregroundStyle(.secondary)
                }
                ForEach(appState.connections) { connection in
                    row(connection)
                        .tag(connection.id)
                        .contextMenu {
                            Button(tr("Rename…")) {
                                newName = connection.name
                                renaming = connection
                            }
                            Button(tr("Remove…"), role: .destructive) { removing = connection }
                        }
                }
            }
            Section(tr("This Mac")) {
                HStack(spacing: 8) {
                    Image(systemName: "antenna.radiowaves.left.and.right").foregroundStyle(DeckStyle.accent).frame(width: 26)
                    Text(tr("Share the VPN")).fontWeight(.medium)
                    Spacer(minLength: 4)
                    if appState.sharing.isOn { StatusDot(color: .green).help(tr("Sharing")) }
                }
                .padding(.vertical, 3)
                .tag(AppState.sharePage)
            }
        }
        .listStyle(.sidebar)
        .toolbar {
            ToolbarItem {
                Button { appState.showingPairing = true } label: { Label(tr("Pair a PC…"), systemImage: "plus") }
                    .help(tr("Pair a PC…"))
            }
        }
        .alert(tr("Rename"), isPresented: Binding { renaming != nil } set: { if !$0 { renaming = nil } }, presenting: renaming) { connection in
            TextField(tr("Name"), text: $newName)
            Button(tr("Cancel"), role: .cancel) {}
            Button(tr("Rename")) { appState.rename(connection.id, to: newName) }
        }
        .alert(tr("Remove {1}?", removing?.name ?? ""), isPresented: Binding { removing != nil } set: { if !$0 { removing = nil } }, presenting: removing) { connection in
            Button(tr("Cancel"), role: .cancel) {}
            Button(tr("Remove"), role: .destructive) { appState.remove(connection.id) }
        } message: { _ in
            Text(tr("This Mac will need a new code to connect again. On the PC, also remove it with the “revoca” command."))
        }
    }

    private func row(_ connection: Connection) -> some View {
        let status = appState.status(of: connection.id)
        return HStack(spacing: 8) {
            ProjectAvatar(name: connection.name, colorHex: nil, seed: connection.id, size: 26)
            VStack(alignment: .leading, spacing: 1) {
                Text(connection.name).fontWeight(.medium).lineLimit(1)
                Text(connection.gateway).font(.caption).foregroundStyle(.secondary).lineLimit(1)
            }
            Spacer(minLength: 4)
            StatusDot(color: status.color, pulsing: status == .connecting)
                .help(status.title)
        }
        .padding(.vertical, 3)
        .accessibilityElement(children: .combine)
        .accessibilityValue(status.title)
    }
}
