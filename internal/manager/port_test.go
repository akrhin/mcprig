package manager

import (
	"net"
	"testing"
)

// portInUse обязан видеть слушателя на конкретном адресе, даже когда бинд на
// wildcard удался (macOS и Windows это разрешают). Подменяем пробу биндом на
// «всегда свободно»: без dial-проверки порт считался бы свободным.
func TestPortInUseDetectsListenerWhenWildcardBindSucceeds(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port

	permissiveBind := func(string, int) error { return nil }
	if !portInUseWith(permissiveBind, "0.0.0.0", port) {
		t.Fatalf("порт %d занят на 127.0.0.1, а portInUseWith при успешном бинде считает его свободным", port)
	}
	if !portInUse("0.0.0.0", port) {
		t.Fatalf("portInUse не видит слушателя на 127.0.0.1:%d", port)
	}

	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	if portInUseWith(permissiveBind, "0.0.0.0", port) {
		t.Fatalf("освобождённый порт %d всё ещё занят", port)
	}
}

// Слушатель на адресе интерфейса (не loopback) тоже занимает wildcard-порт:
// набор слушает 0.0.0.0, и чужой бинд на 10.x/192.168.x с ним конфликтует.
func TestPortInUseSeesListenerOnInterfaceAddr(t *testing.T) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	host := ""
	for _, a := range addrs {
		ipNet, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		if v4 := ipNet.IP.To4(); v4 != nil && !v4.IsLoopback() && !v4.IsLinkLocalUnicast() {
			host = v4.String()
			break
		}
	}
	if host == "" {
		t.Skip("нет не-loopback IPv4-адреса интерфейса")
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(host, "0"))
	if err != nil {
		t.Fatalf("занять порт на %s: %v", host, err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port

	permissiveBind := func(string, int) error { return nil }
	if !portInUseWith(permissiveBind, "0.0.0.0", port) {
		t.Fatalf("порт %d занят на %s, а portInUseWith считает его свободным", port, host)
	}
}
