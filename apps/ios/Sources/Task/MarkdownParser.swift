import Foundation

// Block-level markdown parser. Pure logic, Foundation only.
// Inline syntax (bold, links, code spans) stays raw for AttributedString.

struct MDBlock: Identifiable, Equatable, Sendable {
    /// Zero-based index of the first SOURCE line of the block.
    let id: Int
    var kind: Kind

    indirect enum Kind: Equatable, Sendable {
        case paragraph(String)
        case heading(level: Int, text: String)
        case code(language: String?, text: String, closed: Bool)
        case quote([MDBlock])
        case list(MDList)
        case table(MDTable)
        case rule
    }
}

struct MDList: Equatable, Sendable {
    var ordered: Bool
    var start: Int
    var items: [MDListItem]
}

struct MDListItem: Identifiable, Equatable, Sendable {
    let id: Int
    var checked: Bool?
    var blocks: [MDBlock]
}

enum MDAlign: Equatable, Sendable {
    case leading, center, trailing
}

struct MDTable: Equatable, Sendable {
    var header: [String]
    var alignments: [MDAlign]
    var rows: [[String]]
}

enum MarkdownParser {
    /// Total function: never crashes, tolerant of partial streaming text.
    static func parse(_ source: String) -> [MDBlock] {
        var text = source
        if text.unicodeScalars.contains("\r") {
            text = text.replacingOccurrences(of: "\r\n", with: "\n")
            text = text.replacingOccurrences(of: "\r", with: "\n")
        }
        var lines = text.split(separator: "\n", omittingEmptySubsequences: false).map(String.init)
        if lines.count > 1, lines.last == "" { lines.removeLast() }
        return MDEngine(lines: lines, base: 0).blocks()
    }

    /// One-line plain text preview (markdown markers removed).
    static func plainPreview(_ source: String, limit: Int = 160) -> String {
        let cap = max(limit, 1) * 2
        var collected = ""
        var count = 0
        var fence: MDFence?
        for rawLine in source.split(omittingEmptySubsequences: true, whereSeparator: { $0 == "\n" || $0 == "\r" || $0 == "\r\n" }) {
            if count >= cap { break }
            var line = String(rawLine)
            if MDEngine.isBlank(line) { continue }
            if let f = fence {
                if MDEngine.isFenceClose(line, f) { fence = nil }
                continue
            } else if let f = MDEngine.fenceOpen(line) {
                fence = f
                continue
            }
            if MDEngine.isRule(line) || MDEngine.isDelimiterRow(line) { continue }
            var t = MDEngine.trimmedStart(line)
            while t.hasPrefix(">") {
                t = t.dropFirst()
                t = t.drop(while: { $0 == " " })
            }
            if let h = MDEngine.heading(String(t)) {
                line = h.text
            } else if let m = MDEngine.marker(String(t)) {
                line = m.content
            } else {
                line = String(t)
            }
            line = line.replacingOccurrences(of: "|", with: " ")
            collected += line
            collected += " "
            count += line.count + 1
        }
        let stripped = stripInline(collected)
        let words = stripped.split(whereSeparator: { $0 == " " || $0 == "\t" || $0 == "\n" })
        let flat = words.joined(separator: " ")
        if flat.count <= limit { return flat }
        let cut = String(flat.prefix(max(limit - 1, 0)))
        return cut.trimmingCharacters(in: .whitespaces) + "\u{2026}"
    }

    /// Removes **, __, ` markers; links become their text; images become alt text.
    static func stripInline(_ s: String) -> String {
        let c = Array(s)
        var out = ""
        out.reserveCapacity(c.count)
        var i = 0
        while i < c.count {
            let ch = c[i]
            if ch == "!", i + 1 < c.count, c[i + 1] == "[", let l = link(c, i + 1) {
                out += stripInline(l.text)
                i = l.end
                continue
            }
            if ch == "[", let l = link(c, i) {
                out += stripInline(l.text)
                i = l.end
                continue
            }
            if (ch == "*" || ch == "_"), i + 1 < c.count, c[i + 1] == ch {
                i += 2
                continue
            }
            if ch == "`" {
                i += 1
                continue
            }
            out.append(ch)
            i += 1
        }
        return out
    }

