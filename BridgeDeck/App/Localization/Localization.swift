import Foundation
@_exported import DeckLocalization

/// BridgeDeck's side of the suite's localization: saved choice and Italian dictionary.
enum AppLocalization {
    static let languageKey = "language"

    /// Language chosen in Settings. Until then, Italian on Italian Macs and English elsewhere.
    static var savedLanguage: AppLanguage {
        if let saved = AppLanguage(rawValue: UserDefaults.standard.string(forKey: languageKey) ?? "") { return saved }
        return Locale.preferredLanguages.first?.hasPrefix("it") == true ? .italian : .english
    }

    /// Call once at launch.
    static func start() {
        Localization.register(italianStrings, for: .italian)
        Localization.language = savedLanguage
    }
}
