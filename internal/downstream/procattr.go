package downstream

import (
	"syscall"

	"github.com/akrhin/mcprig/internal/platform"
)

// childAttr — атрибуты прямого ребёнка набора: своя группа процессов (и
// Pdeathsig на Linux как бэкстоп), на Windows — новая группа процессов;
// дерево там гасит Job Object.
func childAttr() *syscall.SysProcAttr { return platform.ChildAttr() }
