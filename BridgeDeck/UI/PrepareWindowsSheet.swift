import AppKit
import DeckDesign
import SwiftUI

/// Says where to download bridgedeck.exe and what to do with it on the PC.
struct PrepareWindowsSheet: View {
    @Environment(AppState.self) private var appState
    @Environment(\.dismiss) private var dismiss
    @State private var copied = false
    private static let page = "https://github.com/brokenicedev/bridgedeck/releases/latest"

    private var steps: [String] {
        appState.pcOutdated ? [
            tr("On the PC, open the download page and download bridgedeck.exe. You can also download it here and copy it over."),
            tr("On the PC, right-click the BridgeDeck icon near the clock and choose Spegni il ponte."),
            tr("Replace the old bridgedeck.exe with the new one and double-click it. Paired Macs, VPNs and names stay."),
        ] : [
            tr("On the PC, open the download page and download bridgedeck.exe. You can also download it here and copy it over."),
            tr("Put it in a folder where it can stay, such as Documents, and double-click it. If Windows asks for permission, answer Yes."),
            tr("Connect the customer's VPN on the PC, then come back here and press Pair a PC."),
        ]
    }

    var body: some View {
        VStack(alignment: .leading, spacing: DeckMetrics.spacingL) {
            VStack(alignment: .leading, spacing: 4) {
                Text(appState.pcOutdated ? tr("Update the Windows PC") : tr("Prepare the Windows PC")).font(.title2.bold())
                Text(tr("The PC needs only one file, bridgedeck.exe: nothing to install."))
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
            Text(verbatim: Self.page).font(.callout.monospaced()).foregroundStyle(.secondary).textSelection(.enabled)
            HStack {
                Button {
                    NSPasteboard.general.clearContents()
                    copied = NSPasteboard.general.setString(Self.page, forType: .string)
                } label: {
                    Label(copied ? tr("Copied") : tr("Copy link"), systemImage: copied ? "checkmark" : "doc.on.doc")
                }
                Spacer()
                Button(tr("Close")) { dismiss() }.keyboardShortcut(.cancelAction)
                Button(tr("Open the download page")) {
                    if let url = URL(string: Self.page) { NSWorkspace.shared.open(url) }
                }
                    .buttonStyle(.borderedProminent)
                    .keyboardShortcut(.defaultAction)
            }
        }
        .padding(22)
        .frame(width: 500)
    }
}
