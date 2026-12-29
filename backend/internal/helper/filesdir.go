package helper

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// The helper reads the shares as root, so the kernel does not stop it at
// another user's private folder (the 0700 folders in the recycle bin). Checking the
// text of a path is not enough: users can create links and rename .recycle
// itself over SFTP or NFS. shareDir is therefore opened first and checked
// afterwards, on the descriptor, and all further work goes through it.

// shareDir is an opened and checked directory of a share.
type shareDir struct {
	*os.Root
	f *os.File
	// rel is the real path below the share root, without links ("" = root).
	rel string
}

func (d *shareDir) close() {
	d.f.Close()
	d.Root.Close()
}

// dir opens the directory p of the share for the caller.
func (c *fileCtx) dir(p string) (*shareDir, error) {
	d, err := c.dirUnchecked(p)
	if err != nil {
		return nil, err
	}
	if d.rel == recycleDirName || strings.HasPrefix(d.rel, recycleDirName+"/") {
		d.close()
		return nil, notFound("Složka neexistuje.")
	}
	if err := c.checkPrivate(d.f); err != nil {
		d.close()
		return nil, err
	}
	return d, nil
}

// dirUnchecked is dir without the checks, for the caller's own bin.
func (c *fileCtx) dirUnchecked(p string) (*shareDir, error) {
	if p == "" {
		p = "."
	}
	r, err := c.root.OpenRoot(p)
	if err != nil {
		if st, serr := c.root.Stat(p); serr == nil && !st.IsDir() {
			return nil, invalid("path", "Cesta není složka.")
		}
		return nil, notFound("Složka neexistuje.")
	}
	f, err := r.Open(".")
	if err != nil {
		r.Close()
		return nil, notFound("Složka neexistuje.")
	}
	d := &shareDir{Root: r, f: f}
	if d.rel, err = c.relPath(f); err != nil {
		d.close()
		return nil, notFound("Složka neexistuje.")
	}
	return d, nil
}

func fdPath(f *os.File) (string, error) {
	return os.Readlink("/proc/self/fd/" + strconv.Itoa(int(f.Fd())))
}

// relPath is where the open directory f really is below the share root.
func (c *fileCtx) relPath(f *os.File) (string, error) {
	top, err := c.root.Open(".")
	if err != nil {
		return "", err
	}
	defer top.Close()
	base, err := fdPath(top)
	if err != nil {
		return "", err
	}
	p, err := fdPath(f)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(base, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
		return "", errors.New("outside the share")
	}
	if rel == "." {
		return "", nil
	}
	return rel, nil
}

// private: a folder of somebody else without any access for the group and
// others. With ACLs the group bits are the mask, so no entry applies either.
func (c *fileCtx) private(uid, mode uint32) bool {
	return !c.admin && int(uid) != c.uid && mode&unix.S_IFMT == unix.S_IFDIR && mode&0o077 == 0
}

// checkPrivate refuses f when it or a folder above it, up to the share root,
// is private. It climbs by "..", so renaming or replacing a folder at the
// same time cannot mislead it.
func (c *fileCtx) checkPrivate(f *os.File) error {
	top, err := c.root.Stat(".")
	if err != nil {
		return internalErr("Složku nelze přečíst.")
	}
	sys := top.Sys().(*syscall.Stat_t)
	fd, err := unix.Openat(int(f.Fd()), ".", unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return internalErr("Složku nelze přečíst.")
	}
	defer func() { unix.Close(fd) }()
	for range 4096 {
		var st unix.Stat_t
		if err := unix.Fstat(fd, &st); err != nil {
			return internalErr("Složku nelze přečíst.")
		}
		if uint64(st.Dev) == uint64(sys.Dev) && uint64(st.Ino) == uint64(sys.Ino) {
			return nil
		}
		if c.private(st.Uid, st.Mode) {
			return privateErr()
		}
		up, err := unix.Openat(fd, "..", unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		if err != nil {
			return internalErr("Složku nelze přečíst.")
		}
		unix.Close(fd)
		fd = up
	}
	return notFound("Složka neexistuje.") // moved out of the share meanwhile
}

func privateErr() *Error {
	return forbidden("Tato složka je soukromá a patří jinému uživateli.")
}

// checkItem refuses to rename, move or delete a private folder itself.
func (c *fileCtx) checkItem(d *shareDir, name string) error {
	st, err := d.Lstat(name)
	if err != nil {
		return notFound("Položka neexistuje.")
	}
	if sys := st.Sys().(*syscall.Stat_t); c.private(sys.Uid, sys.Mode) {
		return privateErr()
	}
	return nil
}
