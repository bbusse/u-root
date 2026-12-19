// SPDX-FileCopyrightText: Björn Busse <bj.rn@baerlin.eu>
// SPDX-License-Identifier: BSD-3-Clause

//go:build linux

// i2c reads and writes byte registers of I2C devices through /dev/i2c-N.
//
// Synopsis:
//
//	i2c list
//	i2c [-f] get BUS ADDRESS REGISTER [COUNT]
//	i2c [-f] set BUS ADDRESS REGISTER VALUE
//
// Description:
//
//	list prints every bus as its number and name.
//	get prints COUNT registers from REGISTER on, one 0xNN per line.
//	set writes one register.
//
//	Every register is its own SMBus byte data transfer, as in i2cget and
//	i2cset. Numbers are decimal, or hex with 0x.
//
// Options:
//
//	-f: use the address even if a kernel driver has it
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

// From linux/i2c-dev.h and linux/i2c.h
const (
	i2cSlave      = 0x0703
	i2cSlaveForce = 0x0706
	i2cSMBus      = 0x0720

	smbusWrite    = 0
	smbusRead     = 1
	smbusByteData = 2
)

// struct i2c_smbus_ioctl_data. data points to a union i2c_smbus_data, whose
// first byte is the value of a byte data transfer
type smbusArgs struct {
	readWrite uint8
	command   uint8
	size      uint32
	data      *[34]byte
}

var errUsage = errors.New("usage: i2c list | i2c [-f] get BUS ADDRESS REGISTER [COUNT] | i2c [-f] set BUS ADDRESS REGISTER VALUE")

type device struct {
	f *os.File
}

func open(bus, address uint64, force bool) (*device, error) {
	f, err := os.OpenFile(fmt.Sprintf("/dev/i2c-%d", bus), os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	request := uint(i2cSlave)
	if force {
		request = i2cSlaveForce
	}
	if err := unix.IoctlSetInt(int(f.Fd()), request, int(address)); err != nil {
		f.Close()
		return nil, fmt.Errorf("address %#02x: %w", address, err)
	}
	return &device{f}, nil
}

func (d *device) transfer(readWrite, register uint8, value *[34]byte) error {
	args := smbusArgs{readWrite, register, smbusByteData, value}
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, d.f.Fd(), i2cSMBus, uintptr(unsafe.Pointer(&args)))
	if errno != 0 {
		return fmt.Errorf("register %#02x: %w", register, errno)
	}
	return nil
}

func (d *device) get(register uint8) (uint8, error) {
	var value [34]byte
	err := d.transfer(smbusRead, register, &value)
	return value[0], err
}

func (d *device) set(register, value uint8) error {
	return d.transfer(smbusWrite, register, &[34]byte{value})
}

func list(w io.Writer) error {
	names, err := filepath.Glob("/sys/class/i2c-dev/i2c-*/name")
	if err != nil {
		return err
	}
	for _, name := range names {
		b, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		bus := strings.TrimPrefix(filepath.Base(filepath.Dir(name)), "i2c-")
		fmt.Fprintf(w, "%s %s", bus, b)
	}
	return nil
}

// numbers parses the arguments, each with its own upper limit
func numbers(args []string, limits ...uint64) ([]uint64, error) {
	if len(args) != len(limits) {
		return nil, errUsage
	}
	n := make([]uint64, len(args))
	for i, arg := range args {
		var err error
		if n[i], err = strconv.ParseUint(arg, 0, 64); err != nil {
			return nil, err
		}
		if n[i] > limits[i] {
			return nil, fmt.Errorf("%s is above %#x", arg, limits[i])
		}
	}
	return n, nil
}

func run(w io.Writer, args []string) error {
	fs := flag.NewFlagSet("i2c", flag.ContinueOnError)
	force := fs.Bool("f", false, "use the address even if a kernel driver has it")
	if err := fs.Parse(args); err != nil {
		return err
	}
	args = fs.Args()
	if len(args) == 0 {
		return errUsage
	}

	switch args[0] {
	case "list":
		return list(w)
	case "get":
		if len(args) == 4 {
			args = append(args, "1")
		}
		n, err := numbers(args[1:], 255, 0x7f, 0xff, 256)
		if err != nil {
			return err
		}
		if n[2]+n[3] > 256 {
			return fmt.Errorf("%d registers from %#02x on pass 0xff", n[3], n[2])
		}
		d, err := open(n[0], n[1], *force)
		if err != nil {
			return err
		}
		defer d.f.Close()
		for register := n[2]; register < n[2]+n[3]; register++ {
			value, err := d.get(uint8(register))
			if err != nil {
				return err
			}
			fmt.Fprintf(w, "%#02x\n", value)
		}
		return nil
	case "set":
		n, err := numbers(args[1:], 255, 0x7f, 0xff, 0xff)
		if err != nil {
			return err
		}
		d, err := open(n[0], n[1], *force)
		if err != nil {
			return err
		}
		defer d.f.Close()
		return d.set(uint8(n[2]), uint8(n[3]))
	}
	return errUsage
}

func main() {
	if err := run(os.Stdout, os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}
