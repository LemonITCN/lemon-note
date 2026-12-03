import AppKit

// 临时占位：逐个替换成真实实现。

final class PageViewController: FlippedView, TabContent {
    let tab: TabItem
    init(tab: TabItem) { self.tab = tab; super.init(frame: .zero) }
    required init?(coder: NSCoder) { fatalError() }
    var pageID: String { tab.target }
    var titleText: String { tab.title }
    func saveState() {}
    func teardown() {}
    func focusContent() {}
    func flush() {}
    func reveal(block: String) {}
    func showFind(replace: Bool) {}
    func toggleBookmark() {}
    func copyLink() {}
    func showHistory() {}
    func showMoveTo() {}
    func duplicatePage() {}
    func toggleFlag(_ k: String) {}
    func trashPage() {}
    func showShare() {}
    func addPageToChat() {}
}

final class GraphTabView: FlippedView, TabContent {
    let tab: TabItem
    init(tab: TabItem) { self.tab = tab; super.init(frame: .zero) }
    required init?(coder: NSCoder) { fatalError() }
    func saveState() {}
    func teardown() {}
    func focusContent() {}
}

final class FilePreviewView: FlippedView, TabContent {
    let tab: TabItem
    init(tab: TabItem) { self.tab = tab; super.init(frame: .zero) }
    required init?(coder: NSCoder) { fatalError() }
    func saveState() {}
    func teardown() {}
    func focusContent() {}
}

final class WelcomeView: FlippedView, TabContent {
    let tab: TabItem
    init(tab: TabItem) { self.tab = tab; super.init(frame: .zero) }
    required init?(coder: NSCoder) { fatalError() }
    func saveState() {}
    func teardown() {}
    func focusContent() {}
}

final class RightPanel: ColorView {
    weak var main: MainWindowController?
    var current = "outline"
    func reset() {}
    func select(_ t: String) { current = t }
    func follow(page: String) {}
}

final class AgentPanel: ColorView {
    weak var main: MainWindowController?
    func workspaceChanged() {}
    func activate() {}
    func teardown() {}
    func addReference(_ r: JSON) {}
}

enum TaskCenter { static let shared = TC(); final class TC { func update(_ p: JSON, window: NSWindow?) {} } }
enum LoginSheet { static func show(ws: WorkspaceInfo, in w: NSWindow?) {} }
enum QuickSwitcher { static func show(in m: MainWindowController) {} }
enum CommandPalette { static func show(in m: MainWindowController) {} }
enum SearchPanel { static func show(in m: MainWindowController) {} }
enum Daily { static func open(date: Date, in m: MainWindowController) async {}; static func step(_ d: Int, in m: MainWindowController) async {} }
enum TemplatePicker { static func show(insertInto: PageViewController?, in m: MainWindowController) {} }
enum ExportSheet { static func show(page: String, title: String, in w: NSWindow?) {} }
enum ImportSheet { static func show(parent: String, in w: NSWindow?) {} }
enum AddServerSheet { static func show(in w: NSWindow?) {} }
enum TrashPopover { static func show(from: NSView, in m: MainWindowController) {} }
enum InboxPopover { static func show(from: NSView, in m: MainWindowController) {} }
enum MovePicker { static func show(page: String, in m: MainWindowController?) {} }
enum WorkspaceSwitcher { static func show(below: NSView, main: MainWindowController?) {} }
enum WorkspaceActions {
    static func openVault(path: String, window: NSWindow?) async {}
    static func pickAndOpenVault(window: NSWindow?) async {}
    static func newVault(window: NSWindow?) async {}
    static func importObsidian(window: NSWindow?) async {}
}
final class PreferencesWindowController { static func show(page: String) {} }
enum SelfTest {
    static func fail(_ s: String) {}
    static func run(outDir: String, window: MainWindowController) async {}
    static func screenshots(outDir: String, window: MainWindowController) async {}
}
final class PageEditorView: NSView {
    func headings() -> [(Int, String, String)] { [] }
    func contextItems(for v: LeafTextView) -> [NSMenuItem] { [] }
    func reveal(block: String, flash: Bool) {}
    @objc func copyAsMarkdown(_ s: Any?) {}
    @objc func findNext(_ s: Any?) {}
    @objc func findPrevious(_ s: Any?) {}
    @objc func moveBlockUp(_ s: Any?) {}
    @objc func moveBlockDown(_ s: Any?) {}
    @objc func duplicateBlocks(_ s: Any?) {}
}
enum MindmapFallback { static func edit(_ p: JSON) -> JSON { p["data"] } }
enum WhiteboardFallback { static func edit(_ p: JSON) -> JSON { ["data": p["data"]] }; static func hit(_ p: JSON) -> JSON { [:] } }
enum MindmapEditor { static func open(data: JSON, editable: Bool, in w: NSWindow?, _ done: @escaping (JSON) -> Void) {} }
enum WhiteboardEditor { static func open(data: JSON, title: String, editable: Bool, pageID: String, in w: NSWindow?, _ done: @escaping (JSON) -> Void) {} }
enum WhiteboardGeometry {
    static func bounds(_ els: [JSON]) -> CGRect? { nil }
    static func drawPreview(_ els: [JSON], in r: NSRect, ctx: CGContext) {}
}
final class DatabaseAtom: AtomBase { override func height(forWidth w: CGFloat) -> CGFloat { 40 } }