    private static func link(_ c: [Character], _ start: Int) -> (text: String, end: Int)? {
        guard start < c.count, c[start] == "[" else { return nil }
        var depth = 1
        var j = start + 1
        let textLimit = min(c.count, start + 500)
        while j < textLimit {
            if c[j] == "[" { depth += 1 }
            else if c[j] == "]" {
                depth -= 1
                if depth == 0 { break }
            }
            j += 1
        }
        guard j < textLimit, depth == 0, j + 1 < c.count, c[j + 1] == "(" else { return nil }
        var k = j + 2
        var pdepth = 1
        let urlLimit = min(c.count, j + 2000)
        while k < urlLimit {
            if c[k] == "(" { pdepth += 1 }
            else if c[k] == ")" {
                pdepth -= 1
                if pdepth == 0 { break }
            }
            k += 1
        }
        guard k < urlLimit, pdepth == 0 else { return nil }
        return (String(c[(start + 1)..<j]), k + 1)
    }
}

// MARK: - Engine

private struct MDFence {
    var char: Character
    var count: Int
    var indent: Int
    var language: String?
}

private struct MDMarker {
    var indent: Int
    var ordered: Bool
    var number: Int
    var content: String
}

private struct MDEngine {
    let lines: [String]
    let base: Int

    static let paragraphChunk = 10_000

    // MARK: Line helpers

    static func isBlank(_ s: String) -> Bool {
        for ch in s where ch != " " && ch != "\t" { return false }
        return true
    }

    static func leadingIndent(_ s: String) -> Int {
        var n = 0
        for ch in s {
            if ch == " " { n += 1 } else if ch == "\t" { n += 4 } else { break }
        }
        return n
    }

    static func trimmedStart(_ s: String) -> Substring {
        s.drop(while: { $0 == " " || $0 == "\t" })
    }

    static func dedent(_ s: String, by columns: Int) -> String {
        var cols = 0
        var idx = s.startIndex
        while idx < s.endIndex, cols < columns {
            let ch = s[idx]
            if ch == " " { cols += 1 } else if ch == "\t" { cols += 4 } else { break }
            idx = s.index(after: idx)
        }
        return String(s[idx...])
    }

    // MARK: Block starts

    static func fenceOpen(_ line: String) -> MDFence? {
        let ind = leadingIndent(line)
        guard ind <= 3 else { return nil }
        let t = trimmedStart(line)
        guard let ch = t.first, ch == "`" || ch == "~" else { return nil }
        let run = t.prefix(while: { $0 == ch })
        guard run.count >= 3 else { return nil }
        let info = t.dropFirst(run.count).trimmingCharacters(in: .whitespaces)
        if ch == "`", info.contains("`") { return nil }
        let lang = info.split(whereSeparator: { $0 == " " || $0 == "\t" }).first.map(String.init)
        return MDFence(char: ch, count: run.count, indent: ind, language: lang)
    }

    static func isFenceClose(_ line: String, _ f: MDFence) -> Bool {
        guard leadingIndent(line) <= 3 else { return false }
        let t = trimmedStart(line)
        let run = t.prefix(while: { $0 == f.char })
        guard run.count >= f.count else { return false }
        return isBlank(String(t.dropFirst(run.count)))
    }

    static func heading(_ line: String) -> (level: Int, text: String)? {
        guard leadingIndent(line) <= 3 else { return nil }
        let t = trimmedStart(line)
        let hashes = t.prefix(while: { $0 == "#" })
        guard (1...6).contains(hashes.count) else { return nil }
        let rest = t.dropFirst(hashes.count)
        if let f = rest.first, f != " ", f != "\t" { return nil }
        var text = rest.trimmingCharacters(in: .whitespaces)
        if text.hasSuffix("#") {
            var chars = Substring(text)
            while chars.last == "#" { chars = chars.dropLast() }
            if chars.isEmpty {
                text = ""
            } else if chars.last == " " || chars.last == "\t" {
                text = chars.trimmingCharacters(in: .whitespaces)
            }
        }
        return (hashes.count, text)
    }

    static func isRule(_ line: String) -> Bool {
        guard leadingIndent(line) <= 3 else { return false }
        var marker: Character?
        var count = 0
        for ch in line {
            if ch == " " || ch == "\t" { continue }
            guard ch == "-" || ch == "*" || ch == "_" else { return false }
            if let m = marker, m != ch { return false }
            marker = ch
            count += 1
        }
        return count >= 3
    }

    static func isQuote(_ line: String) -> Bool {
        leadingIndent(line) <= 3 && trimmedStart(line).first == ">"
    }

