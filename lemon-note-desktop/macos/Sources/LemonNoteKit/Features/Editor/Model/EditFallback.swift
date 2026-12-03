import Foundation

/// edit.apply 的界面侧临时兜底（docs/desktop.md §11）：核心的编辑语义（internal/editcore）还没就绪时，
/// 由这里在块 JSON 上做同样的事，让编辑流程能走通。核心就绪后界面永远优先用核心的结果（三端一致）。
/// 输入输出格式与契约完全相同：{blocks, before?, after?, sel, cmd, args} → {blocks, removed, sel, side_effects?}。
enum EditFallback {
    struct Result {
        var blocks: [JSON]
        var removed: [String] = []
        var sel: JSON = .null
        var effects: [JSON] = []
        var json: JSON {
            var j: JSON = ["blocks": .array(blocks), "removed": JSON(removed), "sel": sel]
            if !effects.isEmpty { j["side_effects"] = .array(effects) }
            return j
        }
    }

    static func textSel(_ block: String, _ leaf: Int, _ a: Int, _ h: Int? = nil) -> JSON {
        ["kind": "text", "block": JSON(block), "leaf": JSON(leaf), "anchor": JSON(a), "head": JSON(h ?? a)]
    }

    /// 契约 §11 的命令名 → 兜底实现；结果按 §11.1 补成整个窗口（before + blocks + after）。
    static func applyContract(_ p0: JSON) -> JSON {
        var p = p0
        let args = p["args"]
        let sel = p["sel"]
        switch p["cmd"].str {
        case "backspace":
            if sel["kind"].str == "blocks" || sel["kind"].str == "node" { p["cmd"] = "delete_blocks_sel" } else if sel["anchor"].intValue != sel["head"].intValue || sel["head"].intValue > 0 {
                p["cmd"] = "insert_text"; p["args"] = ["text": ""]
                if sel["anchor"].intValue == sel["head"].intValue { var s2 = sel; s2["anchor"] = JSON(sel["head"].intValue - 1); p["sel"] = s2 }
            } else { p["cmd"] = "join_backward" }
        case "delete": p["cmd"] = "join_forward"
        case "input":
            // 先插入文字，再看有没有快捷输入规则
            var q = p
            q["cmd"] = "insert_text"
            let r1 = apply(q)
            guard let b = r1["blocks"].arrayValue.first else { return window(p0, r1) }
            var p2 = p
            p2["blocks"] = .array([b] + p["blocks"].arrayValue.dropFirst())
            p2["sel"] = r1["sel"]
            p2["cmd"] = "input_rule"
            let r2 = apply(p2)
            return window(p0, r2["noop"].boolValue ? r1 : r2)
        case "replace_text":
            p["cmd"] = "insert_text"
            if !args["from"].isNull { var s2 = sel; s2["anchor"] = args["from"]; s2["head"] = args["to"]; p["sel"] = s2 }
        case "slash":
            p["args"] = ["item": args["key"], "query_len": JSON(args["range"]["to"].int.map { $0 - args["range"]["from"].intValue } ?? 1)]
        case "pick":
            p["cmd"] = args["kind"].str == "link_to_page" ? "insert_blocks" : "insert_mention"
            if args["kind"].str == "link_to_page" { p["args"] = ["blocks": [PM.withID(PM.node("linkToPage", attrs: ["pageId": args["id"]]), ULID.make())]] } else {
                var a: JSON = ["kind": args["kind"], "id": args["id"], "label": args["title"], "date": args["date"], "endDate": args["end"]]
                if let f = args["range"]["from"].int { a["from"] = JSON(f) }
                p["args"] = a
            }
        case "insert_block": p["cmd"] = "insert_blocks"; p["args"] = ["blocks": args["nodes"].isArray ? args["nodes"] : [args["node"]]]
        case "insert_date":
            p["cmd"] = "insert_mention"
            let f = DateFormatter(); f.dateFormat = "yyyy-MM-dd"
            p["args"] = ["kind": "date", "date": JSON(args["date"].string ?? f.string(from: Date()))]
        case "set_mark":
            p["cmd"] = args["mark"].str == "highlight" ? "set_highlight" : (args["mark"].str == "textColor" ? "set_text_color" : "toggle_mark")
            p["args"] = ["color": JSON(args["attrs"]["color"].str), "mark": args["mark"]]
        case "turn_into":
            let m: [String: JSON] = ["text": ["type": "paragraph"], "h1": ["type": "heading", "attrs": ["level": 1]], "h2": ["type": "heading", "attrs": ["level": 2]],
                                     "h3": ["type": "heading", "attrs": ["level": 3]], "bullet": ["type": "bulletList"], "numbered": ["type": "orderedList"], "todo": ["type": "taskList"],
                                     "toggle": ["type": "toggle"], "toggle_h1": ["type": "toggle", "attrs": ["level": 1]], "toggle_h2": ["type": "toggle", "attrs": ["level": 2]],
                                     "toggle_h3": ["type": "toggle", "attrs": ["level": 3]], "quote": ["type": "blockquote"], "callout": ["type": "callout"], "code": ["type": "codeBlock"]]
            p["args"] = m[args["type"].str] ?? args
        case "toggle_task": p["cmd"] = "toggle_check"
        case "delete_blocks": p["cmd"] = "delete"
        case "paste":
            if args["blocks"].isArray { p["cmd"] = "insert_blocks"; p["args"] = ["blocks": args["blocks"]] } else { p["cmd"] = "insert_text"; p["args"] = ["text": args["text"]] }
        case "add_below":
            let nid = ULID.make()
            var out = p["blocks"].arrayValue
            out.append(PM.paragraph([PM.text("/")], id: nid))
            return window(p0, ["blocks": .array(out), "removed": [], "sel": textSel(nid, 0, 1), "side_effects": [["kind": "open_slash", "block": JSON(nid), "leaf": 0, "range": ["from": 0, "to": 1]]]])
        case "move_up", "move_down":
            let blocks = p["blocks"].arrayValue
            var w = (p["before"].isNull ? [] : [p["before"]]) + blocks + (p["after"].isNull ? [] : [p["after"]])
            let up = p["cmd"].str == "move_up"
            if up, !p["before"].isNull { let b = w.removeFirst(); w.insert(b, at: blocks.count) } else if !up, !p["after"].isNull { let a = w.removeLast(); w.insert(a, at: p["before"].isNull ? 0 : 1) } else { return ["noop": true] }
            return ["blocks": .array(w), "changed": [], "removed": [], "sel": sel]
        default: break
        }
        if p["cmd"].str == "delete_blocks_sel" {
            p["cmd"] = "delete"
        }
        return window(p0, apply(p))
    }

