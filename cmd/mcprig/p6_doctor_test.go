package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// writeDoctorTLSPair пишет самоподписанную пару для loopback и
// panel.example.test: общая положительная фикстура; тесты с ограниченными
// SAN строят пару через writeDoctorTLSPairSAN.
func writeDoctorTLSPair(t *testing.T) (certFile, keyFile string) {
	t.Helper()
	return writeDoctorTLSPairSAN(t, []net.IP{net.ParseIP("127.0.0.1")}, []string{"localhost", "panel.example.test"})
}

func writeDoctorTLSPairSAN(t *testing.T, ips []net.IP, dns []string) (certFile, keyFile string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	tmpl := x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: "mcprig-doctor-test"},
		NotBefore:    time.Now().Add(-time.Minute),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  ips,
		DNSNames:     dns,
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("CreateCertificate: %v", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatalf("MarshalECPrivateKey: %v", err)
	}
	dir := t.TempDir()
	certFile = filepath.Join(dir, "cert.pem")
	keyFile = filepath.Join(dir, "key.pem")
	if err := os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatalf("cert: %v", err)
	}
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		t.Fatalf("key: %v", err)
	}
	return certFile, keyFile
}

func stubDoctorPanelOK(t *testing.T) {
	t.Helper()
	old := doctorPanelHealthz
	doctorPanelHealthz = func(string, string, *tls.Config) (int, error) { return http.StatusOK, nil }
	t.Cleanup(func() { doctorPanelHealthz = old })
}

func stubDoctorSandboxOK(t *testing.T) {
	t.Helper()
	old := doctorSandboxProbe
	doctorSandboxProbe = func() error { return nil }
	t.Cleanup(func() { doctorSandboxProbe = old })
}

func doctorTestOptions(configPath, dataDir string, port int) doctorOptions {
	return doctorOptions{
		ConfigPath: configPath,
		DataDir:    dataDir,
		BindIP:     "0.0.0.0",
		PanelHost:  "127.0.0.1",
		PanelPort:  1,
		FirstPort:  port,
		LastPort:   port,
		Version:    "test",
		Executable: "/bin/mcprig",
	}
}

func startDoctorTLSPanel(t *testing.T, certFile, keyFile string) (*httptest.Server, string, int) {
	t.Helper()
	pair, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		t.Fatalf("LoadX509KeyPair: %v", err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{pair}}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	host, portText, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatalf("адрес TLS-панели: %v", err)
	}
	port, _ := strconv.Atoi(portText)
	return srv, host, port
}

