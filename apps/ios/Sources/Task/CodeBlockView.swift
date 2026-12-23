import SwiftUI
import UIKit

// MARK: - Style

enum CodeBlockStyle: Equatable, Sendable {
    case code, output, failedOutput
}

// MARK: - Highlighter

enum CodeHighlighter {
    /// Plain when `text.count > 4000` or the language is unknown.
    static func attributed(_ text: String, language: String?) -> AttributedString {
        guard text.count <= 4000, let lang = Lang.normalize(language) else {
            return AttributedString(text)
        }
        if lang == .diff { return diff(text) }
        var tokenizer = Tokenizer(chars: Array(text), spec: LangSpec(lang))
        return tokenizer.run()
    }

    fileprivate enum Lang: Equatable, Sendable {
        case swift, go, js, python, bash, json, diff

        static func normalize(_ raw: String?) -> Lang? {
            guard let raw else { return nil }
            switch raw.trimmingCharacters(in: .whitespaces).lowercased() {
            case "swift": return .swift
            case "go", "golang": return .go
            case "js", "javascript", "jsx", "ts", "typescript", "tsx", "mjs", "cjs": return .js
            case "py", "python", "python3": return .python
            case "sh", "bash", "shell", "zsh", "console": return .bash
            case "json", "jsonc": return .json
            case "diff", "patch": return .diff
            default: return nil
            }
        }
    }

    fileprivate struct LangSpec {
        var keywords: Set<String>
        var lineComments: [String]
        var blockComments: Bool
        var quotes: [Character]
        var tripleQuotes: Bool
        var jsonKeys: Bool

        init(_ lang: Lang) {
            switch lang {
            case .swift:
                keywords = ["let", "var", "func", "struct", "class", "enum", "protocol", "extension", "if", "else", "guard", "return", "import", "for", "in", "while", "switch", "case", "default", "break", "continue", "try", "catch", "throw", "throws", "async", "await", "init", "self", "nil", "true", "false", "private", "public", "internal", "static", "final", "some", "any", "where", "do", "defer", "actor", "typealias", "override", "weak", "lazy"]
                lineComments = ["//"]; blockComments = true; quotes = ["\""]
                tripleQuotes = true; jsonKeys = false
            case .go:
                keywords = ["package", "import", "func", "var", "const", "type", "struct", "interface", "map", "chan", "go", "defer", "return", "if", "else", "for", "range", "switch", "case", "default", "break", "continue", "select", "nil", "true", "false", "fallthrough", "goto"]
                lineComments = ["//"]; blockComments = true; quotes = ["\"", "`", "'"]
                tripleQuotes = false; jsonKeys = false
            case .js:
                keywords = ["const", "let", "var", "function", "return", "if", "else", "for", "while", "do", "switch", "case", "default", "break", "continue", "class", "extends", "new", "this", "import", "export", "from", "async", "await", "try", "catch", "finally", "throw", "typeof", "instanceof", "null", "undefined", "true", "false", "interface", "type", "enum", "implements", "of", "in"]
                lineComments = ["//"]; blockComments = true; quotes = ["\"", "'", "`"]
                tripleQuotes = false; jsonKeys = false
            case .python:
                keywords = ["def", "class", "return", "if", "elif", "else", "for", "while", "in", "not", "and", "or", "is", "import", "from", "as", "with", "try", "except", "finally", "raise", "lambda", "pass", "break", "continue", "yield", "None", "True", "False", "async", "await", "global", "nonlocal", "assert", "del"]
                lineComments = ["#"]; blockComments = false; quotes = ["\"", "'"]
                tripleQuotes = true; jsonKeys = false
            case .bash:
                keywords = ["if", "then", "else", "elif", "fi", "for", "while", "do", "done", "case", "esac", "in", "function", "return", "export", "local", "echo", "cd", "set", "unset", "source", "exit", "sudo"]
                lineComments = ["#"]; blockComments = false; quotes = ["\"", "'"]
                tripleQuotes = false; jsonKeys = false
            case .json, .diff:
                keywords = ["true", "false", "null"]
                lineComments = []; blockComments = false; quotes = ["\""]
                tripleQuotes = false; jsonKeys = true
            }
        }
    }

