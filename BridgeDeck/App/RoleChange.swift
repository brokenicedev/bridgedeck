import AppKit
import DeckDesign

/// Using another computer's VPN and lending one's own exclude each other: switching asks first.
/// An `NSAlert` because the menu bar can ask while the main window is closed.
@MainActor
enum RoleChange {
    static func confirmConnecting(to name: String, macs: Int) -> Bool {
        let effect = macs == 0 ? tr("To connect to {1}, sharing must stop.", name)
            : macs == 1 ? tr("To connect to {1}, sharing must stop. The Mac using your VPN will be cut off and will need a new code.", name)
            : tr("To connect to {1}, sharing must stop. The {2} Macs using your VPN will be cut off and will need a new code.", name, "\(macs)")
        return ask(tr("You are sharing your VPN"), effect, action: tr("Stop sharing and connect"))
    }

    static func confirmSharing(insteadOf name: String) -> Bool {
        ask(tr("You are connected to {1}", name), tr("To share this Mac's VPN, the connection to {1} must be closed.", name), action: tr("Disconnect and share"))
    }

    private static func ask(_ title: String, _ detail: String, action: String) -> Bool {
        let alert = NSAlert()
        alert.alertStyle = .warning
        alert.messageText = title
        alert.informativeText = detail
        alert.addButton(withTitle: action)
        alert.addButton(withTitle: tr("Cancel"))
        NSApp.activate()
        return alert.runModal() == .alertFirstButtonReturn
    }
}
