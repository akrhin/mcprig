//go:build !unix

package toolout

import "io/fs"

// ownedBySelf вне Unix не проверяет владельца: проверка прав там своя (ACL).
func ownedBySelf(fs.FileInfo) bool { return true }

// securePerm вне Unix не проверяет биты прав: доступом управляет ACL.
func securePerm(fs.FileInfo) bool { return true }
