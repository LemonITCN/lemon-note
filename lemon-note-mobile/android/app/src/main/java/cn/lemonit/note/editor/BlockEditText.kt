package cn.lemonit.note.editor

import android.annotation.SuppressLint
import android.content.ClipboardManager
import android.content.Context
import android.graphics.Canvas
import android.graphics.Paint
import android.text.Editable
import android.text.InputType
import android.text.Spannable
import android.text.TextWatcher
import android.view.KeyEvent
import android.view.inputmethod.BaseInputConnection
import android.view.inputmethod.EditorInfo
import android.view.inputmethod.InputConnection
import android.view.inputmethod.InputConnectionWrapper
import android.widget.EditText

/** 一个文本叶子把输入事件交给编辑器（§11：在一个文本块里打字、选择、输入法由原生控件处理，其余走 edit.apply）。 */
interface LeafHost {
    /** 原生控件里的文字变了：[start] 起删掉 [removed] 个字符、插入 [inserted]；[before] 是变化前的内容。 */
    fun onEdited(view: BlockEditText, start: Int, removed: Int, inserted: String, before: RichText)
    fun onEnter(view: BlockEditText)
    fun onSoftBreak(view: BlockEditText)
    fun onBackspaceAtStart(view: BlockEditText)
    fun onDeleteAtEnd(view: BlockEditText)
    fun onSelection(view: BlockEditText, start: Int, end: Int)
    fun onFocus(view: BlockEditText, focused: Boolean)
    fun onComposingEnd(view: BlockEditText)
    fun onPaste(view: BlockEditText, text: String, html: String?)
    fun onArrow(view: BlockEditText, up: Boolean)
    fun onTab(view: BlockEditText, shift: Boolean)
    fun onShortcut(view: BlockEditText, keyCode: Int, shift: Boolean): Boolean
}

/**
 * 文本块编辑控件（EditText 派生，经 AndroidView 嵌进 Compose，保证输入法与富文本 Span 完整，§19.3）。
 *
 * - 回车（软键盘 commitText("\n") 或硬件键盘）交给编辑器拆块；代码块里回车是换行；Shift+回车是软换行（hardBreak）。
 * - 行首退格、行尾 Delete 交给编辑器（与上一块合并等）。
 * - 输入法组字期间不替换文字（[isComposing]），组字结束通知编辑器应用推迟的远端改动。
 * - 远端协作者的光标画在文字上方（§9.5）。
 */
@SuppressLint("ViewConstructor")
class BlockEditText(context: Context) : EditText(context) {
    var host: LeafHost? = null
    var blockId: String = ""
    var leaf: Int = 0
    var code: Boolean = false
    /** 已经套用过的块版本与聚焦请求（AndroidView 的 update 用来判断要不要重新设置内容 / 焦点）。 */
    var appliedRev = -1
    var appliedNonce = -1L
    var appliedTheme: SpanTheme? = null

    var carets: List<RemoteCaret> = emptyList()
        set(v) {
            if (field == v) return
            field = v
            invalidate()
        }

    /** 程序设置内容期间不回调 onEdited。 */
    private var suppress = 0
    private var pendingStart = 0
    private var pendingRemoved = 0
    private var pendingInserted = ""
    private var beforeContent: RichText = RichText("")
    private var wasComposing = false
    private var consumedDown = false
    private val caretPaint = Paint(Paint.ANTI_ALIAS_FLAG)
    private val labelPaint = Paint(Paint.ANTI_ALIAS_FLAG)

    init {
        background = null
        setPadding(0, 0, 0, 0)
        inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_FLAG_MULTI_LINE or InputType.TYPE_TEXT_FLAG_CAP_SENTENCES
        imeOptions = EditorInfo.IME_FLAG_NO_ENTER_ACTION or EditorInfo.IME_FLAG_NO_FULLSCREEN
        isSingleLine = false
        setHorizontallyScrolling(false)
        addTextChangedListener(object : TextWatcher {
            override fun beforeTextChanged(s: CharSequence?, start: Int, count: Int, after: Int) {
                if (suppress > 0 || s !is android.text.Spanned) return
                beforeContent = SpanCodec.fromSpanned(s)
            }

            override fun onTextChanged(s: CharSequence?, start: Int, before: Int, count: Int) {
                if (suppress > 0) return
                pendingStart = start
                pendingRemoved = before
                pendingInserted = s?.subSequence(start, start + count)?.toString() ?: ""
            }

            override fun afterTextChanged(s: Editable?) {
                if (suppress > 0) return
                host?.onEdited(this@BlockEditText, pendingStart, pendingRemoved, pendingInserted, beforeContent)
                val composing = isComposing
                if (wasComposing && !composing) host?.onComposingEnd(this@BlockEditText)
                wasComposing = composing
            }
        })
        setOnFocusChangeListener { _, f -> host?.onFocus(this, f) }
    }

