package pgaccess

import "syscall"

const openSafely = syscall.O_NOFOLLOW | syscall.O_NONBLOCK
