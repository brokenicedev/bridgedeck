import AppKit
import DeckDesign
import SwiftUI

/// Saves the bridgedeck.exe carried by the app and says what to do with it on the PC.
struct PrepareWindowsSheet: View {
    @Environment(AppState.self) private var appState
    @Environment(\.dismiss) private var dismiss
    @State private var saved: URL?
    @State private var error: String?

    private var steps: [String] {
        appState.pcOutdated ? [
            tr("Save bridgedeck.exe and copy it to the PC, for example with a USB stick or a shared folder."),
            tr("On the PC, right-click the BridgeDeck icon near the clock and choose Spegni il ponte."),
            tr("Replace the old bridgedeck.exe with the new one and double-click it. Paired Macs, VPNs and names stay."),
        ] : [
            tr("Save bridgedeck.exe and copy it to the PC, for example with a USB stick or a shared folder."),
            tr("Put it in a folder where it can stay, such as Documents, and double-click it. If Windows asks for permission, answer Yes."),
            tr("Connect the customer's VPN on the PC, then come back here and press Pair a PC."),
        ]
    }

    var body: some View {
        VStack(alignment: .leading, spacing: DeckMetrics.spacingL) {
            VStack(alignment: .leading, spacing: 4) {
                Text(appState.pcOutdated ? tr("Update the Windows PC") : tr("Prepare the Windows PC")).font(.title2.bold())
                Text(tr("The PC needs only one file, already inside this app: nothing to install."))
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            VStack(alignment: .leading, spacing: DeckMetrics.spacingM) {
                ForEach(Array(steps.enumerated()), id: \.offset) { index, step in
                    HStack(alignment: .firstTextBaseline, spacing: DeckMetrics.spacingM) {
                        Text(verbatim: "\(index + 1)").font(.callout.bold().monospacedDigit()).foregroundStyle(DeckStyle.accent)
                        Text(step).fixedSize(horizontal: false, vertical: true)
                    }
                }
            }
            .padding(DeckMetrics.spacingL)
            .frame(maxWidth: .infinity, alignment: .leading)
            .deckCard()
            if let error { NoticeBanner(tone: .error, message: error) }
            HStack {
                if let saved {
                    Label(tr("Saved"), systemImage: "checkmark.circle.fill").foregroundStyle(.green)
                    Button(tr("Show in Finder")) { NSWorkspace.shared.activateFileViewerSelecting([saved]) }
                }
                Spacer()
                Button(tr("Close")) { dismiss() }.keyboardShortcut(.cancelAction)
                Button(tr("Save bridgedeck.exe…"), action: save)
                    .buttonStyle(.borderedProminent)
                    .keyboardShortcut(.defaultAction)
            }
        }
        .padding(22)
        .frame(width: 500)
    }

    private func save() {
        error = nil
        guard let source = Bundle.main.url(forResource: "bridgedeck", withExtension: "exe") else {
            error = tr("bridgedeck.exe is missing from the app: build it again.")
            return
        }
        let panel = NSSavePanel()
        panel.nameFieldStringValue = "bridgedeck.exe"
        panel.canCreateDirectories = true
        guard panel.runModal() == .OK, let destination = panel.url else { return }
        do {
            // Written whole or not at all, also over an older one: the panel has already asked.
            try Data(contentsOf: source).write(to: destination, options: .atomic)
            saved = destination
        } catch {
            self.error = error.localizedDescription
        }
    }
}
