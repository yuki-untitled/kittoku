// Go の core（mac/bridge）を呼ぶ。要求も応答も JSON。
// 仕様: docs/spec/gui.md
import CKittoku
import Foundation

enum Bridge {
    /// 1 つの要求を送り、応答を返す。応答に "error" があれば、その文（いまの言語）を BridgeError で投げる。
    @discardableResult
    static func call(_ req: [String: Any]) throws -> [String: Any] {
        let data = try JSONSerialization.data(withJSONObject: req)
        let s = String(decoding: data, as: UTF8.self)
        let raw: [String: Any] = s.withCString { cs in
            let p = KittokuCall(UnsafeMutablePointer(mutating: cs))!
            defer { KittokuFree(p) }
            let d = Data(bytes: p, count: strlen(p))
            return (try? JSONSerialization.jsonObject(with: d)) as? [String: Any] ?? [:]
        }
        if let e = raw["error"] as? String {
            throw BridgeError(message: e)
        }
        return raw
    }

    /// 文言の一覧（いまの言語）。
    static func strings() -> [String: String] {
        let s = try? call(["op": "strings"])
        return (s as? [String: String]) ?? [:]
    }
}

struct BridgeError: LocalizedError {
    let message: String
    var errorDescription: String? { message }
}
