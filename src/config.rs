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
