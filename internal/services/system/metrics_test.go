package system

import (
	"strings"
	"testing"
	"testing/iotest"
)

func TestCountOnlineCPUs(t *testing.T) {
	stat := "cpu  29 0 41 253\ncpu0 14 0 20 126\ncpu3 15 0 21 127\nintr " + strings.Repeat("0 ", 40000) + "\n"
	if got := countOnlineCPUs(strings.NewReader(stat)); got != 2 {
		t.Fatalf("countOnlineCPUs with sparse CPU IDs = %d, want 2", got)
	}
	if got := countOnlineCPUs(strings.NewReader("cpu  29 0 41 253\nintr 42\n")); got != 0 {
		t.Fatalf("countOnlineCPUs with only aggregate totals = %d, want 0", got)
	}
	if got := countOnlineCPUs(iotest.ErrReader(iotest.ErrTimeout)); got != 0 {
		t.Fatalf("countOnlineCPUs with unavailable statistics = %d, want 0", got)
	}
}
