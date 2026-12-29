import DeckDesign
import SwiftUI

/// Page of a customer: status of the PC and VPN, networks and log.
struct ConnectionView: View {
    let connection: Connection
    @Environment(AppState.self) private var appState
    @State private var address = ""

    private var isActive: Bool { appState.activeID == connection.id }
    private var status: ConnectionStatus { appState.status(of: connection.id) }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: DeckMetrics.spacingXL) {
                header
                if status == .pcNotFound, appState.localNetwork.status == .denied {
                    LocalNetworkNotice()
                } else if let advice = status.advice {
                    NoticeBanner(tone: status == .vpnDown ? .warning : .error, message: advice)
                }
                if status == .pcNotFound {
                    AddressField(address: $address, action: tr("Try")) { appState.connect(connection.id, address: address) }
                }
                if isActive { HelperNotice() }
                if isActive, !appState.publicNetworks.isEmpty {
                    VStack(alignment: .leading, spacing: DeckMetrics.spacingM) {
                        NoticeBanner(tone: .warning, message: tr("The PC also offers public Internet addresses: {1}. Accept them only if you know the customer uses them: that traffic would go through the PC.", publicList))
                        Button(tr("Accept and reconnect")) { appState.acceptPublicNetworks() }
                    }
                }
                if isActive, appState.pcOutdated {
                    VStack(alignment: .leading, spacing: DeckMetrics.spacingM) {
                        NoticeBanner(tone: .warning, message: tr("The PC runs an older bridgedeck.exe. Update it so that everything keeps working together."))
                        Button(tr("Update the Windows PC…")) { appState.showingPrepare = true }
                            .buttonStyle(.borderedProminent)
                    }
                }
                tiles
                names
                networks
            }
            .padding(DeckMetrics.pagePadding)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .task { await appState.helper.watch() }
        .safeAreaInset(edge: .bottom, spacing: 0) {
            LogPanel(storageKey: "connectionLog", onClear: appState.clearLog) {
                LogTextView(text: appState.logLines.joined(separator: "\n"))
            }
        }
    }

    private var header: some View {
        HStack(alignment: .center, spacing: DeckMetrics.spacingL) {
            VStack(alignment: .leading, spacing: 6) {
                Text(connection.name).font(.largeTitle.bold()).lineLimit(1)
                HStack(spacing: DeckMetrics.spacingS) {
                    StatusDot(color: status.color, pulsing: status == .connecting)
                    Text(status.title).foregroundStyle(.secondary)
                    HeaderBadge(connection.gateway, systemImage: "pc")
                }
            }
            Spacer()
            if isActive {
                Button { appState.disconnect() } label: { Label(tr("Disconnect"), systemImage: "stop.fill") }
                    .buttonStyle(.deckOutline(accent: .red))
                    .controlSize(.large)
            } else {
                Button { appState.connect(connection.id) } label: { Label(tr("Connect"), systemImage: "bolt.horizontal.fill") }
                    .buttonStyle(.borderedProminent)
                    .controlSize(.large)
            }
        }
    }

    private var tiles: some View {
        LazyVGrid(columns: [GridItem(.adaptive(minimum: 170), spacing: DeckMetrics.spacingM)], spacing: DeckMetrics.spacingM) {
            tile("pc", tr("Windows PC"), ok: appState.reachable, known: isActive && status != .connecting, caption: connection.gateway)
            tile("lock.shield", appState.vpnClient ?? "VPN", ok: appState.vpnUp, known: isActive && appState.reachable,
                 caption: connection.domain.isEmpty ? tr("Customer VPN") : connection.domain)
            StatTile(systemImage: "network", tint: DeckStyle.accent, value: "\(connection.networks.count)", label: tr("Networks"),
                     caption: isActive ? tr("Read from the VPN") : tr("Last known"))
        }
    }

    private func tile(_ symbol: String, _ label: String, ok: Bool, known: Bool, caption: String) -> some View {
        StatTile(systemImage: symbol, tint: !known ? .secondary : ok ? .green : .red,
                 value: !known ? "—" : ok ? tr("OK") : tr("No"), label: label, caption: caption)
    }

    private var publicList: String {
        let all = appState.publicNetworks
        return all.prefix(5).joined(separator: ", ") + (all.count > 5 ? tr(" and {1} more", "\(all.count - 5)") : "")
    }

    private var networksNote: String? {
        guard status == .ready else { return nil }
        let use = tr("Use these addresses directly in Safari, Chrome, the Terminal and every other program.")
        guard !appState.conflicts.isEmpty else { return use }
        return use + "\n" + tr("Orange: this Mac's local network uses the same addresses. While connected they open the customer's servers, except the router and the Windows PC.")
    }

    @ViewBuilder
    private var names: some View {
        if !connection.names.isEmpty {
            DetailSection(tr("Server names"),
                          footer: tr("Turned on at the PC. They work in every program while connected: this Mac's hosts file stays as it is.")) {
                EmptyView()
            } content: {
                LazyVGrid(columns: [GridItem(.adaptive(minimum: 220), alignment: .leading)], alignment: .leading, spacing: DeckMetrics.spacingS) {
                    ForEach(connection.names, id: \.self) { name in
                        Label(name, systemImage: "server.rack")
                            .font(.callout.monospaced())
                            .textSelection(.enabled)
                    }
                }
                .detailRow()
            }
        }
    }

    @ViewBuilder
    private var networks: some View {
        if !connection.networks.isEmpty {
            DetailSection(tr("Customer networks"),
                          footer: networksNote) {
                EmptyView()
            } content: {
                LazyVGrid(columns: [GridItem(.adaptive(minimum: 150), alignment: .leading)], alignment: .leading, spacing: DeckMetrics.spacingS) {
                    ForEach(connection.networks, id: \.self) { network in
                        let conflict = isActive && appState.conflicts.contains(network)
                        Label(network, systemImage: conflict ? "exclamationmark.triangle.fill" : "network")
                            .font(.callout.monospaced())
                            .foregroundStyle(conflict ? Color.orange : .primary)
                            .textSelection(.enabled)
                    }
                }
                .detailRow()
            }
        }
    }
}
