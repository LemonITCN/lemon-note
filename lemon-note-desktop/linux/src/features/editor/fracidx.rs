//! 分数索引（spec §5.1，与网页版 lib/fracidx.ts 同算法，rocicorp/fractional-indexing）：块位置 `position`。

const DIGITS: &[u8] = b"0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz";

fn di(c: u8) -> usize {
    DIGITS.iter().position(|&d| d == c).unwrap_or(0)
}

fn midpoint(a: &str, b: Option<&str>) -> String {
    let ab = a.as_bytes();
    if let Some(b) = b {
        let bb = b.as_bytes();
        let mut n = 0;
        while n < bb.len() && *ab.get(n).unwrap_or(&b'0') == bb[n] {
            n += 1;
        }
        if n > 0 {
            return format!("{}{}", &b[..n], midpoint(a.get(n..).unwrap_or(""), Some(&b[n..])));
        }
    }
    let da = if ab.is_empty() { 0 } else { di(ab[0]) };
    let db = match b {
        Some(b) if !b.is_empty() => di(b.as_bytes()[0]),
        _ => DIGITS.len(),
    };
    if db > da + 1 {
        return (DIGITS[((da + db) as f64 * 0.5).round() as usize] as char).to_string();
    }
    if let Some(b) = b {
        if b.len() > 1 {
            return b[..1].to_string();
        }
    }
    format!("{}{}", DIGITS[da] as char, midpoint(a.get(1..).unwrap_or(""), None))
}

fn int_len(h: u8) -> usize {
    match h {
        b'a'..=b'z' => (h - b'a') as usize + 2,
        b'A'..=b'Z' => (b'Z' - h) as usize + 2,
        _ => 2,
    }
}

fn int_part(k: &str) -> &str {
    let l = int_len(k.as_bytes()[0]).min(k.len());
    &k[..l]
}

fn increment(x: &str) -> Option<String> {
    let mut b: Vec<u8> = x.as_bytes().to_vec();
    let head = b[0];
    let mut carry = true;
    let mut i = b.len() - 1;
    while carry && i >= 1 {
        let d = di(b[i]) + 1;
        if d == DIGITS.len() {
            b[i] = b'0';
        } else {
            b[i] = DIGITS[d];
            carry = false;
        }
        i -= 1;
    }
    let digs = &b[1..];
    if carry {
        if head == b'Z' {
            return Some("a0".into());
        }
        if head == b'z' {
            return None;
        }
        let h = head + 1;
        let mut d: Vec<u8> = digs.to_vec();
        if h > b'a' {
            d.push(b'0');
        } else {
            d.pop();
        }
        return Some(format!("{}{}", h as char, String::from_utf8_lossy(&d)));
    }
    Some(String::from_utf8_lossy(&b).to_string())
}

fn decrement(x: &str) -> Option<String> {
    let mut b: Vec<u8> = x.as_bytes().to_vec();
    let head = b[0];
    let mut borrow = true;
    let mut i = b.len() - 1;
    while borrow && i >= 1 {
        let d = di(b[i]) as i32 - 1;
        if d == -1 {
            b[i] = *DIGITS.last().unwrap();
        } else {
            b[i] = DIGITS[d as usize];
            borrow = false;
        }
        i -= 1;
    }
    if borrow {
        if head == b'a' {
            return Some(format!("Z{}", *DIGITS.last().unwrap() as char));
        }
        if head == b'A' {
            return None;
        }
        let h = head - 1;
        let mut d: Vec<u8> = b[1..].to_vec();
        if h < b'Z' {
            d.push(*DIGITS.last().unwrap());
        } else {
            d.pop();
        }
        return Some(format!("{}{}", h as char, String::from_utf8_lossy(&d)));
    }
    Some(String::from_utf8_lossy(&b).to_string())
}

/// 严格位于 a 与 b 之间的键；None 表示开头 / 结尾。出错时退回在 a 之后。
pub fn between(a: Option<&str>, b: Option<&str>) -> String {
    let a = a.filter(|s| !s.is_empty());
    let b = b.filter(|s| !s.is_empty());
    let smallest = format!("A{}", "0".repeat(26));
    match (a, b) {
        (None, None) => "a0".into(),
        (None, Some(b)) => {
            let ib = int_part(b);
            let fb = &b[ib.len()..];
            if ib == smallest {
                return format!("{ib}{}", midpoint("", Some(fb)));
            }
            if ib.len() < b.len() {
                return ib.to_string();
            }
            decrement(ib).unwrap_or_else(|| format!("{ib}{}", midpoint("", Some(fb))))
        }
        (Some(a), None) => {
            let ia = int_part(a);
            let fa = &a[ia.len()..];
            increment(ia).unwrap_or_else(|| format!("{ia}{}", midpoint(fa, None)))
        }
        (Some(a), Some(b)) => {
            if a >= b {
                return between(Some(a), None);
            }
            let ia = int_part(a);
            let fa = &a[ia.len()..];
            let ib = int_part(b);
            let fb = &b[ib.len()..];
            if ia == ib {
                return format!("{ia}{}", midpoint(fa, Some(fb)));
            }
            match increment(ia) {
                Some(i) if i.as_str() < b => i,
                _ => format!("{ia}{}", midpoint(fa, None)),
            }
        }
    }
}

/// 最长严格递增子序列的下标。
pub fn lis(a: &[String]) -> Vec<usize> {
    let mut tails: Vec<usize> = Vec::new();
    let mut prev = vec![usize::MAX; a.len()];
    for i in 0..a.len() {
        let (mut lo, mut hi) = (0, tails.len());
        while lo < hi {
            let mid = (lo + hi) / 2;
            if a[tails[mid]] < a[i] {
                lo = mid + 1;
            } else {
                hi = mid;
            }
        }
        prev[i] = if lo > 0 { tails[lo - 1] } else { usize::MAX };
        if lo == tails.len() {
            tails.push(i);
        } else {
            tails[lo] = i;
        }
    }
    let mut out = Vec::new();
    let mut k = tails.last().copied().unwrap_or(usize::MAX);
    while k != usize::MAX {
        out.push(k);
        k = prev[k];
    }
    out.reverse();
    out
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn order() {
        let a = between(None, None);
        let b = between(Some(&a), None);
        let m = between(Some(&a), Some(&b));
        assert!(a < m && m < b, "{a} {m} {b}");
        let z = between(None, Some(&a));
        assert!(z < a);
        let mut keys = vec![a.clone()];
        for _ in 0..200 {
            let k = between(Some(keys.last().unwrap()), None);
            keys.push(k);
        }
        for w in keys.windows(2) {
            assert!(w[0] < w[1]);
        }
        let mut lo = a.clone();
        let hi = b.clone();
        for _ in 0..50 {
            let k = between(Some(&lo), Some(&hi));
            assert!(lo < k && k < hi, "{lo} {k} {hi}");
            lo = k;
        }
        assert_eq!(lis(&["b".into(), "a".into(), "c".into()]), vec![1, 2]);
    }
}