    private val baseKeyListener = keyListener
    private val baseInputType = inputType
    private var editableState: Boolean? = null

    /** 切换可编辑 / 只读（只读时仍可选中复制）。只在状态变化时改，避免每次重组都重置输入法。 */
    fun applyEditable(editable: Boolean) {
        if (editableState == editable) return
        editableState = editable
        if (editable) {
            setTextIsSelectable(false)
            keyListener = baseKeyListener
            inputType = baseInputType
            isFocusable = true
            isFocusableInTouchMode = true
            isCursorVisible = true
        } else {
            keyListener = null
            setTextIsSelectable(true)
        }
        showSoftInputOnFocus = editable
    }

    val isComposing: Boolean
        get() {
            val t = text ?: return false
            return BaseInputConnection.getComposingSpanStart(t) >= 0
        }

    /** 当前内容（读 Span）。 */
    fun content(): RichText = text?.let { SpanCodec.fromSpanned(it) } ?: RichText("")

    /** 替换全部内容（命令结果、远端改动、撤销），尽量保持光标。 */
    fun setContent(sp: Spannable, selStart: Int? = null, selEnd: Int? = null) {
        suppress++
        try {
            val keepSel = selStart ?: selectionStart
            val keepEnd = selEnd ?: selectionEnd
            setText(sp, BufferType.EDITABLE)
            val len = text?.length ?: 0
            if (hasFocus() || selStart != null) setSelection(keepSel.coerceIn(0, len), keepEnd.coerceIn(0, len))
        } finally {
            suppress--
        }
    }

    /** 在不触发编辑回调的情况下改 Span（例如语法着色、切换格式后再统一上报）。 */
    fun quietly(block: (Editable) -> Unit) {
        suppress++
        try {
            text?.let(block)
        } finally {
            suppress--
        }
    }

    fun setSelectionQuiet(a: Int, b: Int = a) {
        suppress++
        try {
            val len = text?.length ?: 0
            setSelection(a.coerceIn(0, len), b.coerceIn(0, len))
        } finally {
            suppress--
        }
    }

    override fun onSelectionChanged(selStart: Int, selEnd: Int) {
        super.onSelectionChanged(selStart, selEnd)
        if (suppress == 0) host?.onSelection(this, selStart, selEnd)
    }

    override fun onCreateInputConnection(outAttrs: EditorInfo): InputConnection? {
        val ic = super.onCreateInputConnection(outAttrs) ?: return null
        outAttrs.imeOptions = outAttrs.imeOptions or EditorInfo.IME_FLAG_NO_ENTER_ACTION
        return object : InputConnectionWrapper(ic, true) {
            override fun commitText(text: CharSequence?, newCursorPosition: Int): Boolean {
                val t = text?.toString() ?: return super.commitText(text, newCursorPosition)
                if (!code && t.contains('\n')) {
                    val before = t.substringBefore('\n')
                    if (before.isNotEmpty()) super.commitText(before, newCursorPosition) else super.finishComposingText()
                    host?.onEnter(this@BlockEditText)
                    return true
                }
                return super.commitText(text, newCursorPosition)
            }

            override fun deleteSurroundingText(beforeLength: Int, afterLength: Int): Boolean {
                if (beforeLength > 0 && afterLength == 0 && selectionStart == 0 && selectionEnd == 0) {
                    host?.onBackspaceAtStart(this@BlockEditText)
                    return true
                }
                return super.deleteSurroundingText(beforeLength, afterLength)
            }

            override fun sendKeyEvent(event: KeyEvent): Boolean {
                if (event.action == KeyEvent.ACTION_DOWN && handleKey(event.keyCode, event)) return true
                if (event.action == KeyEvent.ACTION_UP && consumedDown &&
                    (event.keyCode == KeyEvent.KEYCODE_ENTER || event.keyCode == KeyEvent.KEYCODE_DEL)
                ) {
                    consumedDown = false
                    return true
                }
                return super.sendKeyEvent(event)
            }

            override fun finishComposingText(): Boolean {
                val r = super.finishComposingText()
                if (wasComposing) {
                    wasComposing = false
                    host?.onComposingEnd(this@BlockEditText)
                }
                return r
            }
        }
    }

