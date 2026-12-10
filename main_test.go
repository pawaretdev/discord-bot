package main

import (
	"bytes"
	"log"
	"testing"
)

func TestLevelWriterRoutesByLevel(t *testing.T) {
	var out, errOut bytes.Buffer
	l := log.New(levelWriter{out: &out, err: &errOut}, "", log.LstdFlags)

	l.Print("Global commands registered")
	l.Printf("WARN unknown command: %s", "x")
	l.Printf("ERROR ping reply: %v", "boom")

	if got := out.String(); !bytes.Contains(out.Bytes(), []byte("Global commands registered")) || !bytes.Contains(out.Bytes(), []byte("WARN unknown")) || bytes.Contains(out.Bytes(), []byte("ERROR")) {
		t.Fatalf("stdout = %q", got)
	}
	if got := errOut.String(); !bytes.Contains(errOut.Bytes(), []byte("ERROR ping reply: boom")) || bytes.Contains(errOut.Bytes(), []byte("registered")) {
		t.Fatalf("stderr = %q", got)
	}
}
