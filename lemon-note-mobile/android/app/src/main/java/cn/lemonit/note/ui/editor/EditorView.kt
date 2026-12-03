package cn.lemonit.note.ui.editor

import android.content.Context
import android.graphics.Typeface
import android.os.Handler
import android.os.Looper
import android.util.TypedValue
import android.view.Gravity
import android.view.inputmethod.InputMethodManager
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.detectDragGesturesAfterLongPress
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.IntrinsicSize
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.toArgb
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.viewinterop.AndroidView
import cn.lemonit.note.core.JObj
import cn.lemonit.note.core.LemonCore
import cn.lemonit.note.core.Colors
import cn.lemonit.note.core.arr
import cn.lemonit.note.core.asArr
import cn.lemonit.note.core.asInt
import cn.lemonit.note.core.bool
import cn.lemonit.note.core.int
import cn.lemonit.note.core.obj
import cn.lemonit.note.core.str
import cn.lemonit.note.data.AppState
import cn.lemonit.note.data.Time
import cn.lemonit.note.editor.BlockEditText
import cn.lemonit.note.editor.Doc
import cn.lemonit.note.editor.InlineCodec
import cn.lemonit.note.editor.LeafHost
import cn.lemonit.note.editor.PageEditor
import cn.lemonit.note.editor.RemoteCaret
import cn.lemonit.note.editor.RichText
import cn.lemonit.note.editor.Sel
import cn.lemonit.note.editor.SpanCodec
import cn.lemonit.note.editor.SpanTheme
import cn.lemonit.note.editor.SyntaxSpan
import cn.lemonit.note.ui.components.CheckBox
import cn.lemonit.note.ui.components.LnIcon
import cn.lemonit.note.ui.components.Txt
import cn.lemonit.note.ui.theme.LnColors
import cn.lemonit.note.ui.theme.Ln
import kotlinx.coroutines.launch

/** 编辑器的界面上下文：编辑器本身、跟主题走的文字样式、回调。 */
@Immutable
class EditorUi(
    val editor: PageEditor,
    val theme: SpanTheme,
    val colors: LnColors,
    val contentSize: Float,
    val serif: Int,
    val phone: Boolean,
    val onBlockMenu: (String) -> Unit,
    val onOpenPage: (String) -> Unit,
    val onAtom: (JObj, String, List<Int>) -> Unit,
)

val LocalEditorUi = staticCompositionLocalOf<EditorUi?> { null }

fun spanTheme(c: LnColors, density: Float) = SpanTheme(
    text = c.text.toArgb(), text2 = c.text2.toArgb(), text3 = c.text3.toArgb(), accent = c.accent.toArgb(),
    codeBg = c.codeBg.toArgb(), codeText = c.codeText.toArgb(), chipBg = c.bgActive.toArgb(),
    commentBg = c.named["cb-yellow"]?.toArgb() ?: 0x33FFD700,
    named = c.named.mapValues { it.value.toArgb() }, density = density,
)

/**
 * 一个顶层块：按叶子展开成行（列表标记、折叠箭头、引用竖线、标注框底色、缩进），表格单独排成网格。
 * 左侧窄沟里是块把手：点开块菜单，长按拖动排序（§19.3）。
 */
@Composable
fun BlockView(
    block: JObj,
    rev: Int,
    selected: Boolean,
    showGrip: Boolean,
    dragModifier: Modifier,
) {
    val ui = LocalEditorUi.current ?: return
    val id = Doc.id(block)
    val rows = remember(block) { Doc.rows(block) }
    val c = Ln.colors
    Row(
        Modifier.fillMaxWidth().background(if (selected) c.accentSoft else Color.Transparent),
        verticalAlignment = Alignment.Top,
    ) {
        // 块把手
        Box(Modifier.width(if (ui.phone) 22.dp else 28.dp).padding(top = 4.dp).then(dragModifier), contentAlignment = Alignment.TopCenter) {
            if (showGrip) LnIcon("grip", 18.dp, c.text3)
        }
        Column(Modifier.weight(1f).padding(end = if (ui.phone) 14.dp else 24.dp)) {
            if (block.str("type") == "table") TableBlock(block, rows, rev)
            else if (block.str("type") == "columns" && !ui.phone) ColumnsBlock(block, rows, rev)
            else RowsColumn(block, rows, rev)
        }
    }
}

