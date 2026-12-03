import AppKit

/// 系统菜单栏：Lemon Note、文件、编辑、格式、视图、前往、窗口、帮助。
/// 命令都来自 cmd.list（快捷键可在设置里改），编辑类走响应链（当前文本视图接住）。
enum MainMenu {
    static func build() -> NSMenu {
        let main = NSMenu()
        main.addItem(sub(tr("mac.menu.app"), appMenu()))
        main.addItem(sub(tr("mac.menu.file"), fileMenu()))
        main.addItem(sub(tr("mac.menu.edit"), editMenu()))
        main.addItem(sub(tr("mac.menu.format"), formatMenu()))
        main.addItem(sub(tr("mac.menu.view"), viewMenu()))
        main.addItem(sub(tr("mac.menu.go"), goMenu()))
        let win = windowMenu()
        main.addItem(sub(tr("mac.menu.window"), win))
        NSApp.windowsMenu = win
        let help = helpMenu()
        main.addItem(sub(tr("mac.menu.help"), help))
        NSApp.helpMenu = help
        return main
    }

    private static func sub(_ title: String, _ m: NSMenu) -> NSMenuItem {
        m.title = title
        let i = NSMenuItem(title: title, action: nil, keyEquivalent: "")
        i.submenu = m
        return i
    }

    private static func item(_ title: String, _ action: Selector?, _ key: String = "", _ mods: NSEvent.ModifierFlags = [.command], tag: Int = 0) -> NSMenuItem {
        let i = NSMenuItem(title: title, action: action, keyEquivalent: key)
        i.keyEquivalentModifierMask = mods
        i.tag = tag
        return i
    }

