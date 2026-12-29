import DeckDesign
import SwiftUI

/// The button that turns on, or finishes turning on, the connection without password.
struct HelperButton: View {
    @Environment(AppState.self) private var appState

    var body: some View {
        switch appState.helper.status {
        case .on:
            Label(tr("Active"), systemImage: "checkmark.circle.fill").foregroundStyle(.green)
        case .needsApproval, .off:
            Button(tr("Turn On…")) { appState.turnOnHelper() }
                .buttonStyle(.borderedProminent)
        }
    }
}

/// Proposed in the customer's page until it is turned on or hidden.
struct HelperNotice: View {
    @Environment(AppState.self) private var appState
    @AppStorage("hideHelperNotice") private var hidden = false

    var body: some View {
        if !hidden, appState.helper.status != .on {
            VStack(alignment: .leading, spacing: DeckMetrics.spacingM) {
                NoticeBanner(tone: .warning, message: appState.helper.status == .needsApproval
                    ? tr("Almost done: in System Settings turn on BridgeDeck under “Allow in the Background”.")
                    : tr("Tired of typing the password at every connection? Approve BridgeDeck once."))
                HStack {
                    HelperButton()
                    Button(tr("Not now")) { hidden = true }
                }
            }
        }
    }
}
