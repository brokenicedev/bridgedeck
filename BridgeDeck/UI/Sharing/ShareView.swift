import DeckDesign
import SwiftUI

/// Page "Share this Mac's VPN": the same functions as the window on Windows.
struct ShareView: View {
    @Environment(AppState.self) private var appState
    @AppStorage("shareHours") private var hours = 1
    @State private var editing: HostsEditor.Draft?

    private var sharing: Sharing { appState.sharing }
    private var state: Sharing.State? { sharing.state }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: DeckMetrics.spacingXL) {
                header
                if let error = sharing.error { NoticeBanner(tone: .error, message: error) { sharing.error = nil } }
                if let state {
                    if let code = sharing.code { CodeCard(code: code) }
                    if let advice = advice(state) { NoticeBanner(tone: .warning, message: advice) }
                    vpns(state)
                    macs(state)
                    names(state)
                    networks(state)
                } else {
                    steps
                }
            }
            .padding(DeckMetrics.pagePadding)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .safeAreaInset(edge: .bottom, spacing: 0) {
            LogPanel(storageKey: "shareLog", onClear: sharing.clearLog) {
                LogTextView(text: sharing.logLines.joined(separator: "\n"))
            }
        }
        .sheet(item: $editing) { HostsEditor(draft: $0) }
    }

    private var header: some View {
        HStack(alignment: .center, spacing: DeckMetrics.spacingL) {
            VStack(alignment: .leading, spacing: 6) {
                Text(tr("Share the VPN")).font(.largeTitle.bold())
                HStack(spacing: DeckMetrics.spacingS) {
                    StatusDot(color: color, pulsing: sharing.isOn && state == nil)
                    Text(title).foregroundStyle(.secondary)
                    if let end = sharing.end {
                        HeaderBadge(tr("until {1}", end.formatted(date: .omitted, time: .shortened)), systemImage: "clock")
                    }
                }
            }
            Spacer()
            Picker(tr("Duration"), selection: $hours) {
                ForEach(Sharing.durations, id: \.self) { Text(durationName($0)).tag($0) }
            }
            .labelsHidden()
            .fixedSize()
            .onChange(of: hours) { _, new in if sharing.isOn { sharing.setEnd(hours: new) } }
            if sharing.isOn {
                Button { appState.stopSharing() } label: { Label(tr("Stop sharing"), systemImage: "stop.fill") }
                    .buttonStyle(.deckOutline(accent: .red))
                    .controlSize(.large)
            } else {
                Button { appState.startSharing(hours: hours) } label: { Label(tr("Share"), systemImage: "antenna.radiowaves.left.and.right") }
                    .buttonStyle(.borderedProminent)
                    .controlSize(.large)
            }
        }
    }

    private var steps: some View {
        DetailSection(tr("Lend your VPN for a moment"),
                      footer: tr("Whoever you let in reaches everything this VPN reaches: only accept people you trust.")) {
            EmptyView()
        } content: {
            VStack(alignment: .leading, spacing: DeckMetrics.spacingM) {
                ForEach([
                    tr("Press Share and connect the VPN on this Mac, in any order."),
                    tr("On the other Mac, open BridgeDeck, press Pair a PC and choose this Mac."),
                    tr("A code appears here: tell it to your colleague. Your VPN password is never shown or sent."),
                    tr("When you stop sharing, or the time is up, every access ends. Next time a new code is needed."),
                ], id: \.self) { step in
                    Label(step, systemImage: "checkmark.circle").fixedSize(horizontal: false, vertical: true)
                }
            }
            .detailRow()
        }
    }

    private func vpns(_ state: Sharing.State) -> some View {
        DetailSection(tr("VPNs on this Mac")) { EmptyView() } content: {
            VStack(spacing: 0) {
                ForEach(Array((state.vpns ?? []).enumerated()), id: \.offset) { index, vpn in
                    if index > 0 { Divider() }
                    row("lock.shield", vpn.name, vpnDetail(vpn), tint: vpn.inUse ? .green : .secondary) {
                        if vpn.inUse {
                            Text(tr("In use")).font(.callout.weight(.semibold)).foregroundStyle(.green)
                        } else if vpn.connected {
                            Button(tr("Use this")) { sharing.use(vpn) }
                        }
                        if vpn.canOpen { Button(tr("Open")) { sharing.openVPN(vpn) } }
                    }
                }
                if (state.vpns ?? []).isEmpty { empty(tr("No VPN found. Connect one: it appears here by itself.")) }
            }
        }
    }

    private func macs(_ state: Sharing.State) -> some View {
        DetailSection(tr("Macs using it")) { EmptyView() } content: {
            VStack(spacing: 0) {
                ForEach(Array(state.macs.enumerated()), id: \.element.id) { index, mac in
                    if index > 0 { Divider() }
                    row("laptopcomputer", mac.name, mac.online ? tr("Connected") : tr("Not connected"), tint: mac.online ? .green : .secondary) {
                        Button(tr("Remove"), role: .destructive) { sharing.revoke(mac) }
                    }
                }
                if state.macs.isEmpty { empty(tr("Nobody yet. On the other Mac, press Pair a PC and choose “{1}”.", state.name)) }
            }
        }
    }

    private func names(_ state: Sharing.State) -> some View {
        DetailSection(tr("Server names"), footer: tr("Like the hosts file, but for the Macs using the VPN: turn on only the lists you need.")) {
            Button(tr("New")) { editing = .init(id: "", name: "", text: "") }
        } content: {
            VStack(spacing: 0) {
                ForEach(Array((state.hosts ?? []).enumerated()), id: \.element.id) { index, hosts in
                    if index > 0 { Divider() }
                    row("server.rack", hosts.name, hostsDetail(hosts), tint: hosts.on ? DeckStyle.accent : .secondary) {
                        Toggle(hosts.name, isOn: Binding { hosts.on } set: { sharing.setHosts(hosts, on: $0) })
                            .labelsHidden()
                            .toggleStyle(.switch)
                        Button(tr("Edit")) { editing = .init(id: hosts.id, name: hosts.name, text: hosts.text) }
                    }
                }
                if (state.hosts ?? []).isEmpty { empty(tr("No list")) }
            }
        }
    }

    @ViewBuilder
    private func networks(_ state: Sharing.State) -> some View {
        if !state.networks.isEmpty {
            DetailSection(tr("Shared networks")) { EmptyView() } content: {
                LazyVGrid(columns: [GridItem(.adaptive(minimum: 150), alignment: .leading)], alignment: .leading, spacing: DeckMetrics.spacingS) {
                    ForEach(state.networks, id: \.self) { Text($0).font(.callout.monospaced()).textSelection(.enabled) }
                }
                .detailRow()
            }
        }
    }

    private func row(_ symbol: String, _ name: String, _ detail: String, tint: Color, @ViewBuilder actions: () -> some View) -> some View {
        HStack(spacing: DeckMetrics.spacingM) {
            Image(systemName: symbol).font(.title3).foregroundStyle(tint).frame(width: 26)
            VStack(alignment: .leading, spacing: 1) {
                Text(name).fontWeight(.medium).lineLimit(1)
                Text(detail).font(.caption).foregroundStyle(.secondary)
            }
            Spacer(minLength: DeckMetrics.spacingM)
            actions()
        }
        .detailRow()
    }

    private func empty(_ text: String) -> some View {
        Text(text).foregroundStyle(.secondary).frame(maxWidth: .infinity, alignment: .leading).detailRow()
    }

    private var title: String {
        guard sharing.isOn else { return tr("Off") }
        guard let state else { return tr("Starting…") }
        if state.vpn.isEmpty { return state.choose ? tr("Choose which VPN to share") : tr("Waiting for the VPN") }
        let online = state.macs.filter(\.online).count
        return online == 0 ? tr("Ready: {1}", state.vpn) : online == 1 ? tr("{1}, 1 Mac connected", state.vpn) : tr("{1}, {2} Macs connected", state.vpn, "\(online)")
    }

    private var color: Color {
        guard sharing.isOn else { return .secondary }
        guard let state, !state.vpn.isEmpty, !state.full else { return .orange }
        return .green
    }

    private func advice(_ state: Sharing.State) -> String? {
        if state.choose { return tr("More than one VPN is connected, or only a personal one: press Use this on the one to share.") }
        if state.full { return tr("This VPN carries all the traffic without telling which networks it has: it cannot be shared yet.") }
        if state.vpn.isEmpty { return tr("Connect the VPN on this Mac: BridgeDeck notices by itself.") }
        return nil
    }

    private func vpnDetail(_ vpn: Sharing.State.VPN) -> String {
        guard vpn.connected else { return tr("Not connected") }
        return vpn.networks == 1 ? tr("Connected, 1 network") : tr("Connected, {1} networks", "\(vpn.networks)")
    }

    private func hostsDetail(_ hosts: Sharing.State.Hosts) -> String {
        var text = hosts.count == 1 ? tr("1 name") : tr("{1} names", "\(hosts.count)")
        if hosts.unreachable > 0 { text += ", " + tr("{1} outside the networks of the VPN in use", "\(hosts.unreachable)") }
        if hosts.taken > 0 { text += ", " + tr("{1} already in {2}, which wins", "\(hosts.taken)", hosts.by) }
        return text
    }

    private func durationName(_ hours: Int) -> String {
        hours == 0 ? tr("Until I stop") : hours == 1 ? tr("For 1 hour") : tr("For {1} hours", "\(hours)")
    }
}

