import DeckDesign
import SwiftUI

/// Shown while macOS keeps BridgeDeck off the local network. Disappears when it is turned on.
struct LocalNetworkNotice: View {
    var body: some View {
        VStack(alignment: .leading, spacing: DeckMetrics.spacingM) {
            NoticeBanner(tone: .warning, message: tr("macOS is blocking BridgeDeck from the local network, so it cannot find the PC. Turn on BridgeDeck in Privacy & Security › Local Network."))
            Button(tr("Open Local Network settings")) { LocalNetworkPermission.openSystemSettings() }
                .buttonStyle(.borderedProminent)
            Text(tr("If it is already on, turn it off and on again, then quit and reopen BridgeDeck."))
                .font(.caption)
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
        }
    }
}
