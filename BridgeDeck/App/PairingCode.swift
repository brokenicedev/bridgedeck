/// How the one-time code is written while typing or pasting it.
enum PairingCode {
    static let length = 8

    /// "k7qf29xm" and "K7QF 29XM" become "K7QF-29XM".
    static func format(_ text: String) -> String {
        let clean = String(text.uppercased().filter { $0.isASCII && ($0.isLetter || $0.isNumber) }.prefix(length))
        // Only from the fifth character: otherwise the hyphen could not be deleted.
        return clean.count > 4 ? clean.prefix(4) + "-" + clean.dropFirst(4) : clean
    }

    static func isComplete(_ code: String) -> Bool { code.count == length + 1 }
}
