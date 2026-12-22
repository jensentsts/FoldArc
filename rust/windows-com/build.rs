//! COM loads these two callbacks by name. Keep them out of import libraries.
use std::{env, path::PathBuf};

fn main() {
    println!("cargo::rerun-if-changed=../windows-com/exports.def");
    if env::var("CARGO_CFG_TARGET_OS").as_deref() == Ok("windows")
        && env::var("CARGO_CFG_TARGET_ENV").as_deref() == Ok("msvc")
    {
        let exports = PathBuf::from(env::var_os("CARGO_MANIFEST_DIR").unwrap())
            .join("../windows-com/exports.def");
        println!("cargo::rustc-link-arg-cdylib=/DEF:{}", exports.display());
    }
}
