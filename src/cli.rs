use std::error::Error;
use std::fmt;

const HELP: &str = "microvm - a small Linux KVM-based virtual machine monitor

Usage: microvm [--help | --version]

Guest boot support is not implemented yet.
";

/// Handles the supported bootstrap options and writes informational output.
pub fn run(args: impl IntoIterator<Item = String>) -> Result<(), CliError> {
    let mut args = args.into_iter();
    let first = args.next();

    if let Some(extra) = args.next() {
        return Err(CliError::UnexpectedArgument(extra));
    }

    match first.as_deref() {
        None | Some("--help") | Some("-h") => print!("{HELP}"),
        Some("--version") | Some("-V") => {
            println!("microvm {}", env!("CARGO_PKG_VERSION"));
        }
        Some(argument) => return Err(CliError::UnknownArgument(argument.to_owned())),
    }

    Ok(())
}

#[derive(Debug, Eq, PartialEq)]
pub enum CliError {
    UnknownArgument(String),
    UnexpectedArgument(String),
}

impl fmt::Display for CliError {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Self::UnknownArgument(argument) => write!(f, "unknown option: {argument}"),
            Self::UnexpectedArgument(argument) => write!(f, "unexpected argument: {argument}"),
        }
    }
}

impl Error for CliError {}
