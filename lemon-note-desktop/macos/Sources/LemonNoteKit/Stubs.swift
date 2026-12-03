import AppKit

// 临时占位：逐个替换成真实实现。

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
    func pageLoaded(_ p: PageViewController) {}
    func contentChanged(_ p: PageViewController) {}
    func scrolled(_ p: PageViewController) {}
    func startComment(page: String, quote: String, block: String, _ done: @escaping (String) -> Void) {}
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
enum SearchPanel { static func show(in m: MainWindowController, query: String = "") {} }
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
enum MindmapFallback { static func edit(_ p: JSON) -> JSON { p["data"] } }
enum WhiteboardFallback { static func edit(_ p: JSON) -> JSON { ["data": p["data"]] }; static func hit(_ p: JSON) -> JSON { [:] } }
enum MindmapEditor { static func open(data: JSON, editable: Bool, in w: NSWindow?, _ done: @escaping (JSON) -> Void) {} }
enum WhiteboardEditor { static func open(data: JSON, title: String, editable: Bool, pageID: String, in w: NSWindow?, _ done: @escaping (JSON) -> Void) {} }
enum WhiteboardGeometry {
    static func bounds(_ els: [JSON]) -> CGRect? { nil }
    static func drawPreview(_ els: [JSON], in r: NSRect, ctx: CGContext) {}
}
final class DatabaseAtom: AtomBase { override func height(forWidth w: CGFloat) -> CGFloat { 40 } }

final class DatabaseView: FlippedView {
    var header: NSView?
    var contentX: CGFloat = 0
    var contentWidth: CGFloat = 0
    var headerHeight: CGFloat = 0
    var editable = false
    init(databaseID: String, editable: Bool, full: Bool) { super.init(frame: .zero) }
    required init?(coder: NSCoder) { fatalError() }
    func teardown() {}
}
final class RowPropsView: FlippedView {
    var onHeightChange: (() -> Void)?
    init(databaseID: String, rowID: String, editable: Bool) { super.init(frame: .zero) }
    required init?(coder: NSCoder) { fatalError() }
    func height(forWidth w: CGFloat) -> CGFloat { 0 }
    func teardown() {}
}
enum HistoryWindow { static func show(page: PageViewController) {} }
enum ShareSheet { static func show(pageID: String, title: String, role: String, in w: NSWindow?) {} }
