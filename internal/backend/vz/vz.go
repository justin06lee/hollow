//go:build darwin

// Package vz runs desks under Apple's Virtualization framework, on a Mac.
//
// The guest is the same Alpine desk as under QEMU, for the Mac's own
// architecture, booted through UEFI from a raw disk. Disks are copies made
// with APFS clones, so a desk's disk costs nothing until it writes.
//
// The framework's NAT gives the guest an address on a private network the
// host can reach but the guest cannot reach the host's loopback from, so
// the agent comes on each desk's ISO (Backend.AgentOnISO), and the agent's
// port is carried from the host's loopback to the guest's address, learned
// from the DHCP leases macOS keeps.
//
// The binary that uses this needs the com.apple.security.virtualization
// entitlement; without it, starting a VM fails and says so.
package vz

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/Code-Hex/vz/v3"
	"golang.org/x/sys/unix"

	"github.com/justin06lee/hollow/api"
	"github.com/justin06lee/hollow/internal/backend"
)

// Alpine's cloud image for this architecture, as a raw disk in a tarball.
const (
	alpineFile = "alpine-3.24.3-aarch64-cloudinit-r0.raw.tar.gz"
	alpineURL  = "https://dl-cdn.alpinelinux.org/alpine/v3.24/releases/cloud/" + alpineFile
)

// Backend is the Virtualization framework backend.
type Backend struct{}

func New() *Backend { return &Backend{} }

func (b *Backend) Name() string { return "vz" }

func (b *Backend) Check() error {
	if runtime.GOARCH != "arm64" {
		return errors.New("desks on a Mac need Apple silicon")
	}
	if v, err := unix.Sysctl("kern.osproductversion"); err == nil {
		var major int
		if _, err := fmt.Sscanf(v, "%d", &major); err == nil && major < 13 {
			return fmt.Errorf("desks on a Mac need macOS 13 or later; this is %s", v)
		}
	}
	return nil
}

func (b *Backend) DiskExt() string  { return "img" }
func (b *Backend) AgentOnISO() bool { return true }

func (b *Backend) Base() backend.Base {
	return backend.Base{File: alpineFile, URL: alpineURL, Unpack: unpackRaw}
}

// unpackRaw takes the one disk out of Alpine's tarball.
func unpackRaw(downloaded, disk string) error {
	f, err := os.Open(downloaded)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return errors.New("no disk in the archive")
		}
		if err != nil {
			return err
		}
		if h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeGNUSparse {
			continue
		}
		out, err := os.Create(disk + ".part")
		if err != nil {
			return err
		}
		_, err = io.Copy(out, tr)
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			os.Remove(disk + ".part")
			return err
		}
		return os.Rename(disk+".part", disk)
	}
}

// CreateOverlay clones base: on APFS, a copy that shares every block until
// either side writes.
func (b *Backend) CreateOverlay(base, path string, sizeGB int) error {
	os.Remove(path)
	if err := unix.Clonefile(base, path, 0); err != nil {
		return fmt.Errorf("cloning %s: %w (desks need their state on an APFS volume)", filepath.Base(base), err)
	}
	if sizeGB > 0 {
		want := int64(sizeGB) << 30
		if st, err := os.Stat(path); err == nil && st.Size() < want {
			return os.Truncate(path, want)
		}
	}
	return nil
}

// Flatten is a clone too: a raw disk stands on its own already.
func (b *Backend) Flatten(_ context.Context, src, dst string) error {
	os.Remove(dst)
	return unix.Clonefile(src, dst, 0)
}

type vm struct {
	machine *vz.VirtualMachine
	keep    []any // what the machine was made from, alive as long as it is
	mac     net.HardwareAddr
	ln      net.Listener
	done    chan struct{}
	err     error
	once    sync.Once
}