// Нативная TLS-панель проверяется по https с доверием сертификату из
// MCPRIG_TLS_CERT; отсутствующая/битая пара и чужой сертификат — проблемы.
func TestP6DoctorTLSPanel(t *testing.T) {
	port := doctorFreePort(t)
	dataDir := t.TempDir()
	writeDoctorFile(t, filepath.Join(dataDir, registryFileForDoctorTest()),
		`{"version":1,"nextPort":`+strconv.Itoa(port)+`,"servers":[],"sets":[]}`)
	configPath := filepath.Join(t.TempDir(), "servers.json")
	writeDoctorFile(t, configPath, `{"servers":[]}`)
	stubDoctorSandboxOK(t)

	t.Run("healthy TLS panel passes", func(t *testing.T) {
		certFile, keyFile := writeDoctorTLSPair(t)
		_, host, panelPort := startDoctorTLSPanel(t, certFile, keyFile)
		o := doctorTestOptions(configPath, dataDir, port)
		o.PanelHost = host
		o.PanelPort = panelPort
		o.PanelTLS = true
		o.TLSCertSet = true
		o.TLSKeySet = true
		o.TLSCertPath = certFile
		o.TLSKeyPath = keyFile
		o.PublicURL = "https://panel.example.test"
		rep := buildDoctorReport(o, doctorLine{}, false)
		if !rep.OK || rep.Problems != 0 {
			t.Fatalf("здоровая TLS-панель: проблем %d:\n%s", rep.Problems, renderDoctor(rep))
		}
		if out := string(renderDoctor(rep)); !strings.Contains(out, "панель 127.0.0.1:"+strconv.Itoa(panelPort)+": /healthz 200") {
			t.Fatalf("нет успешной проверки TLS-панели:\n%s", out)
		}
	})

	t.Run("local loopback SAN behind HTTPS proxy with separate public cert passes", func(t *testing.T) {
		// Внешний прокси на proxy.example.test терминирует TLS своим отдельным
		// сертификатом, а локальная панель отдаёт сертификат только с SAN 127.0.0.1.
		certFile, keyFile := writeDoctorTLSPairSAN(t, []net.IP{net.ParseIP("127.0.0.1")}, nil)
		_, host, panelPort := startDoctorTLSPanel(t, certFile, keyFile)
		o := doctorTestOptions(configPath, dataDir, port)
		o.PanelHost = host
		o.PanelPort = panelPort
		o.PanelTLS = true
		o.TLSCertSet = true
		o.TLSKeySet = true
		o.TLSCertPath = certFile
		o.TLSKeyPath = keyFile
		o.PublicURL = "https://proxy.example.test"
		rep := buildDoctorReport(o, doctorLine{}, false)
		if !rep.OK || rep.Problems != 0 {
			t.Fatalf("локальный SAN 127.0.0.1 за HTTPS-прокси не прошёл: проблем %d:\n%s", rep.Problems, renderDoctor(rep))
		}
		if out := string(renderDoctor(rep)); !strings.Contains(out, "панель 127.0.0.1:"+strconv.Itoa(panelPort)+": /healthz 200") {
			t.Fatalf("нет успешной проверки TLS-панели за прокси:\n%s", out)
		}
	})

	t.Run("DNS-only SAN with wildcard bind passes via public HTTPS host", func(t *testing.T) {
		certFile, keyFile := writeDoctorTLSPairSAN(t, nil, []string{"panel.example.test"})
		_, _, panelPort := startDoctorTLSPanel(t, certFile, keyFile)
		o := doctorTestOptions(configPath, dataDir, port)
		o.PanelHost = "0.0.0.0"
		o.PanelPort = panelPort
		o.PanelTLS = true
		o.TLSCertSet = true
		o.TLSKeySet = true
		o.TLSCertPath = certFile
		o.TLSKeyPath = keyFile
		o.PublicURL = "https://panel.example.test"
		rep := buildDoctorReport(o, doctorLine{}, false)
		if !rep.OK || rep.Problems != 0 {
			t.Fatalf("DNS-only сертификат не прошёл при dial на loopback: проблем %d:\n%s", rep.Problems, renderDoctor(rep))
		}
		if out := string(renderDoctor(rep)); !strings.Contains(out, "панель 127.0.0.1:"+strconv.Itoa(panelPort)+": /healthz 200") {
			t.Fatalf("нет успешной проверки TLS-панели по DNS-имени:\n%s", out)
		}
	})

	t.Run("trusted certificate for wrong name still fails", func(t *testing.T) {
		certFile, keyFile := writeDoctorTLSPairSAN(t, nil, []string{"wrong.example.test"})
		_, _, panelPort := startDoctorTLSPanel(t, certFile, keyFile)
		o := doctorTestOptions(configPath, dataDir, port)
		o.PanelHost = "0.0.0.0"
		o.PanelPort = panelPort
		o.PanelTLS = true
		o.TLSCertSet = true
		o.TLSKeySet = true
		o.TLSCertPath = certFile
		o.TLSKeyPath = keyFile
		o.PublicURL = "https://panel.example.test"
		rep := buildDoctorReport(o, doctorLine{}, false)
		if rep.OK {
			t.Fatalf("сертификат на чужое имя прошёл проверку:\n%s", renderDoctor(rep))
		}
		if out := string(renderDoctor(rep)); !strings.Contains(out, "панель ") || !strings.Contains(out, "недоступна") {
			t.Fatalf("нет ошибки проверки имени TLS-панели:\n%s", out)
		}
	})

	t.Run("foreign DNS-only certificate still fails", func(t *testing.T) {
		certFile, keyFile := writeDoctorTLSPairSAN(t, nil, []string{"panel.example.test"})
		otherCert, otherKey := writeDoctorTLSPairSAN(t, nil, []string{"other.example.test"})
		_, _, panelPort := startDoctorTLSPanel(t, otherCert, otherKey)
		o := doctorTestOptions(configPath, dataDir, port)
		o.PanelHost = "0.0.0.0"
		o.PanelPort = panelPort
		o.PanelTLS = true
		o.TLSCertSet = true
		o.TLSKeySet = true
		o.TLSCertPath = certFile
		o.TLSKeyPath = keyFile
		o.PublicURL = "https://panel.example.test"
		rep := buildDoctorReport(o, doctorLine{}, false)
		if rep.OK {
			t.Fatalf("чужой DNS-only сертификат прошёл проверку:\n%s", renderDoctor(rep))
		}
		if out := string(renderDoctor(rep)); !strings.Contains(out, "панель ") || !strings.Contains(out, "недоступна") {
			t.Fatalf("нет ошибки проверки TLS-панели:\n%s", out)
		}
	})

	t.Run("missing pair reports file error", func(t *testing.T) {
		stubDoctorPanelOK(t)
		o := doctorTestOptions(configPath, dataDir, port)
		o.PanelTLS = true
		o.TLSCertSet = true
		o.TLSKeySet = true
		o.TLSCertPath = filepath.Join(t.TempDir(), "missing-cert.pem")
		o.TLSKeyPath = filepath.Join(t.TempDir(), "missing-key.pem")
		o.PublicURL = "https://panel.example.test"
		rep := buildDoctorReport(o, doctorLine{}, false)
		if rep.OK {
			t.Fatalf("отсутствующая TLS-пара прошла зелёной:\n%s", renderDoctor(rep))
		}
		out := string(renderDoctor(rep))
		if !strings.Contains(out, "TLS панели") || !strings.Contains(out, "missing-cert.pem") {
			t.Fatalf("нет ошибки файла TLS-пары:\n%s", out)
		}
	})

	t.Run("mismatched pair reports cert error", func(t *testing.T) {
		stubDoctorPanelOK(t)
		certFile, _ := writeDoctorTLSPair(t)
		_, keyFile := writeDoctorTLSPair(t)
		o := doctorTestOptions(configPath, dataDir, port)
		o.PanelTLS = true
		o.TLSCertSet = true
		o.TLSKeySet = true
		o.TLSCertPath = certFile
		o.TLSKeyPath = keyFile
		o.PublicURL = "https://panel.example.test"
		rep := buildDoctorReport(o, doctorLine{}, false)
		if rep.OK {
			t.Fatalf("несогласованная TLS-пара прошла зелёной:\n%s", renderDoctor(rep))
		}
		if out := string(renderDoctor(rep)); !strings.Contains(out, "TLS панели") {
			t.Fatalf("нет ошибки TLS-пары:\n%s", out)
		}
	})

	t.Run("untrusted server certificate fails verification", func(t *testing.T) {
		certFile, keyFile := writeDoctorTLSPair(t)
		otherCert, otherKey := writeDoctorTLSPair(t)
		_, host, panelPort := startDoctorTLSPanel(t, otherCert, otherKey)
		o := doctorTestOptions(configPath, dataDir, port)
		o.PanelHost = host
		o.PanelPort = panelPort
		o.PanelTLS = true
		o.TLSCertSet = true
		o.TLSKeySet = true
		o.TLSCertPath = certFile
		o.TLSKeyPath = keyFile
		o.PublicURL = "https://panel.example.test"
		rep := buildDoctorReport(o, doctorLine{}, false)
		if rep.OK {
			t.Fatalf("сертификат чужой панели прошёл проверку:\n%s", renderDoctor(rep))
		}
		if out := string(renderDoctor(rep)); !strings.Contains(out, "панель ") || !strings.Contains(out, "недоступна") {
			t.Fatalf("нет ошибки проверки TLS-панели:\n%s", out)
		}
	})
}