@Composable
private fun RowsColumn(block: JObj, rows: List<Doc.Row>, rev: Int) {
    val visible = rows.filter { !it.hidden }
    for ((k, r) in visible.withIndex()) {
        val prev = visible.getOrNull(k - 1)
        val next = visible.getOrNull(k + 1)
        androidx.compose.runtime.key(r.path) { LeafRow(block, r, rev, prev, next) }
    }
}

/** 平板上分栏并排显示；手机上竖排（同一套叶子顺序）。 */
@Composable
private fun ColumnsBlock(block: JObj, rows: List<Doc.Row>, rev: Int) {
    val cols = Doc.children(block)
    Row(Modifier.fillMaxWidth().height(IntrinsicSize.Min)) {
        cols.forEachIndexed { ci, col ->
            val w = col.obj("attrs")["width"]?.let { (it as? Number)?.toFloat() } ?: (1f / cols.size)
            Column(Modifier.weight(w.coerceIn(0.05f, 1f)).padding(end = 12.dp)) {
                val mine = rows.filter { it.path.firstOrNull() == ci && !it.hidden }
                for ((k, r) in mine.withIndex()) androidx.compose.runtime.key(r.path) { LeafRow(block, r, rev, mine.getOrNull(k - 1), mine.getOrNull(k + 1)) }
            }
        }
    }
}

@Composable
private fun TableBlock(block: JObj, rows: List<Doc.Row>, rev: Int) {
    val c = Ln.colors
    val grid = rows.groupBy { it.cell?.first ?: 0 }
    val colCount = (rows.maxOfOrNull { it.cell?.second ?: 0 } ?: 0) + 1
    val tableRows = Doc.children(block)
    Box(Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()).padding(vertical = 6.dp)) {
        Column(Modifier.border(1.dp, c.border)) {
            for ((ri, cells) in grid.toSortedMap()) {
                Row(Modifier.height(IntrinsicSize.Min)) {
                    for (ci in 0 until colCount) {
                        val inCell = cells.filter { it.cell?.second == ci }
                        val header = tableRows.getOrNull(ri)?.let { Doc.children(it).getOrNull(ci)?.str("type") == "tableHeader" } == true
                        val width = tableRows.getOrNull(ri)?.let { Doc.children(it).getOrNull(ci) }?.obj("attrs")?.arr("colwidth")?.firstOrNull()?.asInt()
                        Column(
                            Modifier.width((width ?: 140).coerceIn(80, 400).dp).fillMaxHeight()
                                .background(if (header) c.bgSoft else Color.Transparent)
                                .border(0.5.dp, c.border).padding(horizontal = 8.dp, vertical = 6.dp),
                        ) {
                            for (r in inCell) androidx.compose.runtime.key(r.path) { LeafRow(block, r, rev, null, null, inTable = true, bold = header) }
                        }
                    }
                }
            }
        }
    }
}

