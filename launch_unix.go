//go:build unix

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// start replaces this process with the program, so VS Code talks to Claude directly.
func start(program string, argv []string) {
	err := syscall.Exec(program, argv, os.Environ())
	fail(127, "use-profile: cannot run %s: %v", program, err)
}

func which(cmd, path string) string {
	runnable := func(file string) bool {
		info, err := os.Stat(file)
		return err == nil && !info.IsDir() && info.Mode()&0o111 != 0
	}
	if strings.Contains(cmd, "/") {
		if runnable(cmd) {
			return cmd
		}
		return ""
	}
	for _, dir := range filepath.SplitList(path) {
		if file := filepath.Join(dir, cmd); dir != "" && runnable(file) {
			return file
		}
	}
	return ""
}

func shimFiles(me, command string) map[string]string {
	return map[string]string{command: fmt.Sprintf("#!/bin/sh\nexec \"%s\" shim \"%s\" \"$@\"\n", me, command)}
}

func pathKey(path string) string { return path }
