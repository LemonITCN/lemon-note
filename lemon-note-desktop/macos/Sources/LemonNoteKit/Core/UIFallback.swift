import Foundation

/// 核心还没实现的方法的界面侧临时兜底（docs/desktop.md §4.2、§11、§12、§13）。核心实现后自动不再走这里。
/// 汇报里逐个列出这些方法，提醒核心补齐。
enum UIFallback {
    static func call(_ m: String, _ p: JSON) async throws -> JSON? {
        switch m {
        case "edit.apply", "edit.paste": return EditFallback.applyContract(p)
        case "edit.slash_items": return ["items": .array(slashItems)]
        case "cmd.list": return ["commands": .array(commands)]
        case "code.tokens": return ["tokens": .array(CodeTokenizer.tokens(p["text"].str, lang: p["lang"].str).map { JSON([JSON($0.0), JSON($0.1), JSON($0.2)]) })]
        case "graph.get": return try await graph(p)
        case "md.render": return ["text": JSON(MarkdownLite.render(p["blocks"].arrayValue))]
        case "render.mermaid", "render.graphviz", "render.math", "render.chart", "render.mindmap", "render.whiteboard", "render.graph":
            return ["error": ["code": "render_unavailable", "message": JSON(tr("mac.render.unavailable"))]]
        case "mindmap.edit": return MindmapFallback.edit(p)
        case "whiteboard.edit": return WhiteboardFallback.edit(p)
        case "whiteboard.hit": return WhiteboardFallback.hit(p)
        case "core.palette", "core.set_theme", "core.strings": return [:]
        case "sync.status": return ["state": "online", "pending": 0, "conflicts": 0]
        case "sync.issues": return ["issues": []]
        case "mcp.status": return ["enabled": false, "unavailable": true]
        default: return nil
        }
    }

    // MARK: 斜杠菜单（与网页版 extensions/slash.ts 同一份清单）

    static var slashItems: [JSON] {
        let g = (b: "basic", m: "media", d: "diagrams", a: "advanced")
        func it(_ k: String, _ label: String, _ icon: String, _ group: String, _ kw: String, _ md: String = "") -> JSON {
            ["id": JSON(k), "label": JSON(tr(label)), "icon": JSON(icon), "group": JSON(group), "keywords": JSON(kw), "shortcut": JSON(md)]
        }
        return [
            it("text", "editor.text", "text", g.b, "text paragraph zhengwen wenben"),
            it("h1", "editor.h1", "h1", g.b, "h1 heading biaoti", "#"),
            it("h2", "editor.h2", "h2", g.b, "h2 heading biaoti", "##"),
            it("h3", "editor.h3", "h3", g.b, "h3 heading biaoti", "###"),
            it("bullet", "editor.bullet", "list-bullet", g.b, "bullet list ul liebiao", "-"),
            it("numbered", "editor.numbered", "list-number", g.b, "number ordered ol youxu", "1."),
            it("todo", "editor.todo", "list-check", g.b, "todo task check daiban", "[]"),
            it("toggle", "editor.toggle", "toggle", g.b, "toggle details fold zhedie", ">>"),
            it("quote", "editor.quote", "quote", g.b, "quote blockquote yinyong", "\""),
            it("callout", "editor.callout", "callout", g.b, "callout note tip biaozhu"),
            it("divider", "editor.divider", "divider", g.b, "divider hr line fenge", "---"),
            it("page", "editor.page", "page", g.b, "page subpage yemian"),
            it("link_to_page", "editor.linkToPage", "arrow-up-right", g.b, "link page lianjie"),
            it("mention", "editor.mention", "at", g.b, "mention at tiji"),
            it("date", "editor.date", "calendar", g.b, "date riqi today"),
            it("table", "editor.table", "table", g.a, "table biaoge"),
            it("columns2", "mac.editor.columns2", "columns", g.a, "columns fenlan"),
            it("columns3", "mac.editor.columns3", "columns", g.a, "columns fenlan"),
            it("code", "editor.code", "code", g.a, "code daima", "```"),
            it("math", "editor.math", "math", g.a, "math equation latex gongshi", "$$"),
            it("inline_math", "editor.inlineMath", "math", g.a, "inline math latex gongshi"),
            it("toc", "editor.toc", "toc", g.a, "toc mulu"),
            it("breadcrumb", "editor.breadcrumb", "arrow-right", g.a, "breadcrumb"),
            it("database", "editor.database", "database", g.a, "database table shujuku"),
            it("synced", "mac.editor.synced", "refresh", g.a, "synced block tongbu"),
            it("image", "editor.image", "image", g.m, "image picture tupian"),
            it("file", "editor.file", "paperclip", g.m, "file attachment wenjian"),
            it("video", "editor.video", "video", g.m, "video shipin"),
            it("audio", "editor.audio", "audio", g.m, "audio yinpin"),
            it("bookmark", "editor.bookmark", "bookmark", g.m, "bookmark url shuqian"),
            it("embed", "editor.embed", "globe", g.m, "embed iframe qianru"),
            it("mermaid", "editor.mermaid", "flowchart", g.d, "mermaid flowchart sequence gantt liucheng"),
            it("mindmap", "editor.mindmap", "mindmap", g.d, "mindmap siwei daotu"),
            it("whiteboard", "editor.whiteboard", "whiteboard", g.d, "whiteboard excalidraw draw baiban huatu"),
            it("chart", "editor.chart", "chart", g.d, "chart echarts tubiao"),
            it("graphviz", "editor.graphviz", "graph", g.d, "graphviz dot graph"),
        ]
    }

