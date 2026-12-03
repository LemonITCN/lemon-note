import Foundation

/// 页面的一个顶层块（spec §5.1：一行一个顶层节点的完整 ProseMirror JSON）。
public struct BlockDoc: Equatable, Sendable {
    public var id: String
    public var type: String
    public var position: String
    public var data: JSON
    /// 服务器序号（§9.7 的 seq；旧服务器只有 version，这里同一个字段承载）
    public var seq: Int

    public init(id: String, type: String, position: String, data: JSON, seq: Int) {
        self.id = id
        self.type = type
        self.position = position
        self.data = data
        self.seq = seq
    }

    public init(json b: JSON) {
        var d = b["data"]
        let id = b["id"].string ?? d["attrs"]["id"].str
        if d["attrs"]["id"].string == nil, !id.isEmpty { d["attrs"]["id"] = JSON(id) }
        self.init(id: id, type: b["type"].string ?? d["type"].str, position: b["position"].str, data: d,
                  seq: b["seq"].int ?? b["version"].int ?? 0)
    }
}

/// 新块 id（同网页版 newBlockId：26 位小写，时间前缀 + 随机）。
public func newBlockID() -> String {
    let alphabet = Array("0123456789abcdefghjkmnpqrstvwxyz")
    var ms = UInt64(Date().timeIntervalSince1970 * 1000)
    var t: [Character] = []
    for _ in 0..<10 { t.append(alphabet[Int(ms % 32)]); ms /= 32 }
    var out = String(t.reversed())
    for _ in 0..<16 { out.append(alphabet[Int.random(in: 0..<32)]) }
    return out
}

/// 节点类型的分类（spec §5.2）。
public enum NodeKind {
    /// 文字块：可以放光标输入的叶子
    public static let textblocks: Set<String> = ["paragraph", "heading", "codeBlock", "toggleTitle"]
    /// 行内原子节点
    public static let inlineAtoms: Set<String> = ["mention", "mathInline", "hardBreak"]
    /// 块级原子节点（没有可编辑文字，界面原生绘制或卡片）
    public static let blockAtoms: Set<String> = ["horizontalRule", "image", "fileBlock", "video", "audio", "bookmark", "embed", "mathBlock", "mermaid",
                                                 "graphviz", "mindmap", "whiteboard", "chart", "childPage", "childDatabase", "linkToPage",
                                                 "tableOfContents", "breadcrumb"]
    /// 重内容（核心排版、界面照 Scene 画）
    public static let heavy: Set<String> = ["mathBlock", "mermaid", "graphviz", "mindmap", "whiteboard", "chart"]
}

/// 文字叶子：顶层块里第 index 个文字块（深度优先、先序），与 edit.apply 的 Selection.leaf 同一编号（§11）。
public struct TextLeaf: Equatable {
    public var index: Int
    public var path: [Int]
    public var type: String
    public var attrs: JSON
    public var content: [JSON]
}

/// 渲染用的一行（顶层块展开后的叶子与原子节点，带容器装饰信息）。
public struct RenderLine: Equatable {
    public enum Kind: Equatable {
        case text(leaf: Int)
        case atom(node: JSON)
    }
    public enum Marker: Equatable {
        case none
        case bullet(level: Int)
        case number(Int)
        case check(checked: Bool, itemPath: [Int])
        case toggle(open: Bool, togglePath: [Int])
    }

    public var kind: Kind
    public var path: [Int]
    public var nodeType: String
    public var attrs: JSON
    /// 缩进层级（列表、折叠块内容、同步块）
    public var indent: Int
    /// 只在一项的第一行显示标记
    public var marker: Marker
    /// 引用块嵌套深度（左侧竖线条数）
    public var quoteDepth: Int
    /// 所在标注框（颜色、图标），nil 表示不在标注框里
    public var calloutColor: String?
    /// 是否在折叠块的标题行（toggleTitle 带 level 时显示为标题样式）
    public var toggleHeadingLevel: Int
    /// 所在分栏的序号
    public var column: Int?
    /// 块颜色（最近的祖先 color 属性）
    public var blockColor: String?

    public init(kind: Kind, path: [Int], nodeType: String, attrs: JSON, indent: Int, marker: Marker, quoteDepth: Int, calloutColor: String?,
                toggleHeadingLevel: Int, column: Int?, blockColor: String?) {
        self.kind = kind
        self.path = path
        self.nodeType = nodeType
        self.attrs = attrs
        self.indent = indent
        self.marker = marker
        self.quoteDepth = quoteDepth
        self.calloutColor = calloutColor
        self.toggleHeadingLevel = toggleHeadingLevel
        self.column = column
        self.blockColor = blockColor
    }
}

public enum DocModel {
    /// 顶层块里全部文字叶子。
    public static func leaves(_ node: JSON) -> [TextLeaf] {
        var out: [TextLeaf] = []
        walk(node, path: []) { n, p in
            if NodeKind.textblocks.contains(n["type"].str) {
                out.append(TextLeaf(index: out.count, path: p, type: n["type"].str, attrs: n["attrs"], content: n["content"].arrayValue))
                return false
            }
            return true
        }
        return out
    }