    /// 兜底结果补成整个窗口：没提到的 before / after 原样放回首尾。
    private static func window(_ req: JSON, _ r: JSON) -> JSON {
        if r["noop"].boolValue { return r }
        var out = r["blocks"].arrayValue
        let removed = Set(r["removed"].stringArray)
        let ids = Set(out.map(PM.id))
        if !req["before"].isNull, !ids.contains(PM.id(req["before"])), !removed.contains(PM.id(req["before"])) { out.insert(req["before"], at: 0) }
        if !req["after"].isNull, !ids.contains(PM.id(req["after"])), !removed.contains(PM.id(req["after"])) { out.append(req["after"]) }
        var j = r
        j["blocks"] = .array(out)
        j["changed"] = JSON(r["blocks"].arrayValue.map(PM.id))
        return j
    }

    static func apply(_ p: JSON) -> JSON {
        let blocks = p["blocks"].arrayValue
        let sel = p["sel"]
        let args = p["args"]
        let before = p["before"].isNull ? nil : p["before"]
        let after = p["after"].isNull ? nil : p["after"]
        guard let first = blocks.first else { return ["blocks": [], "removed": [], "sel": sel] }
        let leafIdx = sel["leaf"].intValue
        let paths = PM.leafPaths(first)
        let r: Result?
        switch p["cmd"].str {
        case "split": r = split(first, paths, leafIdx, sel["anchor"].intValue, sel["head"].intValue)
        case "join_backward": r = joinBackward(first, paths, leafIdx, before)
        case "join_forward": r = joinForward(first, paths, leafIdx, after)
        case "indent": r = indent(first, paths, leafIdx, before, sel)
        case "outdent": r = outdent(first, paths, leafIdx, sel)
        case "input_rule": r = inputRule(first, paths, leafIdx, sel)
        case "slash": r = slash(first, paths, leafIdx, sel, args)
        case "turn_into": r = turnInto(blocks, args, sel)
        case "set_color": r = Result(blocks: blocks.map { PM.setAttr($0, "color", args["color"].string.map { JSON($0) } ?? .null) }, sel: sel)
        case "set_align": r = Result(blocks: blocks.map { PM.setAttr($0, "textAlign", args["align"]) }, sel: sel)
        case "duplicate":
            let copies = blocks.map { reid($0) }
            r = Result(blocks: blocks + copies, sel: ["kind": "blocks", "ids": JSON(copies.map(PM.id))])
        case "delete": r = Result(blocks: [], removed: blocks.map(PM.id), sel: .null)
        case "toggle_mark", "set_link", "clear_format", "set_text_color", "set_highlight": r = inlineFormat(first, paths, leafIdx, sel, p["cmd"].str, args)
        case "insert_mention": r = insertMention(first, paths, leafIdx, sel, args)
        case "insert_blocks": r = insertBlocks(first, paths, leafIdx, sel, args["blocks"].arrayValue)
        case "insert_text": r = insertText(first, paths, leafIdx, sel, args["text"].str)
        case "toggle_check":
            let path = paths[safe: leafIdx].map { Array($0.dropLast()) } ?? []
            let item = PM.get(first, path)
            r = Result(blocks: [PM.set(first, path, PM.setAttr(item, "checked", JSON(!item["attrs"]["checked"].boolValue)))], sel: sel)
        default: r = nil
        }
        guard let res = r else { return ["blocks": .array(blocks), "removed": [], "sel": sel, "noop": true] }
        return res.json
    }

    /// 复制一个块：顶层与内部全部换新 id。
    static func reid(_ n: JSON) -> JSON {
        var x = n
        if !n["attrs"]["id"].isNull { x = PM.withID(x, ULID.make()) }
        if let c = n["content"].array { x["content"] = .array(c.map { $0["type"].str == "text" ? $0 : reidInner($0) }) }
        return x
    }

    private static func reidInner(_ n: JSON) -> JSON {
        var x = n
        if !n["attrs"]["id"].isNull { x = PM.setAttr(x, "id", JSON(ULID.make())) }
        if let c = n["content"].array { x["content"] = .array(c.map { $0["type"].str == "text" ? $0 : reidInner($0) }) }
        return x
    }

    // MARK: 回车

