package upgrade

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
	"strings"
)

const maxBinaryBytes = 100 * 1024 * 1024

var sha256HexRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

// ParseChecksums finds and validates the expected lowercase SHA256 digest for assetName
// inside a checksums.txt payload, rejecting path separators or traversal segments.
func ParseChecksums(data []byte, assetName string) (string, error) {
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		fields := strings.Fields(trimmed)
		if len(fields) < 2 {
			continue
		}
		sha := strings.ToLower(fields[0])
		file := strings.TrimPrefix(fields[1], "*")
		if file == "" || strings.ContainsAny(file, `/\`) || strings.Contains(file, "..") {
			continue
		}
		if file == assetName {
			if !sha256HexRe.MatchString(sha) {
				return "", fmt.Errorf("invalid SHA256 digest %q for %s", fields[0], assetName)
			}
			return sha, nil
		}
	}
	return "", fmt.Errorf("checksum entry for %s not found in checksums.txt", assetName)
}

// ExtractBinaryFromTarGz validates all tar entries (rejecting traversal, absolute paths,
// and symlinks/hardlinks) and extracts binName.
func ExtractBinaryFromTarGz(archive []byte, binName string) ([]byte, error) {
	gzr, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, fmt.Errorf("open gzip stream: %w", err)
	}
	defer gzr.Close()

	tr := tar.NewReader(gzr)
	var found []byte
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read tar entry: %w", err)
		}
		cleaned, err := validateArchiveEntryPath(hdr.Name)
		if err != nil {
			return nil, err
		}
		if hdr.Typeflag == tar.TypeSymlink || hdr.Typeflag == tar.TypeLink {
			return nil, fmt.Errorf("archive entry %q is a symlink or hardlink (rejected)", hdr.Name)
		}
		if cleaned == binName && (hdr.Typeflag == tar.TypeReg || hdr.Typeflag == tar.TypeRegA) {
			data, err := readBounded(tr, maxBinaryBytes)
			if err != nil {
				return nil, fmt.Errorf("read %s from tar: %w", binName, err)
			}
			found = data
		}
	}
	if found == nil {
		return nil, fmt.Errorf("archive did not contain %s", binName)
	}
	return found, nil
}

// ExtractBinaryFromZip validates all zip entries (rejecting traversal, absolute paths,
// and symlinks) and extracts binName.
func ExtractBinaryFromZip(archive []byte, binName string) ([]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return nil, fmt.Errorf("open zip archive: %w", err)
	}

	var found []byte
	for _, f := range zr.File {
		cleaned, err := validateArchiveEntryPath(f.Name)
		if err != nil {
			return nil, err
		}
		if f.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("archive entry %q is a symlink (rejected)", f.Name)
		}
		if cleaned == binName && !f.FileInfo().IsDir() {
			rc, err := f.Open()
			if err != nil {
				return nil, fmt.Errorf("open %s in zip: %w", binName, err)
			}
			data, readErr := readBounded(rc, maxBinaryBytes)
			_ = rc.Close()
			if readErr != nil {
				return nil, fmt.Errorf("read %s from zip: %w", binName, readErr)
			}
			found = data
		}
	}
	if found == nil {
		return nil, fmt.Errorf("archive did not contain %s", binName)
	}
	return found, nil
}

func validateArchiveEntryPath(rawName string) (string, error) {
	if rawName == "" {
		return "", fmt.Errorf("archive contains empty entry name")
	}
	if strings.ContainsRune(rawName, 0) {
		return "", fmt.Errorf("archive entry %q contains NUL byte", rawName)
	}
	if strings.HasPrefix(rawName, "/") || strings.HasPrefix(rawName, `\`) || strings.Contains(rawName, `\`) {
		return "", fmt.Errorf("archive entry %q uses absolute or backslash path (rejected)", rawName)
	}
	if len(rawName) >= 2 && rawName[1] == ':' {
		return "", fmt.Errorf("archive entry %q uses drive-letter path (rejected)", rawName)
	}
	for _, seg := range strings.Split(rawName, "/") {
		if seg == ".." {
			return "", fmt.Errorf("archive entry %q contains path traversal (rejected)", rawName)
		}
	}
	cleaned := path.Clean(rawName)
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") || path.IsAbs(cleaned) {
		return "", fmt.Errorf("archive entry %q escapes archive root (rejected)", rawName)
	}
	return cleaned, nil
}

func readBounded(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("payload exceeds %d byte limit", limit)
	}
	return data, nil
}
