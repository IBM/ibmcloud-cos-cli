package aspera

import (
	"crypto/tls"
	"crypto/x509"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/credentials"
)

func loadLeaf(t *testing.T, certPath, keyPath string) *x509.Certificate {
	pair, err := tls.LoadX509KeyPair(certPath, keyPath)
	require.NoError(t, err)
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	require.NoError(t, err)
	return leaf
}

func TestEnsureTLSMaterialCreatesAndReuses(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "tls")
	certPath, keyPath, err := ensureTLSMaterial(dir, time.Hour*24*90, time.Hour*24*30)
	require.NoError(t, err)

	leaf := loadLeaf(t, certPath, keyPath)
	assert.NoError(t, leaf.VerifyHostname(defaultAddress))
	pool := x509.NewCertPool()
	pool.AddCert(leaf)
	_, err = leaf.Verify(x509.VerifyOptions{
		Roots: pool,
	})
	assert.NoError(t, err)
	if runtime.GOOS != "windows" {
		info, err := os.Stat(keyPath)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0600), info.Mode().Perm())
	}

	// second call reuses the same certificate
	_, _, err = ensureTLSMaterial(dir, time.Hour*24*90, time.Hour*24*30)
	require.NoError(t, err)
	assert.Equal(t, leaf.SerialNumber, loadLeaf(t, certPath, keyPath).SerialNumber)
}

func TestEnsureTLSMaterialRenewsNearExpiry(t *testing.T) {
	dir := t.TempDir()
	// valid for 1 day, but we ask for renewal when < 30 days remain
	certPath, keyPath, err := ensureTLSMaterial(dir, time.Hour*24, time.Hour)
	require.NoError(t, err)
	old := loadLeaf(t, certPath, keyPath)

	_, _, err = ensureTLSMaterial(dir, time.Hour*24*90, time.Hour*24*30)
	require.NoError(t, err)
	renewed := loadLeaf(t, certPath, keyPath)
	assert.NotEqual(t, old.SerialNumber, renewed.SerialNumber)
	assert.True(t, renewed.NotAfter.After(old.NotAfter))
}

func TestEnsureTLSMaterialRegeneratesCorruptFiles(t *testing.T) {
	dir := t.TempDir()
	certPath, keyPath, err := ensureTLSMaterial(dir, time.Hour*24*90, time.Hour*24*30)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(certPath, []byte("garbage"), 0644))

	_, _, err = ensureTLSMaterial(dir, time.Hour*24*90, time.Hour*24*30)
	require.NoError(t, err)
	assert.NoError(t, loadLeaf(t, certPath, keyPath).VerifyHostname(defaultAddress))
}

func TestWriteDaemonConfigIncludesTLS(t *testing.T) {
	t.Setenv("ASPERA_SDK_PATH", t.TempDir())
	path, err := writeDaemonConfig("tok", "/c.crt", "/c.key")
	require.NoError(t, err)
	defer os.Remove(path)

	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.JSONEq(t, `{"address":"127.0.0.1","port":55002,
		"authentication":{"enabled":true,"api_key":"tok"},
		"tls":{"enabled":true,"certificate":"/c.crt","key":"/c.key","min_tls_version":"TLSv13"}}`, string(data))
}

// startTLSListener starts a real gRPC server using the cert at certPath/keyPath.
func startTLSListener(t *testing.T, certPath, keyPath string) string {
	creds, err := credentials.NewServerTLSFromFile(certPath, keyPath)
	require.NoError(t, err)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	srv := grpc.NewServer(grpc.Creds(creds))
	go srv.Serve(l)
	t.Cleanup(srv.Stop)
	return l.Addr().String()
}

// handshakeResult dials target and reports whether the TLS handshake succeeded.
func handshakeResult(t *testing.T, target, certPath string) bool {
	cc, err := dialTLS(target, certPath, "tok")
	require.NoError(t, err)
	defer cc.Close()
	cc.Connect()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		switch cc.GetState() {
		case connectivity.Ready:
			return true
		case connectivity.TransientFailure:
			return false
		}
		time.Sleep(20 * time.Millisecond)
	}
	return false
}