func (b *Backend) Start(ctx context.Context, spec backend.Spec) (backend.VM, error) {
	if err := b.Check(); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(spec.Dir, 0o755); err != nil {
		return nil, err
	}
	// the framework takes a disk image only in whole blocks; an ISO is
	// padded with zeros past its end, which nothing reads
	if spec.ISO != "" {
		if err := padToBlocks(spec.ISO); err != nil {
			return nil, err
		}
	}
	store, err := vz.NewEFIVariableStore(filepath.Join(spec.Dir, "efi-vars"), vz.WithCreatingEFIVariableStore())
	if err != nil {
		return nil, fmt.Errorf("efi store: %w", err)
	}
	boot, err := vz.NewEFIBootLoader(vz.WithEFIVariableStore(store))
	if err != nil {
		return nil, fmt.Errorf("efi: %w", err)
	}
	cpus := uint(max(spec.CPUs, 1))
	cfg, err := vz.NewVirtualMachineConfiguration(boot, cpus, uint64(max(spec.MemMB, 512))<<20)
	if err != nil {
		return nil, err
	}
	keep := []any{store, boot, cfg}

	var disks []vz.StorageDeviceConfiguration
	for _, d := range []struct {
		path     string
		readOnly bool
	}{{spec.Disk, false}, {spec.ISO, true}} {
		if d.path == "" {
			continue
		}
		att, err := vz.NewDiskImageStorageDeviceAttachment(d.path, d.readOnly)
		if err != nil {
			return nil, fmt.Errorf("disk %s: %w", filepath.Base(d.path), err)
		}
		dev, err := vz.NewVirtioBlockDeviceConfiguration(att)
		if err != nil {
			return nil, err
		}
		keep = append(keep, att, dev)
		disks = append(disks, dev)
	}
	cfg.SetStorageDevicesVirtualMachineConfiguration(disks)

	nat, err := vz.NewNATNetworkDeviceAttachment()
	if err != nil {
		return nil, err
	}
	nic, err := vz.NewVirtioNetworkDeviceConfiguration(nat)
	if err != nil {
		return nil, err
	}
	mac, err := vz.NewRandomLocallyAdministeredMACAddress()
	if err != nil {
		return nil, err
	}
	nic.SetMACAddress(mac)
	cfg.SetNetworkDevicesVirtualMachineConfiguration([]*vz.VirtioNetworkDeviceConfiguration{nic})
	keep = append(keep, nat, nic, mac)

	console, err := vz.NewFileSerialPortAttachment(filepath.Join(spec.Dir, "console.log"), false)
	if err != nil {
		return nil, err
	}
	serial, err := vz.NewVirtioConsoleDeviceSerialPortConfiguration(console)
	if err != nil {
		return nil, err
	}
	cfg.SetSerialPortsVirtualMachineConfiguration([]*vz.VirtioConsoleDeviceSerialPortConfiguration{serial})
	keep = append(keep, console, serial)

	if entropy, err := vz.NewVirtioEntropyDeviceConfiguration(); err == nil {
		cfg.SetEntropyDevicesVirtualMachineConfiguration([]*vz.VirtioEntropyDeviceConfiguration{entropy})
		keep = append(keep, entropy)
	}
	if balloon, err := vz.NewVirtioTraditionalMemoryBalloonDeviceConfiguration(); err == nil {
		cfg.SetMemoryBalloonDevicesVirtualMachineConfiguration([]vz.MemoryBalloonDeviceConfiguration{balloon})
		keep = append(keep, balloon)
	}

	if ok, err := cfg.Validate(); !ok || err != nil {
		return nil, fmt.Errorf("the VM's configuration: %w", err)
	}
	machine, err := vz.NewVirtualMachine(cfg)
	if err != nil {
		return nil, err
	}

	v := &vm{machine: machine, keep: keep, mac: mac.HardwareAddr(), done: make(chan struct{})}
	if spec.AgentPort > 0 {
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", spec.AgentPort))
		if err != nil {
			return nil, fmt.Errorf("the agent's port: %w", err)
		}
		v.ln = ln
		go v.carry(ln)
	}
	if err := machine.Start(); err != nil {
		v.close()
		if strings.Contains(err.Error(), "entitlement") {
			return nil, fmt.Errorf("this hollow isn't allowed to run VMs (it needs the com.apple.security.virtualization entitlement): %w", err)
		}
		return nil, fmt.Errorf("starting the VM: %w", err)
	}
	go v.watch()
	return v, nil
}

// padToBlocks grows a file to a whole number of 4 KiB blocks.
func padToBlocks(path string) error {
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	const block = 4096
	if rem := st.Size() % block; rem != 0 {
		return os.Truncate(path, st.Size()+block-rem)
	}
	return nil
}

