//go:build !darwin

package main

import (
	"github.com/justin06lee/hollow/internal/backend"
	"github.com/justin06lee/hollow/internal/backend/qemu"
)

// newBackend is QEMU with KVM.
func newBackend() backend.Backend { return qemu.New() }
