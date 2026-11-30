use std::error::Error;
use std::fmt;
use std::path::{Path, PathBuf};

/// Guest settings that can be checked without opening host resources.
#[derive(Clone, Debug, Eq, PartialEq)]
pub struct VmConfig {
    kernel_path: PathBuf,
    memory_mib: u64,
    vcpus: u32,
}

impl VmConfig {
    /// Creates a configuration, rejecting values that cannot describe a guest.
    pub fn new(
        kernel_path: impl Into<PathBuf>,
        memory_mib: u64,
        vcpus: u32,
    ) -> Result<Self, ConfigError> {
        let kernel_path = kernel_path.into();
        if kernel_path.as_os_str().is_empty() {
            return Err(ConfigError::MissingKernelPath);
        }
        if memory_mib == 0 {
            return Err(ConfigError::ZeroMemory);
        }
        if vcpus == 0 {
            return Err(ConfigError::ZeroVcpus);
        }

        Ok(Self {
            kernel_path,
            memory_mib,
            vcpus,
        })
    }

    pub fn kernel_path(&self) -> &Path {
        &self.kernel_path
    }

    pub fn memory_mib(&self) -> u64 {
        self.memory_mib
    }

    pub fn vcpus(&self) -> u32 {
        self.vcpus
    }
}

#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub enum ConfigError {
    MissingKernelPath,
    ZeroMemory,
    ZeroVcpus,
}

impl fmt::Display for ConfigError {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Self::MissingKernelPath => f.write_str("kernel image path must not be empty"),
            Self::ZeroMemory => f.write_str("guest memory must be greater than zero MiB"),
            Self::ZeroVcpus => f.write_str("guest must have at least one vCPU"),
        }
    }
}

impl Error for ConfigError {}

#[cfg(test)]
mod tests {
    use super::{ConfigError, VmConfig};
    use std::path::Path;

    #[test]
    fn accepts_a_nonempty_guest_configuration() {
        let config = VmConfig::new("vmlinuz", 256, 2).expect("valid config");

        assert_eq!(config.kernel_path(), Path::new("vmlinuz"));
        assert_eq!(config.memory_mib(), 256);
        assert_eq!(config.vcpus(), 2);
    }

    #[test]
    fn rejects_an_empty_kernel_path() {
        assert_eq!(
            VmConfig::new("", 256, 2),
            Err(ConfigError::MissingKernelPath)
        );
    }

    #[test]
    fn rejects_zero_memory() {
        assert_eq!(VmConfig::new("vmlinuz", 0, 2), Err(ConfigError::ZeroMemory));
    }

    #[test]
    fn rejects_zero_vcpus() {
        assert_eq!(VmConfig::new("vmlinuz", 256, 0), Err(ConfigError::ZeroVcpus));
    }
}