func registryFileForDoctorTest() string { return "registry.json" }

// Включённый сервер с ConfigError — проблема; выключенный — нет; пригодные
// считаются отдельно.
func TestP6DoctorReportsUnusableEnabledServer(t *testing.T) {
	stubDoctorPanelOK(t)
	stubDoctorSandboxOK(t)
	port := doctorFreePort(t)
	dataDir := t.TempDir()
	writeDoctorFile(t, filepath.Join(dataDir, "registry.json"),
		`{"version":1,"nextPort":`+strconv.Itoa(port)+`,"servers":[],"sets":[]}`)
	configPath := filepath.Join(t.TempDir(), "servers.json")
	writeDoctorFile(t, configPath, `{"servers":[
		{"name":"broken","transport":"stdio","command":[],"enabled":true},
		{"name":"good","command":["x"],"enabled":true},
		{"name":"off","transport":"stdio","command":[],"enabled":false}
	]}`)
	rep := buildDoctorReport(doctorTestOptions(configPath, dataDir, port), doctorLine{}, false)
	if rep.OK {
		t.Fatalf("непригодный включённый сервер не стал проблемой:\n%s", renderDoctor(rep))
	}
	var summary string
	problems := 0
	for _, line := range rep.Config {
		if line.Text != "" && strings.Contains(line.Text, "серверов,") {
			summary = line.Text
		}
		if !line.OK {
			problems++
			if !strings.Contains(line.Text, "broken") || !strings.Contains(line.Text, "для stdio нужен command") {
				t.Fatalf("проблема не про broken: %+v", line)
			}
			if strings.Contains(line.Text, "off") {
				t.Fatalf("выключенный сервер попал в проблемы: %+v", line)
			}
		}
	}
	if problems != 1 {
		t.Fatalf("проблем серверов %d, want 1:\n%s", problems, renderDoctor(rep))
	}
	if !strings.Contains(summary, "3 серверов, 2 включено, пригодных 1") {
		t.Fatalf("итог конфига не считает пригодные отдельно: %q", summary)
	}

	t.Run("registry source checks enabled server too", func(t *testing.T) {
		regDir := t.TempDir()
		writeDoctorFile(t, filepath.Join(regDir, "registry.json"),
			`{"version":1,"nextPort":`+strconv.Itoa(port)+`,"servers":[
				{"name":"broken","transport":"stdio","command":[],"enabled":true}
			],"sets":[]}`)
		missingCfg := filepath.Join(t.TempDir(), "servers.json")
		rep := buildDoctorReport(doctorTestOptions(missingCfg, regDir, port), doctorLine{}, false)
		if rep.OK {
			t.Fatalf("битый сервер из реестра не стал проблемой:\n%s", renderDoctor(rep))
		}
		out := string(renderDoctor(rep))
		if !strings.Contains(out, "сервер broken: для stdio нужен command") {
			t.Fatalf("нет проблемы сервера из реестра:\n%s", out)
		}
		if !strings.Contains(out, "включено 1, пригодных 0") {
			t.Fatalf("нет счёта пригодных из реестра:\n%s", out)
		}
	})
}