    static func split(_ top: JSON, _ paths: [[Int]], _ li: Int, _ a: Int, _ h: Int) -> Result? {
        guard let path = paths[safe: li] else { return nil }
        let leaf = PM.get(top, path)
        let inl = PM.content(leaf)
        let from = min(a, h), to = max(a, h)
        let cut = Inline.replace(inl, from, to, with: [])
        let (l, r) = Inline.split(cut, at: from)
        let id = PM.id(top)
        if path.isEmpty {
            // 顶层文本块：拆成两个块
            if PM.type(top) == "codeBlock" { return nil }
            var leftNode = PM.setInline(top, l)
            var rightType = PM.type(top)
            var rightAttrs: JSON = [:]
            if rightType == "heading" {
                if l.isEmpty && !r.isEmpty {
                    // 标题开头回车：上面插空段落，标题保持
                    let empty = PM.paragraph([], id: ULID.make())
                    leftNode = PM.setInline(top, r)
                    return Result(blocks: [empty, leftNode], sel: textSel(id, 0, 0))
                }
                rightType = "paragraph"
            } else if let c = top["attrs"]["color"].string { rightAttrs["color"] = JSON(c) }
            let nid = ULID.make()
            rightAttrs["id"] = JSON(nid)
            let right = PM.setInline(PM.node(rightType, attrs: rightAttrs), r)
            return Result(blocks: [leftNode, right], sel: textSel(nid, 0, 0))
        }
        let parentPath = Array(path.dropLast())
        let parent = PM.get(top, parentPath)
        let pt = PM.type(parent)
        if pt == "listItem" || pt == "taskItem" {
            let itemIdx = parentPath.last!
            let listPath = Array(parentPath.dropLast())
            let list = PM.get(top, listPath)
            // 空项回车：退出列表（嵌套时取消缩进）
            if Inline.length(inl) == 0 && PM.content(parent).count == 1 {
                if listPath.count >= 2 { return outdentItem(top, listPath, itemIdx) }
                return exitList(top, itemIdx)
            }
            var items = PM.content(list)
            var leftItem = parent
            var kids = PM.content(parent)
            kids[path.last!] = PM.setInline(leaf, l)
            leftItem["content"] = .array(kids)
            var rightItem = PM.node(pt, content: [PM.setInline(PM.node("paragraph"), r)])
            if pt == "taskItem" { rightItem["attrs"] = ["checked": false] }
            items[itemIdx] = leftItem
            items.insert(rightItem, at: itemIdx + 1)
            var newList = list
            newList["content"] = .array(items)
            let nt = PM.set(top, listPath, newList)
            // 新项的文本块序号：原文本块之后、该项其余子块里的文本块之后
            let newPaths = PM.leafPaths(nt)
            let target = listPath + [itemIdx + 1, 0]
            return Result(blocks: [nt], sel: textSel(id, newPaths.firstIndex(of: target) ?? li + 1, 0))
        }
        if PM.type(leaf) == "toggleTitle" {
            // 折叠标题回车：展开时插到折叠内容最前面，收起时在折叠块后面新建段落
            if top["attrs"]["open"].bool ?? true {
                var t = top
                var c = PM.content(top)
                c[0] = PM.setInline(leaf, l)
                var body = c.count > 1 ? c[1] : PM.node("toggleBody", content: [])
                var bc = PM.content(body)
                bc.insert(PM.setInline(PM.node("paragraph"), r), at: 0)
                body["content"] = .array(bc)
                if c.count > 1 { c[1] = body } else { c.append(body) }
                t["content"] = .array(c)
                return Result(blocks: [t], sel: textSel(id, li + 1, 0))
            }
            let nid = ULID.make()
            let t = PM.set(top, path, PM.setInline(leaf, l))
            return Result(blocks: [t, PM.setInline(PM.node("paragraph", attrs: ["id": JSON(nid)]), r)], sel: textSel(nid, 0, 0))
        }
        if pt == "tableCell" || pt == "tableHeader" { return nil }
        // 容器里的段落（标注框、引用、分栏、折叠内容）：在同一容器里拆开
        var kids = PM.content(parent)
        let k = path.last!
        kids[k] = PM.setInline(leaf, l)
        var rightType = PM.type(leaf)
        if rightType == "heading" || rightType == "codeBlock" { rightType = "paragraph" }
        kids.insert(PM.setInline(PM.node(rightType), r), at: k + 1)
        var np = parent
        np["content"] = .array(kids)
        let nt = PM.set(top, parentPath, np)
        return Result(blocks: [nt], sel: textSel(id, li + 1, 0))
    }

    /// 顶层列表里的第 i 项回车且为空：列表拆成前后两段，中间变成段落。
    static func exitList(_ list: JSON, _ i: Int) -> Result {
        let items = PM.content(list)
        var out: [JSON] = []
        let nid = ULID.make()
        var head = list
        head["content"] = .array(Array(items[..<i]))
        if i > 0 { out.append(head) }
        out.append(PM.paragraph([], id: nid))
        if i + 1 < items.count {
            var tail = list
            tail["content"] = .array(Array(items[(i + 1)...]))
            tail = i > 0 ? PM.withID(tail, ULID.make()) : tail
            if PM.type(list) == "orderedList" { tail = PM.setAttr(tail, "start", JSON((list["attrs"]["start"].int ?? 1) + i)) }
            out.append(tail)
        }
        var removed: [String] = []
        if i == 0 { removed.append(PM.id(list)) ; if out.count > 1 { out[1] = PM.withID(out[1], ULID.make()) } }
        return Result(blocks: out, removed: removed.filter { id in !out.contains { PM.id($0) == id } }, sel: textSel(nid, 0, 0))
    }

    /// 嵌套列表项取消缩进：移到父项后面成为同级项（后面的兄弟项成为它的子项）。
    static func outdentItem(_ top: JSON, _ listPath: [Int], _ i: Int) -> Result? {
        guard listPath.count >= 2 else { return nil }
        let parentItemPath = Array(listPath.dropLast())
        let outerListPath = Array(parentItemPath.dropLast())
        let parentItemIdx = parentItemPath.last!
        var list = PM.get(top, listPath)
        var items = PM.content(list)
        var item = items[i]
        let following = Array(items[(i + 1)...])
        items = Array(items[..<i])
        if !following.isEmpty {
            var kids = PM.content(item)
            var sub = list
            sub["content"] = .array(following)
            kids.append(sub)
            item["content"] = .array(kids)
        }
        var parentItem = PM.get(top, parentItemPath)
        var pk = PM.content(parentItem)
        let lk = listPath.last!
        if items.isEmpty { pk.remove(at: lk) } else { list["content"] = .array(items); pk[lk] = list }
        parentItem["content"] = .array(pk)
        var outer = PM.get(top, outerListPath)
        var ok = PM.content(outer)
        ok[parentItemIdx] = parentItem
        // 列表项类型要与外层列表一致
        let wantItem = PM.type(outer) == "taskList" ? "taskItem" : "listItem"
        item["type"] = JSON(wantItem)
        if wantItem == "taskItem", item["attrs"]["checked"].isNull { item = PM.setAttr(item, "checked", false) }
        ok.insert(item, at: parentItemIdx + 1)
        outer["content"] = .array(ok)
        let nt = PM.set(top, outerListPath, outer)
        let target = outerListPath + [parentItemIdx + 1, 0]
        return Result(blocks: [nt], sel: textSel(PM.id(top), PM.leafPaths(nt).firstIndex(of: target) ?? 0, 0))
    }

