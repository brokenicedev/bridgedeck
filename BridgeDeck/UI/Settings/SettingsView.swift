import DeckDesign
import SwiftUI

/// Same layout as TestDeck: `TabView`, `SectionCard`, `ThemeBackground`.
struct SettingsView: View {
    @Environment(AppState.self) private var appState

    var body: some View {
        TabView {
            GeneralTab().tabItem { Label(tr("General"), systemImage: "gearshape") }
            page {
                SectionCard(tr("Theme")) {
                    ThemeSettingsView().padding(.horizontal, 14).padding(.vertical, 8)
                }
            }
            .tabItem { Label(tr("Appearance"), systemImage: "paintpalette") }
        }
        .frame(width: 680, height: 500)
        .id(appState.language)
    }
}

private func page(@ViewBuilder content: () -> some View) -> some View {
    ScrollView {
        VStack(alignment: .leading, spacing: 22, content: content)
            .padding(24)
            .frame(maxWidth: .infinity, alignment: .leading)
    }
    .background(ThemeBackground())
}

private struct GeneralTab: View {
    @Environment(AppState.self) private var appState
    @AppStorage(AppState.connectAtLaunchKey) private var connectAtLaunch = false

    var body: some View {
        @Bindable var appState = appState
        @Bindable var updater = AppUpdater.shared
        page {
            SectionCard(tr("General")) {
                row(tr("Language"), tr("Interface language")) {
                    Picker("", selection: $appState.language) {
                        ForEach(AppLanguage.allCases) { Text($0.displayName).tag($0) }
                    }
                    .labelsHidden()
                    .fixedSize()
                }
                Divider().padding(.leading, 18)
                row(tr("Connect at launch"), tr("Uses the last customer")) {
                    Toggle("", isOn: $connectAtLaunch).labelsHidden().toggleStyle(.switch)
                }
            }
            SectionCard(tr("Updates")) {
                row(tr("Check automatically"), tr("Version {1}", updater.currentVersion)) {
                    HStack(spacing: 12) {
                        Button(tr("Check Now")) { updater.checkForUpdates() }.disabled(!updater.canCheckForUpdates)
                        Toggle("", isOn: $updater.automaticallyChecksForUpdates).labelsHidden().toggleStyle(.switch)
                    }
                }
            }
            SectionCard(tr("Permissions")) {
                row(tr("Local Network"), tr("Needed to find the Windows PC")) {
                    switch appState.localNetwork.status {
                    case .granted:
                        Label(tr("Active"), systemImage: "checkmark.circle.fill").foregroundStyle(.green)
                    case .denied:
                        Button(tr("Turn On…")) { LocalNetworkPermission.openSystemSettings() }
                            .buttonStyle(.borderedProminent)
                    case .unknown:
                        Button(tr("Open Settings")) { LocalNetworkPermission.openSystemSettings() }
                    }
                }
                Divider().padding(.leading, 18)
                row(tr("Connect without password"), tr("Approve once: BridgeDeck adds the network interface by itself")) { HelperButton() }
            }
        }
        .task { await appState.helper.watch() }
    }

    private func row(_ title: String, _ detail: String, @ViewBuilder trailing: () -> some View) -> some View {
        HStack(spacing: 13) {
            VStack(alignment: .leading, spacing: 2) {
                Text(title).font(.callout.weight(.semibold))
                Text(detail).font(.caption).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
            }
            Spacer(minLength: 12)
            trailing()
        }
        .padding(.horizontal, 18)
        .padding(.vertical, 10)
    }
}
