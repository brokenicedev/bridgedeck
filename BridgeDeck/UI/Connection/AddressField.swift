import DeckDesign
import SwiftUI

/// Where the PC is, for when it does not appear by itself: for example through the office VPN.
struct AddressField: View {
    @Binding var address: String
    let action: String
    let submit: () -> Void

    private var trimmed: String { address.trimmingCharacters(in: .whitespaces) }

    var body: some View {
        HStack(spacing: DeckMetrics.spacingM) {
            Text(tr("Address of the PC")).foregroundStyle(.secondary)
            TextField(tr("Address of the PC"), text: $address, prompt: Text(verbatim: "192.168.1.15"))
                .labelsHidden()
                .textFieldStyle(.roundedBorder)
                .autocorrectionDisabled()
                .onSubmit(send)
            Button(action, action: send).disabled(trimmed.isEmpty)
        }
    }

    private func send() {
        address = trimmed
        // An address cannot start with a dash: the engine would read an option.
        guard !address.isEmpty, !address.hasPrefix("-") else { return }
        submit()
    }
}
