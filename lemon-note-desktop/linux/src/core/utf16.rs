//! UTF-16 偏移换算（docs/desktop.md §11、§12.6）：契约里的文本偏移一律是 UTF-16 码元，
//! GTK 的 GtkTextBuffer 用字符（Unicode 码点）偏移，Rust 字符串用字节偏移。
//! 行内节点（提及、行内公式）在缓冲区里是一个占位字符 U+FFFC，计 1 个码元（同 ProseMirror 的位置）。

/// 字符偏移 → UTF-16 偏移。
pub fn char_to_u16(s: &str, chars: usize) -> usize {
    s.chars().take(chars).map(|c| c.len_utf16()).sum()
}

/// UTF-16 偏移 → 字符偏移（落在代理对中间时取后一个字符）。
pub fn u16_to_char(s: &str, units: usize) -> usize {
    let mut u = 0;
    for (i, c) in s.chars().enumerate() {
        if u >= units {
            return i;
        }
        u += c.len_utf16();
    }
    s.chars().count()
}

/// UTF-16 偏移 → 字节偏移。
pub fn u16_to_byte(s: &str, units: usize) -> usize {
    let mut u = 0;
    for (i, c) in s.char_indices() {
        if u >= units {
            return i;
        }
        u += c.len_utf16();
    }
    s.len()
}

pub fn len16(s: &str) -> usize {
    s.chars().map(|c| c.len_utf16()).sum()
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn roundtrip() {
        let s = "a中😀b";
        assert_eq!(char_to_u16(s, 3), 4);
        assert_eq!(u16_to_char(s, 4), 3);
        assert_eq!(u16_to_char(s, 3), 3);
        assert_eq!(u16_to_byte(s, 2), 4);
        assert_eq!(len16(s), 5);
    }
}