    // MARK: 命令面板（§13.5）

    static var commands: [JSON] {
        func c(_ id: String, _ cat: String, _ key: String = "", page: Bool = false) -> JSON {
            ["id": JSON(id), "name": JSON(tr("mac.cmd." + id)), "category": JSON(cat), "shortcut": JSON(key), "needs_page": JSON(page)]
        }
        return [
            c("quick_switcher", "nav", "mod+o"), c("command_palette", "nav", "mod+p"), c("search", "nav", "mod+shift+f"),
            c("go_back", "nav", "mod+["), c("go_forward", "nav", "mod+]"),
            c("new_page", "page", "mod+n"), c("new_tab", "tabs", "mod+t"), c("close_tab", "tabs", "mod+w"), c("reopen_tab", "tabs", "mod+shift+t"),
            c("next_tab", "tabs", "ctrl+tab"), c("prev_tab", "tabs", "ctrl+shift+tab"), c("split_right", "tabs"), c("split_down", "tabs"), c("pin_tab", "tabs"),
            c("toggle_sidebar", "view", "mod+\\"), c("toggle_right_panel", "view", "mod+shift+\\"), c("toggle_agent", "view", "mod+j"),
            c("graph_view", "view", "mod+g"), c("outline", "view", page: true), c("backlinks", "view", page: true), c("local_graph", "view", page: true),
            c("page_info", "view", page: true), c("comments", "view", "mod+shift+m", page: true),
            c("find_in_page", "edit", "mod+f", page: true), c("replace_in_page", "edit", "mod+alt+f", page: true),
            c("daily_today", "daily", "mod+shift+d"), c("daily_prev", "daily"), c("daily_next", "daily"),
            c("insert_template", "template", "", page: true), c("new_from_template", "template"),
            c("bookmark_page", "page", "mod+shift+b", page: true), c("copy_link", "page", "mod+shift+c", page: true), c("history", "page", "", page: true),
            c("export", "page", "", page: true), c("move_page", "page", "mod+shift+p", page: true), c("duplicate_page", "page", "", page: true),
            c("lock_page", "page", "", page: true), c("full_width", "page", "", page: true), c("trash_page", "page", "", page: true),
            c("share", "page", "", page: true), c("add_to_chat", "page", "", page: true),
            c("open_settings", "app", "mod+,"), c("open_vault", "workspace", "mod+shift+o"), c("new_vault", "workspace"), c("import_obsidian", "workspace"),
            c("import", "workspace"), c("add_server", "workspace"), c("sync_now", "workspace"), c("trash", "nav"), c("inbox", "nav"),
        ]
    }

