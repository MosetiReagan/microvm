use std::process::ExitCode;

fn main() -> ExitCode {
    match microvm::cli::run(std::env::args().skip(1)) {
        Ok(()) => ExitCode::SUCCESS,
        Err(error) => {
            eprintln!("microvm: {error}");
            ExitCode::from(2)
        }
    }
}
