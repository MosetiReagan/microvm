// Package backend provides optional, explicit runtime integration adapters.
package backend

import domain "github.com/microvm-registry/microvm-registry/internal/backend"

type Adapter = domain.Adapter
type Firecracker = domain.Firecracker
type SimulatedBackend = domain.SimulatedBackend
type Result = domain.Result

var CreateSnapshot = domain.CreateSnapshot
var LoadSnapshot = domain.LoadSnapshot
var ObserveLinux = domain.ObserveLinux
