package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/calebtonn/coal/internal/store"
)

// #77: setting a corrupt index aside waits for the exclusive index lock,
// so it never races another process that is rebuilding the index.
func TestCorruptSetAsideTakesIndexLock(t *testing.T) {
	home := t.TempDir()
	s, err := store.Open(home, store.WithHistory(false))
	must(t, err)
	ipath := filepath.Join(s.Dir(), "index.db")
	must(t, os.WriteFile(ipath, []byte("garbage garbage garbage garbage garbage garbage garbage garbage"), 0o600))

	unlock, err := (&App{Store: s}).indexLock(true)
	must(t, err)
	done := make(chan error, 1)
	go func() {
		a, err := Open(home, store.WithHistory(false))
		if err == nil {
			a.Close()
		}
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("Open finished while another process held the index lock: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if broken, _ := filepath.Glob(ipath + ".broken.*"); len(broken) != 0 {
		t.Fatalf("set aside without the lock: %v", broken)
	}
	unlock()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Open never finished")
	}
	if broken, _ := filepath.Glob(ipath + ".broken.*"); len(broken) == 0 {
		t.Error("the corrupt index was not set aside")
	}
}

// #77: each kind of open failure gets a message with its own next step,
// and the generic one says to move the files by hand, since coal reindex
// itself opens the index.
func TestIndexOpenError(t *testing.T) {
	path := "/data/index.db"
	for _, c := range []struct {
		err  error
		want string
	}{
		{&os.PathError{Op: "open", Path: path, Err: syscall.EACCES}, "permission denied on the search index /data/index.db"},
		{&os.PathError{Op: "write", Path: path, Err: syscall.ENOSPC}, "is full"},
		{&os.PathError{Op: "open", Path: path, Err: syscall.EROFS}, "read-only"},
		{errors.New("file is not a database"), "by hand"},
	} {
		got := indexOpenError(path, c.err).Error()
		if !strings.Contains(got, c.want) || !errors.Is(indexOpenError(path, c.err), c.err) {
			t.Errorf("%v: %s", c.err, got)
		}
	}
	generic := indexOpenError(path, errors.New("boom")).Error()
	for _, want := range []string{"Move index.db and its -wal, -shm and -journal files out of /data by hand", "nothing is lost"} {
		if !strings.Contains(generic, want) {
			t.Errorf("generic message lacks %q: %s", want, generic)
		}
	}
}

// #77: an index that cannot be opened for lack of permission says so
// through Open, instead of the generic hint.
func TestOpenPermissionMessage(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root ignores file modes")
	}
	home := t.TempDir()
	a, err := Open(home, store.WithHistory(false))
	must(t, err)
	a.Close()
	ipath := filepath.Join(a.Store.Dir(), "index.db")
	for _, sfx := range []string{"-wal", "-shm"} {
		os.Remove(ipath + sfx)
	}
	must(t, os.Chmod(ipath, 0))
	defer os.Chmod(ipath, 0o600)
	a, err = Open(home, store.WithHistory(false))
	if err == nil {
		a.Close()
		t.Skip("this platform opened a mode-0 file")
	}
	if !strings.Contains(err.Error(), "permission denied") || strings.Contains(err.Error(), "by hand") {
		t.Errorf("message: %v", err)
	}
}
