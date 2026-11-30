use std::process::Command;

fn microvm() -> Command {
    Command::new(env!("CARGO_BIN_EXE_microvm"))
}

#[test]
fn help_describes_the_bootstrap_state() {
    let output = microvm().arg("--help").output().expect("run microvm");

    assert!(output.status.success());
    let stdout = String::from_utf8(output.stdout).expect("help is UTF-8");
    assert!(stdout.contains("Usage: microvm"));
    assert!(stdout.contains("not implemented yet"));
}

#[test]
fn version_prints_the_package_version() {
    let output = microvm().arg("--version").output().expect("run microvm");

    assert!(output.status.success());
    let stdout = String::from_utf8(output.stdout).expect("version is UTF-8");
    assert!(stdout.contains(env!("CARGO_PKG_VERSION")));
}

#[test]
fn unknown_options_fail_with_a_usage_error() {
    let output = microvm().arg("--bogus").output().expect("run microvm");

    assert_eq!(output.status.code(), Some(2));
    let stderr = String::from_utf8(output.stderr).expect("error is UTF-8");
    assert!(stderr.contains("unknown option: --bogus"));
}
