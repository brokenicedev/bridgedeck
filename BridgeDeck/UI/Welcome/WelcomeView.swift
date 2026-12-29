import AppKit
import DeckDesign
import SwiftUI

/// Empty detail area, with the same hero layout and dashed frame as LaraDeck and TestDeck.
struct WelcomeView: View {
    @Environment(AppState.self) private var appState

    var body: some View {
        VStack(spacing: 28) {
            Image(nsImage: NSApp.applicationIconImage)
                .resizable()
                .interpolation(.high)
                .frame(width: 128, height: 128)
                .shadow(color: .black.opacity(0.25), radius: 18, y: 8)
                .accessibilityHidden(true)

            VStack(spacing: 8) {
                Text(tr("Your customer's network."))
                    .font(.system(size: 34, weight: .semibold))
                Text(tr("On your Mac."))
                    .font(.system(size: 34, weight: .semibold))
                    .foregroundStyle(.secondary)
            }
            .multilineTextAlignment(.center)

            Text(tr("BridgeDeck reaches the customer through the Windows PC connected by VPN."))
                .foregroundStyle(.secondary)
                .multilineTextAlignment(.center)
                .lineSpacing(4)
                .frame(maxWidth: 420)

            Button { appState.showingPairing = true } label: { Label(tr("Pair a PC"), systemImage: "plus") }
                .buttonStyle(.borderedProminent)
                .controlSize(.large)
            Button(tr("Prepare the Windows PC…")) { appState.showingPrepare = true }
                .buttonStyle(.link)
            Button(tr("Share this Mac's VPN instead")) { appState.selection = AppState.sharePage }
                .buttonStyle(.link)
        }
        .padding(.horizontal, 48)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .overlay {
            RoundedRectangle(cornerRadius: 16, style: .continuous)
                .strokeBorder(style: StrokeStyle(lineWidth: 2, dash: [8, 6]))
                .foregroundStyle(.quaternary)
                .padding(32)
        }
    }
}