    static func marker(_ line: String) -> MDMarker? {
        let ind = leadingIndent(line)
        let t = trimmedStart(line)
        guard let f = t.first else { return nil }
        if f == "-" || f == "*" || f == "+" {
            let rest = t.dropFirst()
            guard let n = rest.first, n == " " || n == "\t" else { return nil }
            let content = String(rest.drop(while: { $0 == " " || $0 == "\t" }))
            return MDMarker(indent: ind, ordered: false, number: 1, content: content)
        }
        if f.isASCII, f.isNumber {
            let digits = t.prefix(while: { $0.isASCII && $0.isNumber })
            guard digits.count <= 9 else { return nil }
            let rest = t.dropFirst(digits.count)
            guard let d = rest.first, d == "." || d == ")" else { return nil }
            let after = rest.dropFirst()
            guard let n = after.first, n == " " || n == "\t" else { return nil }
            let content = String(after.drop(while: { $0 == " " || $0 == "\t" }))
            return MDMarker(indent: ind, ordered: true, number: Int(digits) ?? 1, content: content)
        }
        return nil
    }

    static func splitCells(_ line: String) -> [String] {
        var s = Substring(line.trimmingCharacters(in: .whitespaces))
        if s.hasPrefix("|") { s = s.dropFirst() }
        var cells: [String] = []
        var cur = ""
        var escaped = false
        for ch in s {
            if escaped {
                if ch != "|" { cur.append("\\") }
                cur.append(ch)
                escaped = false
            } else if ch == "\\" {
                escaped = true
            } else if ch == "|" {
                cells.append(cur.trimmingCharacters(in: .whitespaces))
                cur = ""
            } else {
                cur.append(ch)
            }
        }
        if escaped { cur.append("\\") }
        let last = cur.trimmingCharacters(in: .whitespaces)
        // A trailing pipe leaves an empty final cell that is not a column.
        if !(last.isEmpty && line.trimmingCharacters(in: .whitespaces).hasSuffix("|")) {
            cells.append(last)
        }
        return cells
    }

    static func isDelimiterRow(_ line: String) -> Bool {
        guard line.contains("|") || line.contains("-") else { return false }
        guard line.contains("|") else { return false }
        let cells = splitCells(line)
        guard !cells.isEmpty else { return false }
        for c in cells {
            var body = Substring(c)
            if body.hasPrefix(":") { body = body.dropFirst() }
            if body.hasSuffix(":") { body = body.dropLast() }
            if body.isEmpty || !body.allSatisfy({ $0 == "-" }) { return false }
        }
        return true
    }

    func isTableStart(_ i: Int) -> Bool {
        guard i + 1 < lines.count, lines[i].contains("|") else { return false }
        guard MDEngine.isDelimiterRow(lines[i + 1]) else { return false }
        return MDEngine.splitCells(lines[i]).count == MDEngine.splitCells(lines[i + 1]).count
    }

    private func interruptsParagraph(_ j: Int) -> Bool {
        let l = lines[j]
        if MDEngine.fenceOpen(l) != nil { return true }
        if MDEngine.heading(l) != nil { return true }
        if MDEngine.isRule(l) { return true }
        if MDEngine.isQuote(l) { return true }
        if let m = MDEngine.marker(l), !m.ordered || m.number == 1, !m.content.isEmpty { return true }
        return isTableStart(j)
    }

    // MARK: Parsing

