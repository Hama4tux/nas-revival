package helper

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// privateBin gives share "data" a recycle bin with a private folder that
// belongs to nobody in the fixture (the test process' uid), plus the ways a
// user with write access to the share can reach it over SFTP: links and a
// renamed bin.
func privateBin(t *testing.T) (*FileManager, string) {
	t.Helper()
	if uid := os.Getuid(); uid == 1001 || uid == 1002 {
		t.Skip("the test process has the uid of a fixture user")
	}
	m, vol, _ := filesFixture(t)
	data := filepath.Join(vol, "data")
	for _, d := range []string{".recycle/petr/sub", "renamed/petr/sub"} {
		if err := os.MkdirAll(filepath.Join(data, d), 0o770); err != nil {
			t.Fatal(err)
		}
	}
	for _, b := range []string{".recycle", "renamed"} {
		os.WriteFile(filepath.Join(data, b, "petr", "secret.txt"), []byte("private"), 0o660)
		os.WriteFile(filepath.Join(data, b, "petr", "sub", "deep.txt"), []byte("private"), 0o660)
		os.Chmod(filepath.Join(data, b, "petr"), 0o700)
	}
	os.Symlink(".recycle", filepath.Join(data, "x"))
	os.Symlink("../.recycle/petr", filepath.Join(data, "docs", "y"))
	os.Symlink("docs", filepath.Join(data, "good"))
	os.Symlink(".", filepath.Join(data, "self"))
	return m, data
}

func TestFilesKeepOutOfAnotherUsersBin(t *testing.T) {
	ctx := context.Background()
	for _, dir := range []string{"x/petr", "docs/y", "self/x/petr", "self/.recycle/petr", "renamed/petr", "x/petr/sub", "docs/y/sub", "renamed/petr/sub"} {
		m, data := privateBin(t)
		file := "secret.txt"
		if strings.HasSuffix(dir, "/sub") {
			file = "deep.txt"
		}
		if l, err := m.List(ctx, "jana", "data", dir, 0); err == nil {
			t.Errorf("list %s = %+v", dir, l.Entries)
		}
		if fr, err := m.Open(ctx, "jana", "data", dir+"/"+file); err == nil {
			b, _ := io.ReadAll(fr.f)
			fr.f.Close()
			t.Errorf("open %s/%s = %q", dir, file, b)
		}
		if _, err := m.Mkdir(ctx, "jana", "data", dir, "new"); err == nil {
			t.Errorf("mkdir in %s", dir)
		}
		if _, err := m.Rename(ctx, "jana", "data", dir+"/"+file, "z.txt"); err == nil {
			t.Errorf("rename in %s", dir)
		}
		if res, _ := m.Move(ctx, "jana", "data", []string{dir + "/" + file}, ""); res.Done != 0 {
			t.Errorf("move out of %s", dir)
		}
		if res, _ := m.Move(ctx, "jana", "data", []string{"b.txt"}, dir); res.Done != 0 {
			t.Errorf("move into %s", dir)
		}
		if res, _ := m.Delete(ctx, "jana", "data", []string{dir + "/" + file}); res.Done != 0 {
			t.Errorf("delete in %s", dir)
		}
		if fr, err := m.UploadOpen(ctx, "jana", "data", dir, "u.txt", 1, false); err == nil {
			fr.f.Close()
			t.Errorf("upload into %s", dir)
		}
		for _, f := range []string{".recycle/petr/secret.txt", "renamed/petr/secret.txt", "renamed/petr/sub/deep.txt", "b.txt"} {
			if _, err := os.Stat(filepath.Join(data, f)); err != nil {
				t.Errorf("%s: %s is gone", dir, f)
			}
		}
	}
}

func TestFilesPrivateFolderItself(t *testing.T) {
	m, data := privateBin(t)
	ctx := context.Background()
	if _, err := m.List(ctx, "jana", "data", "x", 0); err == nil {
		t.Error("the bin listed through a link")
	}
	if _, err := m.Rename(ctx, "jana", "data", "renamed/petr", "mine"); err == nil {
		t.Error("private folder renamed")
	}
	if res, _ := m.Move(ctx, "jana", "data", []string{"renamed/petr"}, "docs"); res.Done != 0 {
		t.Error("private folder moved")
	}
	if res, _ := m.Delete(ctx, "jana", "data", []string{"renamed/petr"}); res.Done != 0 {
		t.Error("private folder deleted")
	}
	// The link itself may go, its target stays.
	if res, _ := m.Delete(ctx, "jana", "data", []string{"x"}); res.Done != 1 {
		t.Errorf("delete the link = %+v", res)
	}
	if _, err := os.Stat(filepath.Join(data, ".recycle", "petr", "secret.txt")); err != nil {
		t.Error("the bin is gone")
	}
}

func TestFilesStillWorkBesideThePrivateBin(t *testing.T) {
	m, _ := privateBin(t)
	ctx := context.Background()
	l, err := m.List(ctx, "jana", "data", "good", 0) // a link inside the share still works
	if err != nil || l.Path != "good" || l.Total != 3 {
		t.Errorf("list good = %+v %v", l, err)
	}
	if fr, err := m.Open(ctx, "jana", "data", "good/a.txt"); err != nil {
		t.Errorf("open good/a.txt = %v", err)
	} else {
		fr.f.Close()
	}
	if l, err := m.List(ctx, "jana", "data", "self", 0); err != nil {
		t.Error(err)
	} else {
		for _, e := range l.Entries {
			if e.Name == ".recycle" {
				t.Error("the bin shows through a link to the share root")
			}
		}
	}
	if _, err := m.List(ctx, "jana", "data", "b.txt", 0); code(err) != CodeInvalid {
		t.Errorf("list a file = %v", err)
	}
	// A private folder opens for its owner and for an administrator.
	db, _ := m.DB()
	for i := range db.Passwd {
		if db.Passwd[i].Name == "jana" {
			db.Passwd[i].UID = os.Getuid()
		}
	}
	if _, err := m.List(ctx, "jana", "data", "renamed/petr", 0); err != nil {
		t.Errorf("owner = %v", err)
	}
	m, _ = privateBin(t)
	m.Recovery = func() string { return "admin" }
	if _, err := m.List(ctx, "admin", "data", "renamed/petr", 0); err != nil {
		t.Errorf("administrator = %v", err)
	}
	if _, err := m.List(ctx, "admin", "data", "x/petr", 0); err == nil {
		t.Error("the bin is not part of the File Station, also for administrators")
	}
}

// A bin folder replaced by a link must not redirect deleted files.
func TestRecycleIntoALinkRefused(t *testing.T) {
	m, vol, _ := filesFixture(t)
	bin := filepath.Join(vol, "bin")
	os.MkdirAll(filepath.Join(bin, ".recycle"), 0o770)
	os.Mkdir(filepath.Join(bin, "elsewhere"), 0o770)
	os.Symlink("../elsewhere", filepath.Join(bin, ".recycle", "jana"))
	if res, _ := m.Delete(context.Background(), "jana", "bin", []string{"old.txt"}); res.Done != 0 {
		t.Error("deleted into a link")
	}
	if _, err := os.Stat(filepath.Join(bin, "old.txt")); err != nil {
		t.Error("the file is gone")
	}
}
