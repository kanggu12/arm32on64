package apk

import "syscall"

// errQuota is the error of a user who has used up their share of the disk:
// ERROR_DISK_QUOTA_EXCEEDED.
var errQuota error = syscall.Errno(1295)
