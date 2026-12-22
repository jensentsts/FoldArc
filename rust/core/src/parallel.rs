//! One nonblocking helper budget per process. Each caller already has a
//! worker, so an exhausted budget always means running on that worker.
use std::sync::LazyLock;
use std::sync::atomic::{AtomicUsize, Ordering};

static SPARE: LazyLock<AtomicUsize> = LazyLock::new(|| {
    let cpus = std::thread::available_parallelism().map_or(1, usize::from);
    AtomicUsize::new(((cpus - 1) / 2).min(3))
});

pub(crate) struct Helpers(usize);

impl Helpers {
    pub(crate) fn count(&self) -> usize {
        self.0
    }

    pub(crate) fn claim(wanted: usize) -> Self {
        if wanted == 0 {
            return Self(0);
        }
        let mut available = SPARE.load(Ordering::Acquire);
        while available != 0 {
            let take = available.min(wanted);
            match SPARE.compare_exchange_weak(
                available,
                available - take,
                Ordering::AcqRel,
                Ordering::Acquire,
            ) {
                Ok(_) => return Self(take),
                Err(current) => available = current,
            }
        }
        Self(0)
    }
}

impl Drop for Helpers {
    fn drop(&mut self) {
        if self.0 != 0 {
            SPARE.fetch_add(self.0, Ordering::Release);
        }
    }
}