/// The one-time code for the Mac that is asking.
private struct CodeCard: View {
    let code: Sharing.Code
    @State private var copied = false

    var body: some View {
        VStack(spacing: DeckMetrics.spacingM) {
            Text(tr("“{1}” wants to use your VPN", code.mac)).font(.title3.bold())
            Text(code.text)
                .font(.system(size: 34, weight: .bold, design: .monospaced))
                .foregroundStyle(DeckStyle.accent)
                .textSelection(.enabled)
            Button {
                NSPasteboard.general.clearContents()
                copied = NSPasteboard.general.setString(code.text, forType: .string)
            } label: {
                Label(copied ? tr("Copied") : tr("Copy code"), systemImage: copied ? "checkmark" : "doc.on.doc")
            }
            .onChange(of: code.text) { copied = false }
            .task(id: copied) {
                guard copied, (try? await Task.sleep(for: .seconds(2))) != nil else { return }
                copied = false
            }
            Text(code.problem ?? tr("If you know them, tell them this code. It is valid until {1}.", code.expires.formatted(date: .omitted, time: .shortened)))
                .foregroundStyle(code.problem == nil ? Color.secondary : .red)
                .multilineTextAlignment(.center)
        }
        .padding(DeckMetrics.spacingXL)
        .frame(maxWidth: .infinity)
        .deckCard()
    }
}

