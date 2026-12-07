//go:build darwin

package store

// underFS is under without regard to case: macOS disks are usually
// case-insensitive, and EvalSymlinks does not canonicalize case.
func underFS(p, dir string) bool { return underFold(p, dir) }