    // MARK: 行首退格

    static func joinBackward(_ top: JSON, _ paths: [[Int]], _ li: Int, _ before: JSON?) -> Result? {
        guard let path = paths[safe: li] else { return nil }
        let leaf = PM.get(top, path)
        let id = PM.id(top)
        if path.isEmpty {
            if PM.type(top) != "paragraph" {
                // 标题、代码块等：先变成段落
                var p = PM.node("paragraph", attrs: ["id": JSON(id)])
                p = PM.setInline(p, PM.type(top) == "codeBlock" ? Inline.fromPlain(PM.plainText(top)) : PM.content(top))
                return Result(blocks: [p], sel: textSel(id, 0, 0))
            }
            guard let b = before else { return nil }
            let bp = PM.leafPaths(b)
            if bp.isEmpty {
                // 前面是原子块：空段落直接删掉并选中原子块，否则只选中原子块
                if Inline.length(PM.content(top)) == 0 { return Result(blocks: [], removed: [id], sel: ["kind": "node", "block": JSON(PM.id(b)), "leaf": 0]) }
                return Result(blocks: [top], sel: ["kind": "node", "block": JSON(PM.id(b)), "leaf": 0])
            }
            let lastPath = bp.last!
            let lastLeaf = PM.get(b, lastPath)
            let offset = Inline.length(PM.content(lastLeaf))
            let merged = PM.setInline(lastLeaf, Inline.concat(PM.content(lastLeaf), PM.content(top)))
            let nb = PM.set(b, lastPath, merged)
            return Result(blocks: [nb], removed: [id], sel: textSel(PM.id(b), bp.count - 1, offset))
        }
        let parentPath = Array(path.dropLast())
        let parent = PM.get(top, parentPath)
        let pt = PM.type(parent)
        if (pt == "listItem" || pt == "taskItem") && path.last == 0 {
            let listPath = Array(parentPath.dropLast())
            let itemIdx = parentPath.last!
            if listPath.count >= 2 { return outdentItem(top, listPath, itemIdx) }
            // 顶层列表的项：变成段落（列表在这里断开）
            let list = PM.get(top, listPath)
            let items = PM.content(list)
            var out: [JSON] = []
            if itemIdx > 0 { var h = list; h["content"] = .array(Array(items[..<itemIdx])); out.append(h) }
            let pid = itemIdx == 0 ? id : ULID.make()
            var para = PM.setInline(PM.node("paragraph", attrs: ["id": JSON(pid)]), PM.content(leaf))
            _ = para
            out.append(para)
            // 该项其余子块跟在段落后面（嵌套列表变成新的顶层列表）
            for extra in PM.content(parent).dropFirst() { out.append(PM.withID(extra, ULID.make())) }
            if itemIdx + 1 < items.count {
                var t = list
                t["content"] = .array(Array(items[(itemIdx + 1)...]))
                t = PM.withID(t, ULID.make())
                if PM.type(list) == "orderedList" { t = PM.setAttr(t, "start", JSON((list["attrs"]["start"].int ?? 1) + itemIdx + 1)) }
                out.append(t)
            }
            if itemIdx == 0 { para = PM.withID(para, id); out[0] = para }
            return Result(blocks: out, sel: textSel(pid, 0, 0))
        }
        if PM.type(leaf) == "toggleTitle" {
            // 折叠块标题行首退格：变成段落，折叠内容跟在后面
            var out = [PM.setInline(PM.node("paragraph", attrs: ["id": JSON(id)]), PM.content(leaf))]
            for b in PM.content(PM.content(top)[safe: 1] ?? .null) { out.append(PM.withID(b, ULID.make())) }
            return Result(blocks: out, sel: textSel(id, 0, 0))
        }
        if pt == "tableCell" || pt == "tableHeader" { return nil }
        // 容器里的段落：与前一个文本块合并；容器第一个段落则把它移出容器
        if let k = path.last, k > 0 {
            let prevPath = parentPath + [k - 1]
            let prev = PM.get(top, prevPath)
            if PM.textBlocks.contains(PM.type(prev)) {
                let off = Inline.length(PM.content(prev))
                var kids = PM.content(parent)
                kids[k - 1] = PM.setInline(prev, Inline.concat(PM.content(prev), PM.content(leaf)))
                kids.remove(at: k)
                var np = parent
                np["content"] = .array(kids)
                return Result(blocks: [PM.set(top, parentPath, np)], sel: textSel(id, li - 1, off))
            }
            return nil
        }
        if parentPath.isEmpty && (PM.type(top) == "blockquote" || PM.type(top) == "callout") {
            var kids = PM.content(top)
            kids.removeFirst()
            let para = PM.setInline(PM.node("paragraph", attrs: ["id": JSON(ULID.make())]), PM.content(leaf))
            var out = [para]
            if !kids.isEmpty { var t = top; t["content"] = .array(kids); out.append(t) }
            if kids.isEmpty { return Result(blocks: [PM.withID(para, id)], sel: textSel(id, 0, 0)) }
            return Result(blocks: out, sel: textSel(PM.id(para), 0, 0))
        }
        return nil
    }

    // MARK: 行尾 Delete

    static func joinForward(_ top: JSON, _ paths: [[Int]], _ li: Int, _ after: JSON?) -> Result? {
        guard let path = paths[safe: li] else { return nil }
        let leaf = PM.get(top, path)
        let off = Inline.length(PM.content(leaf))
        if li + 1 < paths.count {
            let nextPath = paths[li + 1]
            let next = PM.get(top, nextPath)
            guard Array(nextPath.dropLast()) == Array(path.dropLast()) else { return nil }
            var nt = PM.set(top, path, PM.setInline(leaf, Inline.concat(PM.content(leaf), PM.content(next))))
            let parentPath = Array(nextPath.dropLast())
            var parent = PM.get(nt, parentPath)
            var kids = PM.content(parent)
            kids.remove(at: nextPath.last!)
            parent["content"] = .array(kids)
            nt = PM.set(nt, parentPath, parent)
            return Result(blocks: [nt], sel: textSel(PM.id(top), li, off))
        }
        guard let a = after, PM.textBlocks.contains(PM.type(a)), PM.type(a) != "codeBlock" else { return nil }
        let nt = PM.set(top, path, PM.setInline(leaf, Inline.concat(PM.content(leaf), PM.content(a))))
        return Result(blocks: [nt], removed: [PM.id(a)], sel: textSel(PM.id(top), li, off))
    }