/** 一行：缩进 + 标记 + 内容（文本叶子用 EditText，原子块用原生视图）。 */
@Composable
private fun LeafRow(block: JObj, r: Doc.Row, rev: Int, prev: Doc.Row?, next: Doc.Row?, inTable: Boolean = false, bold: Boolean = false) {
    val ui = LocalEditorUi.current ?: return
    val c = Ln.colors
    val scope = rememberCoroutineScope()
    val id = Doc.id(block)
    // 块颜色：叶子自己的，或最近的容器 / 列表的
    val colorAttr = r.node.obj("attrs").str("color").ifEmpty { r.decos.lastOrNull { it.attrs.str("color").isNotEmpty() }?.attrs?.str("color") ?: "" }
        .ifEmpty { if (r.path.isEmpty()) "" else block.obj("attrs").str("color") }
    val (fg, bg) = c.blockColor(colorAttr)
    val callout = r.decos.lastOrNull { it.type == "callout" }
    val quoteDepth = r.decos.count { it.type == "blockquote" }
    val calloutFirst = callout != null && prev?.decos?.any { it.path == callout.path } != true
    val calloutLast = callout != null && next?.decos?.any { it.path == callout.path } != true
    val calloutBg = callout?.let { c.bgColor(it.attrs.str("color").removeSuffix("_background").ifEmpty { "gray" }) ?: c.bgSunken }
    val top = if (calloutFirst) 10.dp else 0.dp
    val bottom = if (calloutLast) 10.dp else 0.dp
    Row(
        Modifier.fillMaxWidth()
            .let { m -> if (calloutBg != null) m.clip(RoundedCornerShape(topStart = if (calloutFirst) 6.dp else 0.dp, topEnd = if (calloutFirst) 6.dp else 0.dp, bottomStart = if (calloutLast) 6.dp else 0.dp, bottomEnd = if (calloutLast) 6.dp else 0.dp)).background(calloutBg).padding(start = 12.dp, end = 12.dp, top = top, bottom = bottom) else m }
            .let { m -> if (bg != null && callout == null) m.clip(RoundedCornerShape(3.dp)).background(bg) else m },
        verticalAlignment = Alignment.Top,
    ) {
        if (callout != null && calloutFirst) {
            Box(Modifier.padding(end = 8.dp, top = 3.dp)) { CalloutIcon(callout.attrs.str("icon")) }
        } else if (callout != null) Spacer(Modifier.width(28.dp))
        repeat(quoteDepth) {
            Box(Modifier.padding(end = 12.dp).width(3.dp).height(if (r.isText) 26.dp else 40.dp).background(c.text))
        }
        if (r.indent > 0) Spacer(Modifier.width((r.indent * 24).dp))
        Marker(r, id, ui)
        Box(Modifier.weight(1f)) {
            if (r.isText) TextLeaf(id, r, rev, fg, bold)
            else AtomBlock(block, r)
        }
    }
    @Suppress("UNUSED_VARIABLE") val unused = scope to inTable
}

@Composable
private fun CalloutIcon(icon: String) {
    if (icon.isEmpty()) LnIcon("callout", 20.dp, Ln.colors.text2)
    else cn.lemonit.note.ui.screens.PageIconView(if (icon.length <= 2 || !icon.matches(Regex("[a-z-]+"))) icon else "icon:$icon", size = 20.dp)
}

@Composable
private fun Marker(r: Doc.Row, blockId: String, ui: EditorUi) {
    val c = Ln.colors
    val scope = rememberCoroutineScope()
    val h = rowLineHeight(r, ui)
    when (r.marker) {
        Doc.MarkerKind.None -> {}
        Doc.MarkerKind.Bullet -> Box(Modifier.width(24.dp).height(h), contentAlignment = Alignment.Center) {
            Txt(listOf("•", "◦", "▪")[r.markerDepth % 3], size = (ui.contentSize + 2).sp, color = c.text)
        }
        Doc.MarkerKind.Number -> Box(Modifier.widthIn(min = 24.dp).height(h).padding(end = 4.dp), contentAlignment = Alignment.CenterEnd) {
            Txt(numberLabel(r.markerNumber, r.markerDepth) + ".", size = ui.contentSize.sp, color = c.text)
        }
        Doc.MarkerKind.Task -> Box(Modifier.width(28.dp).height(h), contentAlignment = Alignment.Center) {
            CheckBox(r.checked, if (ui.editor.editable) ({ _ ->
                scope.launch { ui.editor.command("toggle_task", emptyMap(), Sel.text(blockId, r.leaf, 0, 0)) }
            }) else null)
        }
        Doc.MarkerKind.Toggle -> Box(
            Modifier.width(24.dp).height(h).clip(RoundedCornerShape(4.dp)).clickable {
                scope.launch { ui.editor.command("toggle_open", emptyMap(), Sel.text(blockId, r.leaf, 0, 0)) }
            },
            contentAlignment = Alignment.Center,
        ) { LnIcon(if (r.open) "chevron-down" else "chevron-right", 16.dp, c.text2) }
    }
}

