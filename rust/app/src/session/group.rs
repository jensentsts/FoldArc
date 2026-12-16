//! Only group the tabs added by one batch. Never shuffle the user's
//! existing tabs or use their absolute paths to compare layouts.
use super::*;
use std::collections::HashSet;
fn shape(c: &Catalog) -> HashSet<String> {
    let mut root = ROOT;
    // Ignore a single versioned wrapper such as project-2.0/.
    for _ in 0..3 {
        if let [only] = c.children(root)
            && c.is_dir(*only)
        {
            root = *only;
        } else {
            break;
        }
    }
    let mut items = HashSet::new();
    let mut queue = VecDeque::from([(root, String::new(), 0)]);
    let mut budget = 2048usize;
    while let Some((id, prefix, depth)) = queue.pop_front() {
        for &child in c.children(id) {
            if budget == 0 || items.len() >= 256 {
                return items;
            }
            budget -= 1;
            if !c.is_dir(child) {
                continue;
            }
            let part = c
                .name(child)
                .chars()
                .take(96)
                .collect::<String>()
                .to_lowercase();
            let key = format!("{prefix}/{part}");
            if depth < 2 {
                queue.push_back((child, key.clone(), depth + 1));
            }
            items.insert(key);
        }
    }
    items
}
pub(super) fn arrange(tabs: &mut [Book], cancel: &Cancel) -> Result<()> {
    if tabs.len() < 3 {
        return Ok(());
    }
    for section in tabs.split_mut(|b| b.pinned.is_some()) {
        let mut signatures: Vec<(usize, HashSet<String>)> = Vec::new();
        let mut group = std::collections::HashMap::new();
        for (i, b) in section.iter().enumerate() {
            cancel.check()?;
            let current = shape(&b.index);
            let mut destination = i;
            let mut best = 69;
            if current.len() >= 2 {
                for (key, prior) in signatures.iter().rev().take(64) {
                    let both = current.intersection(prior).count();
                    let similarity = 100 * both / (current.len() + prior.len() - both);
                    if similarity > best {
                        best = similarity;
                        destination = *key;
                    }
                }
                if destination == i {
                    signatures.push((i, current));
                }
            }
            group.insert(b.id, destination);
        }
        section.sort_by_key(|b| group[&b.id]);
    }
    Ok(())
}
