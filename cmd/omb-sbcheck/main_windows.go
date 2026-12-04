//go:build windows

package main

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"syscall"
	"unsafe"

	"omb/internal/secureboot"
)

const (
	exitInstalled = 0
	exitNotInDB   = 10
	exitError     = 2

	efiImageSecurityDatabaseGUID = "{d719b2cb-3d3a-4596-a3bc-dad00e67656f}"

	tokenAdjustPrivileges = 0x0020
	tokenQuery            = 0x0008
	sePrivilegeEnabled    = 0x00000002

	errInsufficientBuffer syscall.Errno = 122
	errNotAllAssigned     syscall.Errno = 1300
)

type luid struct {
	LowPart  uint32
	HighPart int32
}

type luidAndAttributes struct {
	Luid       luid
	Attributes uint32
}

type tokenPrivileges struct {
	PrivilegeCount uint32
	Privileges     [1]luidAndAttributes
}

var (
	modAdvapi32                     = syscall.NewLazyDLL("advapi32.dll")
	procOpenProcessToken            = modAdvapi32.NewProc("OpenProcessToken")
	procLookupPrivilegeValueW       = modAdvapi32.NewProc("LookupPrivilegeValueW")
	procAdjustTokenPrivileges       = modAdvapi32.NewProc("AdjustTokenPrivileges")
	modKernel32                     = syscall.NewLazyDLL("kernel32.dll")
	procGetFirmwareEnvironmentVarW  = modKernel32.NewProc("GetFirmwareEnvironmentVariableW")
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) != 1 || args[0] == "" {
		fmt.Fprintln(os.Stderr, "usage: omb-sbcheck.exe <cert.cer>")
		return exitError
	}

	certSHA256, err := readCertSHA256(args[0])
	if err != nil {
		fmt.Fprintf(os.Stderr, "OMB certificate check failed: %v\n", err)
		return exitError
	}

	if err := enableSystemEnvironmentPrivilege(); err != nil {
		fmt.Fprintf(os.Stderr, "OMB certificate check failed: %v\n", err)
		return exitError
	}

	dbBytes, err := readUEFIVariable("db", efiImageSecurityDatabaseGUID)
	if err != nil {
		fmt.Fprintf(os.Stderr, "OMB certificate check failed: %v\n", err)
		return exitError
	}

	found, err := secureboot.HasCertSHA256InESL(dbBytes, certSHA256)
	if err != nil {
		fmt.Fprintf(os.Stderr, "OMB certificate check failed: parse UEFI db: %v\n", err)
		return exitError
	}

	if found {
		fmt.Printf("OMB certificate: installed in db (sha256: %s)\n", certSHA256[:8])
		return exitInstalled
	}
	fmt.Println("OMB certificate: not in db (enroll omb-secureboot.cer in BIOS)")
	return exitNotInDB
}

func readCertSHA256(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read certificate %s: %w", path, err)
	}
	der := raw
	if block, _ := pem.Decode(raw); block != nil && len(block.Bytes) > 0 {
		der = block.Bytes
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return "", fmt.Errorf("parse certificate %s: %w", path, err)
	}
	sum := sha256.Sum256(cert.Raw)
	return hex.EncodeToString(sum[:]), nil
}

func enableSystemEnvironmentPrivilege() error {
	procHandle, err := syscall.GetCurrentProcess()
	if err != nil {
		return fmt.Errorf("get current process: %w", err)
	}

	var token syscall.Handle
	r1, _, callErr := procOpenProcessToken.Call(
		uintptr(procHandle),
		uintptr(tokenAdjustPrivileges|tokenQuery),
		uintptr(unsafe.Pointer(&token)),
	)
	if r1 == 0 {
		return fmt.Errorf("OpenProcessToken: %w", callErr)
	}
	defer syscall.CloseHandle(token)

	privName, err := syscall.UTF16PtrFromString("SeSystemEnvironmentPrivilege")
	if err != nil {
		return err
	}
	var privLUID luid
	r1, _, callErr = procLookupPrivilegeValueW.Call(
		0,
		uintptr(unsafe.Pointer(privName)),
		uintptr(unsafe.Pointer(&privLUID)),
	)
	if r1 == 0 {
		return fmt.Errorf("LookupPrivilegeValueW: %w", callErr)
	}

	tp := tokenPrivileges{
		PrivilegeCount: 1,
		Privileges: [1]luidAndAttributes{{
			Luid:       privLUID,
			Attributes: sePrivilegeEnabled,
		}},
	}
	r1, _, callErr = procAdjustTokenPrivileges.Call(
		uintptr(token),
		0,
		uintptr(unsafe.Pointer(&tp)),
		uintptr(unsafe.Sizeof(tp)),
		0,
		0,
	)
	if r1 == 0 {
		return fmt.Errorf("AdjustTokenPrivileges: %w", callErr)
	}
	if errors.Is(callErr, errNotAllAssigned) {
		return fmt.Errorf("AdjustTokenPrivileges: SeSystemEnvironmentPrivilege not held")
	}
	return nil
}

func readUEFIVariable(name, guid string) ([]byte, error) {
	namePtr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	guidPtr, err := syscall.UTF16PtrFromString(guid)
	if err != nil {
		return nil, err
	}

	bufSize := 64 * 1024
	const maxBufSize = 4 * 1024 * 1024
	for bufSize <= maxBufSize {
		buf := make([]byte, bufSize)
		r1, _, callErr := procGetFirmwareEnvironmentVarW.Call(
			uintptr(unsafe.Pointer(namePtr)),
			uintptr(unsafe.Pointer(guidPtr)),
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(len(buf)),
		)
		if r1 > 0 {
			return buf[:r1], nil
		}
		if errors.Is(callErr, errInsufficientBuffer) {
			bufSize *= 2
			continue
		}
		return nil, fmt.Errorf("GetFirmwareEnvironmentVariableW(%s): %w", name, callErr)
	}
	return nil, fmt.Errorf("UEFI variable %s exceeds %d bytes", name, maxBufSize)
}
