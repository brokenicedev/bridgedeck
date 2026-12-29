import DeckDesign
import SwiftUI

/// Pairing in two steps: choose a PC found on the network, then type the code it shows.
struct PairingSheet: View {
    @Environment(AppState.self) private var appState
    @Environment(\.dismiss) private var dismiss
    @State private var pcs: [Engine.PC] = []
    @State private var chosen: Engine.PC?
    /// Names the new connection's file: the code is valid only for the key saved there.
    @State private var id = UUID().uuidString.lowercased()
    @State private var asked = false
    @State private var typed = ""
    /// The typed address, when the PC was found there.
    @State private var address = ""
    @State private var code = ""
    @State private var error: String?
    @State private var task: Task<Void, Never>?
    @FocusState private var codeFocused: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: DeckMetrics.spacingL) {
            if asked, let chosen { codeStep(chosen) } else { searchStep }
            if let error { NoticeBanner(tone: .error, message: error) }
            HStack {
                if !asked {
                    Button(tr("Prepare the Windows PC…")) {
                        dismiss()
                        appState.showingPrepare = true
                    }
                    .buttonStyle(.link)
                }
                if asked {
                    Button(tr("Back")) { restart() }.disabled(task != nil)
                }
                Spacer()
                if task != nil { ProgressView().controlSize(.small) }
                Button(tr("Cancel")) { dismiss() }
                    .keyboardShortcut(.cancelAction)
                if asked {
                    Button(tr("Pair"), action: pair)
                        .keyboardShortcut(.defaultAction)
                        .disabled(!PairingCode.isComplete(code) || task != nil)
                }
            }
        }
        .padding(22)
        .frame(width: 460)
        // Searches again when the permission arrives.
        .task(id: appState.localNetwork.status) {
            for await found in Engine.search() { pcs = found }
        }
        .onDisappear {
            task?.cancel()
            appState.discardPairing(id)
        }
    }

    private var searchStep: some View {
        VStack(alignment: .leading, spacing: DeckMetrics.spacingL) {
            title(tr("Pair a PC"), tr("Open bridgedeck.exe on the Windows PC. On the same network it appears here by itself."))
            VStack(spacing: 0) {
                ForEach(pcs) { pc in
                    HStack(spacing: DeckMetrics.spacingM) {
                        Image(systemName: "pc").font(.title2).foregroundStyle(DeckStyle.accent)
                        Text(pc.name).fontWeight(.medium).lineLimit(1)
                        Spacer()
                        Button(tr("Pair")) { ask(pc, at: "") }
                            .buttonStyle(.borderedProminent)
                            .disabled(task != nil)
                    }
                    .detailRow()
                }
                if pcs.isEmpty {
                    HStack(spacing: DeckMetrics.spacingS) {
                        ProgressView().controlSize(.small)
                        Text(tr("Looking for PCs…")).foregroundStyle(.secondary)
                    }
                    .frame(maxWidth: .infinity, minHeight: 64)
                }
            }
            .deckCard()
            VStack(alignment: .leading, spacing: 6) {
                AddressField(address: $typed, action: tr("Search")) { find() }
                    .disabled(task != nil)
                Text(tr("Only if it does not appear, for example when you reach the office by VPN."))
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
            if pcs.isEmpty, appState.localNetwork.status == .denied {
                LocalNetworkNotice()
            } else if pcs.isEmpty, appState.localNetwork.status == .unknown {
                Text(tr("If macOS asks to find devices on the local network, choose Allow."))
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
        }
    }

    private func codeStep(_ pc: Engine.PC) -> some View {
        VStack(alignment: .leading, spacing: DeckMetrics.spacingL) {
            title(tr("Enter the code"), tr("{1} is showing it now, in the BridgeDeck window. It is valid for 10 minutes.", pc.name))
            TextField(tr("Code"), text: $code, prompt: Text(verbatim: "K7QF-29XM"))
                .labelsHidden()
                .textFieldStyle(.roundedBorder)
                .font(.system(size: 26, weight: .semibold, design: .monospaced))
                .multilineTextAlignment(.center)
                .autocorrectionDisabled()
                .focused($codeFocused)
                .disabled(task != nil)
                .onAppear { codeFocused = true }
                .onChange(of: code) { _, new in
                    let written = PairingCode.format(new)
                    if written != new { code = written }
                }
        }
    }

    private func title(_ title: String, _ detail: String) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(title).font(.title2.bold())
            Text(detail).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
        }
    }

    private func find() {
        run {
            let pc = try await Engine.find(at: typed)
            try await askCode(pc, at: typed)
        }
    }

    private func ask(_ pc: Engine.PC, at address: String) {
        run { try await askCode(pc, at: address) }
    }

    private func askCode(_ pc: Engine.PC, at address: String) async throws {
        try await appState.askCode(id, pc: pc, address: address)
        self.address = address
        chosen = pc
        asked = true
    }

    private func pair() {
        guard let chosen else { return }
        run {
            try await appState.pair(id, pc: chosen, address: address, code: code)
            dismiss()
        }
    }

    private func restart() {
        (asked, chosen, code, error) = (false, nil, "", nil)
    }

    private func run(_ work: @escaping () async throws -> Void) {
        error = nil
        task = Task {
            defer { task = nil }
            do {
                try await work()
            } catch {
                if !Task.isCancelled { self.error = error.localizedDescription }
            }
        }
    }
}