// watch closes done once the machine has stopped, however it stopped.
func (v *vm) watch() {
	for state := range v.machine.StateChangedNotify() {
		switch state {
		case vz.VirtualMachineStateStopped:
			v.finish(nil)
			return
		case vz.VirtualMachineStateError:
			v.finish(errors.New("the VM stopped with an error"))
			return
		}
	}
}

func (v *vm) finish(err error) {
	v.once.Do(func() {
		v.err = err
		v.close()
		close(v.done)
	})
}

func (v *vm) close() {
	if v.ln != nil {
		v.ln.Close()
	}
}

func (v *vm) Done() <-chan struct{} { return v.done }

func (v *vm) Wait() error {
	<-v.done
	return v.err
}

func (v *vm) Shutdown(ctx context.Context) error {
	if v.machine.CanRequestStop() {
		if _, err := v.machine.RequestStop(); err == nil {
			select {
			case <-v.done:
				return nil
			case <-ctx.Done():
			}
		}
	}
	return v.Kill()
}

func (v *vm) Kill() error {
	select {
	case <-v.done:
		return nil
	default:
	}
	var err error
	if v.machine.CanStop() {
		err = v.machine.Stop()
	}
	select {
	case <-v.done:
	case <-time.After(10 * time.Second):
		v.finish(errors.New("the VM did not stop"))
	}
	return err
}

// carry takes connections to the agent's port on the host's loopback to
// the agent in the guest, at whatever address its DHCP lease gave it.
func (v *vm) carry(ln net.Listener) {
	var ip string
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		if ip == "" {
			ip = leaseFor(v.mac)
		}
		go func(conn net.Conn, ip string) {
			defer conn.Close()
			if ip == "" {
				return // no lease yet: the guest isn't on the network; the caller tries again
			}
			up, err := net.DialTimeout("tcp", net.JoinHostPort(ip, fmt.Sprint(api.AgentPort)), 5*time.Second)
			if err != nil {
				return
			}
			defer up.Close()
			go func() {
				_, _ = io.Copy(up, conn)
				if tc, ok := up.(*net.TCPConn); ok {
					_ = tc.CloseWrite()
				}
			}()
			_, _ = io.Copy(conn, up)
		}(conn, ip)
	}
}

// leaseFor finds the address macOS's DHCP server gave this MAC address,
// newest lease first; "" when it has none yet.
func leaseFor(mac net.HardwareAddr) string {
	data, err := os.ReadFile("/var/db/dhcpd_leases")
	if err != nil {
		return ""
	}
	var ip, hw string
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "{":
			ip, hw = "", ""
		case strings.HasPrefix(line, "ip_address="):
			ip = strings.TrimPrefix(line, "ip_address=")
		case strings.HasPrefix(line, "hw_address="):
			hw = strings.TrimPrefix(line, "hw_address=")
		case line == "}":
			// the file lists the newest lease first
			if ip != "" && leaseIs(hw, mac) {
				return ip
			}
		}
	}
	return ""
}

// leaseIs says whether a lease's hw_address is this MAC's. It is "1,<mac>"
// from a client that names itself by its MAC, and "ff,<iaid>:<duid>" from
// one that names itself by a DUID (RFC 4361): Alpine's does, and its IAID is
// the interface's MAC's last four bytes. The DUID can't be used: one made on
// the golden image's first boot is the same in every desk.
func leaseIs(hw string, mac net.HardwareAddr) bool {
	kind, rest, ok := strings.Cut(hw, ",")
	if !ok {
		return false
	}
	have := strings.Split(normalMAC(rest), ":")
	want := strings.Split(normalMAC(mac.String()), ":")
	switch kind {
	case "1":
		return strings.Join(have, ":") == strings.Join(want, ":")
	case "ff":
		return len(have) >= 4 && len(want) == 6 && strings.Join(have[:4], ":") == strings.Join(want[2:], ":")
	}
	return false
}

// normalMAC writes bytes the way the leases file does: no leading zeros.
func normalMAC(mac string) string {
	parts := strings.Split(strings.ToLower(mac), ":")
	for i, p := range parts {
		parts[i] = strings.TrimLeft(p, "0")
		if parts[i] == "" {
			parts[i] = "0"
		}
	}
	return strings.Join(parts, ":")
}