    /// 简单力导向（核心布局 linkindex.Layout 注入前的兜底）。
    static func layout(_ nodes0: [JSON], _ edges: [(String, String)], pinned: JSON) -> JSON {
        let ids = nodes0.map { $0["id"].str }
        var pos: [String: (Double, Double)] = [:]
        for (i, id) in ids.enumerated() {
            if let pp = pinned[id].array, pp.count == 2 { pos[id] = (pp[0].double ?? 0, pp[1].double ?? 0); continue }
            let a = Double(i) * 2.399963, r = 18 * sqrt(Double(i + 1))
            pos[id] = (cos(a) * r, sin(a) * r)
        }
        var deg = [String: Int]()
        for (a, b) in edges { deg[a, default: 0] += 1; deg[b, default: 0] += 1 }
        let n = ids.count
        let iters = n > 1500 ? 30 : 120
        for _ in 0..<iters {
            var disp = [String: (Double, Double)]()
            for (a0, b0) in edges {
                guard let a = pos[a0], let b = pos[b0] else { continue }
                let dx = b.0 - a.0, dy = b.1 - a.1, d = max(1, hypot(dx, dy)), f = (d - 40) * 0.05
                disp[a0, default: (0, 0)].0 += dx / d * f; disp[a0, default: (0, 0)].1 += dy / d * f
                disp[b0, default: (0, 0)].0 -= dx / d * f; disp[b0, default: (0, 0)].1 -= dy / d * f
            }
            if n <= 600 {
                for i in 0..<n { for j in (i + 1)..<n {
                    let a = pos[ids[i]]!, b = pos[ids[j]]!
                    let dx = b.0 - a.0, dy = b.1 - a.1, d2 = max(25, dx * dx + dy * dy), f = 600 / d2, d = sqrt(d2)
                    disp[ids[i], default: (0, 0)].0 -= dx / d * f; disp[ids[i], default: (0, 0)].1 -= dy / d * f
                    disp[ids[j], default: (0, 0)].0 += dx / d * f; disp[ids[j], default: (0, 0)].1 += dy / d * f
                } }
            }
            for (k, v) in disp where pinned[k].isNull { pos[k] = (pos[k]!.0 + max(-8, min(8, v.0)), pos[k]!.1 + max(-8, min(8, v.1))) }
        }
        let nodes = nodes0.map { nd -> JSON in
            var x = nd
            let pt = pos[nd["id"].str]!
            x["x"] = JSON(pt.0); x["y"] = JSON(pt.1)
            if x["r"].isNull { x["r"] = JSON(3 + min(9, Double(deg[nd["id"].str] ?? 0) * 0.8)) }
            return x
        }
        return ["nodes": .array(nodes), "edges": .array(edges.map { ["a": JSON($0.0), "b": JSON($0.1)] }), "fallback": true]
    }

    // MARK: 图谱（核心没有 graph.get 时：链接索引 + 兜底布局；再不行按页面树画父子关系，§12.9）

