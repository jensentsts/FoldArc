//! One reusable buffer per query, no cache proportional to the directory.
//! See src/phonetic/generate.py for the shared offline table format.
const TABLE: &[u8] = include_bytes!("../../../src/phonetic/han.bin");

fn syllable(c: char, before: char, after: char) -> &'static str {
    match c {
        '重' if "庆慶新复複叠启啟建命装排试做组".contains(after) => "chong",
        '长' | '長' if "沙春安江城期度短途久征三方线".contains(after) => "chang",
        '行' if "银銀同各本分总支".contains(before) || "业業号数列情距".contains(after) => {
            "hang"
        }
        '乐' | '樂' if "音声交民管弦器".contains(before) || "器谱团队章".contains(after) => {
            "yue"
        }
        '厦' | '廈' if matches!(after, '门' | '門') => "xia",
        '藏' if before == '西' || after == '族' => "zang",
        '调' | '調' if "整试节优音解".contains(after) => "tiao",
        '还' | '還' if "款原书债车贷".contains(after) => "huan",
        '\u{3400}'..='\u{9fff}' => {
            let i = 2 * (c as usize - 0x3400);
            let offset =
                2 * (0xa000 - 0x3400) + u16::from_le_bytes([TABLE[i], TABLE[i + 1]]) as usize;
            let tail = &TABLE[offset..];
            std::str::from_utf8(&tail[..tail.iter().position(|&b| b == 0).unwrap()]).unwrap()
        }
        _ => "",
    }
}

pub fn eligible(text: &str, explicit: bool) -> bool {
    let mut letters = 0;
    for b in text.bytes() {
        if b.is_ascii_lowercase() {
            letters += 1
        } else if !b.is_ascii_digit() {
            return false;
        }
    }
    letters >= 2 || explicit && letters > 0
}

#[derive(Clone, Default)]
pub struct Scratch {
    full: String,
    initials: String,
    // Cumulative syllable ends and Chinese character counts. Byte ranges
    // in the source are needed only for the rows that are actually shown.
    ends: Vec<usize>,
    han: Vec<usize>,
    source: Vec<(usize, usize)>,
}

impl Scratch {
    pub fn matches(&mut self, name: &str, needle: &str) -> bool {
        self.visit(name, needle, None)
    }
    pub fn visit(
        &mut self,
        name: &str,
        needle: &str,
        mut mark: Option<&mut dyn FnMut(usize, usize)>,
    ) -> bool {
        if name.is_ascii() || needle.is_empty() {
            return false;
        }
        self.full.clear();
        self.initials.clear();
        self.ends.clear();
        self.han.clear();
        self.source.clear();
        let mut prev = '\0';
        let mut count = 0;
        let mut chars = name.char_indices().peekable();
        while let Some((start, c)) = chars.next() {
            let part = syllable(c, prev, chars.peek().map_or('\0', |(_, x)| *x));
            prev = c;
            if !part.is_empty() {
                count += 1;
                self.full.push_str(part);
                self.initials.push(part.as_bytes()[0] as char);
            } else if matches!(c, '-' | '_' | ' ') {
                continue;
            } else {
                let b = if c.is_ascii() {
                    c.to_ascii_lowercase()
                } else {
                    '\0'
                };
                self.full.push(b);
                self.initials.push(b);
            }
            self.ends.push(self.full.len());
            self.han.push(count);
            if mark.is_some() {
                self.source.push((start, start + c.len_utf8()));
            }
        }
        if count == 0 {
            return false;
        }
        let boundary = |n| {
            if n == 0 {
                Some(0)
            } else {
                self.ends.binary_search(&n).ok().map(|k| k + 1)
            }
        };
        let mut found = false;
        for (full, data) in [(false, &self.initials), (true, &self.full)] {
            let mut from = 0;
            while let Some(delta) = data[from..].find(needle) {
                let pos = from + delta;
                from = pos + 1;
                let end = pos + needle.len();
                // A substring of an unrelated syllable (e.g. ai in zai)
                // isn't a pinyin match. Neither is an ASCII-only run.
                let (a, b) = if full {
                    let (Some(a), Some(b)) = (boundary(pos), boundary(end)) else {
                        continue;
                    };
                    (a, b)
                } else {
                    (pos, end)
                };
                if self.han[b - 1] == if a == 0 { 0 } else { self.han[a - 1] } {
                    continue;
                }
                let Some(visit) = mark.as_mut() else {
                    return true;
                };
                found = true;
                for &(start, stop) in &self.source[a..b] {
                    visit(start, stop);
                }
                from = end;
            }
        }
        found
    }
}
