package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestPrintUsageUsesDoubleDashFlags(t *testing.T) {
	var buf bytes.Buffer
	printUsage(&buf)
	out := buf.String()

	for _, want := range []string{"--name", "--control", "-q, --quiet"} {
		if !strings.Contains(out, want) {
			t.Fatalf("printUsage output missing %q", want)
		}
	}

	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "  -name ") {
			t.Fatalf("printUsage contains single-dash flag line %q", line)
		}
	}
}