    // Adaptive green-ish for strings (light / dark).
    fileprivate static var stringColor: Color {
        Color(UIColor { trait in
            trait.userInterfaceStyle == .dark
                ? UIColor(red: 0.45, green: 0.85, blue: 0.55, alpha: 1)
                : UIColor(red: 0.05, green: 0.48, blue: 0.20, alpha: 1)
        })
    }

    private static func diff(_ text: String) -> AttributedString {
        var out = AttributedString()
        let lines = text.components(separatedBy: "\n")
        for (index, line) in lines.enumerated() {
            var piece = AttributedString(index < lines.count - 1 ? line + "\n" : line)
            if line.hasPrefix("+++") || line.hasPrefix("---") {
                piece.foregroundColor = .secondary
            } else if line.hasPrefix("+") {
                piece.foregroundColor = stringColor
            } else if line.hasPrefix("-") {
                piece.foregroundColor = .red
            } else if line.hasPrefix("@@") {
                piece.foregroundColor = Theme.accent
            }
            out += piece
        }
        return out
    }

    fileprivate struct Tokenizer {
        let chars: [Character]
        let spec: LangSpec
        var out = AttributedString()
        var buf = ""

        init(chars: [Character], spec: LangSpec) {
            self.chars = chars
            self.spec = spec
        }

        private mutating func flush() {
            if !buf.isEmpty { out += AttributedString(buf); buf = "" }
        }

        private mutating func emit(_ s: String, _ color: Color) {
            flush()
            var a = AttributedString(s)
            a.foregroundColor = color
            out += a
        }

        private func has(_ s: String, at i: Int) -> Bool {
            let p = Array(s)
            guard i + p.count <= chars.count else { return false }
            for k in 0..<p.count where chars[i + k] != p[k] { return false }
            return true
        }

        private func isIdentStart(_ c: Character) -> Bool { c.isLetter || c == "_" || c == "$" }
        private func isIdent(_ c: Character) -> Bool { c.isLetter || c.isNumber || c == "_" || c == "$" }

        mutating func run() -> AttributedString {
            let n = chars.count
            var i = 0
            while i < n {
                let c = chars[i]

                // Line comments
                if let marker = spec.lineComments.first(where: { has($0, at: i) }),
                   marker != "#" || i == 0 || chars[i - 1].isWhitespace {
                    var j = i
                    while j < n, chars[j] != "\n" { j += 1 }
                    emit(String(chars[i..<j]), .secondary)
                    i = j
                    continue
                }
                // Block comments
                if spec.blockComments, has("/*", at: i) {
                    var j = i + 2
                    while j < n, !has("*/", at: j) { j += 1 }
                    j = min(n, j + 2)
                    emit(String(chars[i..<j]), .secondary)
                    i = j
                    continue
                }
                // Strings
                if spec.quotes.contains(c) {
                    var j = i + 1
                    if spec.tripleQuotes, has(String(repeating: String(c), count: 3), at: i) {
                        let closer = String(repeating: String(c), count: 3)
                        j = i + 3
                        while j < n, !has(closer, at: j) { j += 1 }
                        j = min(n, j + 3)
                    } else {
                        while j < n {
                            if chars[j] == "\\" { j += 2; continue }
                            if chars[j] == c { j += 1; break }
                            if chars[j] == "\n", c != "`" { break }
                            j += 1
                        }
                        j = min(n, j)
                    }
                    var color = CodeHighlighter.stringColor
                    if spec.jsonKeys {
                        var k = j
                        while k < n, chars[k] == " " || chars[k] == "\t" { k += 1 }
                        if k < n, chars[k] == ":" { color = Theme.accent }
                    }
                    emit(String(chars[i..<j]), color)
                    i = j
                    continue
                }
                // Numbers
                if c.isNumber {
                    var j = i + 1
                    while j < n, chars[j].isLetter || chars[j].isNumber || chars[j] == "." || chars[j] == "_" { j += 1 }
                    emit(String(chars[i..<j]), Theme.accent)
                    i = j
                    continue
                }
                // Identifiers / keywords
                if isIdentStart(c) {
                    var j = i + 1
                    while j < n, isIdent(chars[j]) { j += 1 }
                    let word = String(chars[i..<j])
                    if spec.keywords.contains(word) {
                        emit(word, Theme.accent)
                    } else {
                        buf += word
                    }
                    i = j
                    continue
                }
                buf.append(c)
                i += 1
            }
            flush()
            return out
        }
    }
}

