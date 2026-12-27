package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

var kernel32 = syscall.NewLazyDLL("kernel32.dll")

// start runs the program and ends with its exit code. Windows cannot replace a process, so this one stays in between.
func start(program string, argv []string) {
	release, err := endChildrenWithUs()
	if err != nil {
		fmt.Fprintf(os.Stderr, "use-profile: closing this may leave %s running: %v\n", argv[0], err)
	}
	signal.Notify(make(chan os.Signal, 1), os.Interrupt) // Ctrl-C is for the program, which gets it too
	cmd := &exec.Cmd{Path: program, Args: argv, Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr}
	err = cmd.Run()
	release()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		fail(127, "use-profile: cannot run %s: %v", program, err)
	}
	os.Exit(cmd.ProcessState.ExitCode())
}

// JOBOBJECT_EXTENDED_LIMIT_INFORMATION
type jobLimits struct {
	processTime, jobTime     int64
	flags                    uint32
	minSet, maxSet           uintptr
	activeProcesses          uint32
	affinity                 uintptr
	priority, scheduling     uint32
	io                       [6]uint64
	processMemory, jobMemory uintptr
	peakProcess, peakJob     uintptr
}

// endChildrenWithUs puts this process in a job that ends with it. VS Code closes a tab by killing this process,
// and Claude would otherwise keep running. After a normal exit, release lets anything still running stay.
func endChildrenWithUs() (release func(), err error) {
	const (
		extendedLimits = 9
		breakawayOK    = 0x800
		killOnClose    = 0x2000
	)
	release = func() {}
	job, _, callErr := kernel32.NewProc("CreateJobObjectW").Call(0, 0)
	if job == 0 {
		return release, callErr
	}
	setFlags := func(flags uint32) error {
		limits := jobLimits{flags: flags}
		ok, _, callErr := kernel32.NewProc("SetInformationJobObject").Call(job, extendedLimits,
			uintptr(unsafe.Pointer(&limits)), unsafe.Sizeof(limits))
		if ok == 0 {
			return callErr
		}
		return nil
	}
	if err := setFlags(killOnClose | breakawayOK); err != nil {
		return release, err
	}
	self, _ := syscall.GetCurrentProcess()
	if ok, _, callErr := kernel32.NewProc("AssignProcessToJobObject").Call(job, uintptr(self)); ok == 0 {
		return release, callErr
	}
	return func() { setFlags(breakawayOK) }, nil
}

func which(cmd, path string) string {
	extensions := strings.Split(strings.ToLower(or(os.Getenv("PATHEXT"), ".com;.exe;.bat;.cmd")), ";")
	find := func(file string) string {
		isFile := func(p string) bool { info, err := os.Stat(p); return err == nil && !info.IsDir() }
		for _, ext := range extensions {
			if ext != "" && strings.HasSuffix(strings.ToLower(file), ext) && isFile(file) {
				return file
			}
		}
		for _, ext := range extensions {
			if ext != "" && isFile(file+ext) {
				return file + ext
			}
		}
		return ""
	}
	if strings.ContainsAny(cmd, `\/`) {
		return find(cmd)
	}
	for _, dir := range filepath.SplitList(path) {
		if file := find(filepath.Join(dir, cmd)); dir != "" && file != "" {
			return file
		}
	}
	return ""
}

// shimFiles: the .cmd is for PowerShell and cmd, the plain file for Git Bash, which Claude Code uses on Windows.
func shimFiles(me, command string) map[string]string {
	return map[string]string{
		command + ".cmd": fmt.Sprintf("@\"%s\" shim \"%s\" %%*\r\n", me, command),
		command:          fmt.Sprintf("#!/bin/sh\nexec \"%s\" shim \"%s\" \"$@\"\n", filepath.ToSlash(me), command),
	}
}

// pathKey: Windows treats C:\Code and c:\code as the same folder.
func pathKey(path string) string { return strings.ToLower(path) }
