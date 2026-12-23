//go:build unix

package server

import (
	"context"
	"os"
	"strings"
	"testing"
)

// TestStatusOwnerCheck checks the refusal for a database the running user does not own, with a user
// id other than the real one (a test cannot chown a file), and passes for the real owner.
func TestStatusOwnerCheck(t *testing.T) {
	_, path := newStatusDB(t, "cairnbook.db")
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkStatusOwnerAs(path, fi, os.Geteuid()); err != nil {
		t.Errorf("the owner was refused: %v", err)
	}
	err = checkStatusOwnerAs(path, fi, os.Geteuid()+1)
	if err == nil || !strings.Contains(err.Error(), "run db status as the user that owns the database") {
		t.Errorf("err = %v, want a refusal that says to run it as the service user", err)
	}
}

// TestDBStatusRefusesAFileAnotherUserOwns runs DBStatus on a file that really is owned by root (the
// hosts file), as a user who is not root. The run stops at the owner check, before anything is opened.
// It skips where there is no such file, or where the tests run as root.
func TestDBStatusRefusesAFileAnotherUserOwns(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root: the hosts file is owned by the running user")
	}
	if _, err := os.Stat("/etc/hosts"); err != nil {
		t.Skip("no /etc/hosts")
	}
	_, err := DBStatus(context.Background(), "/etc/hosts")
	if err == nil || !strings.Contains(err.Error(), "not by the user running this command") {
		t.Fatalf("err = %v, want the owner refusal", err)
	}
}