/** 有序列表的序号（同网页版：第一层数字、第二层字母、第三层罗马数字）。 */
fun numberLabel(n: Int, depth: Int): String = when (depth % 3) {
    1 -> {
        var x = n
        val sb = StringBuilder()
        while (x > 0) {
            x--
            sb.insert(0, 'a' + x % 26)
            x /= 26
        }
        sb.toString()
    }
    2 -> roman(n)
    else -> n.toString()
}

private fun roman(nIn: Int): String {
    var n = nIn.coerceIn(1, 3999)
    val v = intArrayOf(1000, 900, 500, 400, 100, 90, 50, 40, 10, 9, 5, 4, 1)
    val s = arrayOf("m", "cm", "d", "cd", "c", "xc", "l", "xl", "x", "ix", "v", "iv", "i")
    val sb = StringBuilder()
    for (i in v.indices) while (n >= v[i]) {
        sb.append(s[i])
        n -= v[i]
    }
    return sb.toString()
}

private fun headingLevel(r: Doc.Row, block: JObj? = null): Int = when (r.type) {
    "heading" -> r.node.obj("attrs").int("level", 1)
    "toggleTitle" -> r.decos.lastOrNull()?.let { 0 } ?: 0
    else -> 0
}

private fun textSize(r: Doc.Row, ui: EditorUi, block: JObj?): Float {
    val toggleLevel = if (r.type == "toggleTitle" && block != null) Doc.nodeAt(block, r.path.dropLast(1))?.obj("attrs")?.int("level") ?: 0 else 0
    return when (maxOf(headingLevel(r), toggleLevel)) {
        1 -> 28f
        2 -> 23f
        3 -> 19.5f
        else -> if (r.type == "codeBlock") 14f else ui.contentSize
    }
}

@Composable
private fun rowLineHeight(r: Doc.Row, ui: EditorUi): Dp = (textSize(r, ui, null) * 1.55f + 6).dp