    static func graph(_ p: JSON) async throws -> JSON? {
        guard let s = Workspaces.shared.session else { return nil }
        // 先用工作区引擎的链接索引（GET /api/graph，§13.7.1）；没有布局时界面算一个简单力导向
        var q: [String: String] = ["space": s.currentSpace, "w": String(p["size"]["w"].intValue), "h": String(p["size"]["h"].intValue)]
        if !p["page_id"].str.isEmpty { q["page"] = p["page_id"].str; q["depth"] = String(p["depth"].int ?? 1) }
        for k in ["show_orphans", "show_tags", "show_attachments", "show_unresolved"] { q[k] = p["filters"][k].boolValue ? "1" : "0" }
        if p["pinned"].isObject { q["pinned"] = p["pinned"].encoded() }
        if let r = try? await API.get("/api/graph", q), !r["nodes"].arrayValue.isEmpty {
            if r["laid_out"].boolValue { return r }
            return layout(r["nodes"].arrayValue, r["edges"].arrayValue.map { ($0["a"].str, $0["b"].str) }, pinned: p["pinned"])
        }
        var nodes: [JSON] = []
        var edges: [JSON] = []
        var ids = Set<String>()
        let scopeLocal = p["scope"].str == "local"
        let center = p["page_id"].str
        for (_, m) in s.pages where !m.trashed && !m.isFile && m.databaseID.isEmpty {
            if scopeLocal {
                let parent = s.meta(center)?.parentID ?? ""
                guard m.id == center || m.parentID == center || m.id == parent || (m.parentID == parent && !parent.isEmpty) else { continue }
            }
            ids.insert(m.id)
        }
        for id in ids { if let m = s.meta(id), ids.contains(m.parentID) { edges.append(["a": JSON(m.parentID), "b": JSON(id)]) } }
        // 简单力导向（界面兜底，核心给的布局为准）
        let list = Array(ids).sorted()
        var pos: [String: (Double, Double)] = [:]
        for (i, id) in list.enumerated() {
            let a = Double(i) * 2.399963
            let r = 18 * sqrt(Double(i + 1))
            pos[id] = (cos(a) * r, sin(a) * r)
        }
        let index = Dictionary(uniqueKeysWithValues: list.enumerated().map { ($1, $0) })
        var deg = [String: Int]()
        for e in edges { deg[e["a"].str, default: 0] += 1; deg[e["b"].str, default: 0] += 1 }
        if list.count <= 1500 {
            for _ in 0..<120 {
                var disp = [String: (Double, Double)]()
                for e in edges {
                    guard let a = pos[e["a"].str], let b = pos[e["b"].str] else { continue }
                    let dx = b.0 - a.0, dy = b.1 - a.1
                    let d = max(1, hypot(dx, dy))
                    let f = (d - 40) * 0.05
                    disp[e["a"].str, default: (0, 0)].0 += dx / d * f; disp[e["a"].str, default: (0, 0)].1 += dy / d * f
                    disp[e["b"].str, default: (0, 0)].0 -= dx / d * f; disp[e["b"].str, default: (0, 0)].1 -= dy / d * f
                }
                if list.count <= 400 {
                    for i in 0..<list.count {
                        for j in (i + 1)..<list.count {
                            let a = pos[list[i]]!, b = pos[list[j]]!
                            let dx = b.0 - a.0, dy = b.1 - a.1
                            let d2 = max(25, dx * dx + dy * dy)
                            let f = 600 / d2
                            let d = sqrt(d2)
                            disp[list[i], default: (0, 0)].0 -= dx / d * f; disp[list[i], default: (0, 0)].1 -= dy / d * f
                            disp[list[j], default: (0, 0)].0 += dx / d * f; disp[list[j], default: (0, 0)].1 += dy / d * f
                        }
                    }
                }
                for (k, v) in disp { pos[k] = (pos[k]!.0 + max(-8, min(8, v.0)), pos[k]!.1 + max(-8, min(8, v.1))) }
            }
        }
        _ = index
        for id in list {
            let m = s.meta(id)!
            let pt = pos[id]!
            nodes.append(["id": JSON(id), "title": JSON(m.displayTitle), "kind": "page", "x": JSON(pt.0), "y": JSON(pt.1),
                          "r": JSON(3 + min(9, Double(deg[id] ?? 0) * 0.8)), "color": .null])
        }
        return ["nodes": .array(nodes), "edges": .array(edges), "fallback": true]
    }
}

/// 代码着色兜底：常见语言的关键字、字符串、数字、注释（核心 code.tokens 用 chroma，这里只求能看）。
enum CodeTokenizer {
    static let keywords: Set<String> = ["func", "function", "var", "let", "const", "if", "else", "for", "while", "return", "import", "from", "export", "class", "struct",
                                        "enum", "interface", "type", "package", "def", "in", "of", "new", "switch", "case", "default", "break", "continue", "try", "catch",
                                        "finally", "throw", "public", "private", "protected", "static", "async", "await", "go", "defer", "select", "map", "chan", "fn", "pub",
                                        "use", "mod", "impl", "trait", "match", "self", "this", "true", "false", "nil", "null", "None", "True", "False", "and", "or", "not",
                                        "SELECT", "FROM", "WHERE", "INSERT", "UPDATE", "DELETE", "CREATE", "TABLE", "JOIN", "ON", "AS", "AND", "OR", "ORDER", "BY", "GROUP"]