// MARK: - Cache

@MainActor
private enum CodeHighlightCache {
    struct Key: Hashable { let text: String; let language: String? }
    private static var store: [Key: AttributedString] = [:]
    private static var order: [Key] = []

    static func attributed(_ text: String, language: String?) -> AttributedString {
        let key = Key(text: text, language: language?.lowercased())
        if let hit = store[key] { return hit }
        let value = CodeHighlighter.attributed(text, language: language)
        store[key] = value
        order.append(key)
        if order.count > 64 {
            let old = order.removeFirst()
            store[old] = nil
        }
        return value
    }
}

// MARK: - View

struct CodeBlockView: View {
    private let text: String
    private let language: String?
    private let isComplete: Bool
    private let style: CodeBlockStyle
    private let collapsedLineLimit: Int

    private static let hardLineCap = 2000

    @State private var expanded = false
    @State private var copied = false
    @State private var copyToken = 0
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    init(_ text: String, language: String? = nil, isComplete: Bool = true, style: CodeBlockStyle = .code, collapsedLineLimit: Int = Theme.Limits.code) {
        self.text = text
        self.language = language
        self.isComplete = isComplete
        self.style = style
        self.collapsedLineLimit = max(1, collapsedLineLimit)
    }

    private var lines: [String] {
        var t = text
        while t.hasSuffix("\n") { t.removeLast() }
        return t.components(separatedBy: "\n")
    }

    private var languageLabel: String? {
        guard let l = language?.trimmingCharacters(in: .whitespaces), !l.isEmpty else { return nil }
        return l
    }

    var body: some View {
        let all = lines
        let total = all.count
        let capped = Array(all.prefix(Self.hardLineCap))
        let hidden = max(0, total - Self.hardLineCap)
        let canCollapse = isComplete && capped.count > collapsedLineLimit
        let isCollapsed = canCollapse && !expanded
        let shown = isCollapsed ? Array(capped.prefix(collapsedLineLimit)) : capped
        let shownText = shown.joined(separator: "\n")
        let attributed = CodeHighlightCache.attributed(shownText, language: style == .code ? language : nil)
        let font = style == .code ? Theme.Typo.code : Theme.Typo.codeSmall

        VStack(alignment: .leading, spacing: 0) {
            if style == .code { header }

            ScrollView(.horizontal, showsIndicators: false) {
                Text(attributed)
                    .font(font)
                    .fixedSize(horizontal: true, vertical: true)
                    .textSelection(.enabled)
                    .padding(10)
            }
            .background(Theme.Surface.inset, in: RoundedRectangle(cornerRadius: Theme.Radius.small, style: .continuous))
            .overlay(alignment: .bottom) {
                if isCollapsed {
                    LinearGradient(colors: [Theme.Surface.inset.opacity(0), Theme.Surface.inset],
                                   startPoint: .top, endPoint: .bottom)
                        .frame(height: 32)
                        .allowsHitTesting(false)
                        .accessibilityHidden(true)
                }
            }
            .overlay(alignment: .bottom) {
                if !isComplete {
                    DashedBottomEdge()
                        .stroke(Color.secondary, style: StrokeStyle(lineWidth: 1, dash: [4, 3]))
                        .frame(height: 1)
                        .accessibilityHidden(true)
                }
            }
            .overlay(alignment: .leading) {
                if style == .failedOutput {
                    Rectangle().fill(Color.red).frame(width: 3)
                        .accessibilityHidden(true)
                }
            }
            .clipShape(RoundedRectangle(cornerRadius: Theme.Radius.small, style: .continuous))
            .accessibilityElement(children: .combine)
            .accessibilityLabel(contentLabel(lineCount: total))
            .accessibilityValue(shownText)

            if isComplete {
                if canCollapse { toggleButton(count: capped.count) }
                if hidden > 0 {
                    Text("… \(hidden) more lines not shown")
                        .font(Theme.Typo.meta)
                        .foregroundStyle(.secondary)
                        .padding(.top, Theme.Space.xs)
                }
            }
        }
        .accessibilityElement(children: .contain)
    }