    private static func appMenu() -> NSMenu {
        let m = NSMenu()
        m.addItem(item(tr("mac.menu.about"), #selector(NSApplication.orderFrontStandardAboutPanel(_:))))
        m.addItem(item(tr("mac.menu.checkUpdate"), #selector(AppDelegate.checkForUpdates(_:))))
        m.addItem(.separator())
        m.addItem(commandItem("open_settings", title: tr("mac.menu.settings")))
        m.addItem(.separator())
        let services = NSMenu()
        m.addItem(sub(tr("mac.menu.services"), services))
        NSApp.servicesMenu = services
        m.addItem(.separator())
        m.addItem(item(tr("mac.menu.hide"), #selector(NSApplication.hide(_:)), "h"))
        m.addItem(item(tr("mac.menu.hideOthers"), #selector(NSApplication.hideOtherApplications(_:)), "h", [.command, .option]))
        m.addItem(item(tr("mac.menu.showAll"), #selector(NSApplication.unhideAllApplications(_:))))
        m.addItem(.separator())
        m.addItem(item(tr("mac.menu.quit"), #selector(NSApplication.terminate(_:)), "q"))
        return m
    }

    private static func fileMenu() -> NSMenu {
        let m = NSMenu()
        for id in ["new_page", "new_tab", "new_from_template"] { m.addItem(commandItem(id)) }
        m.addItem(.separator())
        for id in ["open_vault", "new_vault", "import_obsidian", "add_server"] { m.addItem(commandItem(id)) }
        let recent = NSMenu()
        recent.delegate = RecentVaultsMenu.shared
        m.addItem(sub(tr("mac.menu.recentVaults"), recent))
        m.addItem(.separator())
        for id in ["import", "export", "sync_now"] { m.addItem(commandItem(id)) }
        m.addItem(.separator())
        for id in ["close_tab", "reopen_tab"] { m.addItem(commandItem(id)) }
        m.addItem(item(tr("mac.menu.closeWindow"), #selector(NSWindow.performClose(_:)), "w", [.command, .shift]))
        return m
    }

    private static func editMenu() -> NSMenu {
        let m = NSMenu()
        m.addItem(item(tr("mac.menu.undo"), Selector(("undo:")), "z"))
        m.addItem(item(tr("mac.menu.redo"), Selector(("redo:")), "z", [.command, .shift]))
        m.addItem(.separator())
        m.addItem(item(tr("mac.menu.cut"), #selector(NSText.cut(_:)), "x"))
        m.addItem(item(tr("common.copy"), #selector(NSText.copy(_:)), "c"))
        m.addItem(item(tr("mac.menu.copyMarkdown"), #selector(PageEditorView.copyAsMarkdown(_:)), "c", [.command, .option]))
        m.addItem(item(tr("mac.menu.paste"), #selector(NSText.paste(_:)), "v"))
        m.addItem(item(tr("mac.menu.pastePlain"), #selector(NSTextView.pasteAsPlainText(_:)), "v", [.command, .shift, .option]))
        m.addItem(item(tr("common.delete"), #selector(NSText.delete(_:))))
        m.addItem(item(tr("mac.menu.selectAll"), #selector(NSText.selectAll(_:)), "a"))
        m.addItem(.separator())
        m.addItem(commandItem("find_in_page"))
        m.addItem(commandItem("replace_in_page"))
        m.addItem(item(tr("mac.menu.findNext"), #selector(PageEditorView.findNext(_:)), "g"))
        m.addItem(item(tr("mac.menu.findPrevious"), #selector(PageEditorView.findPrevious(_:)), "g", [.command, .shift]))
        m.addItem(.separator())
        let speech = NSMenu()
        speech.addItem(item(tr("mac.menu.startSpeaking"), #selector(NSTextView.startSpeaking(_:))))
        speech.addItem(item(tr("mac.menu.stopSpeaking"), #selector(NSTextView.stopSpeaking(_:))))
        m.addItem(sub(tr("mac.menu.speech"), speech))
        let spell = NSMenu()
        spell.addItem(item(tr("mac.menu.spelling"), #selector(NSText.showGuessPanel(_:)), ":"))
        spell.addItem(item(tr("mac.menu.checkSpelling"), #selector(NSText.checkSpelling(_:)), ";"))
        spell.addItem(item(tr("mac.menu.checkWhileTyping"), #selector(NSTextView.toggleContinuousSpellChecking(_:))))
        m.addItem(sub(tr("mac.menu.spellingGroup"), spell))
        return m
    }

    private static func formatMenu() -> NSMenu {
        let m = NSMenu()
        m.addItem(item(tr("editor.bold"), #selector(LeafTextView.lnBold(_:)), "b"))
        m.addItem(item(tr("editor.italic"), #selector(LeafTextView.lnItalic(_:)), "i"))
        m.addItem(item(tr("editor.underline"), #selector(LeafTextView.lnUnderline(_:)), "u"))
        m.addItem(item(tr("editor.strike"), #selector(LeafTextView.lnStrike(_:)), "s", [.command, .shift]))
        m.addItem(item(tr("editor.inlineCode"), #selector(LeafTextView.lnCode(_:)), "e"))
        m.addItem(item(tr("editor.inlineMath"), #selector(LeafTextView.lnMath(_:)), "e", [.command, .shift]))
        m.addItem(item(tr("editor.link"), #selector(LeafTextView.lnLink(_:)), "k"))
        m.addItem(item(tr("mac.editor.clearFormat"), #selector(LeafTextView.lnClear(_:)), "\\", [.command, .option]))
        m.addItem(.separator())
        let turn = NSMenu()
        for (k, key) in [("text", "0"), ("h1", "1"), ("h2", "2"), ("h3", "3"), ("todo", "4"), ("bullet", "5"), ("numbered", "6"), ("toggle", "7"), ("code", "8")] {
            let it = item(tr("editor." + (k == "text" ? "text" : k)), #selector(LeafTextView.lnTurnInto(_:)), key, [.command, .option])
            it.representedObject = k
            turn.addItem(it)
        }
        m.addItem(sub(tr("editor.turnInto"), turn))
        m.addItem(.separator())
        m.addItem(item(tr("mac.editor.indent"), #selector(LeafTextView.lnIndent(_:)), "]", [.command]))
        m.addItem(item(tr("mac.editor.outdent"), #selector(LeafTextView.lnOutdent(_:)), "[", [.command]))
        m.addItem(item(tr("mac.editor.moveUp"), #selector(PageEditorView.moveBlockUp(_:)), String(UnicodeScalar(NSUpArrowFunctionKey)!), [.command, .shift]))
        m.addItem(item(tr("mac.editor.moveDown"), #selector(PageEditorView.moveBlockDown(_:)), String(UnicodeScalar(NSDownArrowFunctionKey)!), [.command, .shift]))
        m.addItem(item(tr("editor.duplicateBlock"), #selector(PageEditorView.duplicateBlocks(_:)), "d"))
        return m
    }

    private static func viewMenu() -> NSMenu {
        let m = NSMenu()
        for id in ["toggle_sidebar", "toggle_right_panel", "toggle_agent"] { m.addItem(commandItem(id)) }
        m.addItem(.separator())
        for id in ["outline", "backlinks", "local_graph", "comments", "page_info"] { m.addItem(commandItem(id)) }
        m.addItem(.separator())
        for id in ["graph_view", "split_right", "split_down"] { m.addItem(commandItem(id)) }
        m.addItem(.separator())
        let ap = NSMenu()
        for (k, l) in [("system", "settings.themeSystem"), ("light", "settings.themeLight"), ("dark", "settings.themeDark")] {
            ap.addItem(menuItem(tr(l), checked: ClientSettings.shared.theme == k) { ClientSettings.shared.update(["theme": JSON(k)]); NSApp.mainMenu = MainMenu.build() })
        }
        m.addItem(sub(tr("settings.theme"), ap))
        m.addItem(item(tr("mac.menu.fullScreen"), #selector(NSWindow.toggleFullScreen(_:)), "f", [.command, .control]))
        return m
    }

    private static func goMenu() -> NSMenu {
        let m = NSMenu()
        for id in ["quick_switcher", "command_palette", "search"] { m.addItem(commandItem(id)) }
        m.addItem(.separator())
        for id in ["go_back", "go_forward"] { m.addItem(commandItem(id)) }
        m.addItem(.separator())
        for id in ["daily_today", "daily_prev", "daily_next"] { m.addItem(commandItem(id)) }
        m.addItem(.separator())
        for id in ["inbox", "trash"] { m.addItem(commandItem(id)) }
        return m
    }

    private static func windowMenu() -> NSMenu {
        let m = NSMenu()
        m.addItem(item(tr("mac.menu.minimize"), #selector(NSWindow.performMiniaturize(_:)), "m"))
        m.addItem(item(tr("mac.menu.zoom"), #selector(NSWindow.performZoom(_:))))
        m.addItem(.separator())
        for id in ["next_tab", "prev_tab", "pin_tab"] { m.addItem(commandItem(id)) }
        m.addItem(.separator())
        m.addItem(item(tr("mac.menu.showMain"), #selector(AppDelegate.showMainWindow(_:)), "0"))
        m.addItem(item(tr("mac.menu.bringAll"), #selector(NSApplication.arrangeInFront(_:))))
        return m
    }

    private static func helpMenu() -> NSMenu {
        let m = NSMenu()
        m.addItem(item(tr("mac.menu.helpSite"), #selector(AppDelegate.openHelp(_:))))
        m.addItem(item(tr("mac.menu.diagnostics"), #selector(AppDelegate.showDiagnostics(_:))))
        return m
    }
}

/// 「最近打开的仓库」子菜单。
final class RecentVaultsMenu: NSObject, NSMenuDelegate {
    static let shared = RecentVaultsMenu()
    func menuNeedsUpdate(_ menu: NSMenu) {
        menu.removeAllItems()
        let list = ClientSettings.shared.recentVaults
        for p in list {
            let it = menuItem((p as NSString).lastPathComponent, icon: "folder") { Task { await WorkspaceActions.openVault(path: p, window: LemonNoteApp.delegate?.main?.window) } }
            it.toolTip = p
            menu.addItem(it)
        }
        if list.isEmpty { menu.addItem(menuItem(tr("mac.common.empty"), enabled: false)) } else {
            menu.addItem(.separator())
            menu.addItem(menuItem(tr("mac.menu.clearRecent")) { ClientSettings.shared.update(["recent_vaults": []]) })
        }
    }
}