/** 文本叶子：EditText 经 AndroidView 嵌入。 */
@Composable
private fun TextLeaf(blockId: String, r: Doc.Row, rev: Int, fg: Color?, bold: Boolean) {
    val ui = LocalEditorUi.current ?: return
    val editor = ui.editor
    val c = Ln.colors
    val s = Ln.s
    val block = editor.block(blockId)
    val size = textSize(r, ui, block)
    val code = r.type == "codeBlock"
    val checkedDone = r.marker == Doc.MarkerKind.Task && r.checked
    val textColor = (if (checkedDone) c.text3 else fg ?: c.text).toArgb()
    val level = maxOf(headingLevel(r), if (r.type == "toggleTitle" && block != null) Doc.nodeAt(block, r.path.dropLast(1))?.obj("attrs")?.int("level") ?: 0 else 0)
    val placeholder = when {
        r.type == "heading" -> s["editor.h" + r.node.obj("attrs").int("level", 1)]
        r.type == "toggleTitle" -> s["editor.toggle"]
        r.marker == Doc.MarkerKind.Task -> s["editor.todo"]
        r.marker == Doc.MarkerKind.Bullet || r.marker == Doc.MarkerKind.Number -> s["android.editor.list_placeholder"]
        else -> s["page.placeholder"]
    }
    val presence = editor.store.presence[editor.pageId]
    // 协作者光标：块内序列偏移（§15.1）换算成本叶子里的偏移；anchor 在别的块或别的叶子时只画光标
    val carets = presence?.values?.filter { it.block == blockId && it.userId != editor.store.me?.id }?.mapNotNull {
        val b = block ?: return@mapNotNull null
        val (hl, ho) = Doc.leafOffset(b, it.head)
        if (hl != r.leaf) return@mapNotNull null
        val (al, ao) = if (it.anchorBlock.isEmpty() || it.anchorBlock == blockId) Doc.leafOffset(b, it.anchor) else hl to ho
        RemoteCaret(it.name.ifEmpty { editor.store.userName(it.userId) }, Colors.parse(it.color) ?: avatarColor(it.userId), if (al == hl) ao else ho, ho)
    } ?: emptyList()
    val focus = editor.focusReq
    val align = r.node.obj("attrs").str("textAlign")
    val host = remember(editor) { EditorHost(editor) }
    val density = LocalDensity.current.density
    val box = Modifier.fillMaxWidth().let { m ->
        if (code) m.padding(vertical = 4.dp).clip(RoundedCornerShape(4.dp)).background(c.codeBg.copy(alpha = 0.6f)).padding(12.dp)
        else m.padding(vertical = if (level > 0) 6.dp else 3.dp)
    }
    Column(box) {
        if (code) {
            val lang = r.node.obj("attrs").str("language")
            Txt(lang.ifEmpty { "plain text" }, Modifier.padding(bottom = 4.dp).clickable { ui.onAtom(r.node, blockId, r.path) }, size = 11.sp, color = c.text3)
        }
        AndroidView(
            factory = { ctx ->
                BlockEditText(ctx).also {
                    it.host = host
                    AppState.count("block_view", 1)
                }
            },
            modifier = Modifier.fillMaxWidth(),
            onRelease = { v ->
                editor.unregister(v)
                v.host = null
                AppState.count("block_view", -1)
            },
            update = { v ->
                v.blockId = blockId
                v.leaf = r.leaf
                v.code = code
                editor.register(v)
                v.applyEditable(editor.editable)
                v.setTextSize(TypedValue.COMPLEX_UNIT_SP, size)
                v.setLineSpacing(0f, if (code) 1.35f else if (level > 0) 1.25f else 1.5f)
                v.typeface = when {
                    code -> Typeface.MONOSPACE
                    level > 0 || bold -> Typeface.create(ui.serifTypeface(), Typeface.BOLD)
                    else -> ui.serifTypeface()
                }
                v.setTextColor(textColor)
                v.setHintTextColor(c.text3.toArgb())
                v.highlightColor = c.accentSoft.toArgb()
                v.paintFlags = if (checkedDone) v.paintFlags or android.graphics.Paint.STRIKE_THRU_TEXT_FLAG else v.paintFlags and android.graphics.Paint.STRIKE_THRU_TEXT_FLAG.inv()
                v.gravity = when (align) {
                    "center" -> Gravity.CENTER_HORIZONTAL
                    "right" -> Gravity.END
                    else -> Gravity.START
                } or Gravity.TOP
                v.hint = if (v.hasFocus() && editor.editable) placeholder else if (r.type == "heading" && editor.editable) placeholder else null
                if (v.appliedRev != rev || v.appliedTheme != ui.theme || v.text.isNullOrEmpty() && block != null && Doc.leafText(Doc.nodeAt(block, r.path) ?: emptyMap()).isNotEmpty()) {
                    v.appliedRev = rev
                    v.appliedTheme = ui.theme
                    val rt = editor.leafRich(blockId, r.leaf)
                    if (!v.isComposing) v.setContent(SpanCodec.toSpannable(rt, ui.theme) { atomLabel(it, editor) })
                    if (code) host.highlight(v, r.node.obj("attrs").str("language"))
                }
                v.carets = carets
                if (focus != null && focus.nonce != v.appliedNonce && focus.sel.block == blockId && focus.sel.leaf == r.leaf && focus.sel.kind == "text") {
                    v.appliedNonce = focus.nonce
                    v.requestFocus()
                    v.setSelectionQuiet(focus.sel.anchor, focus.sel.head)
                    if (editor.editable) v.post {
                        (v.context.getSystemService(Context.INPUT_METHOD_SERVICE) as InputMethodManager).showSoftInput(v, 0)
                    }
                }
            },
        )
    }
    DisposableEffect(Unit) { onDispose { } }
    @Suppress("UNUSED_VARIABLE") val unused = density
}