    // MARK: Tab / Shift+Tab

    static func indent(_ top: JSON, _ paths: [[Int]], _ li: Int, _ before: JSON?, _ sel: JSON) -> Result? {
        guard let path = paths[safe: li] else { return nil }
        if path.count >= 2 {
            let itemPath = Array(path.dropLast())
            let item = PM.get(top, itemPath)
            guard PM.type(item) == "listItem" || PM.type(item) == "taskItem", let i = itemPath.last, i > 0 else { return nil }
            let listPath = Array(itemPath.dropLast())
            var list = PM.get(top, listPath)
            var items = PM.content(list)
            var prev = items[i - 1]
            var pk = PM.content(prev)
            if let last = pk.last, ["bulletList", "orderedList", "taskList"].contains(PM.type(last)) {
                var sub = last
                var sk = PM.content(sub)
                sk.append(item)
                sub["content"] = .array(sk)
                pk[pk.count - 1] = sub
            } else {
                var sub = PM.node(PM.type(list), content: [item])
                if PM.type(list) == "orderedList" { sub["attrs"] = ["start": 1] }
                pk.append(sub)
            }
            prev["content"] = .array(pk)
            items[i - 1] = prev
            items.remove(at: i)
            list["content"] = .array(items)
            let nt = PM.set(top, listPath, list)
            let np = PM.leafPaths(nt)
            // 原文本块仍是第 li 个（文档顺序不变）
            return Result(blocks: [nt], sel: textSel(PM.id(top), min(li, np.count - 1), sel["anchor"].intValue, sel["head"].intValue))
        }
        // 非列表块：成为上一块的子块（上一块是折叠块 / 列表时）
        guard path.isEmpty, let b = before else { return nil }
        switch PM.type(b) {
        case "toggle":
            var c = PM.content(b)
            var body = c.count > 1 ? c[1] : PM.node("toggleBody", content: [])
            var bc = PM.content(body)
            var moved = top
            if case .object(var o) = moved, var at = o["attrs"]?.object { at["id"] = nil; o["attrs"] = .object(at); moved = .object(o) }
            bc.append(moved)
            body["content"] = .array(bc)
            if c.count > 1 { c[1] = body } else { c.append(body) }
            var nb = PM.setAttr(b, "open", true)
            nb["content"] = .array(c)
            return Result(blocks: [nb], removed: [PM.id(top)], sel: textSel(PM.id(b), PM.leafPaths(nb).count - 1, sel["anchor"].intValue))
        case "bulletList", "orderedList", "taskList":
            var items = PM.content(b)
            guard var last = items.popLast() else { return nil }
            var lk = PM.content(last)
            var moved = top
            if case .object(var o) = moved, var at = o["attrs"]?.object { at["id"] = nil; o["attrs"] = .object(at); moved = .object(o) }
            lk.append(moved)
            last["content"] = .array(lk)
            items.append(last)
            var nb = b
            nb["content"] = .array(items)
            return Result(blocks: [nb], removed: [PM.id(top)], sel: textSel(PM.id(b), PM.leafPaths(nb).count - 1, sel["anchor"].intValue))
        default: return nil
        }
    }

    static func outdent(_ top: JSON, _ paths: [[Int]], _ li: Int, _ sel: JSON) -> Result? {
        guard let path = paths[safe: li], path.count >= 4 else {
            // 顶层列表的第一层：变成段落
            if let path = paths[safe: li], path.count == 2 { return joinBackward(top, paths, li, nil) }
            return nil
        }
        let itemPath = Array(path.dropLast())
        guard ["listItem", "taskItem"].contains(PM.type(PM.get(top, itemPath))) else { return nil }
        return outdentItem(top, Array(itemPath.dropLast()), itemPath.last!)
    }

    // MARK: Markdown 快捷输入

    static func inputRule(_ top: JSON, _ paths: [[Int]], _ li: Int, _ sel: JSON) -> Result? {
        guard let path = paths[safe: li] else { return nil }
        let leaf = PM.get(top, path)
        guard PM.type(leaf) == "paragraph" else { return nil }
        let inl = PM.content(leaf)
        let text = Inline.flatText(inl)
        let caret = sel["head"].intValue
        let id = PM.id(top)
        // 行内：**x** *x* `x` ~~x~~ $x$ 闭合时转格式
        if let r = inlineRule(inl, text, caret) {
            return Result(blocks: [PM.set(top, path, PM.setInline(leaf, r.0))], sel: textSel(id, li, r.1))
        }
        guard path.isEmpty else {
            return nil
        }
        let prefix = String(decoding: Array(text.utf16.prefix(caret)), as: UTF16.self)
        let rest = Inline.slice(inl, caret, Inline.length(inl))
        let color = top["attrs"]["color"]
        func block(_ type: String, _ attrs: JSON = [:], inner: JSON? = nil) -> Result {
            var a = attrs
            a["id"] = JSON(id)
            if !color.isNull { a["color"] = color }
            var n: JSON
            if let inner { n = PM.node(type, attrs: a, content: [inner]) } else { n = PM.setInline(PM.node(type, attrs: a), rest) }
            return Result(blocks: [n], sel: textSel(id, 0, 0))
        }
        let para = PM.setInline(PM.node("paragraph"), rest)
        switch prefix {
        case "# ": return block("heading", ["level": 1])
        case "## ": return block("heading", ["level": 2])
        case "### ": return block("heading", ["level": 3])
        case "- ", "* ", "+ ": return block("bulletList", inner: PM.node("listItem", content: [para]))
        case "[] ", "[ ] ": return block("taskList", inner: PM.node("taskItem", attrs: ["checked": false], content: [para]))
        case "[x] ": return block("taskList", inner: PM.node("taskItem", attrs: ["checked": true], content: [para]))
        case "> ", "\" ": return block("blockquote", inner: para)
        case ">> ":
            let n = PM.node("toggle", attrs: ["id": JSON(id), "open": true, "level": 0], content: [PM.setInline(PM.node("toggleTitle"), rest), PM.node("toggleBody", content: [PM.node("paragraph")])])
            return Result(blocks: [n], sel: textSel(id, 0, 0))
        case "```":
            return Result(blocks: [PM.node("codeBlock", attrs: ["id": JSON(id), "language": ""])], sel: textSel(id, 0, 0))
        case "---":
            let nid = ULID.make()
            return Result(blocks: [PM.node("horizontalRule", attrs: ["id": JSON(id)]), PM.paragraph(rest, id: nid)], sel: textSel(nid, 0, 0))
        case "$$":
            return Result(blocks: [PM.node("mathBlock", attrs: ["id": JSON(id), "latex": ""])], sel: ["kind": "node", "block": JSON(id), "leaf": 0, "edit": true])
        default: break
        }
        // 有序列表：数字 + 点 + 空格
        if prefix.hasSuffix(". "), let n = Int(prefix.dropLast(2)), n >= 0, prefix.count <= 6 {
            return block("orderedList", ["start": JSON(n)], inner: PM.node("listItem", content: [para]))
        }
        if prefix.hasPrefix("```"), prefix.hasSuffix(" ") {
            let lang = prefix.dropFirst(3).trimmingCharacters(in: .whitespaces)
            return Result(blocks: [PM.node("codeBlock", attrs: ["id": JSON(id), "language": JSON(lang)])], sel: textSel(id, 0, 0))
        }
        return nil
    }

