import SwiftUI

/// What the user needs to know about the active connection, from the first broken link.
enum ConnectionStatus: Equatable {
    case off, connecting, pcNotFound, noInterface, vpnDown, ready

    var title: String {
        switch self {
        case .off: tr("Not connected")
        case .connecting: tr("Connecting…")
        case .pcNotFound: tr("PC not found")
        case .noInterface: tr("Network interface not added")
        case .vpnDown: tr("Customer VPN disconnected")
        case .ready: tr("Connected to the customer")
        }
    }

    var color: Color {
        switch self {
        case .off: .secondary
        case .connecting: .yellow
        case .pcNotFound, .noInterface: .red
        case .vpnDown: .orange
        case .ready: .green
        }
    }

    /// What to do about it.
    var advice: String? {
        switch self {
        case .off, .connecting, .ready: nil
        case .pcNotFound: tr("BridgeDeck keeps trying. Check that bridgedeck.exe is open on the PC and that this Mac is in the office network or connected to it by VPN. If the PC revoked this Mac, pair it again.")
        case .noInterface: tr("BridgeDeck needs this Mac's password to reach the customer. Press Disconnect, then Connect, and enter it. If it still fails, details are in the log.")
        case .vpnDown: tr("Connect the customer's VPN on the Windows PC: BridgeDeck notices by itself. Until then nothing is sent, so customer addresses never reach your local network by mistake.")
        }
    }
}
