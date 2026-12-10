package aspera

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
)

const (
	// The certificate is private to this user and renewed automatically, so a
	// short lifetime costs nothing.
	tlsCertValidity = 90 * 24 * time.Hour
	// Renew when less than this is left, so a transfer never starts with a
	// certificate that is about to expire.
	tlsRenewBefore = 30 * 24 * time.Hour
)

// tlsDir is where the per-user transferd certificate and key are kept.
func tlsDir() string {
	return filepath.Join(SDKDir(), "tls")
}

// ensureTLSMaterial returns the paths of a usable self-signed certificate and
// its private key, creating or renewing them when they are missing, invalid
// or expire within renewBefore. The certificate is the only thing the client
// trusts, so only a daemon holding the matching private key (readable only by
// the current user) can pass the TLS handshake.
func ensureTLSMaterial(dir string, validity, renewBefore time.Duration) (certPath, keyPath string, err error) {
	certPath = filepath.Join(dir, "server.crt")
	keyPath = filepath.Join(dir, "server.key")
	addr, _ := daemonAddressAndPort()
	if tlsMaterialUsable(certPath, keyPath, addr, renewBefore) {
		return
	}

	if err = os.MkdirAll(dir, 0700); err != nil {
		return "", "", fmt.Errorf("failed to create %s: %v", dir, err)
	}
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", "", fmt.Errorf("failed to generate TLS key: %v", err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return "", "", fmt.Errorf("failed to generate TLS serial number: %v", err)
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "asperatransferd-local"},
		NotBefore:             now.Add(-5 * time.Minute), // tolerate small clock skew
		NotAfter:              now.Add(validity),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	if ip := net.ParseIP(addr); ip != nil {
		tmpl.IPAddresses = []net.IP{ip}
	} else {
		tmpl.DNSNames = []string{addr}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		return "", "", fmt.Errorf("failed to create TLS certificate: %v", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		return "", "", fmt.Errorf("failed to encode TLS key: %v", err)
	}

	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	// Key first: a half-written pair fails tlsMaterialUsable and is regenerated.
	if err = writeFileAtomic(keyPath, keyPEM, 0600); err != nil {
		return "", "", err
	}
	if err = writeFileAtomic(certPath, certPEM, 0644); err != nil {
		return "", "", err
	}
	return
}

// tlsMaterialUsable reports whether the certificate and key exist, belong
// together, cover the configured address and are not close to expiry.
func tlsMaterialUsable(certPath, keyPath, addr string, renewBefore time.Duration) bool {
	pair, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return false
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return false
	}
	if time.Until(leaf.NotAfter) < renewBefore {
		return false
	}
	if !leaf.IsCA || (leaf.KeyUsage&x509.KeyUsageCertSign == 0) {
		return false
	}
	return leaf.VerifyHostname(addr) == nil
}

// writeFileAtomic writes via a temp file and rename so that concurrent CLI
// invocations never observe a partially written file.
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp*")
	if err != nil {
		return fmt.Errorf("failed to write %s: %v", path, err)
	}
	tmp := f.Name()
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp, perm)
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
		return fmt.Errorf("failed to write %s: %v", path, err)
	}
	return nil
}

// dialTLS connects to target over TLS 1.3, trusting only the certificate at
// certPath (no system CAs), and sends token with every call.
func dialTLS(target, certPath, token string) (*grpc.ClientConn, error) {
	pemBytes, err := os.ReadFile(certPath)
	if err != nil {
		return nil, fmt.Errorf("failed to read TLS certificate: %v", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pemBytes) {
		return nil, fmt.Errorf("invalid TLS certificate in %s", certPath)
	}
	addr, _ := daemonAddressAndPort()
	creds := credentials.NewTLS(&tls.Config{
		RootCAs:    pool,
		ServerName: addr,
		MinVersion: tls.VersionTLS13,
	})
	return grpc.Dial(target,
		grpc.WithTransportCredentials(creds),
		grpc.WithPerRPCCredentials(tokenCredentials{token: token}),
	)
}

// portInUse reports whether something accepts TCP connections on the
// transferd address and port, regardless of what protocol it speaks.
func portInUse(addr string, port int) bool {
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(addr, strconv.Itoa(port)), 500*time.Millisecond)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}