    static func tokens(_ text: String, lang: String) -> [(Int, Int, String)] {
        var out: [(Int, Int, String)] = []
        let u = Array(text.utf16)
        var i = 0
        let hashComment = ["python", "py", "bash", "sh", "shell", "yaml", "yml", "ruby", "toml", "dockerfile", "r"].contains(lang.lowercased())
        func isIdent(_ c: UInt16) -> Bool { (c >= 65 && c <= 90) || (c >= 97 && c <= 122) || (c >= 48 && c <= 57) || c == 95 || c == 36 }
        while i < u.count {
            let c = u[i]
            if c == 47 && i + 1 < u.count && u[i + 1] == 47 || (hashComment && c == 35) || (c == 45 && i + 1 < u.count && u[i + 1] == 45 && lang.lowercased() == "sql") {
                var j = i
                while j < u.count && u[j] != 10 { j += 1 }
                out.append((i, j - i, "comment")); i = j; continue
            }
            if c == 47 && i + 1 < u.count && u[i + 1] == 42 {
                var j = i + 2
                while j + 1 < u.count && !(u[j] == 42 && u[j + 1] == 47) { j += 1 }
                j = min(u.count, j + 2)
                out.append((i, j - i, "comment")); i = j; continue
            }
            if c == 34 || c == 39 || c == 96 {
                var j = i + 1
                while j < u.count && u[j] != c { if u[j] == 92 { j += 1 }; if u[j < u.count ? j : u.count - 1] == 10 && c != 96 { break }; j += 1 }
                j = min(u.count, j + 1)
                out.append((i, j - i, "string")); i = j; continue
            }
            if c >= 48 && c <= 57 {
                var j = i
                while j < u.count && (isIdent(u[j]) || u[j] == 46) { j += 1 }
                out.append((i, j - i, "number")); i = j; continue
            }
            if isIdent(c) {
                var j = i
                while j < u.count && isIdent(u[j]) { j += 1 }
                let w = String(decoding: u[i..<j], as: UTF16.self)
                if keywords.contains(w) { out.append((i, j - i, "keyword")) } else if j < u.count && u[j] == 40 { out.append((i, j - i, "function")) } else if let f = w.unicodeScalars.first, CharacterSet.uppercaseLetters.contains(f), w.count > 1 { out.append((i, j - i, "type")) }
                i = j; continue
            }
            i += 1
        }
        return out
    }
}

/// 块 → Markdown 的极简兜底（复制为 Markdown；核心 md.render 为准）。
enum MarkdownLite {
    static func render(_ blocks: [JSON]) -> String {
        blocks.map { block($0, indent: "") }.joined(separator: "\n\n")
    }

    static func inline(_ inl: [JSON]) -> String {
        inl.map { n -> String in
            switch n["type"].str {
            case "text":
                var s = n["text"].str
                for m in n["marks"].arrayValue {
                    switch m["type"].str {
                    case "bold": s = "**\(s)**"
                    case "italic": s = "*\(s)*"
                    case "strike": s = "~~\(s)~~"
                    case "code": s = "`\(s)`"
                    case "link": s = "[\(s)](\(m["attrs"]["href"].str))"
                    default: break
                    }
                }
                return s
            case "hardBreak": return "<br>"
            case "mathInline": return "$\(n["attrs"]["latex"].str)$"
            case "mention": return n["attrs"]["label"].string ?? n["attrs"]["date"].str
            default: return ""
            }
        }.joined()
    }

    static func block(_ b: JSON, indent: String) -> String {
        let c = PM.content(b)
        switch PM.type(b) {
        case "paragraph": return indent + inline(c)
        case "heading": return String(repeating: "#", count: b["attrs"]["level"].int ?? 1) + " " + inline(c)
        case "bulletList", "orderedList", "taskList":
            return c.enumerated().map { i, item -> String in
                let mark = PM.type(b) == "orderedList" ? "\((b["attrs"]["start"].int ?? 1) + i)." : (PM.type(b) == "taskList" ? (item["attrs"]["checked"].boolValue ? "- [x]" : "- [ ]") : "-")
                let kids = PM.content(item)
                var s = indent + mark + " " + inline(PM.content(kids.first ?? .null))
                for k in kids.dropFirst() { s += "\n" + block(k, indent: indent + "  ") }
                return s
            }.joined(separator: "\n")
        case "blockquote": return c.map { "> " + block($0, indent: "") }.joined(separator: "\n")
        case "codeBlock": return "```\(b["attrs"]["language"].str)\n\(PM.plainText(b))\n```"
        case "horizontalRule": return "---"
        case "mathBlock": return "$$\n\(b["attrs"]["latex"].str)\n$$"
        case "mermaid": return "```mermaid\n\(b["attrs"]["code"].str)\n```"
        case "graphviz": return "```dot\n\(b["attrs"]["code"].str)\n```"
        case "image": return "![\(b["attrs"]["alt"].str)](\(b["attrs"]["src"].str))"
        default: return c.map { block($0, indent: indent) }.joined(separator: "\n")
        }
    }
}