// Битый или нечитаемый oauth.json набора — проблема doctor; отсутствие файла
// остаётся нормой, проверка ничего не пишет и не меняет права.
func TestP6DoctorValidatesOAuthStore(t *testing.T) {
	stubDoctorPanelOK(t)
	stubDoctorSandboxOK(t)
	port := doctorFreePort(t)
	dataDir := t.TempDir()
	tok := "01234567" + "89abcdef"
	writeDoctorFile(t, filepath.Join(dataDir, "registry.json"),
		`{"version":1,"nextPort":`+strconv.Itoa(port)+`,"servers":[],"sets":[
			{"id":"case","name":"case","servers":[],"port":`+strconv.Itoa(port)+`,"token":"`+tok+`"}
		]}`)
	configPath := filepath.Join(t.TempDir(), "servers.json")
	writeDoctorFile(t, configPath, `{"servers":[]}`)
	setDir := filepath.Join(dataDir, "sets", "case")
	if err := os.MkdirAll(setDir, 0o700); err != nil {
		t.Fatal(err)
	}
	oauthPath := filepath.Join(setDir, "oauth.json")
	writeDoctorFile(t, oauthPath, `{`)

	rep := buildDoctorReport(doctorTestOptions(configPath, dataDir, port), doctorLine{}, false)
	if rep.OK {
		t.Fatalf("битый oauth.json прошёл зелёным:\n%s", renderDoctor(rep))
	}
	var found bool
	for _, line := range rep.Services {
		if !line.OK && strings.Contains(line.Text, "sets/case") && strings.Contains(line.Text, "повреждён") && strings.Contains(line.Text, "oauth.json") {
			found = true
		}
	}
	if !found {
		t.Fatalf("нет проблемы oauth.json:\n%s", renderDoctor(rep))
	}
	// Файл не чинится и не удаляется doctor.
	if body, err := os.ReadFile(oauthPath); err != nil || string(body) != `{` {
		t.Fatalf("doctor изменил oauth.json: %q, %v", body, err)
	}

	// Валидный файл снова ok и его права не трогаются.
	writeDoctorFile(t, oauthPath, `{"k":{"access_token":"`+strings.Repeat("s", 12)+`","token_type":"Bearer"}}`)
	if err := os.Chmod(oauthPath, 0o644); err != nil {
		t.Fatal(err)
	}
	rep = buildDoctorReport(doctorTestOptions(configPath, dataDir, port), doctorLine{}, false)
	if !rep.OK {
		t.Fatalf("валидный oauth.json дал проблемы:\n%s", renderDoctor(rep))
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(oauthPath)
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o644 {
			t.Fatalf("doctor поменял права oauth.json: %o", perm)
		}
	}

	t.Run("unreadable oauth store is a problem", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("POSIX-only: права 0000 проверяет DACL")
		}
		if os.Geteuid() == 0 {
			t.Skip("root читает файл с правами 0000")
		}
		writeDoctorFile(t, oauthPath, `{"k":{"access_token":"`+strings.Repeat("t", 12)+`"}}`)
		if err := os.Chmod(oauthPath, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(oauthPath, 0o600) })
		rep := buildDoctorReport(doctorTestOptions(configPath, dataDir, port), doctorLine{}, false)
		if rep.OK {
			t.Fatalf("нечитаемый oauth.json прошёл зелёным:\n%s", renderDoctor(rep))
		}
		if out := string(renderDoctor(rep)); !strings.Contains(out, "sets/case") || !strings.Contains(out, "oauth.json") {
			t.Fatalf("нет проблемы нечитаемого oauth.json:\n%s", out)
		}
		info, err := os.Stat(oauthPath)
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o000 {
			t.Fatalf("doctor поменял права нечитаемого oauth.json: %o", perm)
		}
	})

	t.Run("invalid expiry hides raw decoder value", func(t *testing.T) {
		synthetic := "SYNTH_EXPIRY_VALUE_" + "7f3a"
		writeDoctorFile(t, oauthPath, `{"k":{"access_token":"opaque","expiry":"`+synthetic+`"}}`)
		rep := buildDoctorReport(doctorTestOptions(configPath, dataDir, port), doctorLine{}, false)
		if rep.OK {
			t.Fatalf("oauth.json с битым expiry прошёл зелёным:\n%s", renderDoctor(rep))
		}
		out := string(renderDoctor(rep))
		if strings.Contains(out, synthetic) {
			t.Fatalf("doctor вывел сырое значение expiry:\n%s", out)
		}
		if !strings.Contains(out, "sets/case") || !strings.Contains(out, "oauth.json") || !strings.Contains(out, "повреждён") || !strings.Contains(out, "неверный формат JSON") {
			t.Fatalf("нет безопасной категории ошибки oauth.json:\n%s", out)
		}
	})
}

