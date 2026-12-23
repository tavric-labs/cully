import SwiftUI

enum MarkdownStyle: Equatable, Sendable { case body, compact }

// MARK: - Inline

enum MarkdownInline {
    private static let allowedSchemes: Set<String> = ["http", "https", "mailto"]

    static func isAllowed(_ url: URL) -> Bool {
        guard let scheme = url.scheme?.lowercased() else { return false }
        return allowedSchemes.contains(scheme)
    }

    static func attributed(_ raw: String) -> AttributedString {
        let options = AttributedString.MarkdownParsingOptions(
            allowsExtendedAttributes: false,
            interpretedSyntax: .inlineOnlyPreservingWhitespace,
            failurePolicy: .returnPartiallyParsedIfPossible
        )
        var result: AttributedString
        if let parsed = try? AttributedString(markdown: raw, options: options) {
            result = parsed
        } else {
            return AttributedString(raw)
        }

        var codeRanges: [Range<AttributedString.Index>] = []
        var strippedLinks: [Range<AttributedString.Index>] = []
        for run in result.runs {
            if let intent = run.inlinePresentationIntent, intent.contains(.code) {
                codeRanges.append(run.range)
            }
            if let url = run.link, !isAllowed(url) {
                strippedLinks.append(run.range)
            }
        }
        for range in strippedLinks { result[range].link = nil }
        for range in codeRanges {
            result[range].font = Font.system(.footnote, design: .monospaced)
            result[range].backgroundColor = Theme.Surface.inset
        }
        return result
    }
}

// MARK: - Parse cache

@MainActor
private enum MarkdownCache {
    private static var store: [String: [MDBlock]] = [:]
    private static var order: [String] = []
    private static let cap = 64

    static func blocks(for source: String) -> [MDBlock] {
        if let hit = store[source] { return hit }
        let parsed = MarkdownParser.parse(source)
        if order.count >= cap {
            store.removeValue(forKey: order.removeFirst())
        }
        store[source] = parsed
        order.append(source)
        return parsed
    }
}

// MARK: - Root

struct MarkdownView: View {
    private enum Source { case text(String), blocks([MDBlock]) }
    private let source: Source
    private let style: MarkdownStyle

    init(_ source: String, style: MarkdownStyle = .body) {
        self.source = .text(source)
        self.style = style
    }

    init(blocks: [MDBlock], style: MarkdownStyle = .body) {
        self.source = .blocks(blocks)
        self.style = style
    }

    private var resolved: [MDBlock] {
        switch source {
        case .text(let s): return MarkdownCache.blocks(for: s)
        case .blocks(let b): return b
        }
    }

    var body: some View {
        MDBlocksView(blocks: resolved, style: style)
            .transaction { $0.animation = nil }
            .environment(\.openURL, OpenURLAction { url in
                MarkdownInline.isAllowed(url) ? .systemAction : .discarded
            })
    }
}

// MARK: - Blocks

private struct MDBlocksView: View {
    let blocks: [MDBlock]
    let style: MarkdownStyle
    var spacing: CGFloat = 10