    private func contentLabel(lineCount: Int) -> String {
        let n = lineCount == 1 ? "1 line" : "\(lineCount) lines"
        if style == .failedOutput { return "Failed output, \(n)" }
        if style == .output { return "Output, \(n)" }
        return "Code, \(languageLabel ?? "plain text"), \(n)"
    }

    // MARK: Header

    private var header: some View {
        HStack(spacing: Theme.Space.s) {
            if let label = languageLabel {
                Text(label.uppercased())
                    .font(Theme.Typo.micro)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
                    .accessibilityHidden(true)
            }
            Spacer(minLength: 0)
            copyButton
        }
    }

    private var copyButton: some View {
        Button(action: copy) {
            HStack(spacing: Theme.Space.xs) {
                Image(systemName: copied ? "checkmark" : "doc.on.doc")
                if copied {
                    Text("Copied").font(Theme.Typo.micro)
                }
            }
            .font(Theme.Typo.meta)
            .foregroundStyle(.secondary)
            .id(copied)
            .transition(reduceMotion ? .opacity : .scale.combined(with: .opacity))
            .frame(minWidth: 44, minHeight: 44, alignment: .trailing)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .animation(Motion.resolved(Motion.snappy, reduceMotion: reduceMotion), value: copied)
        .accessibilityLabel("Copy code")
        .accessibilityValue(copied ? "Copied" : "")
        .accessibilityHint("Copies the code to the clipboard")
    }

    private func copy() {
        UIPasteboard.general.string = text
        Haptics.success()
        copied = true
        copyToken += 1
        let token = copyToken
        Task { @MainActor in
            try? await Task.sleep(nanoseconds: 1_500_000_000)
            if token == copyToken { copied = false }
        }
    }

    // MARK: Collapse toggle

    private func toggleButton(count: Int) -> some View {
        Button {
            withAnimation(Motion.resolved(Motion.snappy, reduceMotion: reduceMotion)) {
                expanded.toggle()
            }
        } label: {
            HStack(spacing: Theme.Space.xs) {
                Image(systemName: "chevron.down")
                    .rotationEffect(.degrees(expanded ? 180 : 0))
                    .accessibilityHidden(true)
                Text(expanded ? "Show less" : "Show all \(count) lines")
            }
            .font(Theme.Typo.meta.weight(.semibold))
            .foregroundStyle(.secondary)
            .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityValue(expanded ? "expanded" : "collapsed")
        .accessibilityHint(expanded ? "Collapses the block" : "Expands the block")
    }
}

private struct DashedBottomEdge: Shape {
    func path(in rect: CGRect) -> Path {
        var p = Path()
        p.move(to: CGPoint(x: rect.minX, y: rect.maxY - 0.5))
        p.addLine(to: CGPoint(x: rect.maxX, y: rect.maxY - 0.5))
        return p
    }
}

// MARK: - Previews