    private static func inlineRule(_ inl: [JSON], _ text: String, _ caret: Int) -> ([JSON], Int)? {
        let u = Array(text.utf16)
        guard caret > 0, caret <= u.count else { return nil }
        let before = String(decoding: u[..<caret], as: UTF16.self)
        let rules: [(String, String)] = [("**", "bold"), ("~~", "strike"), ("`", "code"), ("*", "italic"), ("$", "math")]
        for (d, mark) in rules {
            guard before.hasSuffix(d) else { continue }
            let body = before.dropLast(d.count)
            guard let r = body.range(of: d, options: .backwards) else { continue }
            let inner = body[r.upperBound...]
            guard !inner.isEmpty, !inner.hasPrefix(" "), !inner.hasSuffix(" ") else { continue }
            if d == "*" && body[..<r.lowerBound].hasSuffix("*") { continue }
            let start = body[..<r.lowerBound].utf16.count
            let innerLen = inner.utf16.count
            let dl = d.utf16.count
            if mark == "math" {
                let node: JSON = ["type": "mathInline", "attrs": ["latex": JSON(String(inner))]]
                let out = Inline.replace(inl, start, caret, with: [node])
                return (out, start + 1)
            }
            var out = Inline.replace(inl, caret - dl, caret, with: [])
            out = Inline.replace(out, start, start + dl, with: [])
            out = Inline.setMark(out, start, start + innerLen, mark: ["type": JSON(mark)], remove: false)
            return (out, start + innerLen)
        }
        return nil
    }

    // MARK: 斜杠菜单

