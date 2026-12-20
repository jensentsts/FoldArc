use std::cmp::Ordering;

// Match FoldArc's byte order, not the host locale. Only ASCII letters
// ignore case in the first pass. Numeric runs never go through an integer.
#[inline]
pub fn natural(left: &[u8], right: &[u8]) -> Ordering {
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
#[derive(Clone)]
struct Needle {
    needle: String,
    literal: bool,
    scratch: String,
}

pub(crate) fn lowercase(s: &str, out: &mut String) {
    out.clear();
    if s.is_ascii() {
        out.push_str(s);
        out.make_ascii_lowercase();
    } else {
        out.extend(s.chars().map(|c| c.to_lowercase().next().unwrap_or(c)));
    }
}

impl Needle {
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
        if !self.literal || self.needle.is_empty() {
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

/// A reusable filter for catalog rows, archive paths and shelf records.
/// All terms must match. A negative term excludes matches in either field.
#[derive(Clone)]
pub struct Search {
    pattern: Option<regex::Regex>,
    terms: Vec<Term>,
    pub(crate) content: Vec<(String, bool)>,
    invalid: bool,
    sounds: crate::phonetic::Scratch,
}

#[derive(Clone)]
struct Term {
    needle: Needle,
    exclude: bool,
    path: bool,
    phonetic: bool,
    mode: Mode,
}
#[derive(Clone)]
enum Mode {
    Contains,
    Wildcard,
    Pinyin,
    Range(Option<crate::search_filter::Bounds>),
    Content,
    Extension(Vec<String>),
    Directory(bool),
}

impl Search {
    pub fn new(query: &str) -> Self {
        // Keep spaces, quotes and backslashes intact in filename expressions.
        if let Some(raw) = query.strip_prefix("re:") {
            let pattern = if raw.is_empty() || raw.len() > 4096 {
                None
            } else {
                regex::RegexBuilder::new(raw)
                    .case_insensitive(true)
                    .size_limit(4 * 1024 * 1024)
                    .build()
                    .ok()
            };
            return Self {
                invalid: pattern.is_none(),
                pattern,
                terms: Vec::new(),
                content: Vec::new(),
                sounds: Default::default(),
            };
        }
        let mut terms = Vec::new();
        let mut word = String::new();
        let (mut quoted, mut phrase) = (false, false);
        for ch in query.chars() {
            if ch == '"' {
                if !quoted && word.is_empty() {
                    phrase = true;
                }
                quoted = !quoted;
            } else if !quoted && ch.is_whitespace() {
                if !word.is_empty() {
                    terms.push(Term::new(&word, phrase));
                }
                word.clear();
                phrase = false;
            } else {
                word.push(ch);
            }
        }
        if !word.is_empty() {
            terms.push(Term::new(&word, phrase));
        }
        let mut content = Vec::new();
        let mut invalid = false;
        terms.retain(|term| {
            invalid |= term.needle.needle.is_empty()
                || matches!(term.mode, Mode::Range(None))
                || matches!(term.mode, Mode::Pinyin) && !term.phonetic;
            if matches!(term.mode, Mode::Content) {
                content.push((term.needle.needle.clone(), term.exclude));
                false
            } else {
                true
            }
        });
        Self {
            pattern: None,
            terms,
            content,
            invalid,
            sounds: Default::default(),
        }
    }
    /// Start/length pairs for DirectWrite. Only visible rows are marked.
    /// Folded text can differ in byte length, so map every match back to the
    /// original scalar before converting it to a UTF-16 offset.
    pub fn highlights(&mut self, text: &str, path: bool) -> Vec<usize> {
        if text.is_empty() || self.invalid || path && !self.uses_path() {
            return vec![];
        }
        let mut folded = String::new();
        let mut source = Vec::new();
        let mut bits = vec![false; text.len()];
        if let Some(pattern) = &self.pattern {
            for hit in pattern.find_iter(text) {
                bits[hit.range()].fill(true);
            }
        }
        let mut literal = |needle: &str, bits: &mut [bool]| {
            if needle.is_empty() {
                return false;
            }
            if source.is_empty() {
                for (i, c) in text.char_indices() {
                    let c = if c == '\\' {
                        '/'
                    } else {
                        c.to_lowercase().next().unwrap_or(c)
                    };
                    source.extend(std::iter::repeat_n(i, c.len_utf8()));
                    folded.push(c);
                }
                source.push(text.len());
            }
            let mut hit = false;
            for (i, _) in folded.match_indices(needle) {
                bits[source[i]..source[i + needle.len()]].fill(true);
                hit = true;
            }
            hit
        };
        for term in &self.terms {
            if term.exclude || term.path != path {
                continue;
            }
            let needle = &term.needle.needle;
            match &term.mode {
                Mode::Extension(_) => {
                    if let Some(dot) = text.rfind('.') {
                        bits[dot + 1..].fill(true);
                    }
                }
                Mode::Wildcard => {
                    for frag in needle.split(['*', '?']) {
                        literal(frag, &mut bits);
                    }
                }
                Mode::Contains | Mode::Pinyin => {
                    if matches!(term.mode, Mode::Contains) && literal(needle, &mut bits) {
                        continue;
                    }
                    if term.phonetic {
                        self.sounds
                            .visit(text, needle, Some(&mut |a, b| bits[a..b].fill(true)));
                    }
                }
                _ => {}
            }
        }
        let mut spans = vec![];
        let mut start = None;
        let mut pos = 0;
        for (i, c) in text.char_indices() {
            if bits[i] {
                start.get_or_insert(pos);
            } else if let Some(a) = start.take() {
                spans.extend([a, pos - a]);
            }
            pos += c.len_utf16();
        }
        if let Some(a) = start {
            spans.extend([a, pos - a]);
        }
        spans
    }

    pub fn is_valid(&self) -> bool {
        !self.invalid
    }
    pub fn needs_content(&self) -> bool {
        !self.content.is_empty()
    }
    pub fn empty(&self) -> bool {
        self.pattern.is_none() && self.terms.is_empty() && self.content.is_empty()
    }
    pub(crate) fn relative_glob(&self) -> bool {
        self.terms.iter().any(|t| {
            t.path
                && matches!(t.mode, Mode::Wildcard)
                && !t.needle.needle.starts_with('/')
                && !t.needle.needle.contains(":/")
        })
    }
    pub fn uses_path(&self) -> bool {
        self.terms.iter().any(|t| t.path)
    }
    pub(crate) fn excludes(&self, name: &[u8]) -> bool {
        self.terms
            .iter()
            .any(|t| !t.exclude && matches!(t.mode, Mode::Contains) && t.needle.excludes(name))
    }
    #[cfg(test)]
    fn matches(&mut self, name: &str) -> bool {
        self.matches_item(name, "", "", false)
    }

    pub fn matches_item(&mut self, name: &str, path: &str, details: &str, directory: bool) -> bool {
        self.matches_entry(name, path, details, directory, None, None)
    }
    pub fn matches_entry(
        &mut self,
        name: &str,
        path: &str,
        details: &str,
        directory: bool,
        size: Option<u64>,
        modified: Option<u64>,
    ) -> bool {
        !self.needs_content() && self.candidate(name, path, details, directory, size, modified)
    }
    pub(crate) fn candidate(
        &mut self,
        name: &str,
        path: &str,
        details: &str,
        directory: bool,
        size: Option<u64>,
        modified: Option<u64>,
    ) -> bool {
        if self.invalid || directory && self.needs_content() {
            return false;
        }
        if let Some(pattern) = &self.pattern {
            return pattern.is_match(name);
        }
        self.terms.iter_mut().all(|term| {
            let value = if term.path && !path.is_empty() {
                path
            } else {
                name
            };
            let hit = match &term.mode {
                Mode::Contains => {
                    term.needle.matches(value)
                        || !details.is_empty() && term.needle.matches(details)
                        || term.phonetic && self.sounds.matches(name, &term.needle.needle)
                }
                Mode::Pinyin => self.sounds.matches(name, &term.needle.needle),
                Mode::Content | Mode::Range(None) => return false,
                Mode::Range(Some(b)) => {
                    let Some(n) = (if b.date {
                        modified
                    } else if directory {
                        None
                    } else {
                        size
                    }) else {
                        return false;
                    };
                    n >= b.lo && n <= b.hi
                }
                Mode::Wildcard => wildcard(&term.needle.needle, value),
                Mode::Directory(dir) => directory == *dir,
                Mode::Extension(exts) => {
                    !directory
                        && name.rsplit_once('.').is_some_and(|(_, ext)| {
                            lowercase(ext, &mut term.needle.scratch);
                            exts.contains(&term.needle.scratch)
                        })
                }
            };
            hit != term.exclude
        })
    }
}
impl Term {
    fn new(raw: &str, phrase: bool) -> Self {
        let exclude = !phrase && raw.len() > 1 && raw.starts_with('-');
        let raw = if exclude { &raw[1..] } else { raw };
        let mut raw = if phrase {
            raw.to_owned()
        } else {
            raw.replacen('：', ":", 1)
        };
        let mut path = false;
        let mut special = None;
        if !phrase && let Some((prefix, value)) = raw.split_once(':') {
            let key = prefix.to_ascii_lowercase();
            match key.as_str() {
                "content" | "text" | "内容" | "正文" => {
                    special = Some(Mode::Content);
                    raw = value.to_owned();
                }
                "size" | "大小" | "date" | "mtime" | "modified" | "日期" | "修改日期" => {
                    special = Some(Mode::Range(crate::search_filter::Bounds::parse(
                        &value.to_ascii_lowercase(),
                        !matches!(key.as_str(), "size" | "大小"),
                    )));
                }
                "py" | "拼音" => {
                    special = Some(Mode::Pinyin);
                    raw = value.to_owned();
                }
                "path" | "路径" => {
                    path = true;
                    raw = value.to_owned();
                }
                "name" | "名称" => {
                    raw = value.to_owned();
                }
                _ => {}
            }
        }
        if !matches!(special, Some(Mode::Content)) {
            raw = raw.replace('\\', "/");
        }
        path |= raw.contains('/');
        let needle = Needle::new(&raw);
        let mode = if let Some(m) = special {
            m
        } else if phrase {
            Mode::Contains
        } else {
            match needle.needle.as_str() {
                "type:folder" | "类型:文件夹" | "类型:目录" => Mode::Directory(true),
                "type:file" | "类型:文件" => Mode::Directory(false),
                term if term.starts_with("ext:") || term.starts_with("扩展名:") => {
                    let exts: Vec<_> = term
                        .split_once(':')
                        .unwrap()
                        .1
                        .split([',', '，', ';'])
                        .map(|ext| ext.strip_prefix('.').unwrap_or(ext))
                        .filter(|ext| !ext.is_empty())
                        .map(str::to_owned)
                        .collect();
                    if exts.is_empty() {
                        Mode::Contains
                    } else {
                        Mode::Extension(exts)
                    }
                }
                term if term.contains(['*', '?']) => Mode::Wildcard,
                _ => Mode::Contains,
            }
        };
        Self {
            exclude,
            path,
            phonetic: !phrase
                && !path
                && crate::phonetic::eligible(&needle.needle, matches!(mode, Mode::Pinyin)),
            needle,
            mode,
        }
    }
}

// Retry from the previous star without recursion. Advance only on char boundaries.
fn wildcard(mut pattern: &str, mut value: &str) -> bool {
    let mut retry = None;
    while let Some(ch) = value.chars().next() {
        if let Some(rest) = pattern.strip_prefix('*') {
            pattern = rest;
            retry = Some((rest, value));
        } else if let Some(p) = pattern.chars().next()
            && (p == '?' || ch.to_lowercase().next() == Some(p))
        {
            pattern = &pattern[p.len_utf8()..];
            value = &value[ch.len_utf8()..];
        } else if let Some((rest, tail)) = retry
            && let Some(skip) = tail.chars().next()
        {
            pattern = rest;
            value = &tail[skip.len_utf8()..];
            retry = Some((rest, value));
        } else {
            return false;
        }
    }
    pattern.trim_start_matches('*').is_empty()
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
    fn combined_search() {
        for (q, name, path, details, dir, want) in [
            (
                "年报 ext:pdf,xlsx -草稿",
                "2025年报.XLSX",
                "",
                "",
                false,
                true,
            ),
            (
                "年报 ext:pdf,xlsx -草稿",
                "草稿-年报.pdf",
                "",
                "",
                false,
                false,
            ),
            ("txt -临时", "收件.TXT", "", "临时文件", false, false),
            ("项目 北区", "第3项目.txt", "", "北区 2026-11", false, true),
            ("年度 计划", "计划2026 年度.md", "", "", false, true),
            ("\"年度 计划\"", "年度发展计划.csv", "", "", false, false),
            ("\"年度 计划\"", "2026 年度 计划.csv", "", "", false, true),
            ("\"年度 计", "2026 年度 计划.csv", "", "", false, true),
            ("\"-草稿\"", "-草稿-1.md", "", "", false, true),
            ("-\"第二 版\"", "报告 第二 版.xlsx", "", "", false, false),
            ("*.p?f", "中文.𠮷.PDF", "", "", false, true),
            ("*.p?f", "中文.pdf.bak", "", "", false, false),
            ("中?年报*.??", "中𠮷年报.MD", "", "", false, true),
            ("*.?*ab*c", "aaaa.ABCaaabc", "", "", false, true),
            ("\"a?b\"", "ab-c", "", "", false, false),
            (
                "材料\\2026\\*.pdf -作废",
                "报价.pdf",
                "材料/2026/报价.pdf",
                "",
                false,
                true,
            ),
            (
                "材料/ ext:pdf -作废",
                "报价.pdf",
                "材料/2026/报价.pdf",
                "",
                false,
                true,
            ),
            ("type:folder 计划", "年度计划", "", "", true, true),
            ("type:file", "资料", "", "", true, false),
            ("类型:文件夹", "计划", "", "", true, true),
            ("扩展名:.pdf，xlsx", "12.pdf", "", "", true, false),
            ("NTFS C:\\", "OS (C:)", "", "C:/ NTFS 本地磁盘", true, true),
            ("   ", "x", "", "", false, true),
        ] {
            assert_eq!(
                Search::new(q).matches_item(name, path, details, dir),
                want,
                "{q} on {name}"
            );
        }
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
