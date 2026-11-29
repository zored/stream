package main

import (
	"io"
	"os/exec"
)

func nowPlayingCommand(script, lib string) *exec.Cmd {
	return exec.Command("/usr/bin/perl", script, lib)
}

func nowPlayingWriter(in io.Writer) io.Writer { return in }