    /// 深度优先先序遍历；visit 返回 false 时不进入子节点。
    public static func walk(_ node: JSON, path: [Int], _ visit: (JSON, [Int]) -> Bool) {
        guard visit(node, path) else { return }
        for (i, c) in node["content"].arrayValue.enumerated() where c["type"].str != "text" && !NodeKind.inlineAtoms.contains(c["type"].str) {
            walk(c, path: path + [i], visit)
        }
    }

    public static func node(_ root: JSON, at path: [Int]) -> JSON {
        var n = root
        for i in path { n = n["content"][i] }
        return n
    }

    /// 替换某个路径上的节点。
    public static func replacing(_ root: JSON, at path: [Int], with new: JSON) -> JSON {
        guard let first = path.first else { return new }
        var r = root
        var content = r["content"].arrayValue
        guard first < content.count else { return root }
        content[first] = replacing(content[first], at: Array(path.dropFirst()), with: new)
        r["content"] = .array(content)
        return r
    }

    /// 替换第 leaf 个文字叶子的行内内容。
    public static func settingLeafContent(_ root: JSON, leaf: Int, content: [JSON]) -> JSON {
        let ls = leaves(root)
        guard leaf < ls.count else { return root }
        var n = node(root, at: ls[leaf].path)
        if content.isEmpty { n.remove("content") } else { n["content"] = .array(content) }
        return replacing(root, at: ls[leaf].path, with: n)
    }

    /// 改某个路径上节点的属性。
    public static func settingAttr(_ root: JSON, at path: [Int], key: String, value: JSON) -> JSON {
        var n = node(root, at: path)
        n["attrs"][key] = value
        return replacing(root, at: path, with: n)
    }

    /// 节点的纯文本（行内原子节点：提及取 label / 公式取 latex / 换行取 \n；多个文字块之间用 \n 连接）。
    public static func plainText(_ node: JSON) -> String {
        func inline(_ content: [JSON]) -> String {
            var s = ""
            for n in content {
                switch n["type"].str {
                case "text": s += n["text"].str
                case "hardBreak": s += "\n"
                case "mention": s += n["attrs"]["label"].string ?? n["attrs"]["date"].str
                case "mathInline": s += n["attrs"]["latex"].str
                default: break
                }
            }
            return s
        }
        if NodeKind.textblocks.contains(node["type"].str) { return inline(node["content"].arrayValue) }
        return leaves(node).map { inline($0.content) }.joined(separator: "\n")
    }

    /// 展开成渲染行（叶子与原子节点），折叠块关闭时跳过其内容。
    public static func renderLines(_ root: JSON) -> [RenderLine] {
        var out: [RenderLine] = []
        var leafCounter = 0
        struct Ctx {
            var indent = 0
            var quote = 0
            var callout: String?
            var column: Int?
            var color: String?
            var hidden = false
        }
        func emit(_ n: JSON, _ path: [Int], _ c: Ctx, marker: RenderLine.Marker, toggleLevel: Int = 0) {
            let t = n["type"].str
            let color = n["attrs"]["color"].string ?? c.color
            if NodeKind.textblocks.contains(t) {
                let idx = leafCounter
                leafCounter += 1
                if c.hidden { return }
                out.append(RenderLine(kind: .text(leaf: idx), path: path, nodeType: t, attrs: n["attrs"], indent: c.indent, marker: marker,
                                      quoteDepth: c.quote, calloutColor: c.callout, toggleHeadingLevel: toggleLevel, column: c.column, blockColor: color))
            } else {
                if c.hidden { return }
                out.append(RenderLine(kind: .atom(node: n), path: path, nodeType: t, attrs: n["attrs"], indent: c.indent, marker: marker,
                                      quoteDepth: c.quote, calloutColor: c.callout, toggleHeadingLevel: 0, column: c.column, blockColor: color))
            }
        }
        func rec(_ n: JSON, _ path: [Int], _ ctx: Ctx, firstMarker: RenderLine.Marker = .none) {
            let t = n["type"].str
            var c = ctx
            if let col = n["attrs"]["color"].string { c.color = col }
            let kids = n["content"].arrayValue
            switch t {
            case "bulletList", "orderedList", "taskList":
                var num = n["attrs"]["start"].int ?? 1
                for (i, item) in kids.enumerated() {
                    let m: RenderLine.Marker
                    switch t {
                    case "bulletList": m = .bullet(level: c.indent)
                    case "orderedList": m = .number(num); num += 1
                    default: m = .check(checked: item["attrs"]["checked"].boolValue, itemPath: path + [i])
                    }
                    rec(item, path + [i], c, firstMarker: m)
                }
            case "listItem", "taskItem":
                for (i, k) in kids.enumerated() {
                    var cc = c
                    cc.indent = c.indent + 1
                    if i == 0 {
                        // 第一段与标记同一行
                        rec(k, path + [i], cc, firstMarker: firstMarker)
                    } else {
                        rec(k, path + [i], cc)
                    }
                }
            case "toggle":
                let open = n["attrs"]["open"].bool ?? false
                let level = n["attrs"]["level"].intValue
                for (i, k) in kids.enumerated() {
                    if k["type"].str == "toggleTitle" {
                        var cc = c
                        cc.indent = c.indent + 1
                        emit(k, path + [i], cc, marker: .toggle(open: open, togglePath: path), toggleLevel: level)
                    } else {
                        var cc = c
                        cc.indent = c.indent + 1
                        if !open { cc.hidden = true }
                        rec(k, path + [i], cc)
                    }
                }
            case "toggleBody", "syncedBlock", "column", "tableRow", "tableCell", "tableHeader", "table":
                for (i, k) in kids.enumerated() { rec(k, path + [i], c, firstMarker: i == 0 ? firstMarker : .none) }
            case "columns":
                for (i, k) in kids.enumerated() {
                    var cc = c
                    cc.column = i
                    rec(k, path + [i], cc)
                }
            case "blockquote":
                var cc = c
                cc.quote += 1
                for (i, k) in kids.enumerated() { rec(k, path + [i], cc, firstMarker: i == 0 ? firstMarker : .none) }
            case "callout":
                var cc = c
                cc.callout = n["attrs"]["color"].string ?? "gray_background"
                for (i, k) in kids.enumerated() { rec(k, path + [i], cc, firstMarker: i == 0 ? firstMarker : .none) }
            default:
                emit(n, path, c, marker: firstMarker)
            }
        }
        rec(root, [], Ctx())
        return out
    }

