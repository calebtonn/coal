//go:build !darwin

package store

// underFS is under with exact case: Linux disks are case-sensitive, so
// ~/documents and ~/Documents are different folders.
func underFS(p, dir string) bool { return under(p, dir) }