func TestDialTLSTrustsOnlyPinnedCertificate(t *testing.T) {
	good := t.TempDir()
	goodCert, goodKey, err := ensureTLSMaterial(good, time.Hour*24*90, time.Hour)
	require.NoError(t, err)
	evil := t.TempDir()
	evilCert, evilKey, err := ensureTLSMaterial(evil, time.Hour*24*90, time.Hour)
	require.NoError(t, err)

	// the legitimate daemon (holds the pinned key) is accepted
	assert.True(t, handshakeResult(t, startTLSListener(t, goodCert, goodKey), goodCert))
	// an impostor with its own certificate is rejected
	assert.False(t, handshakeResult(t, startTLSListener(t, evilCert, evilKey), goodCert))
}

func TestDialTLSRejectsPlaintextListener(t *testing.T) {
	certPath, _, err := ensureTLSMaterial(t.TempDir(), time.Hour*24*90, time.Hour)
	require.NoError(t, err)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	assert.False(t, handshakeResult(t, l.Addr().String(), certPath))
}

func TestTokenCredentialsRequireTLS(t *testing.T) {
	assert.True(t, tokenCredentials{}.RequireTransportSecurity())
}

func TestDaemonAddressAndPortDefaults(t *testing.T) {
	t.Setenv("ASPERA_SDK_PATH", t.TempDir())
	addr, port := daemonAddressAndPort()
	assert.Equal(t, defaultAddress, addr)
	assert.Equal(t, defaultPort, port)
}

func TestDaemonAddressAndPortFromConfig(t *testing.T) {
	sdkDir := t.TempDir()
	t.Setenv("ASPERA_SDK_PATH", sdkDir)
	cfgDir := filepath.Join(sdkDir, "config")
	require.NoError(t, os.MkdirAll(cfgDir, 0700))

	// Config with custom address and numeric port
	cfgContent := `{"address": "127.0.0.2", "port": 55100}`
	require.NoError(t, os.WriteFile(filepath.Join(cfgDir, "asperatransferd.json"), []byte(cfgContent), 0644))

	addr, port := daemonAddressAndPort()
	assert.Equal(t, "127.0.0.2", addr)
	assert.Equal(t, 55100, port)

	// Config with string port
	cfgContent = `{"address": "127.0.0.3", "port": "55200"}`
	require.NoError(t, os.WriteFile(filepath.Join(cfgDir, "asperatransferd.json"), []byte(cfgContent), 0644))

	addr, port = daemonAddressAndPort()
	assert.Equal(t, "127.0.0.3", addr)
	assert.Equal(t, 55200, port)
}

func TestWriteDaemonConfigWithCustomAddressAndPort(t *testing.T) {
	sdkDir := t.TempDir()
	t.Setenv("ASPERA_SDK_PATH", sdkDir)
	cfgDir := filepath.Join(sdkDir, "config")
	require.NoError(t, os.MkdirAll(cfgDir, 0700))

	cfgContent := `{"address": "127.0.0.1", "port": 55999, "log_level": "info"}`
	require.NoError(t, os.WriteFile(filepath.Join(cfgDir, "asperatransferd.json"), []byte(cfgContent), 0644))

	path, err := writeDaemonConfig("tok123", "/cert.crt", "/key.key")
	require.NoError(t, err)
	defer os.Remove(path)

	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.JSONEq(t, `{"address":"127.0.0.1","port":55999,"log_level":"info",
		"authentication":{"enabled":true,"api_key":"tok123"},
		"tls":{"enabled":true,"certificate":"/cert.crt","key":"/key.key","min_tls_version":"TLSv13"}}`, string(data))
}

func TestPortInUse(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer l.Close()

	port := l.Addr().(*net.TCPAddr).Port
	assert.True(t, portInUse("127.0.0.1", port))
	// Unused port
	assert.False(t, portInUse("127.0.0.1", port+1000))
}
