import Foundation
import Security

/// 设备令牌等密钥存钥匙串（§19：设备令牌存钥匙串）。核心在移动模式下不写 secrets/ 文件，
/// 而是发 `secrets.changed {key, value|null}` 事件，界面写进钥匙串；启动核心时把全部密钥放进配置交回去。
/// 可访问性：首次解锁后（后台刷新外箱时也能读），只在本机（不进 iCloud 钥匙串、不随备份迁移到别的设备）。
enum Keychain {
    static let service = "cn.lemonit.note.core"

    static func set(_ key: String, _ value: String?) {
        let base: [String: Any] = [kSecClass as String: kSecClassGenericPassword, kSecAttrService as String: service, kSecAttrAccount as String: key]
        guard let value else {
            SecItemDelete(base as CFDictionary)
            return
        }
        let data = Data(value.utf8)
        let attrs: [String: Any] = [kSecValueData as String: data, kSecAttrAccessible as String: kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly]
        let st = SecItemUpdate(base as CFDictionary, attrs as CFDictionary)
        if st == errSecItemNotFound {
            var add = base
            for (k, v) in attrs { add[k] = v }
            SecItemAdd(add as CFDictionary, nil)
        }
    }

    static func get(_ key: String) -> String? {
        let q: [String: Any] = [kSecClass as String: kSecClassGenericPassword, kSecAttrService as String: service, kSecAttrAccount as String: key,
                                kSecReturnData as String: true, kSecMatchLimit as String: kSecMatchLimitOne]
        var out: CFTypeRef?
        guard SecItemCopyMatching(q as CFDictionary, &out) == errSecSuccess, let d = out as? Data else { return nil }
        return String(data: d, encoding: .utf8)
    }

    /// 全部键值（启动核心时交给它）。
    static func all() -> [String: String] {
        let q: [String: Any] = [kSecClass as String: kSecClassGenericPassword, kSecAttrService as String: service,
                                kSecReturnAttributes as String: true, kSecReturnData as String: true, kSecMatchLimit as String: kSecMatchLimitAll]
        var out: CFTypeRef?
        guard SecItemCopyMatching(q as CFDictionary, &out) == errSecSuccess, let items = out as? [[String: Any]] else { return [:] }
        var m: [String: String] = [:]
        for it in items {
            if let k = it[kSecAttrAccount as String] as? String, let d = it[kSecValueData as String] as? Data, let v = String(data: d, encoding: .utf8) { m[k] = v }
        }
        return m
    }
}