// Проверка bwrap видит серверы из реестра, когда клиентского servers.json
// нет; выбранный источник (конфиг) по-прежнему главнее реестра.
func TestP6DoctorRegistryOnlyBwrap(t *testing.T) {
	stubDoctorPanelOK(t)
	port := doctorFreePort(t)
	dataDir := t.TempDir()
	writeDoctorFile(t, filepath.Join(dataDir, "registry.json"),
		`{"version":1,"nextPort":`+strconv.Itoa(port)+`,"servers":[
			{"name":"sandboxed","command":["x"],"enabled":true,"sandbox":{"mode":"bwrap"}}
		],"sets":[]}`)
	missingCfg := filepath.Join(t.TempDir(), "servers.json")

	oldProbe := doctorSandboxProbe
	doctorSandboxProbe = func() error { return errors.New("bwrap не найден в PATH — установите bubblewrap") }
	t.Cleanup(func() { doctorSandboxProbe = oldProbe })

	rep := buildDoctorReport(doctorTestOptions(missingCfg, dataDir, port), doctorLine{}, false)
	if rep.OK {
		t.Fatalf("bwrap из реестра без bwrap в PATH прошёл зелёным:\n%s", renderDoctor(rep))
	}
	var sandboxProblem bool
	for _, line := range rep.Services {
		if !line.OK && strings.Contains(line.Text, "песочница") && strings.Contains(line.Text, "bwrap не найден в PATH") {
			sandboxProblem = true
		}
	}
	if !sandboxProblem {
		t.Fatalf("нет проблемы песочницы из реестра:\n%s", renderDoctor(rep))
	}

	// Если конфиг есть, источник — он; bwrap из реестра не должен давать проблему.
	configPath := filepath.Join(t.TempDir(), "servers.json")
	writeDoctorFile(t, configPath, `{"servers":[]}`)
	rep = buildDoctorReport(doctorTestOptions(configPath, dataDir, port), doctorLine{}, false)
	if !rep.OK {
		t.Fatalf("сервер реестра дал проблему при выбранном конфиге:\n%s", renderDoctor(rep))
	}
}

