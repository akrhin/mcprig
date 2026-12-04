//go:build !linux

package manager

// listenerOwned вне Linux не читает дескрипторы процессов; known=false
// оставляет проверку запасному варианту по выходу процесса.
func listenerOwned(int, int) (owned, known bool) { return false, false }
