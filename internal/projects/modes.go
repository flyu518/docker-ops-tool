package projects

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
)

const (
	defaultPrepareDirMode  = "0775"
	defaultManagedFileMode = "0644"
	defaultRecursiveFile   = "0644"
)

func normalizeMode(value, fallback string) (string, os.FileMode, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		value = fallback
	}
	value = strings.TrimPrefix(value, "0o")
	value = strings.TrimPrefix(value, "0O")
	if value == "" || len(value) > 4 {
		return "", 0, errors.New("权限必须是 0-7777 的八进制值")
	}
	bits, err := strconv.ParseUint(value, 8, 32)
	if err != nil || bits > 0o7777 {
		return "", 0, errors.New("权限必须是 0-7777 的八进制值")
	}
	return fmt.Sprintf("%04o", bits), unixMode(bits), nil
}

func unixMode(bits uint64) os.FileMode {
	mode := os.FileMode(bits & 0o777)
	if bits&0o4000 != 0 {
		mode |= os.ModeSetuid
	}
	if bits&0o2000 != 0 {
		mode |= os.ModeSetgid
	}
	if bits&0o1000 != 0 {
		mode |= os.ModeSticky
	}
	return mode
}
