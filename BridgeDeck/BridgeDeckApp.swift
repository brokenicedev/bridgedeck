import AppKit
import DeckDesign
import DeckProcess
import SwiftUI

final class AppDelegate: NSObject, NSApplicationDelegate {
    /// Starts the scheduled update checks.
    func applicationDidFinishLaunching(_ notification: Notification) { _ = AppUpdater.shared }

    /// The tunnel never survives BridgeDeck.
    func applicationWillTerminate(_ notification: Notification) {
        ProcessRunner.terminateAllSynchronously()
    }
}

@main
struct BridgeDeckApp: App {
    @NSApplicationDelegateAdaptor(AppDelegate.self) private var appDelegate
    /// Built once per process: SwiftUI may initialize the `App` struct more than once.
    private static let sharedAppState = AppState()
    @State private var appState = BridgeDeckApp.sharedAppState

    var body: some Scene {
        Window("BridgeDeck", id: "main") {
            MainWindowView()
                .environment(appState)
                .appThemed()
                .environment(\.locale, appState.language.locale)
        }
        .defaultSize(width: 1080, height: 740)
        .commands {
            // Reading the language refreshes the menu items when it changes.
            let _ = appState.language
            SidebarCommands()
            CommandGroup(after: .appInfo) {
                Button(tr("Check for Updates…")) { AppUpdater.shared.checkForUpdates() }
                    .disabled(!AppUpdater.shared.canCheckForUpdates)
            }
            CommandGroup(replacing: .newItem) {
                Button(tr("Pair a PC…")) { appState.showingPairing = true }
                    .keyboardShortcut("n")
                Button(tr("Prepare the Windows PC…")) { appState.showingPrepare = true }
            }
            CommandMenu(tr("Connection")) { ConnectionMenuItems().environment(appState) }
            DeckHelpCommands(appName: "BridgeDeck")
        }

        Window(DeckGuide.menuTitle(appName: "BridgeDeck"), id: DeckGuide.windowID) {
            GuideView()
                .deckGuideWindowFrame()
                .id(appState.language)
                .appThemed()
        }
        .defaultSize(width: DeckGuide.defaultWidth, height: DeckGuide.defaultHeight)

        Settings {
            SettingsView()
                .environment(appState)
                .appThemed()
                .environment(\.locale, appState.language.locale)
        }

        MenuBarExtra {
            MenuBarView().environment(appState)
        } label: {
            Image("MenuBarMark").renderingMode(.template)
                .accessibilityLabel("BridgeDeck: " + appState.status.title)
        }
    }
}