/// Creates or changes a list of names.
private struct HostsEditor: View {
    struct Draft: Identifiable {
        var id: String
        var name: String
        var text: String
    }

    @State var draft: Draft
    @Environment(AppState.self) private var appState
    @Environment(\.dismiss) private var dismiss
    @State private var note: String?

    var body: some View {
        VStack(alignment: .leading, spacing: DeckMetrics.spacingM) {
            Text(draft.id.isEmpty ? tr("New list of names") : tr("Edit list")).font(.title2.bold())
            TextField(tr("Name"), text: $draft.name).textFieldStyle(.roundedBorder)
            Text(tr("Lines, as in the hosts file: address, then name")).foregroundStyle(.secondary)
            TextEditor(text: $draft.text)
                .font(.body.monospaced())
                .autocorrectionDisabled()
                .frame(height: 170)
                .overlay { RoundedRectangle(cornerRadius: 6).strokeBorder(.quaternary) }
            Button(tr("Copy from this Mac's hosts file"), action: importHosts)
            if case .failed(let message) = appState.sharing.saveResult {
                NoticeBanner(tone: .error, message: message)
            } else if let note {
                Text(note).foregroundStyle(.secondary)
            }
            HStack {
                if !draft.id.isEmpty {
                    Button(tr("Delete"), role: .destructive) {
                        appState.sharing.deleteHosts(draft.id)
                        dismiss()
                    }
                }
                Spacer()
                Button(tr("Cancel")) { dismiss() }.keyboardShortcut(.cancelAction)
                Button(tr("Save")) { appState.sharing.saveHosts(id: draft.id, name: draft.name, text: draft.text) }
                    .buttonStyle(.borderedProminent)
                    .disabled(!appState.sharing.isOn)
            }
        }
        .padding(22)
        .frame(width: 500)
        .onAppear { appState.sharing.clearSaveResult() }
        .onChange(of: appState.sharing.saveResult) { _, result in if result == .saved { dismiss() } }
    }

    /// The person's own lines: without macOS's and those that block sites.
    private func importHosts() {
        let file = (try? String(contentsOfFile: "/etc/hosts", encoding: .utf8)) ?? ""
        let have = Set(draft.text.components(separatedBy: .newlines).map { $0.trimmingCharacters(in: .whitespaces) })
        let new = file.components(separatedBy: .newlines)
            .map { $0.trimmingCharacters(in: .whitespaces) }
            .filter { line in
                guard let first = line.split(whereSeparator: \.isWhitespace).first, !line.hasPrefix("#") else { return false }
                return !first.hasPrefix("127.") && !first.contains(":") && first != "0.0.0.0" && first != "255.255.255.255" && !have.contains(line)
            }
        note = new.isEmpty ? tr("No new names in this Mac's hosts file.") : nil
        guard !new.isEmpty else { return }
        draft.text = ([draft.text.trimmingCharacters(in: .newlines)] + new).filter { !$0.isEmpty }.joined(separator: "\n")
    }
}
