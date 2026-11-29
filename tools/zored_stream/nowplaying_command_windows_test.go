package main

import (
	"bufio"
	"net"
	"testing"
	"time"
)

func TestMediaCommandWriterSendsSeek(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	_, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	old := mediaCommandPort
	mediaCommandPort = port
	defer func() { mediaCommandPort = old }()
	got := make(chan string, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		line, _ := bufio.NewReader(conn).ReadString('\n')
		got <- line
	}()
	if _, err := (mediaCommandWriter{}).Write([]byte("seek 42.000\n")); err != nil {
		t.Fatal(err)
	}
	select {
	case line := <-got:
		if line != "seek 42.000\n" {
			t.Fatalf("command = %q", line)
		}
	case <-time.After(time.Second):
		t.Fatal("helper did not receive command")
	}
}
