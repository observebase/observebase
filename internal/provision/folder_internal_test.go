package provision

import (
	"errors"
	"io/fs"
	"testing"
)

func TestOnlyAWorkspaceFolderThatDoesNotExistYetIsQuiet(t *testing.T) {
	missing := &fs.PathError{Op: "lstat", Path: "/provision/acme", Err: fs.ErrNotExist}
	denied := &fs.PathError{Op: "open", Path: "/provision/acme", Err: fs.ErrPermission}
	cases := []struct {
		name      string
		ownFolder bool
		err       error
		want      bool
	}{
		{"a workspace folder not made yet", true, missing, true},
		{"a workspace folder that cannot be opened", true, denied, false},
		{"the top-level folder missing", false, missing, false},
		{"another failure", true, errors.New("boom"), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := &Provisioner{ownFolder: c.ownFolder}
			if got := p.folderNotMadeYet(c.err); got != c.want {
				t.Errorf("folderNotMadeYet = %v, want %v", got, c.want)
			}
		})
	}
}
