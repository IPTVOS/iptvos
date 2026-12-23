package ingest

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"io"
	"os"
)

// QuickPart is how much of the start and of the end of a file the quick
// hash reads.
const QuickPart = 4 << 20

// QuickHash is SHA-256 over the size and the first and last 4 MB of a file
// (the whole file when it is shorter than 8 MB). Two files with the same
// quick hash are only candidates: the full hash decides.
func QuickHash(path string) (hash string, size int64, err error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	return QuickHashFile(f)
}

// QuickHashFile is QuickHash of an open file (read from its start).
func QuickHashFile(f *os.File) (hash string, size int64, err error) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", 0, err
	}
	st, err := f.Stat()
	if err != nil {
		return "", 0, err
	}
	size = st.Size()
	h := sha256.New()
	var n [8]byte
	binary.BigEndian.PutUint64(n[:], uint64(size))
	h.Write(n[:])
	if size <= 2*QuickPart {
		if _, err := io.Copy(h, f); err != nil {
			return "", 0, err
		}
	} else {
		if _, err := io.CopyN(h, f, QuickPart); err != nil {
			return "", 0, err
		}
		if _, err := io.Copy(h, io.NewSectionReader(f, size-QuickPart, QuickPart)); err != nil {
			return "", 0, err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), size, nil
}

// FullHash is SHA-256 over the whole file. It stops when ctx ends.
func FullHash(ctx context.Context, path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	return FullHashFile(ctx, f)
}

// FullHashFile is FullHash of an open file (read from its start).
func FullHashFile(ctx context.Context, f *os.File) (string, error) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	h := sha256.New()
	buf := make([]byte, 1<<20)
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n, err := f.Read(buf)
		h.Write(buf[:n])
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