    private fun handleKey(keyCode: Int, event: KeyEvent): Boolean {
        val h = host ?: return false
        when (keyCode) {
            KeyEvent.KEYCODE_ENTER, KeyEvent.KEYCODE_NUMPAD_ENTER -> {
                if (code && !event.isCtrlPressed) return false
                consumedDown = true
                if (event.isShiftPressed) h.onSoftBreak(this) else h.onEnter(this)
                return true
            }
            KeyEvent.KEYCODE_DEL -> if (selectionStart == 0 && selectionEnd == 0) {
                consumedDown = true
                h.onBackspaceAtStart(this)
                return true
            }
            KeyEvent.KEYCODE_FORWARD_DEL -> if (selectionStart == selectionEnd && selectionEnd == (text?.length ?: 0)) {
                h.onDeleteAtEnd(this)
                return true
            }
            KeyEvent.KEYCODE_TAB -> {
                h.onTab(this, event.isShiftPressed)
                return true
            }
            KeyEvent.KEYCODE_DPAD_UP -> {
                val l = layout
                if (l != null && l.getLineForOffset(selectionStart) == 0) {
                    h.onArrow(this, true)
                    return true
                }
            }
            KeyEvent.KEYCODE_DPAD_DOWN -> {
                val l = layout
                if (l != null && l.getLineForOffset(selectionEnd) == l.lineCount - 1) {
                    h.onArrow(this, false)
                    return true
                }
            }
        }
        if (event.isCtrlPressed || event.isMetaPressed) return h.onShortcut(this, keyCode, event.isShiftPressed)
        return false
    }

    override fun onKeyDown(keyCode: Int, event: KeyEvent): Boolean {
        if (handleKey(keyCode, event)) return true
        return super.onKeyDown(keyCode, event)
    }

    override fun onKeyUp(keyCode: Int, event: KeyEvent): Boolean {
        if (consumedDown && (keyCode == KeyEvent.KEYCODE_ENTER || keyCode == KeyEvent.KEYCODE_DEL)) {
            consumedDown = false
            return true
        }
        return super.onKeyUp(keyCode, event)
    }

    override fun onTextContextMenuItem(id: Int): Boolean {
        if (id == android.R.id.paste || id == android.R.id.pasteAsPlainText) {
            val cm = context.getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager
            val item = cm.primaryClip?.getItemAt(0)
            if (item != null) {
                val html = if (id == android.R.id.paste) item.htmlText else null
                val t = item.coerceToText(context)?.toString() ?: ""
                if (t.isNotEmpty() || html != null) {
                    host?.onPaste(this, t, html)
                    return true
                }
            }
        }
        return super.onTextContextMenuItem(id)
    }

    override fun onDraw(canvas: Canvas) {
        super.onDraw(canvas)
        val l = layout ?: return
        if (carets.isEmpty()) return
        val len = text?.length ?: 0
        val d = resources.displayMetrics.density
        for (c in carets) {
            val a = c.anchor.coerceIn(0, len)
            val b = c.head.coerceIn(0, len)
            if (a != b) {
                caretPaint.color = (c.color and 0x00FFFFFF) or 0x33000000
                val path = android.graphics.Path()
                l.getSelectionPath(minOf(a, b), maxOf(a, b), path)
                canvas.save()
                canvas.translate(totalPaddingLeft.toFloat(), totalPaddingTop.toFloat())
                canvas.drawPath(path, caretPaint)
                canvas.restore()
            }
            val line = l.getLineForOffset(b)
            val x = l.getPrimaryHorizontal(b) + totalPaddingLeft
            val top = l.getLineTop(line).toFloat() + totalPaddingTop
            val bottom = l.getLineBottom(line).toFloat() + totalPaddingTop
            caretPaint.color = c.color
            canvas.drawRect(x - d, top, x + d, bottom, caretPaint)
            labelPaint.textSize = 10 * d
            labelPaint.color = 0xFFFFFFFF.toInt()
            val tw = labelPaint.measureText(c.name)
            val ly = maxOf(0f, top - 13 * d)
            canvas.drawRoundRect(x, ly, x + tw + 6 * d, ly + 13 * d, 2 * d, 2 * d, caretPaint)
            canvas.drawText(c.name, x + 3 * d, ly + 10 * d, labelPaint)
        }
    }

    /** 光标所在的水平位置（上下方向键跨块时对齐用）。 */
    fun caretX(): Float = layout?.getPrimaryHorizontal(selectionStart) ?: 0f

    fun offsetForX(x: Float, last: Boolean): Int {
        val l = layout ?: return 0
        return l.getOffsetForHorizontal(if (last) l.lineCount - 1 else 0, x)
    }
}
