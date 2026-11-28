package videodl

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// Attach copies a video file made by hand (e.g. downloaded from another site) into the video directory under a name the server
// generates, after checking that it is an MP4 the projector plays (the same check as for the downloaded videos). It returns the
// name and the size; the caller records it in the database.
func Attach(dir, src string) (name string, size int64, err error) {
	st, err := os.Stat(src)
	if err != nil {
		return "", 0, err
	}
	if !st.Mode().IsRegular() {
		return "", 0, fmt.Errorf("%s is not a file", src)
	}
	if err := checkMP4(src); err != nil {
		return "", 0, err
	}
	if err := os.MkdirAll(filepath.Join(dir, ".part"), 0o755); err != nil {
		return "", 0, err
	}
	name, err = randomName()
	if err != nil {
		return "", 0, err
	}
	in, err := os.Open(src)
	if err != nil {
		return "", 0, err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Join(dir, ".part"), "attach-*")
	if err != nil {
		return "", 0, err
	}
	defer os.Remove(tmp.Name()) // gone after the rename, removed when something failed
	n, err := io.Copy(tmp, in)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", 0, err
	}
	if n != st.Size() {
		return "", 0, errors.New("the copy is shorter than the file")
	}
	if err := os.Rename(tmp.Name(), filepath.Join(dir, name)); err != nil {
		return "", 0, err
	}
	return name, n, nil
}