    var body: some View {
        VStack(alignment: .leading, spacing: spacing) {
            ForEach(blocks) { block in
                MDBlockView(block: block, style: style)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

private struct MDBlockView: View {
    let block: MDBlock
    let style: MarkdownStyle

    private var bodyFont: Font { style == .compact ? .footnote : Theme.Typo.body }
    private var lineSpacing: CGFloat { style == .compact ? 2 : Theme.Typo.bodyLineSpacing }

    var body: some View {
        switch block.kind {
        case .paragraph(let text):
            Text(MarkdownInline.attributed(text))
                .font(bodyFont)
                .lineSpacing(lineSpacing)
                .fixedSize(horizontal: false, vertical: true)
                .textSelection(.enabled)
                .frame(maxWidth: .infinity, alignment: .leading)
        case .heading(let level, let text):
            Text(MarkdownInline.attributed(text))
                .font(headingFont(level))
                .fixedSize(horizontal: false, vertical: true)
                .textSelection(.enabled)
                .accessibilityAddTraits(.isHeader)
                .padding(.top, 4)
                .frame(maxWidth: .infinity, alignment: .leading)
        case .code(let language, let text, let closed):
            CodeBlockView(text, language: language, isComplete: closed)
        case .quote(let inner):
            MDQuoteView(blocks: inner, style: style)
        case .list(let list):
            MDListView(list: list, style: style)
        case .table(let table):
            MDTableView(table: table, style: style)
        case .rule:
            Rectangle()
                .fill(Color(.separator))
                .frame(height: 1)
                .accessibilityHidden(true)
        }
    }

    private func headingFont(_ level: Int) -> Font {
        let compact = style == .compact
        switch level {
        case 1, 2: return compact ? Font.headline : Theme.Typo.title
        case 3: return compact ? Font.subheadline.weight(.semibold) : Font.headline
        default: return Font.subheadline.weight(.semibold)
        }
    }
}

private struct MDQuoteView: View {
    let blocks: [MDBlock]
    let style: MarkdownStyle

    var body: some View {
        HStack(alignment: .top, spacing: 10) {
            Rectangle()
                .fill(Theme.accent.opacity(0.5))
                .frame(width: 3)
                .accessibilityHidden(true)
            MDBlocksView(blocks: blocks, style: style, spacing: 6)
                .foregroundStyle(.secondary)
        }
        .fixedSize(horizontal: false, vertical: true)
    }
}

private struct MDListView: View {
    let list: MDList
    let style: MarkdownStyle
    @ScaledMetric(relativeTo: .body) private var indent: CGFloat = 16
    @ScaledMetric(relativeTo: .body) private var numberWidth: CGFloat = 26

    private var depthMarker: String { "\u{2022}" }

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            ForEach(Array(list.items.enumerated()), id: \.element.id) { index, item in
                HStack(alignment: .firstTextBaseline, spacing: 6) {
                    marker(index: index, item: item)
                    MDBlocksView(blocks: item.blocks, style: style, spacing: 4)
                }
                .accessibilityElement(children: .combine)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    @ViewBuilder
    private func marker(index: Int, item: MDListItem) -> some View {
        if let checked = item.checked {
            Image(systemName: checked ? "checkmark.square" : "square")
                .font(style == .compact ? .footnote : .body)
                .foregroundStyle(.secondary)
                .frame(width: indent, alignment: .center)
        } else if list.ordered {
            Text("\(list.start + index).")
                .font(style == .compact ? .footnote : .body)
                .monospacedDigit()
                .foregroundStyle(.secondary)
                .frame(minWidth: numberWidth, alignment: .trailing)
        } else {
            Text(depthMarker)
                .font(style == .compact ? .footnote : .body)
                .foregroundStyle(.secondary)
                .frame(width: indent, alignment: .center)
        }
    }
}

private struct MDTableView: View {
    let table: MDTable
    let style: MarkdownStyle

    private var columns: Int { table.header.count }

    private func align(_ i: Int) -> MDAlign {
        i < table.alignments.count ? table.alignments[i] : .leading
    }

    private func cell(_ row: [String], _ i: Int) -> String {
        i < row.count ? row[i] : ""
    }

    var body: some View {
        ScrollView(.horizontal) {
            Grid(alignment: .leading, horizontalSpacing: 16, verticalSpacing: 0) {
                gridRow(cells: table.header, header: true, label: "Header")
                ForEach(Array(table.rows.enumerated()), id: \.offset) { index, row in
                    Divider().gridCellUnsizedAxes(.horizontal)
                    gridRow(cells: row, header: false, label: "Row \(index + 1)")
                }
            }
            .padding(.vertical, 2)
        }
    }

    private func rowLabel(_ label: String, _ cells: [String]) -> String {
        let parts = (0..<columns).map { MarkdownParser.stripInline(cell(cells, $0)) }
        return "\(label): " + parts.joined(separator: ", ")
    }

    private func gridRow(cells: [String], header: Bool, label: String) -> some View {
        GridRow {
            ForEach(0..<columns, id: \.self) { i in
                MDTableCell(
                    text: cell(cells, i),
                    alignment: align(i),
                    header: header,
                    style: style,
                    a11yLabel: i == 0 ? rowLabel(label, cells) : nil
                )
            }
        }
    }
}

private struct MDTableCell: View {
    let text: String
    let alignment: MDAlign
    let header: Bool
    let style: MarkdownStyle
    let a11yLabel: String?

    private var frameAlignment: Alignment {
        switch alignment {
        case .leading: return .leading
        case .center: return .center
        case .trailing: return .trailing
        }
    }

    private var textAlignment: TextAlignment {
        switch alignment {
        case .leading: return .leading
        case .center: return .center
        case .trailing: return .trailing
        }
    }

    var body: some View {
        let base = style == .compact ? Font.footnote : Font.subheadline
        let label = Text(MarkdownInline.attributed(text))
            .font(header ? base.weight(.semibold) : base)
            .multilineTextAlignment(textAlignment)
            .textSelection(.enabled)
            .padding(.vertical, 6)
            .frame(minWidth: 72, maxWidth: 260, alignment: frameAlignment)
        if let a11yLabel {
            label.accessibilityLabel(a11yLabel)
        } else {
            label.accessibilityHidden(true)
        }
    }
}

#if DEBUG
struct MarkdownView_Previews_Local: PreviewProvider {
    static let sample = """
    # Title
    Some **bold**, _italic_, `code` and [a link](https://example.com).

    - one
    - two
      - nested
    1. first
    2. second

    > quoted text

    | Name | Count |
    |:-----|------:|
    | a | 1 |
    | b | 22 |

    ```swift
    let x = 1
    ```
    """
    static var previews: some View {
        ScrollView { MarkdownView(sample).padding() }
    }
}
#endif
