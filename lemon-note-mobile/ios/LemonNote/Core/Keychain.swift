import Foundation
import Security

/// 机密主钥存钥匙串（§19.2 统一做法）：宿主生成 32 字节随机主钥，每次启动经 configJSON 的 `secrets_key`（base64）交给核心，
/// 核心用它以 AES-256-GCM 加密 `secrets/secrets.json`（设备令牌、证书指纹、只存本机的模型密钥）。
/// 可访问性：首次解锁后（后台刷新外箱时也能读），只在本机（不进 iCloud 钥匙串、不随备份迁移到别的设备）；
/// 换机或重装后主钥变了，旧令牌解不开，服务器工作区回到 auth_required，重新登录即可。
enum Keychain {
    static let service = "cn.lemonit.note.core"
    static let secretsKeyAccount = "secrets_key"

    static func set(_ key: String, _ value: Data?) {
        let base: [String: Any] = [kSecClass as String: kSecClassGenericPassword, kSecAttrService as String: service, kSecAttrAccount as String: key]
        guard let value else {
            SecItemDelete(base as CFDictionary)
            return
        }
        let attrs: [String: Any] = [kSecValueData as String: value, kSecAttrAccessible as String: kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly]
        let st = SecItemUpdate(base as CFDictionary, attrs as CFDictionary)
        if st == errSecItemNotFound {
            var add = base
            for (k, v) in attrs { add[k] = v }
            SecItemAdd(add as CFDictionary, nil)
        }
    }

    static func get(_ key: String) -> Data? {
        let q: [String: Any] = [kSecClass as String: kSecClassGenericPassword, kSecAttrService as String: service, kSecAttrAccount as String: key,
                                kSecReturnData as String: true, kSecMatchLimit as String: kSecMatchLimitOne]
        var out: CFTypeRef?
        guard SecItemCopyMatching(q as CFDictionary, &out) == errSecSuccess, let d = out as? Data else { return nil }
        return d
    }

    /// 机密主钥（base64）；没有就生成并存入。钥匙串不可用时（极少见，例如设备首次解锁前）返回 nil，核心退回自己的做法。
    static func secretsKey() -> String? {
        if let d = get(secretsKeyAccount), d.count == 32 { return d.base64EncodedString() }
        var bytes = [UInt8](repeating: 0, count: 32)
        guard SecRandomCopyBytes(kSecRandomDefault, bytes.count, &bytes) == errSecSuccess else { return nil }
        let d = Data(bytes)
        set(secretsKeyAccount, d)
        // 写入后读回确认，写不进去时不交给核心（否则下次启动换了主钥，令牌全部失效）
        guard get(secretsKeyAccount) == d else { return nil }
        return d.base64EncodedString()
    }
}