// Выключенный bwrap-сервер или enabled с fallback (warn/allow) при недоступном
// bwrap — предупреждение (exit 0); ошибка только для enabled fail-closed.
func TestP6DoctorBwrapFallbackWarning(t *testing.T) {
	requirePOSIX(t, "bwrap и путь /usr проверяются на POSIX")
	stubDoctorPanelOK(t)
	port := doctorFreePort(t)
	missCfg := filepath.Join(t.TempDir(), "servers.json")

	oldProbe := doctorSandboxProbe
	doctorSandboxProbe = func() error { return errors.New("bwrap не найден в PATH — установите bubblewrap") }
	t.Cleanup(func() { doctorSandboxProbe = oldProbe })

	cases := []struct {
		name     string
		server   string
		wantOK   bool
		wantText string
	}{
		{"disabled fail-closed", `{"name":"off","command":["x"],"enabled":false,"sandbox":{"mode":"bwrap"}}`, true, "внимание: песочница"},
		{"enabled fallback warn", `{"name":"warn","command":["x"],"enabled":true,"sandbox":{"mode":"bwrap","onUnavailable":"warn"}}`, true, "внимание: песочница"},
		{"enabled fallback allow", `{"name":"allow","command":["x"],"enabled":true,"sandbox":{"mode":"bwrap","onUnavailable":"allow"}}`, true, "внимание: песочница"},
		{"enabled fail-closed", `{"name":"required","command":["x"],"enabled":true,"sandbox":{"mode":"bwrap","onUnavailable":"deny"}}`, false, "проблема: песочница"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dataDir := t.TempDir()
			writeDoctorFile(t, filepath.Join(dataDir, "registry.json"),
				`{"version":1,"nextPort":`+strconv.Itoa(port)+`,"servers":[`+tc.server+`],"sets":[]}`)
			rep := buildDoctorReport(doctorTestOptions(missCfg, dataDir, port), doctorLine{}, false)
			if rep.OK != tc.wantOK {
				t.Fatalf("OK=%v, want %v, проблем %d:\n%s", rep.OK, tc.wantOK, rep.Problems, renderDoctor(rep))
			}
			out := string(renderDoctor(rep))
			if !strings.Contains(out, tc.wantText) || !strings.Contains(out, "bwrap не найден в PATH") {
				t.Fatalf("нет ожидаемой строки %q:\n%s", tc.wantText, out)
			}
		})
	}
}

