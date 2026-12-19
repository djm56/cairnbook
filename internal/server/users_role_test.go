package server

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/djm56/cairnbook/internal/core"
)

// TestAddUserRefusesABadRoleBeforeOpeningTheDatabase checks that a role that is none of admin,
// operator and viewer is refused before any database is opened, so a path that does not exist
// stays absent. The command line checks the role itself, so the test calls AddUser directly.
func TestAddUserRefusesABadRoleBeforeOpeningTheDatabase(t *testing.T) {
	for _, role := range []string{"", "agent", "root", "Admin"} {
		db := filepath.Join(t.TempDir(), "cairnbook.db")
		_, err := AddUser(context.Background(), db, core.ServerUserCreateRequest{
			Username: "ana", Role: role, Generate: true,
		})
		if err == nil || !strings.Contains(err.Error(), "the role must be admin, operator or viewer") {
			t.Errorf("role %q: error %v, want the role refusal", role, err)
		}
		for _, f := range dbFiles(t, db) {
			t.Errorf("role %q: a refused add made %s", role, f)
		}
		if _, statErr := os.Stat(db); !errors.Is(statErr, fs.ErrNotExist) {
			t.Errorf("role %q: the database exists after a refused add (stat error %v)", role, statErr)
		}
	}
}