fun EditorUi.serifTypeface(): Typeface = when (serif) {
    1 -> Typeface.SERIF
    2 -> Typeface.MONOSPACE
    else -> Typeface.DEFAULT
}

fun avatarColor(id: String): Int {
    val palette = intArrayOf(0xFF2F6FDE.toInt(), 0xFF2F8A5B.toInt(), 0xFF7B5BD6.toInt(), 0xFFD9730D.toInt(), 0xFFC94F8B.toInt(), 0xFFB59A12.toInt())
    return palette[(id.hashCode() and 0x7fffffff) % palette.size]
}

/** 行内原子的显示文字：页面提及取当前标题，用户提及取名字，日期按日期写法。 */
fun atomLabel(n: JObj, editor: PageEditor): String {
    val a = n.obj("attrs")
    return when (n.str("type")) {
        "mention" -> when (a.str("kind")) {
            "user" -> "@" + editor.store.userName(a.str("id")).ifEmpty { a.str("label") }
            "date" -> a.str("date") + (a.str("endDate").takeIf { it.isNotEmpty() }?.let { " → $it" } ?: "")
            else -> (editor.store.pages[a.str("id")]?.title?.ifEmpty { null } ?: a.str("label").ifEmpty { a.str("title") }).ifEmpty { "Untitled" }
        }
        "mathInline" -> a.str("latex")
        else -> "?"
    }
}

/** 文本叶子的事件 → 编辑器（§11）。 */
class EditorHost(private val editor: PageEditor) : LeafHost {
    private val handler = Handler(Looper.getMainLooper())
    private val highlightJobs = HashMap<BlockEditText, Runnable>()

    private fun selOf(v: BlockEditText) = Sel.text(v.blockId, v.leaf, v.selectionStart, v.selectionEnd)

    private fun run(cmd: String, v: BlockEditText, args: Map<String, Any?> = emptyMap(), fallback: (() -> Unit)? = null) {
        val s = selOf(v)
        editor.scope.launch {
            val ok = editor.command(cmd, args, s)
            if (!ok && editor.engineMissing) fallback?.invoke()
        }
    }

    override fun onEdited(view: BlockEditText, start: Int, removed: Int, inserted: String, before: RichText) {
        editor.leafEdited(view, start, removed, inserted, before)
        if (view.code) scheduleHighlight(view)
    }

    override fun onEnter(view: BlockEditText) = run("split", view)

    override fun onSoftBreak(view: BlockEditText) {
        val e = view.text ?: return
        e.replace(view.selectionStart, view.selectionEnd, "\n")
    }

    override fun onBackspaceAtStart(view: BlockEditText) = run("backspace", view)
    override fun onDeleteAtEnd(view: BlockEditText) = run("delete", view)
    override fun onSelection(view: BlockEditText, start: Int, end: Int) = editor.selectionChanged(view, start, end)
    override fun onFocus(view: BlockEditText, focused: Boolean) = editor.focusChanged(view, focused)
    override fun onComposingEnd(view: BlockEditText) = editor.composingEnded(view)

    override fun onPaste(view: BlockEditText, text: String, html: String?) {
        val args = HashMap<String, Any?>()
        args["text"] = text
        if (html != null) args["html"] = html
        run("paste", view, args) {
            // 编辑语义没接上时退回纯文本粘贴
            view.text?.replace(view.selectionStart, view.selectionEnd, text)
        }
    }

