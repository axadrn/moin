package daemon

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

func unpackFile(path, dir string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	return unpack(file, dir)
}

const maxUnpackedSize = 1 << 30

var errUnpackTooBig = errors.New("Your app's files are too big once unpacked")

func unpack(source io.Reader, dir string) error {
	return unpackLimited(source, dir, maxUnpackedSize)
}

func unpackLimited(source io.Reader, dir string, limit int64) error {
	archive, err := gzip.NewReader(source)
	if err != nil {
		return fmt.Errorf("unpack: %w", err)
	}
	defer archive.Close()
	reader := tar.NewReader(archive)
	var written int64
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("unpack: %w", err)
		}
		n, err := unpackEntry(dir, header, reader, limit-written)
		if err != nil {
			return fmt.Errorf("unpack: %w", err)
		}
		written += n
	}
}

func unpackEntry(dir string, header *tar.Header, reader io.Reader, remaining int64) (int64, error) {
	target := filepath.Join(dir, filepath.FromSlash(header.Name))
	if !within(dir, target) {
		return 0, fmt.Errorf("%s leaves the source directory", header.Name)
	}
	switch header.Typeflag {
	case tar.TypeDir:
		return 0, os.MkdirAll(target, 0o755)
	case tar.TypeReg:
		if header.Size < 0 || header.Size > remaining {
			return 0, errUnpackTooBig
		}
		return writeFile(target, reader, header.FileInfo().Mode(), remaining)
	}
	return 0, nil
}

func writeFile(path string, content io.Reader, mode fs.FileMode, limit int64) (int64, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return 0, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, (mode.Perm()&0o755)|0o600)
	if err != nil {
		return 0, err
	}
	written, err := io.Copy(file, io.LimitReader(content, limit+1))
	closeErr := file.Close()
	if err == nil && written > limit {
		_ = os.Remove(path)
		return written, errUnpackTooBig
	}
	return written, errors.Join(err, closeErr)
}

func within(dir, path string) bool {
	relative, err := filepath.Rel(dir, path)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) && !filepath.IsAbs(relative)
}
