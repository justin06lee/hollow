//go:build darwin

package main

import (
	"github.com/justin06lee/hollow/internal/backend"
	"github.com/justin06lee/hollow/internal/backend/vz"
)

// newBackend on a Mac is Apple's Virtualization framework.
func newBackend() backend.Backend { return vz.New() }
