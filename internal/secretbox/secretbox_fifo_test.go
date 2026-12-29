//go:build unix

package secretbox

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestOpenKeyFileDoesNotWaitOnAFifo: openKeyFile is the only step between the path and the file Load reads, so
// a FIFO at the path (including one swapped in just before the open) must neither block it nor look regular.
// The test calls it directly, with a FIFO that has no writer, under a deadline.
func TestOpenKeyFileDoesNotWaitOnAFifo(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fifo-key-file")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Skipf("this file system makes no FIFO: %v", err)
	}
	t.Cleanup(func() { // lets a blocked open go, so the goroutine ends
		if f, err := os.OpenFile(path, os.O_RDWR, 0); err == nil {
			f.Close()
		}
	})
	type result struct {
		regular bool
		err     error
	}
	done := make(chan result, 1)
	go func() {
		f, info, err := openKeyFile(path)
		if err != nil {
			done <- result{err: err}
			return
		}
		f.Close()
		done <- result{regular: info.Mode().IsRegular()}
	}()
	select {
	case r := <-done:
		if r.err != nil || r.regular {
			t.Fatalf("openKeyFile of a FIFO: regular=%v, err=%v; want an open file that is not regular", r.regular, r.err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("openKeyFile of a FIFO did not return within 3s: it is blocked in open")
	}
}

// TestLoadRefusesAFifoWithoutHanging: a FIFO named as the key file is refused as "not a regular file". Opening
// a FIFO for reading blocks until a writer appears, so a Load that opens before it checks the kind would hang
// the server at start. The test runs Load in a goroutine with a deadline, so a hang is a failure and not a
// stuck test run.
func TestLoadRefusesAFifoWithoutHanging(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fifo-key-file")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Skipf("this file system makes no FIFO: %v", err)
	}
	// If Load is blocked in open, this lets it go (a read-write open of a FIFO does not wait) so the goroutine ends.
	t.Cleanup(func() {
		if f, err := os.OpenFile(path, os.O_RDWR, 0); err == nil {
			f.Close()
		}
	})
	done := make(chan error, 1)
	go func() {
		_, err := Load(path, "")
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "not a regular file") {
			t.Fatalf("Load of a FIFO = %v, want the refusal \"not a regular file\"", err)
		}
		if strings.Contains(err.Error(), "fifo-key-file") {
			t.Errorf("the error names the path: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Load of a FIFO did not return within 3s: it is blocked in open")
	}
}
