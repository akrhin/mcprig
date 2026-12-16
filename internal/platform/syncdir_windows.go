//go:build windows

package platform

import "os"

// SyncDir на Windows — no-op: каталоги не поддерживают FlushFileBuffers, а
// rename в NTFS виден после закрытия дескриптора. Durability каталога на
// уровне ФС не гарантируется: после сбоя питания последний rename может не
// сохраниться, хотя файл до rename сброшен на диск. Граница честно вынесена
// в docs/decisions.
func SyncDir(_ *os.File) error { return nil }
