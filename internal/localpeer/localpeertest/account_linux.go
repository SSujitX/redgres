package localpeertest

import "syscall"

func setAccount(uid int) error { return syscall.Setfsuid(uid) }