    static func slash(_ top: JSON, _ paths: [[Int]], _ li: Int, _ sel: JSON, _ args: JSON) -> Result? {
        guard let path = paths[safe: li] else { return nil }
        let leaf = PM.get(top, path)
        let caret = sel["head"].intValue
        let qlen = args["query_len"].intValue // 包括「/」
        let inl = Inline.replace(PM.content(leaf), max(0, caret - qlen), caret, with: [])
        let item = args["item"].str
        let id = PM.id(top)
        let empty = Inline.length(inl) == 0
        var effects: [JSON] = []
        // 文本类：就地转换
        let turn: [String: (String, JSON)] = ["text": ("paragraph", [:]), "h1": ("heading", ["level": 1]), "h2": ("heading", ["level": 2]), "h3": ("heading", ["level": 3]),
                                              "bullet": ("bulletList", [:]), "numbered": ("orderedList", [:]), "todo": ("taskList", [:]), "toggle": ("toggle", [:]),
                                              "quote": ("blockquote", [:]), "callout": ("callout", [:]), "code": ("codeBlock", [:]),
                                              "toggle_h1": ("toggle", ["level": 1]), "toggle_h2": ("toggle", ["level": 2]), "toggle_h3": ("toggle", ["level": 3])]
        if let (t, a) = turn[item], path.isEmpty {
            let base = PM.setInline(top, inl)
            return turnInto([base], ["type": JSON(t), "attrs": a], textSel(id, 0, max(0, caret - qlen)))
        }
        if item == "inline_math" || item == "mention" || item == "date" {
            let at = max(0, caret - qlen)
            if item == "inline_math" {
                let n = Inline.replace(inl, at, at, with: [["type": "mathInline", "attrs": ["latex": ""]]])
                return Result(blocks: [PM.set(top, path, PM.setInline(leaf, n))], sel: textSel(id, li, at + 1), effects: [["kind": "edit_inline_math", "block": JSON(id), "leaf": JSON(li), "offset": JSON(at)]])
            }
            if item == "date" {
                let f = DateFormatter(); f.dateFormat = "yyyy-MM-dd"
                let n = Inline.replace(inl, at, at, with: [["type": "mention", "attrs": ["kind": "date", "date": JSON(f.string(from: Date()))]]])
                return Result(blocks: [PM.set(top, path, PM.setInline(leaf, n))], sel: textSel(id, li, at + 1))
            }
            return Result(blocks: [PM.set(top, path, PM.setInline(leaf, inl))], sel: textSel(id, li, at), effects: [["kind": "open_mention", "at": JSON(at)]])
        }
        // 原子块与复杂块：插在当前块后面（当前顶层块为空段落时替换它）
        var node: JSON
        let nid = ULID.make()
        switch item {
        case "divider": node = PM.node("horizontalRule")
        case "table":
            func cell(_ t: String) -> JSON { PM.node(t, attrs: ["colspan": 1, "rowspan": 1], content: [PM.node("paragraph")]) }
            node = PM.node("table", content: (0..<3).map { r in PM.node("tableRow", content: (0..<3).map { _ in cell(r == 0 ? "tableHeader" : "tableCell") }) })
        case "columns2", "columns3", "columns":
            let n = item == "columns3" ? 3 : 2
            node = PM.node("columns", content: (0..<n).map { _ in PM.node("column", attrs: ["width": JSON(1.0 / Double(n))], content: [PM.node("paragraph")]) })
        case "image": node = PM.node("image", attrs: ["src": "", "alt": "", "width": .null]); effects.append(["kind": "upload", "accept": "image", "block": JSON(nid)])
        case "file": node = PM.node("fileBlock", attrs: ["src": "", "name": ""]); effects.append(["kind": "upload", "accept": "file", "block": JSON(nid)])
        case "video": node = PM.node("video", attrs: ["src": ""]); effects.append(["kind": "upload", "accept": "video", "block": JSON(nid)])
        case "audio": node = PM.node("audio", attrs: ["src": ""]); effects.append(["kind": "upload", "accept": "audio", "block": JSON(nid)])
        case "bookmark": node = PM.node("bookmark", attrs: ["url": ""]); effects.append(["kind": "edit_atom", "block": JSON(nid)])
        case "embed": node = PM.node("embed", attrs: ["url": "", "height": 400]); effects.append(["kind": "edit_atom", "block": JSON(nid)])
        case "math": node = PM.node("mathBlock", attrs: ["latex": ""]); effects.append(["kind": "edit_atom", "block": JSON(nid)])
        case "mermaid": node = PM.node("mermaid", attrs: ["code": "flowchart LR\n  A[开始] --> B[结束]"]); effects.append(["kind": "edit_atom", "block": JSON(nid)])
        case "graphviz": node = PM.node("graphviz", attrs: ["code": "digraph G {\n  A -> B\n}", "engine": "dot"]); effects.append(["kind": "edit_atom", "block": JSON(nid)])
        case "mindmap":
            node = PM.node("mindmap", attrs: ["data": ["root": ["id": JSON(ULID.make()), "text": JSON(tr("editor.mindmap")), "children": []], "layout": "logical"]])
        case "whiteboard": node = PM.node("whiteboard", attrs: ["title": "", "data": ["elements": [], "appState": [:], "files": [:]]]); effects.append(["kind": "open_whiteboard", "block": JSON(nid)])
        case "chart":
            node = PM.node("chart", attrs: ["data": ["type": "bar", "title": "", "source": ["kind": "static", "option": ["xAxis": ["type": "category", "data": ["A", "B", "C"]], "yAxis": ["type": "value"], "series": [["type": "bar", "data": [3, 5, 2]]]]]]])
            effects.append(["kind": "edit_atom", "block": JSON(nid)])
        case "toc": node = PM.node("tableOfContents")
        case "breadcrumb": node = PM.node("breadcrumb")
        case "page": node = PM.node("childPage", attrs: ["pageId": ""]); effects.append(["kind": "create_page", "block": JSON(nid)])
        case "database": node = PM.node("childDatabase", attrs: ["pageId": "", "viewId": ""]); effects.append(["kind": "create_database", "block": JSON(nid)])
        case "link_to_page": node = PM.node("linkToPage", attrs: ["pageId": ""]); effects.append(["kind": "pick_page", "block": JSON(nid)])
        case "synced": node = PM.node("syncedBlock", attrs: ["sourceId": .null], content: [PM.node("paragraph")])
        default: return nil
        }
        node = PM.withID(node, nid)
        if path.isEmpty && empty && PM.type(top) == "paragraph" {
            var out = [node]
            var sel2: JSON = ["kind": "node", "block": JSON(nid), "leaf": 0]
            if PM.leafPaths(node).count > 0 { sel2 = textSel(nid, 0, 0) } else {
                let pid = ULID.make()
                out.append(PM.paragraph([], id: pid))
            }
            return Result(blocks: out, removed: [id], sel: sel2, effects: effects)
        }
        let cur = PM.set(top, path, PM.setInline(leaf, inl))
        let s2: JSON = PM.leafPaths(node).count > 0 ? textSel(nid, 0, 0) : ["kind": "node", "block": JSON(nid), "leaf": 0]
        return Result(blocks: [cur, node], sel: s2, effects: effects)
    }

    // MARK: 转换为

    static func turnInto(_ blocks: [JSON], _ args: JSON, _ sel: JSON) -> Result? {
        let t = args["type"].str
        let a = args["attrs"]
        var out: [JSON] = []
        for b in blocks {
            let id = PM.id(b)
            // 取出全部文本块的行内内容（多个合并成一个时用硬换行连接）
            var inls: [[JSON]] = []
            PM.forEachLeaf(b) { leaf, _ in inls.append(PM.type(leaf) == "codeBlock" ? Inline.fromPlain(PM.plainText(leaf)) : PM.content(leaf)) }
            if inls.isEmpty { out.append(b); continue }
            var attrs: JSON = ["id": JSON(id)]
            for (k, v) in a.object?.pairs ?? [] { attrs[k] = v }
            if let c = b["attrs"]["color"].string { attrs["color"] = JSON(c) }
            func para(_ i: [JSON]) -> JSON { PM.setInline(PM.node("paragraph"), i) }
            switch t {
            case "paragraph", "heading":
                if t == "heading", attrs["level"].isNull { attrs["level"] = 1 }
                if inls.count == 1 { out.append(PM.setInline(PM.node(t, attrs: attrs), inls[0])) } else {
                    for (i, x) in inls.enumerated() {
                        var at = attrs
                        if i > 0 { at["id"] = JSON(ULID.make()) }
                        out.append(PM.setInline(PM.node(t, attrs: at), x))
                    }
                }
            case "bulletList", "orderedList":
                out.append(PM.node(t, attrs: attrs, content: inls.map { PM.node("listItem", content: [para($0)]) }))
            case "taskList":
                out.append(PM.node(t, attrs: attrs, content: inls.map { PM.node("taskItem", attrs: ["checked": false], content: [para($0)]) }))
            case "blockquote":
                out.append(PM.node(t, attrs: attrs, content: inls.map(para)))
            case "callout":
                if attrs["icon"].isNull { attrs["icon"] = "lightbulb" }
                if attrs["color"].isNull { attrs["color"] = "gray_background" }
                out.append(PM.node(t, attrs: attrs, content: inls.map(para)))
            case "toggle":
                if attrs["open"].isNull { attrs["open"] = true }
                if attrs["level"].isNull { attrs["level"] = 0 }
                let rest = inls.dropFirst().map(para)
                out.append(PM.node(t, attrs: attrs, content: [PM.setInline(PM.node("toggleTitle"), inls[0]), PM.node("toggleBody", content: rest.isEmpty ? [PM.node("paragraph")] : Array(rest))]))
            case "codeBlock":
                let txt = inls.map { Inline.flatText($0) }.joined(separator: "\n")
                if attrs["language"].isNull { attrs["language"] = "" }
                out.append(PM.node(t, attrs: attrs, content: txt.isEmpty ? nil : [PM.text(txt)]))
            default: out.append(b)
            }
        }
        var s = sel
        if s["kind"].str == "text" { s["leaf"] = 0 }
        return Result(blocks: out, sel: s)
    }

