//go:build !linux

package hostlogs

import "os/exec"

// The helper runs only on Linux; these keep the package buildable and its
// platform-independent tests runnable elsewhere.

const openNoFollow = 0

func confine(*exec.Cmd) {}