    /// 在线状态的偏移口径（§15.1，与 CRDT 序列一致）：块内按文档顺序，每个文本块开头计 1，每个 UTF-16 码元计 1，
    /// 每个行内节点计 1，块内原子节点计 1，容器的开头结尾不计；顶层是原子块时恒为 0。
    /// 返回顺序排好的片段：(是不是文本叶子, 叶子编号, 起点, 长度)。
    static func sequence(_ root: JSON) -> [(text: Bool, leaf: Int, start: Int, length: Int)] {
        var out: [(Bool, Int, Int, Int)] = []
        var pos = 0
        var leaf = 0
        func rec(_ n: JSON) {
            let t = n["type"].str
            if NodeKind.textblocks.contains(t) {
                let len = Inline.length(Inline.items(n["content"].arrayValue))
                out.append((true, leaf, pos, len))
                leaf += 1
                pos += 1 + len
                return
            }
            let kids = n["content"].arrayValue
            if kids.isEmpty {
                out.append((false, -1, pos, 0))
                pos += 1
                return
            }
            for k in kids { rec(k) }
        }
        if NodeKind.textblocks.contains(root["type"].str) || !root["content"].isArray {
            rec(root)
        } else {
            for k in root["content"].arrayValue { rec(k) }
        }
        return out
    }

    /// 叶子内偏移 → 块内序列偏移。
    public static func blockOffset(_ root: JSON, leaf: Int, offset: Int) -> Int {
        guard let s = sequence(root).first(where: { $0.text && $0.leaf == leaf }) else { return 0 }
        return s.start + 1 + max(0, min(offset, s.length))
    }

    /// 块内序列偏移 → (叶子, 叶子内偏移)；落在原子节点上时取下一个叶子开头。
    public static func leafOffset(_ root: JSON, _ off: Int) -> (leaf: Int, offset: Int)? {
        let seq = sequence(root).filter(\.text)
        guard !seq.isEmpty else { return nil }
        for s in seq where off <= s.start + s.length + 1 && off >= s.start {
            return (s.leaf, max(0, min(s.length, off - s.start - 1)))
        }
        if let after = seq.first(where: { $0.start > off }) { return (after.leaf, 0) }
        let last = seq[seq.count - 1]
        return (last.leaf, last.length)
    }

    /// 页面大纲：标题块与折叠标题（右侧面板「大纲」用）。
    public static func outline(_ blocks: [BlockDoc]) -> [(id: String, level: Int, text: String)] {
        var out: [(String, Int, String)] = []
        for b in blocks {
            let t = b.data["type"].str
            if t == "heading" {
                out.append((b.id, b.data["attrs"]["level"].int ?? 1, plainText(b.data)))
            } else if t == "toggle", let lv = b.data["attrs"]["level"].int, lv > 0 {
                out.append((b.id, lv, plainText(b.data["content"][0])))
            }
        }
        return out
    }

    /// 字数统计（同 Obsidian：英文按词、中日韩按字）。
    public static func wordCount(_ text: String) -> (words: Int, chars: Int) {
        var words = 0, chars = 0
        var inWord = false
        for ch in text.unicodeScalars {
            if CharacterSet.whitespacesAndNewlines.contains(ch) { inWord = false; continue }
            chars += 1
            let v = ch.value
            let cjk = (0x4E00...0x9FFF).contains(v) || (0x3400...0x4DBF).contains(v) || (0x3040...0x30FF).contains(v) || (0xAC00...0xD7AF).contains(v)
            if cjk { words += 1; inWord = false; continue }
            if CharacterSet.punctuationCharacters.contains(ch) { inWord = false; continue }
            if !inWord { words += 1; inWord = true }
        }
        return (words, chars)
    }
}
