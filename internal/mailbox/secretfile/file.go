// Package secretfile reads a mailbox credential from a protected local file.
package secretfile

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
)

const maxSecretBytes = 16 << 10

type Source struct {
	Path string
}

func New(path string) (*Source, error) {
	if strings.TrimSpace(path) == "" || strings.TrimSpace(path) != path {
		return nil, errors.New("mailbox credential file path is required")
	}
	return &Source{Path: path}, nil
}

// Secret reads the credential only when the provider needs it. The file must
// be a private regular file; symlinks and group/world-readable files fail closed.
func (s *Source) Secret(ctx context.Context) (string, error) {
	if s == nil || s.Path == "" {
		return "", errors.New("mailbox credential file source is not initialized")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	info, err := os.Lstat(s.Path)
	if err != nil {
		return "", errors.New("mailbox credential file is unavailable")
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return "", errors.New("mailbox credential file must be a private regular file")
	}
	if info.Size() > maxSecretBytes {
		return "", errors.New("mailbox credential file exceeds size limit")
	}
	file, err := os.Open(s.Path)
	if err != nil {
		return "", errors.New("mailbox credential file cannot be opened")
	}
	defer file.Close()
	openedInfo, err := file.Stat()
	if err != nil || !openedInfo.Mode().IsRegular() || openedInfo.Mode().Perm()&0077 != 0 || !os.SameFile(info, openedInfo) {
		return "", errors.New("mailbox credential file changed during open or is not private")
	}
	currentInfo, err := os.Lstat(s.Path)
	if err != nil || currentInfo.Mode()&os.ModeSymlink != 0 || !os.SameFile(openedInfo, currentInfo) {
		return "", errors.New("mailbox credential file path changed during open")
	}
	if openedInfo.Size() > maxSecretBytes {
		return "", errors.New("mailbox credential file exceeds size limit")
	}
	data, err := io.ReadAll(io.LimitReader(file, maxSecretBytes+1))
	if err != nil || len(data) > maxSecretBytes {
		return "", errors.New("mailbox credential file cannot be read within size limit")
	}
	secret := strings.TrimRight(string(data), "\r\n")
	if secret == "" || strings.ContainsAny(secret, "\x00\r\n") {
		return "", errors.New("mailbox credential file is empty or malformed")
	}
	return secret, nil
}