    override fun onArrow(view: BlockEditText, up: Boolean) {
        val n = editor.neighbourLeaf(view.blockId, view.leaf, up) ?: return
        val len = editor.leafRich(n.first, n.second).length
        editor.requestFocus(Sel.text(n.first, n.second, if (up) len else 0))
    }

    override fun onTab(view: BlockEditText, shift: Boolean) = run(if (shift) "outdent" else "indent", view)

    override fun onShortcut(view: BlockEditText, keyCode: Int, shift: Boolean): Boolean {
        when (keyCode) {
            android.view.KeyEvent.KEYCODE_B -> run("toggle_mark", view, mapOf("mark" to "bold"))
            android.view.KeyEvent.KEYCODE_I -> run("toggle_mark", view, mapOf("mark" to "italic"))
            android.view.KeyEvent.KEYCODE_U -> run("toggle_mark", view, mapOf("mark" to "underline"))
            android.view.KeyEvent.KEYCODE_E -> run("toggle_mark", view, mapOf("mark" to "code"))
            android.view.KeyEvent.KEYCODE_Z -> if (shift) editor.redo() else editor.undo()
            android.view.KeyEvent.KEYCODE_Y -> editor.redo()
            android.view.KeyEvent.KEYCODE_D -> run("duplicate", view)
            else -> return false
        }
        return true
    }

    private fun scheduleHighlight(view: BlockEditText) {
        highlightJobs[view]?.let { handler.removeCallbacks(it) }
        val block = editor.block(view.blockId) ?: return
        val path = Doc.leafPaths(block).getOrNull(view.leaf) ?: return
        val lang = Doc.nodeAt(block, path)?.obj("attrs")?.str("language") ?: ""
        val job = Runnable { highlight(view, lang) }
        highlightJobs[view] = job
        handler.postDelayed(job, 300)
    }

    /** 代码着色（§12.6 code.tokens，偏移是 UTF-16）。 */
    fun highlight(view: BlockEditText, lang: String) {
        val text = view.text?.toString() ?: return
        if (text.length > 20_000) return
        val colors = editor.store.let { _ -> null }
        @Suppress("UNUSED_VARIABLE") val u = colors
        editor.scope.launch {
            val r = runCatching { LemonCore.obj("code.tokens", mapOf("lang" to lang, "text" to text)) }.getOrNull() ?: return@launch
            if (view.text?.toString() != text) return@launch
            val pal = Syntax.colors
            view.quietly { e ->
                for (sp in e.getSpans(0, e.length, SyntaxSpan::class.java)) e.removeSpan(sp)
                for (t in r.arr("tokens")) {
                    val a = t.asArr()
                    val st = (a.getOrNull(0) as? Number)?.toInt() ?: continue
                    val len = (a.getOrNull(1) as? Number)?.toInt() ?: continue
                    val col = pal[a.getOrNull(2) as? String ?: continue] ?: continue
                    if (st < 0 || st + len > e.length || len <= 0) continue
                    e.setSpan(SyntaxSpan(col), st, st + len, android.text.Spanned.SPAN_EXCLUSIVE_EXCLUSIVE)
                }
            }
        }
    }
}

/** 当前主题的代码配色（由编辑器界面设置）。 */
object Syntax {
    var colors: Map<String, Int> = emptyMap()
}

/** 拖动把手的手势：点开块菜单，长按后拖动排序。 */
fun Modifier.gripGestures(onTap: () -> Unit, onDragStart: () -> Unit, onDrag: (Float) -> Unit, onDragEnd: () -> Unit): Modifier =
    this.pointerInput(Unit) { detectTapGestures(onTap = { onTap() }) }
        .pointerInput(Unit) {
            detectDragGesturesAfterLongPress(
                onDragStart = { onDragStart() },
                onDrag = { change, amount ->
                    change.consume()
                    onDrag(amount.y)
                },
                onDragEnd = onDragEnd,
                onDragCancel = onDragEnd,
            )
        }

@Suppress("unused")
private fun unused(t: Time) = t
