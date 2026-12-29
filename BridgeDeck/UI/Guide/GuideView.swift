import DeckDesign
import SwiftUI

struct GuideView: View {
    private var topics: [(title: String, symbol: String, steps: [String])] {
        [
            (tr("How it works"), "point.3.connected.trianglepath.dotted", [
                tr("The Windows PC stays connected to the customer by VPN and runs bridgedeck.exe."),
                tr("This Mac finds the PC by itself on the same network. Everything between them is encrypted."),
                tr("Only the networks the VPN reaches are available. Everything else keeps using your normal connection."),
            ]),
            (tr("Pair a PC"), "link", [
                tr("On the PC, open bridgedeck.exe and connect the VPN, in any order. It stays active near the clock even if you close its window."),
                tr("Here choose File › Pair a PC and pick the PC from the list."),
                tr("The PC shows a one-time code: type it here."),
                tr("Each Mac has its own key. To remove one, select it in the BridgeDeck window on the PC and press Scollega."),
            ]),
            (tr("Work on the customer's network"), "safari", [
                tr("Press Connect and wait for “Connected to the customer”."),
                tr("macOS asks for this Mac's password: BridgeDeck adds a network interface, removed when you disconnect. To approve it only once: Settings › General › Connect without password."),
                tr("Use the customer's addresses in any program, as you would on the PC. Ping does not answer yet: try the service itself."),
                tr("Without the password the customer cannot be reached: disconnect and connect again."),
            ]),
            (tr("Server names"), "server.rack", [
                tr("In the BridgeDeck window on the PC, under Nomi dei server, press Nuovo: give the list a name and paste the lines you would put in the hosts file."),
                tr("You can make several lists and turn on only the ones you need, whatever VPN is in use. Every paired Mac follows by itself."),
                tr("If this Mac's hosts file already has the same name, that line wins: remove it when you no longer need it."),
            ]),
            (tr("From outside the office"), "house", [
                tr("Turn on your office VPN first, then connect here: BridgeDeck uses it to reach the PC."),
                tr("The Mac remembers the PC's last address. If it changed, type the new one."),
                tr("Customer addresses always go through BridgeDeck, even if the office VPN uses the same ones."),
            ]),
            (tr("Same addresses at home and at the customer"), "exclamationmark.triangle", [
                tr("If both networks use, for example, 192.168.1.50, the customer's server opens while you are connected."),
                tr("Local devices with those addresses, such as a printer, are back when you disconnect. The router and the Windows PC always stay reachable."),
                tr("If the VPN disconnects, nothing is sent: you get an error instead of the wrong device."),
            ]),
        ]
    }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: DeckMetrics.spacingXL) {
                Text(DeckGuide.menuTitle(appName: "BridgeDeck")).font(.largeTitle.bold())
                ForEach(topics, id: \.title) { topic in
                    VStack(alignment: .leading, spacing: DeckMetrics.spacingM) {
                        Label(topic.title, systemImage: topic.symbol).font(.title3.bold())
                        VStack(alignment: .leading, spacing: DeckMetrics.spacingS) {
                            ForEach(topic.steps, id: \.self) { step in
                                HStack(alignment: .firstTextBaseline, spacing: DeckMetrics.spacingS) {
                                    Text(verbatim: "•").foregroundStyle(.secondary)
                                    Text(step).fixedSize(horizontal: false, vertical: true)
                                }
                            }
                        }
                        .padding(DeckMetrics.spacingL)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .deckCard()
                    }
                }
            }
            .padding(DeckMetrics.pagePadding)
        }
        .background { ThemeBackground() }
    }
}
