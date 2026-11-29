package main

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
)

func telegramCredential(ctx context.Context, account string) (string, error) {
	out, err := exec.CommandContext(ctx, "/usr/bin/security", "find-generic-password", "-s", "tg-digest", "-a", account, "-w").Output()
	if err != nil {
		return "", fmt.Errorf("keychain tg-digest/%s: %w", account, err)
	}
	return strings.TrimSpace(string(out)), nil
}
