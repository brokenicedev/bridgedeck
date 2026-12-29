import DeckDesign
import SwiftUI

/// Main window: native split view as in LaraDeck and TestDeck, with customers in the sidebar.
struct MainWindowView: View {
    @Environment(AppState.self) private var appState
    @State private var askingLocalNetwork = false

    var body: some View {
        @Bindable var appState = appState
        NavigationSplitView {
            SidebarView()
                .scrollContentBackground(.hidden)
                .background(DeckStyle.current.glass ? Color.clear : DeckStyle.current.header)
                .navigationSplitViewColumnWidth(min: 200, ideal: 240)
                .themedToolbar()
        } detail: {
            Group {
                if appState.selection == AppState.sharePage {
                    ShareView()
                } else if let connection = appState.selected {
                    ConnectionView(connection: connection).id(connection.id)
                } else {
                    WelcomeView()
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .safeAreaInset(edge: .top, spacing: 0) { banner }
            .background { ThemeBackground() }
            .themedToolbar()
        }
        .id(appState.language)
        .frame(minWidth: 820, minHeight: 560)
        .sheet(isPresented: $appState.showingPairing) { PairingSheet() }
        .sheet(isPresented: $appState.showingPrepare) { PrepareWindowsSheet() }
        .task { await appState.localNetwork.watch() }
        .onReceive(NotificationCenter.default.publisher(for: NSApplication.didBecomeActiveNotification)) { _ in
            Task { await appState.localNetwork.watch() }
        }
        .onChange(of: appState.localNetwork.status) { _, status in
            // The pairing sheet shows its own notice.
            askingLocalNetwork = status == .denied && !appState.showingPairing
        }
        .alert(tr("Turn on Local Network for BridgeDeck"), isPresented: $askingLocalNetwork) {
            Button(tr("Open Settings")) { LocalNetworkPermission.openSystemSettings() }
            Button(tr("Not Now"), role: .cancel) {}
        } message: {
            Text(tr("BridgeDeck needs it to find the Windows PC. In Privacy & Security › Local Network, turn on BridgeDeck."))
        }
    }

    @ViewBuilder
    private var banner: some View {
        if let notice = appState.notice {
            NoticeBanner(tone: notice.tone, message: notice.message) { appState.notice = nil }
                .padding(.horizontal, DeckMetrics.pagePadding)
                .padding(.top, DeckMetrics.spacingL)
        }
    }
}