    func blocks() -> [MDBlock] {
        var out: [MDBlock] = []
        var i = 0
        let n = lines.count
        while i < n {
            let line = lines[i]
            if MDEngine.isBlank(line) { i += 1; continue }

            if let f = MDEngine.fenceOpen(line) {
                var body: [String] = []
                var closed = false
                var j = i + 1
                while j < n {
                    if MDEngine.isFenceClose(lines[j], f) { closed = true; j += 1; break }
                    body.append(MDEngine.dedent(lines[j], by: f.indent))
                    j += 1
                }
                out.append(MDBlock(id: base + i, kind: .code(language: f.language, text: body.joined(separator: "\n"), closed: closed)))
                i = j
                continue
            }

            if let h = MDEngine.heading(line) {
                out.append(MDBlock(id: base + i, kind: .heading(level: h.level, text: h.text)))
                i += 1
                continue
            }

            if MDEngine.isRule(line) {
                out.append(MDBlock(id: base + i, kind: .rule))
                i += 1
                continue
            }

            if MDEngine.isQuote(line) {
                var inner: [String] = []
                var j = i
                while j < n, MDEngine.isQuote(lines[j]) {
                    var t = MDEngine.trimmedStart(lines[j]).dropFirst()
                    if t.first == " " { t = t.dropFirst() }
                    inner.append(String(t))
                    j += 1
                }
                let body = MDEngine(lines: inner, base: base + i).blocks()
                out.append(MDBlock(id: base + i, kind: .quote(body)))
                i = j
                continue
            }

            if isTableStart(i) {
                let header = MDEngine.splitCells(line)
                let aligns = MDEngine.splitCells(lines[i + 1]).map { cell -> MDAlign in
                    let l = cell.hasPrefix(":")
                    let r = cell.hasSuffix(":")
                    if l && r { return .center }
                    if r { return .trailing }
                    return .leading
                }
                var rows: [[String]] = []
                var j = i + 2
                while j < n, !MDEngine.isBlank(lines[j]), lines[j].contains("|") {
                    var cells = MDEngine.splitCells(lines[j])
                    if cells.count > header.count { cells = Array(cells.prefix(header.count)) }
                    while cells.count < header.count { cells.append("") }
                    rows.append(cells)
                    j += 1
                }
                out.append(MDBlock(id: base + i, kind: .table(MDTable(header: header, alignments: aligns, rows: rows))))
                i = j
                continue
            }

            if MDEngine.marker(line) != nil {
                let (list, next) = parseList(from: i)
                out.append(MDBlock(id: base + i, kind: .list(list)))
                i = next
                continue
            }

            // Paragraph, split at line boundaries when very long.
            var buf: [String] = []
            var size = 0
            var chunkStart = i
            var j = i
            while j < n {
                let l = lines[j]
                if MDEngine.isBlank(l) { break }
                if j > i, interruptsParagraph(j) { break }
                let t = l.trimmingCharacters(in: .whitespaces)
                if !buf.isEmpty, size + t.count + 1 > MDEngine.paragraphChunk {
                    out.append(MDBlock(id: base + chunkStart, kind: .paragraph(buf.joined(separator: "\n"))))
                    buf = []
                    size = 0
                    chunkStart = j
                }
                buf.append(t)
                size += t.count + 1
                j += 1
            }
            if !buf.isEmpty {
                out.append(MDBlock(id: base + chunkStart, kind: .paragraph(buf.joined(separator: "\n"))))
            }
            i = max(j, i + 1)
        }
        return out
    }

    private func nextNonBlank(after k: Int) -> Int? {
        var n = k
        while n < lines.count {
            if !MDEngine.isBlank(lines[n]) { return n }
            n += 1
        }
        return nil
    }

    private func parseList(from start: Int) -> (MDList, Int) {
        let first = MDEngine.marker(lines[start])!
        var items: [MDListItem] = []
        var j = start
        var end = start + 1

        while j < lines.count, let m = MDEngine.marker(lines[j]), !MDEngine.isRule(lines[j]),
              m.ordered == first.ordered, abs(m.indent - first.indent) < 2 {
            var content = m.content
            var checked: Bool?
            if content.hasPrefix("[ ] ") || content == "[ ]" {
                checked = false
                content = String(content.dropFirst(3)).trimmingCharacters(in: .whitespaces)
            } else if content.hasPrefix("[x] ") || content.hasPrefix("[X] ") || content == "[x]" || content == "[X]" {
                checked = true
                content = String(content.dropFirst(3)).trimmingCharacters(in: .whitespaces)
            }

            var itemLines = [content]
            var k = j + 1
            let childIndent = m.indent + 2
            scan: while k < lines.count {
                let l = lines[k]
                if MDEngine.isBlank(l) {
                    guard let nb = nextNonBlank(after: k),
                          MDEngine.leadingIndent(lines[nb]) >= childIndent else { break scan }
                    while k < nb { itemLines.append(""); k += 1 }
                    continue
                }
                if MDEngine.leadingIndent(l) >= childIndent {
                    itemLines.append(MDEngine.dedent(l, by: childIndent))
                    k += 1
                    continue
                }
                if MDEngine.marker(l) != nil || MDEngine.fenceOpen(l) != nil || MDEngine.heading(l) != nil
                    || MDEngine.isRule(l) || MDEngine.isQuote(l) { break scan }
                guard let prev = itemLines.last, !MDEngine.isBlank(prev) else { break scan }
                itemLines.append(l.trimmingCharacters(in: .whitespaces))
                k += 1
            }

            let body = MDEngine(lines: itemLines, base: base + j).blocks()
            items.append(MDListItem(id: base + j, checked: checked, blocks: body))
            end = k

            if let nb = nextNonBlank(after: k), let nm = MDEngine.marker(lines[nb]),
               !MDEngine.isRule(lines[nb]), nm.ordered == first.ordered, abs(nm.indent - first.indent) < 2 {
                j = nb
            } else {
                break
            }
        }
        return (MDList(ordered: first.ordered, start: first.ordered ? first.number : 1, items: items), end)
    }
}
