use std::cmp::Ordering;

// Match FoldArc's byte order, not the host locale. Only ASCII letters
// ignore case in the first pass. Numeric runs never go through an integer.
#[inline]
pub(crate) fn natural(left: &[u8], right: &[u8]) -> Ordering {
    // Scans and exports often share a long prefix. Never split a number
    // at a block boundary: "...19" must sort before "...101".
    let mut start = 0;
    let common = left.len().min(right.len());
    while start + 8 <= common && left[start..start + 8] == right[start..start + 8] {
        start += 8;
    }
    if start == common {
        return left.len().cmp(&right.len());
    }
    if start != 0 && (left[start].is_ascii_digit() || right[start].is_ascii_digit()) {
        while start != 0 && left[start - 1].is_ascii_digit() {
            start -= 1;
        }
    }
    let (mut a, mut b) = (&left[start..], &right[start..]);
    while let ([x, rest_a @ ..], [y, rest_b @ ..]) = (a, b) {
        if x.is_ascii_digit() && y.is_ascii_digit() {
            let (digits_a, next_a) = digits(a);
            let (digits_b, next_b) = digits(b);
            let order = if digits_a.len() == digits_b.len() {
                digits_a.cmp(digits_b)
            } else {
                let n = significant(digits_a);
                let m = significant(digits_b);
                n.len()
                    .cmp(&m.len())
                    .then_with(|| n.cmp(m))
                    .then_with(|| digits_a.len().cmp(&digits_b.len()))
            };
            if !order.is_eq() {
                return order;
            }
            (a, b) = (next_a, next_b);
        } else {
            if x != y {
                let order = x.to_ascii_lowercase().cmp(&y.to_ascii_lowercase());
                if !order.is_eq() {
                    return order;
                }
            }
            (a, b) = (rest_a, rest_b);
        }
    }
    left.len().cmp(&right.len()).then_with(|| left.cmp(right))
}

fn digits(s: &[u8]) -> (&[u8], &[u8]) {
    let end = s
        .iter()
        .position(|c| !c.is_ascii_digit())
        .unwrap_or(s.len());
    s.split_at(end)
}

fn significant(mut s: &[u8]) -> &[u8] {
    while let [b'0', rest @ ..] = s {
        s = rest;
    }
    s
}

pub(crate) fn extension(name: &[u8]) -> &[u8] {
    let Some(dot) = name.iter().rposition(|b| *b == b'.') else {
        return "文件".as_bytes();
    };
    let ext = &name[dot + 1..];
    if (1..=16).contains(&ext.len()) {
        ext
    } else {
        "文件".as_bytes()
    }
}

pub(crate) fn by_type(a: &[u8], b: &[u8]) -> Ordering {
    let (x, y) = (extension(a), extension(b));
    if x == y {
        return Ordering::Equal;
    }
    if !x.is_ascii() || !y.is_ascii() {
        let upper = |s: &[u8]| {
            String::from_utf8_lossy(s)
                .chars()
                .map(|c| c.to_uppercase().next().unwrap_or(c))
                .collect::<String>()
        };
        return upper(x).cmp(&upper(y));
    }
    x.iter()
        .map(u8::to_ascii_uppercase)
        .cmp(y.iter().map(u8::to_ascii_uppercase))
}

// Go uses simple, per-codepoint casing (including U+0130 and Greek sigma).
// Reuse a single buffer across the whole search, including long names.
pub(crate) struct Search {
    needle: String,
    literal: bool,
    scratch: String,
}

fn lowercase(s: &str, out: &mut String) {
    out.clear();
    if s.is_ascii() {
        out.push_str(s);
        out.make_ascii_lowercase();
    } else {
        out.extend(s.chars().map(|c| c.to_lowercase().next().unwrap_or(c)));
    }
}

impl Search {
    pub(crate) fn new(query: &str) -> Self {
        let mut needle = String::new();
        lowercase(query, &mut needle);
        let literal = needle
            .chars()
            .all(|c| (c.is_ascii() && !c.is_ascii_alphabetic()) || ('一'..='鿿').contains(&c));
        Self {
            needle,
            literal,
            scratch: String::new(),
        }
    }

    // A literal CJK or numeric search can reject most rows before decoding.
    // This is a necessary condition only. Bound the work for long patterns.
    pub(crate) fn excludes(&self, name: &[u8]) -> bool {
        if !self.literal {
            return false;
        }
        let needle = self.needle.as_bytes();
        if name.len() < needle.len() {
            return true;
        }
        if let Some(prefix) = needle.first_chunk::<4>() {
            return !name.windows(4).any(|w| w == prefix);
        }
        !name.contains(&needle[0])
    }

    pub(crate) fn matches(&mut self, name: &str) -> bool {
        if self.literal {
            return name.contains(&self.needle);
        }
        lowercase(name, &mut self.scratch);
        self.scratch.contains(&self.needle)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn numbers_and_case() {
        let ordered = [
            "0", "00", "2", "02", "10", "A2", "a2", "a02", "A10", "x002", "x100", "图片9", "图片10",
        ];
        for (i, a) in ordered.iter().enumerate() {
            for (j, b) in ordered.iter().enumerate() {
                assert_eq!(natural(a.as_bytes(), b.as_bytes()), i.cmp(&j));
            }
        }
        let zeros = "0".repeat(32_000);
        assert!(natural(format!("{zeros}2").as_bytes(), b"10").is_lt());
        assert!(natural(b"abc-00009", b"abc-000010").is_lt());
    }

    #[test]
    fn simple_case_search() {
        for (pattern, name) in [
            ("ΣΟΣ", "σοσ"),
            ("i.pdf", "İ.PDF"),
            ("k", "K"),
            ("体.中文.z", "主体.中文.Zip"),
            ("𐐨", "𐐀.txt"),
        ] {
            assert!(Search::new(pattern).matches(name));
        }
        assert!(!Search::new("ss").matches("ß"));
        assert!(!Search::new("??").matches("match"));
    }
}
