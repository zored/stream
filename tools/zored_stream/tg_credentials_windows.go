package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	credentialLibrary = windows.NewLazySystemDLL("advapi32.dll")
	readCredential    = credentialLibrary.NewProc("CredReadW")
	freeCredential    = credentialLibrary.NewProc("CredFree")
)

type windowsCredential struct {
	flags, kind     uint32
	target, comment *uint16
	lastWritten     windows.Filetime
	blobSize        uint32
	blob            *uint16
}

func telegramCredential(ctx context.Context, account string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	name := "tg-digest/" + account
	target, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return "", err
	}
	const generic = 1
	var credential *windowsCredential
	ok, _, err := readCredential.Call(uintptr(unsafe.Pointer(target)), generic, 0, uintptr(unsafe.Pointer(&credential)))
	if ok == 0 {
		return "", fmt.Errorf("Windows Credential Manager %s: %w", name, err)
	}
	defer freeCredential.Call(uintptr(unsafe.Pointer(credential)))
	if credential.blob == nil || credential.blobSize == 0 || credential.blobSize%2 != 0 {
		return "", errors.New("Telegram credential must contain a UTF-16 password")
	}
	value := strings.TrimSpace(windows.UTF16ToString(unsafe.Slice(credential.blob, credential.blobSize/2)))
	if value == "" {
		return "", fmt.Errorf("Windows Credential Manager %s: empty password", name)
	}
	return value, nil
}