// Реальный бинарник с пустым PATH: сервер с bwrap из одного реестра даёт
// проблему и код 1 (без кэша sandbox.Probe в процессе теста).
func TestP6DoctorRegistryOnlyBwrapBinary(t *testing.T) {
	requirePOSIX(t, "пустой PATH и запуск бинарника проверяются на POSIX")
	bin := filepath.Join(t.TempDir(), "mcprig-p6-doctor")
	build := exec.Command("go", "build", "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("сборка: %v\n%s", err, out)
	}
	dataDir := t.TempDir()
	writeDoctorFile(t, filepath.Join(dataDir, "registry.json"),
		`{"version":1,"nextPort":9100,"servers":[
			{"name":"sandboxed","command":["x"],"enabled":true,"sandbox":{"mode":"bwrap"}}
		],"sets":[]}`)
	missingCfg := filepath.Join(t.TempDir(), "servers.json")
	cmd := exec.Command(bin, "doctor", "--json", "--config", missingCfg)
	cmd.Env = []string{
		"PATH=" + t.TempDir(),
		"MCPRIG_DATA_DIR=" + dataDir,
		"MCPRIG_HOST=127.0.0.1",
		"MCPRIG_PORT=1",
		"HOME=" + t.TempDir(),
	}
	out, err := cmd.Output()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
		t.Fatalf("doctor без bwrap: err=%v, want exit 1\n%s", err, out)
	}
	var rep doctorReport
	if err := json.Unmarshal(out, &rep); err != nil {
		t.Fatalf("doctor --json: %v\n%s", err, out)
	}
	var sandboxProblem bool
	for _, line := range rep.Services {
		if !line.OK && strings.Contains(line.Text, "песочница") && strings.Contains(line.Text, "bwrap не найден в PATH") {
			sandboxProblem = true
		}
	}
	if !sandboxProblem {
		t.Fatalf("в отчёте бинарника нет проблемы bwrap:\n%s", out)
	}

	// Выключенный/допускающий fallback bwrap не даёт код 1: предупреждение,
	// здоровье панели отвечает 200.
	healthz := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			w.WriteHeader(http.StatusOK)
		}
	}))
	t.Cleanup(healthz.Close)
	_, panelPort, err := net.SplitHostPort(strings.TrimPrefix(healthz.URL, "http://"))
	if err != nil {
		t.Fatalf("адрес healthz: %v", err)
	}
	for _, tc := range []struct {
		name   string
		server string
	}{
		{"disabled", `{"name":"off","command":["x"],"enabled":false,"sandbox":{"mode":"bwrap"}}`},
		{"fallback", `{"name":"warn","command":["x"],"enabled":true,"sandbox":{"mode":"bwrap","onUnavailable":"warn"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeDoctorFile(t, filepath.Join(dataDir, "registry.json"),
				`{"version":1,"nextPort":9100,"servers":[`+tc.server+`],"sets":[]}`)
			cmd := exec.Command(bin, "doctor", "--json", "--config", missingCfg)
			cmd.Env = []string{
				"PATH=" + t.TempDir(),
				"MCPRIG_DATA_DIR=" + dataDir,
				"MCPRIG_HOST=127.0.0.1",
				"MCPRIG_PORT=" + panelPort,
				"HOME=" + t.TempDir(),
			}
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("doctor с bwrap-предупреждением: err=%v, want exit 0\n%s", err, out)
			}
			var rep doctorReport
			if err := json.Unmarshal(out, &rep); err != nil {
				t.Fatalf("doctor --json: %v\n%s", err, out)
			}
			if !rep.OK {
				t.Fatalf("предупреждение стало проблемой:\n%s", out)
			}
			var warning bool
			for _, line := range rep.Services {
				if line.OK && strings.Contains(line.Text, "предупреждение: песочница") && strings.Contains(line.Text, "bwrap не найден в PATH") {
					warning = true
				}
			}
			if !warning {
				t.Fatalf("нет предупреждения песочницы:\n%s", out)
			}
		})
	}
}

// Legacy-запись с одним token читается как канонический активный ключ; doctor
// не считает её отсутствующей и не переписывает реестр.
func TestP6DoctorLegacyKey(t *testing.T) {
	stubDoctorPanelOK(t)
	stubDoctorSandboxOK(t)
	port := doctorFreePort(t)
	dataDir := t.TempDir()
	regPath := filepath.Join(dataDir, "registry.json")
	tok := "01234567" + "89abcdef"
	regBody := `{"version":1,"nextPort":` + strconv.Itoa(port) + `,"servers":[],"sets":[
		{"id":"legacy","name":"legacy","servers":[],"port":` + strconv.Itoa(port) + `,"token":"` + tok + `"}
	]}`
	writeDoctorFile(t, regPath, regBody)
	configPath := filepath.Join(t.TempDir(), "servers.json")
	writeDoctorFile(t, configPath, `{"servers":[]}`)

	rep := buildDoctorReport(doctorTestOptions(configPath, dataDir, port), doctorLine{}, false)
	if !rep.OK || rep.Problems != 0 {
		t.Fatalf("legacy-ключ дал проблемы %d:\n%s", rep.Problems, renderDoctor(rep))
	}
	if out := string(renderDoctor(rep)); !strings.Contains(out, "legacy: ключей 1, активный — 01234567") {
		t.Fatalf("legacy-ключ не показан активным:\n%s", out)
	}
	after, err := os.ReadFile(regPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != regBody {
		t.Fatalf("doctor переписал реестр с legacy-ключом:\n%s", after)
	}
}

// MCPRIG_AUTH=off главнее пароля: предупреждение остаётся, код 0; без off
// заданный пароль закрывает вопрос.
func TestP6DoctorAuthOffWinsOverPassword(t *testing.T) {
	stubDoctorPanelOK(t)
	stubDoctorSandboxOK(t)
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, "MCPRIG_") {
			t.Setenv(name, "")
		}
	}
	port := doctorFreePort(t)
	dataDir := t.TempDir()
	writeDoctorFile(t, filepath.Join(dataDir, "registry.json"),
		`{"version":1,"nextPort":`+strconv.Itoa(port)+`,"servers":[],"sets":[]}`)
	configPath := filepath.Join(t.TempDir(), "servers.json")
	writeDoctorFile(t, configPath, `{"servers":[]}`)
	t.Setenv("MCPRIG_DATA_DIR", dataDir)
	t.Setenv("MCPRIG_HOST", "127.0.0.1")
	t.Setenv("MCPRIG_PORT", "1")
	t.Setenv("MCPRIG_TLS_CERT", "")
	t.Setenv("MCPRIG_TLS_KEY", "")
	t.Setenv("MCPRIG_PUBLIC_URL", "")
	t.Setenv("MCPRIG_PASSWORD", strings.Repeat("p", 16))
	t.Setenv("MCPRIG_PASSWORD_HASH", "")
	t.Setenv("MCPRIG_AUTH", "off")

	var wrong error
	out := captureStdout(t, func() {
		wrong = runDoctor([]string{"-config", configPath})
	})
	if wrong != nil {
		t.Fatalf("runDoctor с MCPRIG_AUTH=off: %v\n%s", wrong, out)
	}
	if !strings.Contains(out, "внимание: панель без пароля") || !strings.Contains(out, "MCPRIG_AUTH=off главнее") {
		t.Fatalf("при MCPRIG_AUTH=off и пароле нет предупреждения:\n%s", out)
	}

	t.Setenv("MCPRIG_AUTH", "")
	out = captureStdout(t, func() {
		wrong = runDoctor([]string{"-config", configPath})
	})
	if wrong != nil {
		t.Fatalf("runDoctor с паролем: %v\n%s", wrong, out)
	}
	if strings.Contains(out, "без пароля") {
		t.Fatalf("предупреждение при действующем пароле:\n%s", out)
	}
}
