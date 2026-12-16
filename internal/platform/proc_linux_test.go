//go:build linux

package platform

import (
	"syscall"
	"testing"
)

func TestChildAttrLinuxPdeathsig(t *testing.T) {
	attr := ChildAttr()
	if attr == nil || !attr.Setpgid || attr.Pdeathsig != syscall.SIGTERM {
		t.Fatalf("ChildAttr = %+v, ждали Setpgid и Pdeathsig SIGTERM", attr)
	}
}
