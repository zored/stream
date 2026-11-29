package main

import (
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

func newBrightness(b *bar, companionDB string) (*brightness, error) {
	ctl, err := readControllerBrightness(companionDB)
	if err != nil {
		return nil, err
	}
	return &brightness{ctl: ctl, bar: b, adjustDisplay: adjustMacDisplayBrightness}, nil
}

func readControllerBrightness(db string) (int, error) {
	out, err := exec.Command("/usr/bin/sqlite3", "-readonly", db,
		"select json_extract(value, '$.config.brightness') from surfaces where id like 'loupedeck:%'").Output()
	if err != nil {
		return 0, fmt.Errorf("read controller brightness from %s: %w", db, err)
	}
	lines := strings.Fields(string(out))
	if len(lines) != 1 {
		return 0, fmt.Errorf("%s: want one loupedeck surface, got %q", db, out)
	}
	return strconv.Atoi(lines[0])
}

func adjustMacDisplayBrightness(amount int) (int, error) {
	level, err := readDisplayBrightness()
	if err != nil {
		return 0, err
	}
	level = max(0, min(100, level+amount))
	if err := writeDisplayBrightness(level); err != nil {
		return 0, err
	}
	return level, nil
}
