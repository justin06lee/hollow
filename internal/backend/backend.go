// Package backend is the hypervisor behind a desk, behind an interface.
//
// The first backend is QEMU with KVM, on a Linux host. Apple's Virtualization
// framework on a Mac is the second, for macOS guests, which can run nowhere
// else. Everything above this package — images, desks, the API — is the same
// either way, which is the reason the interface exists before the second
// implementation does.
package backend

import "context"

// Spec is everything a backend needs to start one VM.
type Spec struct {
	// Name labels the process, for ps and for logs.
	Name string

	// Dir is the VM's working directory: pid file, control socket, logs.
	Dir string

	// Disk is the disk to boot, in the backend's own format (DiskExt).
	Disk string

	// ISO, if set, is attached as a CD-ROM. It is how a desk learns what it
	// is: hollow's port, the display size, its own name.
	ISO string

	MemMB int
	CPUs  int

	// AgentPort is a port on the host's loopback that is forwarded to the
	// agent's port inside the guest.
	AgentPort int

	// NoReboot makes a guest that powers off exit rather than restart —
	// what a provisioning run wants, so that its end is observable.
	NoReboot bool
}

// VM is a running machine.
type VM interface {
	// Done is closed when the VM has exited.
	Done() <-chan struct{}

	// Wait blocks until the VM exits and reports how.
	Wait() error

	// Shutdown asks the guest to power off, and kills it when ctx ends
	// before it has.
	Shutdown(ctx context.Context) error

	// Kill ends the VM at once.
	Kill() error
}

// Backend starts VMs.
type Backend interface {
	// Name is what status output calls this backend.
	Name() string

	// Check reports why this backend cannot run on this machine, or nil.
	Check() error

	// Start boots a VM. It returns once the process is running, not once
	// the guest is up.
	Start(ctx context.Context, spec Spec) (VM, error)

	// DiskExt is the extension of the backend's disks: "qcow2", "img".
	DiskExt() string

	// CreateOverlay makes path a copy-on-write disk on top of base. sizeGB
	// of 0 keeps the base's size; larger grows the virtual disk, which the
	// guest's first boot is expected to notice.
	CreateOverlay(base, path string, sizeGB int) error

	// Flatten writes src at dst as a disk that stands on its own.
	Flatten(ctx context.Context, src, dst string) error

	// Base is the stock cloud image golden disks are built from.
	Base() Base

	// AgentOnISO says the guest cannot fetch its agent from the host's
	// loopback, so each desk's ISO carries it.
	AgentOnISO() bool
}

// Base is a stock cloud image: where it is, and how to turn what was
// downloaded into a disk of the backend's format (nil: it already is one).
type Base struct {
	File   string
	URL    string
	Unpack func(downloaded, disk string) error
}
