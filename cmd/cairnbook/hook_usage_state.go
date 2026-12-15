package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// usageHeadBytes is how much of the start of a transcript the offset file remembers, as a SHA-256, to tell a file
// that was replaced from one that grew (DESIGN §4.1, "Where the offset lives").
const usageHeadBytes = 4 << 10

// usageStateMaxAge is how long an offset file may go untouched before SessionEnd removes it. A transcript idle for
// this long is not coming back, and a restart from 0 would be safe in any case: the server de-duplicates by message id.
const usageStateMaxAge = 90 * 24 * time.Hour

// usageState is the content of one offset file: where the next read of one transcript starts, and enough of the
// file as it was to notice that it has since been replaced or cut short. It holds a byte count, a length and a
// hash, and no text and no path.
type usageState struct {
	// Offset is where the next read starts: the end of the last record the server answered for, or the reader's own
	// end of the last whole line once every batch of a run has been answered.
	Offset int64 `json:"offset"`
	// Size is the size of the transcript when the state was saved.
	Size int64 `json:"size"`
	// HeadLen is how many bytes of the start of the file HeadSHA256 covers: at most usageHeadBytes.
	HeadLen int `json:"head_len"`
	// HeadSHA256 is the hex SHA-256 of the first HeadLen bytes of the file when the state was saved.
	HeadSHA256 string `json:"head_sha256"`
}

// usageStore is the folder of offset files. There is one small JSON file for each transcript, named by the hex
// SHA-256 of the transcript's path so that the path is not kept as text. The folder is 0700 and each file 0600.
type usageStore struct {
	dir string
}

// openUsageStore returns the store under os.UserCacheDir()/cairnbook/usage. It makes no folder: save does, so a run
// that sends nothing leaves no trace on disk. The error is os.UserCacheDir's, when it finds no cache folder.
func openUsageStore() (usageStore, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return usageStore{}, err
	}
	return usageStore{dir: filepath.Join(cache, "cairnbook", "usage")}, nil
}

// file returns the path of the offset file for the transcript at path.
func (s usageStore) file(path string) string {
	sum := sha256.Sum256([]byte(path))
	return filepath.Join(s.dir, hex.EncodeToString(sum[:])+".json")
}

// start returns the offset to read the transcript f (the open file at path) from: the saved offset, or 0 when there
// is none, when it cannot be read, or when the file is no longer the one it was saved for. The file was replaced
// or cut short when it is now smaller than the saved offset or than the saved size, shorter than the saved head,
// or its head hashes differently. A restart from 0 is safe: the server de-duplicates by message id (CONTRACT §9
// item 66). The first return value is 0 and the second says why, for a restart the caller may report; the reason
// is "" for an ordinary start.
func (s usageStore) start(f *os.File, size int64) (offset int64, restartReason string) {
	raw, err := os.ReadFile(s.file(f.Name()))
	if errors.Is(err, os.ErrNotExist) {
		return 0, ""
	}
	if err != nil {
		return 0, "the offset file cannot be read"
	}
	var st usageState
	if err := json.Unmarshal(raw, &st); err != nil || st.Offset < 0 || st.HeadLen < 0 || st.HeadLen > usageHeadBytes {
		return 0, "the offset file is not valid"
	}
	if size < st.Offset || size < st.Size || int64(st.HeadLen) > size {
		return 0, "the transcript is shorter than when its offset was saved"
	}
	head := make([]byte, st.HeadLen)
	if _, err := f.ReadAt(head, 0); err != nil && !errors.Is(err, io.EOF) {
		return 0, "the head of the transcript cannot be read"
	}
	sum := sha256.Sum256(head)
	if hex.EncodeToString(sum[:]) != st.HeadSHA256 {
		return 0, "the transcript was replaced"
	}
	return st.Offset, ""
}

// save records offset as where the next read of the transcript f starts. The size and the head are taken from f
// itself, the file the records were read from, so a file replaced after the read does not pass for the old one at
// the next run. The state is written to a temporary name and renamed into place, so a crash leaves the old state.
func (s usageStore) save(f *os.File, offset int64) error {
	st, err := f.Stat()
	if err != nil {
		return err
	}
	head := make([]byte, min(st.Size(), usageHeadBytes))
	n, err := f.ReadAt(head, 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	sum := sha256.Sum256(head[:n])
	raw, err := json.Marshal(usageState{Offset: offset, Size: st.Size(), HeadLen: n, HeadSHA256: hex.EncodeToString(sum[:])})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.dir, "state-*.tmp") // created 0600
	if err != nil {
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), s.file(f.Name())); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}

// sweep removes the offset files and the leftover temporary files not touched for usageStateMaxAge before now. It
// runs on SessionEnd. A missing folder is not an error. It returns how many it removed and the first failure, and
// goes on past a failure, since one stubborn file must not keep the rest.
func (s usageStore) sweep(now time.Time) (int, error) {
	entries, err := os.ReadDir(s.dir)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	var first error
	removed := 0
	for _, e := range entries {
		name := e.Name()
		if !e.Type().IsRegular() || !(strings.HasSuffix(name, ".json") || strings.HasSuffix(name, ".tmp")) {
			continue
		}
		info, err := e.Info()
		if err != nil || now.Sub(info.ModTime()) <= usageStateMaxAge {
			continue
		}
		if err := os.Remove(filepath.Join(s.dir, name)); err != nil {
			if first == nil {
				first = err
			}
			continue
		}
		removed++
	}
	return removed, first
}