    // MARK: 行内格式

    static func inlineFormat(_ top: JSON, _ paths: [[Int]], _ li: Int, _ sel: JSON, _ cmd: String, _ args: JSON) -> Result? {
        guard let path = paths[safe: li] else { return nil }
        let leaf = PM.get(top, path)
        let inl = PM.content(leaf)
        let a = sel["anchor"].intValue, h = sel["head"].intValue
        let from = min(a, h), to = max(a, h)
        guard to > from else { return nil }
        var out = inl
        switch cmd {
        case "toggle_mark":
            let m = args["mark"].str
            var mark: JSON = ["type": JSON(m)]
            if !args["attrs"].isNull { mark["attrs"] = args["attrs"] }
            out = Inline.setMark(inl, from, to, mark: mark, remove: Inline.allHave(inl, from, to, mark: m))
        case "set_link":
            let href = args["href"].str
            out = Inline.setMark(inl, from, to, mark: ["type": "link", "attrs": ["href": JSON(href)]], remove: href.isEmpty)
        case "set_text_color":
            let c = args["color"].str
            out = Inline.setMark(inl, from, to, mark: ["type": "textColor", "attrs": ["color": JSON(c)]], remove: c.isEmpty || c == "default")
        case "set_highlight":
            let c = args["color"].str
            out = Inline.setMark(inl, from, to, mark: ["type": "highlight", "attrs": ["color": JSON(c)]], remove: c.isEmpty || c == "default")
        case "clear_format": out = Inline.clearMarks(inl, from, to)
        default: return nil
        }
        return Result(blocks: [PM.set(top, path, PM.setInline(leaf, out))], sel: sel)
    }

    static func insertMention(_ top: JSON, _ paths: [[Int]], _ li: Int, _ sel: JSON, _ args: JSON) -> Result? {
        guard let path = paths[safe: li] else { return nil }
        let leaf = PM.get(top, path)
        let caret = sel["head"].intValue
        let from = args["from"].int ?? caret
        var attrs: JSON = ["kind": args["kind"]]
        for k in ["id", "label", "date", "endDate"] where !args[k].isNull { attrs[k] = args[k] }
        let node: JSON = ["type": "mention", "attrs": attrs]
        let out = Inline.replace(PM.content(leaf), from, caret, with: [node, PM.text(" ")])
        return Result(blocks: [PM.set(top, path, PM.setInline(leaf, out))], sel: textSel(PM.id(top), li, from + 2))
    }

    static func insertText(_ top: JSON, _ paths: [[Int]], _ li: Int, _ sel: JSON, _ text: String) -> Result? {
        guard let path = paths[safe: li] else { return nil }
        let leaf = PM.get(top, path)
        let a = sel["anchor"].intValue, h = sel["head"].intValue
        let ins = Inline.fromPlain(text)
        let out = Inline.replace(PM.content(leaf), min(a, h), max(a, h), with: ins)
        return Result(blocks: [PM.set(top, path, PM.setInline(leaf, out))], sel: textSel(PM.id(top), li, min(a, h) + Inline.length(ins)))
    }

    /// 粘贴多块：当前块是空段落时替换，否则在光标处拆开插入。
    static func insertBlocks(_ top: JSON, _ paths: [[Int]], _ li: Int, _ sel: JSON, _ blocks: [JSON]) -> Result? {
        let incoming = blocks.map { PM.withID($0, ULID.make()) }
        guard !incoming.isEmpty else { return nil }
        let lastID = PM.id(incoming.last!)
        let lastLeaves = PM.leafPaths(incoming.last!).count
        let endSel: JSON = lastLeaves > 0 ? textSel(lastID, lastLeaves - 1, Inline.length(PM.content(PM.get(incoming.last!, PM.leafPaths(incoming.last!).last!)))) : ["kind": "node", "block": JSON(lastID), "leaf": 0]
        if let path = paths[safe: li], path.isEmpty, PM.type(top) == "paragraph", Inline.length(PM.content(top)) == 0 {
            return Result(blocks: incoming, removed: [PM.id(top)], sel: endSel)
        }
        if let path = paths[safe: li], path.isEmpty, PM.textBlocks.contains(PM.type(top)), PM.type(top) != "codeBlock" {
            let caret = sel["head"].intValue
            let (l, r) = Inline.split(PM.content(top), at: caret)
            var out = [PM.setInline(top, l)] + incoming
            if Inline.length(r) > 0 { out.append(PM.paragraph(r, id: ULID.make())) }
            return Result(blocks: out, sel: endSel)
        }
        return Result(blocks: [top] + incoming, sel: endSel)
    }
}

extension Array {
    subscript(safe i: Int) -> Element? { i >= 0 && i < count ? self[i] : nil }
}

