//! Size bounds are binary bytes. Local date end points include the whole day.
use chrono::{Datelike, Days, Local, NaiveDate};

#[derive(Clone)]
pub struct Bounds {
    pub date: bool,
    pub lo: u64,
    pub hi: u64,
}
impl Bounds {
    pub fn parse(s: &str, date: bool) -> Option<Self> {
        let parse = |v: &str| {
            if date {
                date_span(v.trim(), Local::now().date_naive())
            } else {
                bytes(v.trim()).map(|n| (n, n))
            }
        };
        let (lo, hi) = if let Some((a, b)) = s.split_once("..") {
            if a.is_empty() && b.is_empty() {
                return None;
            }
            (
                if a.is_empty() { 0 } else { parse(a)?.0 },
                if b.is_empty() {
                    i64::MAX as u64
                } else {
                    parse(b)?.1
                },
            )
        } else {
            let op = [">=", "<=", ">", "<", "="]
                .into_iter()
                .find(|p| s.starts_with(p))
                .unwrap_or("");
            let (lo, hi) = parse(&s[op.len()..])?;
            match op {
                ">=" => (lo, i64::MAX as u64),
                "<=" => (0, hi),
                ">" => (hi.checked_add(1)?, i64::MAX as u64),
                "<" => (0, lo.checked_sub(1)?),
                _ => (lo, hi),
            }
        };
        (lo <= hi).then_some(Self { lo, hi, date })
    }
}
fn bytes(s: &str) -> Option<u64> {
    let n = s
        .bytes()
        .take_while(|b| b.is_ascii_digit() || *b == b'.')
        .count();
    let power = match s[n..].trim() {
        "" | "b" | "字节" => 0,
        "k" | "kb" | "kib" => 10,
        "m" | "mb" | "mib" => 20,
        "g" | "gb" | "gib" => 30,
        "t" | "tb" | "tib" => 40,
        _ => return None,
    };
    let x = s[..n].parse::<f64>().ok()? * (1u64 << power) as f64;
    (x < (1u64 << 63) as f64).then_some(x as u64)
}
fn date_span(s: &str, today: NaiveDate) -> Option<(u64, u64)> {
    let mut end = today;
    let start = match s {
        "today" | "今天" | "今日" => today,
        "yesterday" | "昨天" | "昨日" => {
            end = today.pred_opt()?;
            end
        }
        "week" | "本周" => {
            today.checked_sub_days(Days::new(today.weekday().num_days_from_monday() as u64))?
        }
        "month" | "本月" => today.with_day(1)?,
        _ => {
            if let Some(n) = s.strip_suffix('d').or_else(|| s.strip_suffix('天')) {
                let n = n.parse::<u64>().ok()?;
                if !(1..=36500).contains(&n) {
                    return None;
                }
                today.checked_sub_days(Days::new(n - 1))?
            } else {
                let d = NaiveDate::parse_from_str(&s.replace('/', "-"), "%Y-%m-%d").ok()?;
                if s.len() != 10 || d.year() < 1970 {
                    return None;
                }
                end = d;
                d
            }
        }
    };
    let midnight = |d: NaiveDate| {
        Some(
            d.and_hms_opt(0, 0, 0)?
                .and_local_timezone(Local)
                .earliest()?
                .timestamp()
                .max(0) as u64,
        )
    };
    Some((midnight(start)?, midnight(end.succ_opt()?)?.checked_sub(1)?))
}
